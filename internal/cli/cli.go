// Package cli implements the sdd command-line interface: a thin layer over the
// use cases in internal/app, which the MCP server shares.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/agents"
	"github.com/darkcarard/quipu-sdd/internal/app"
	"github.com/darkcarard/quipu-sdd/internal/config"
	"github.com/darkcarard/quipu-sdd/internal/diffview"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/templates"
	"github.com/darkcarard/quipu-sdd/internal/version"
)

// Exit codes.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

// App holds the I/O and working directory for a CLI invocation.
type App struct {
	Dir    string    // working directory; commands find the project root at or above it
	Stdin  io.Reader // nil: no input
	Stdout io.Writer
	Stderr io.Writer

	// Identity returns who performs an action; nil reads git config user.name/email.
	Identity func(ctx context.Context) (feature.Identity, error)
	// Now returns the current time; nil uses time.Now.
	Now func() time.Time
	// DiffEnv is where `sdd review` looks for an editor; the zero value uses
	// the process environment.
	DiffEnv diffview.Env
}

type command struct {
	name      string
	summary   string
	milestone string // non-empty for commands not implemented yet
	run       func(a *App, ctx context.Context, args []string) error
}

func (a *App) commands() []command {
	return []command{
		{name: "init", summary: "Set up sdd in the current project (and an agent with --agent)", run: (*App).runInit},
		{name: "version", summary: "Print the Quipu (sdd) version", run: (*App).runVersion},
		{name: "status", summary: "Show feature state and the next action", run: (*App).runStatus},
		{name: "guide", summary: "Print the drafting instructions and template for a topic", run: (*App).runGuide},
		{name: "mcp", summary: "Serve sdd to a coding agent over MCP (stdio)", run: (*App).runMCP},
		{name: "hook", summary: "Agent hooks: block human-only commands, run /sdd actions typed in the prompt", run: (*App).runHook},
		{name: "adopt", summary: "Inventory an existing project to document it as baseline specs", run: (*App).runAdopt},
		{name: "feature", summary: "Show or change a feature's title and description", run: (*App).runFeature},
		{name: "spec", summary: "Create, lint and approve specs", run: (*App).runSpec},
		{name: "plan", summary: "Create and approve the implementation plan", run: (*App).runPlan},
		{name: "amend", summary: "Change a merged feature's behavior through its specs and a short plan (open, drop)", run: (*App).runAmend},
		{name: "fix", summary: "Fix a merged feature's code against an existing AC (new, approve, drop)", run: (*App).runFix},
		{name: "decision", summary: "Project decisions: ADRs (approved with sdd approve ADR-###) and their analyses, DARs (new, list)", run: (*App).runDecision},
		{name: "quick", summary: "Small changes no spec describes: one verified commit, approved and merged (new, verify, drop, list)", run: (*App).runQuick},
		{name: "implement", summary: "Start implementing a feature in its isolated worktree", run: (*App).runImplement},
		{name: "task", summary: "Get the next task or finish the current one (used by the agent)", run: (*App).runTask},
		{name: "group", summary: "Verify and commit the current group (used by the agent)", run: (*App).runGroup},
		{name: "review", summary: "Review the group awaiting approval (sdd review G2)", run: (*App).runReview},
		{name: "approve", summary: "Approve the reviewed group and continue (sdd approve G2), a quick change (Q3) or an ADR (ADR-004)", run: (*App).runApproveGroup},
		{name: "revise", summary: "Send review feedback to the agent for the current group", run: (*App).runRevise},
		{name: "resume", summary: "Repair state after an interruption", run: (*App).runResume},
		{name: "merge", summary: "Merge a validated feature into the project's branch and remove its worktree", run: (*App).runMerge},
		{name: "clean", summary: "Remove a feature worktree (the branch is kept)", run: (*App).runClean},
		{name: "validate", summary: "Run integration tests and every sync check, write the report", run: (*App).runValidate},
		{name: "sync", summary: "Check consistency between specs, plan and code", run: (*App).runSync},
		{name: "trace", summary: "Trace an ID across specs, plan, commits and tests", run: (*App).runTrace},
		{name: "upgrade", summary: "Migrate the project layout to this binary's version", milestone: "later"},
	}
}

// Run executes the CLI with args (excluding the program name) and returns an exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		a.usage(a.Stdout)
		if len(args) == 0 {
			return ExitUsage
		}
		return ExitOK
	}
	for _, c := range a.commands() {
		if c.name != args[0] {
			continue
		}
		if c.run == nil {
			fmt.Fprintf(a.Stderr, "sdd %s: not implemented yet (planned for %s, see docs/ROADMAP.md)\n", c.name, c.milestone)
			return ExitError
		}
		err := c.run(a, ctx, args[1:])
		switch {
		case err == nil:
			return ExitOK
		case errors.Is(err, flag.ErrHelp):
			return ExitOK
		case errors.Is(err, errUsage):
			return ExitUsage
		case errors.Is(err, errFailed):
			return ExitError
		default:
			fmt.Fprintf(a.Stderr, "sdd %s: %v\n", c.name, err)
			return ExitError
		}
	}
	fmt.Fprintf(a.Stderr, "sdd: unknown command %q\n\n", args[0])
	a.usage(a.Stderr)
	return ExitUsage
}

var (
	errUsage = errors.New("usage error")
	// errFailed makes a command exit with ExitError after it has already reported why.
	errFailed = errors.New("failed")
)

func (a *App) usage(w io.Writer) {
	fmt.Fprintln(w, "Quipu: Spec-Driven Development for coding agents")
	fmt.Fprintln(w, "\nUsage: sdd <command> [arguments]\n\nCommands:")
	for _, c := range a.commands() {
		note := ""
		if c.run == nil {
			note = fmt.Sprintf(" (%s)", c.milestone)
		}
		fmt.Fprintf(w, "  %-10s %s%s\n", c.name, c.summary, note)
	}
	fmt.Fprintln(w, "\nWorkflow: specify → plan → implement → validate. See docs/WORKFLOW.md.")
}

func (a *App) newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("sdd "+name, flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	return fs
}

// parseArgs parses flags that may appear before, between or after positional
// arguments (Go's flag package stops at the first positional one).
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func (a *App) usageErr(usage string) error {
	fmt.Fprintln(a.Stderr, "usage: "+usage)
	return errUsage
}

// open loads the project that contains the working directory.
func (a *App) open() (*app.App, error) {
	p, err := app.Open(a.Dir)
	if err != nil {
		return nil, err
	}
	p.Who, p.Now = a.Identity, a.Now
	p.Warn = func(msg string) { fmt.Fprintln(a.Stderr, "warning: "+msg) }
	return p, nil
}

func (a *App) runVersion(_ context.Context, args []string) error {
	fs := a.newFlagSet("version")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "sdd %s (Quipu, layout v%d, %s, %s/%s)\n",
		version.Version, version.LayoutVersion, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return nil
}

const initUsage = "sdd init [--agent claude|codex|antigravity|generic[,…]] [--check] [--force]"

func (a *App) runInit(_ context.Context, args []string) error {
	fs := a.newFlagSet("init")
	force := fs.Bool("force", false, "overwrite templates and profiles in .sdd/ with the built-in versions")
	agent := fs.String("agent", "", "also set up coding agents, comma-separated: "+strings.Join(agents.Names, ", "))
	check := fs.Bool("check", false, "report what is missing without writing anything")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var chosen []string
	for _, n := range strings.Split(*agent, ",") {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" && !slices.Contains(chosen, n) {
			chosen = append(chosen, n)
		}
	}
	bad := slices.ContainsFunc(chosen, func(n string) bool { return !slices.Contains(agents.Names, n) })
	if fs.NArg() > 0 || bad || (*check && *force) {
		return a.usageErr(initUsage)
	}
	l := state.Layout{Root: a.Dir}
	if _, err := os.Stat(filepath.Join(a.Dir, ".git")); err != nil {
		fmt.Fprintln(a.Stderr, "warning: not a git repository; run `git init` before `sdd implement` (worktrees need git)")
	}

	// sdd's own files: sdd.yaml, .sdd/.gitignore, templates and profiles.
	own := []agents.File{
		agents.OwnFile(rel(a.Dir, l.ConfigFile()), []byte(config.DefaultYAML())),
		{Path: rel(a.Dir, l.GitignoreFile()), Content: []byte(state.Gitignore)},
	}
	missingTemplates, err := templates.Missing(l.TemplatesDir(), l.ProfilesDir())
	if err != nil {
		return err
	}
	// Agents can share files (AGENTS.md, .agents/skills): each is listed once.
	var files []agents.File
	for _, n := range chosen {
		list, err := agents.Files(n, app.WorkflowGuide())
		if err != nil {
			return err
		}
		for _, f := range list {
			if !slices.ContainsFunc(files, func(g agents.File) bool { return g.Path == f.Path }) {
				files = append(files, f)
			}
		}
	}

	if *check {
		results, err := agents.Install(a.Dir, append(own, files...), true)
		if err != nil {
			return err
		}
		todo := a.report(results)
		if slices.Contains(chosen, "claude") {
			todo.obsolete = a.reportObsolete()
		}
		for _, p := range missingTemplates {
			fmt.Fprintf(a.Stdout, "missing  %s\n", rel(a.Dir, p))
		}
		todo.missing = todo.missing || len(missingTemplates) > 0
		if steps := todo.steps(*agent); len(steps) > 0 {
			fmt.Fprintln(a.Stdout, "\nTo finish:")
			for i, st := range steps {
				fmt.Fprintf(a.Stdout, "  %d. %s\n", i+1, st)
			}
			return errFailed
		}
		fmt.Fprintln(a.Stdout, "Everything is in place.")
		if slices.Contains(chosen, "claude") {
			fmt.Fprintln(a.Stdout, "Each person installs the Quipu plugin once: "+agents.MarketplaceAdd+" (once per machine), then "+agents.PluginInstall)
		}
		return nil
	}

	if err := l.Init(); err != nil {
		return err
	}
	results, err := agents.Install(a.Dir, own, false)
	if err != nil {
		return err
	}
	written, err := templates.Install(l.TemplatesDir(), l.ProfilesDir(), *force)
	if err != nil {
		return fmt.Errorf("installing templates: %w", err)
	}
	a.report(results)
	for _, p := range written {
		fmt.Fprintf(a.Stdout, "created  %s\n", rel(a.Dir, p))
	}
	if len(files) > 0 {
		results, err := agents.Install(a.Dir, files, false)
		if err != nil {
			return err
		}
		a.report(results)
	}
	if slices.Contains(chosen, "claude") {
		a.reportObsolete()
	}

	if len(chosen) == 0 {
		next := "sdd init --agent claude|codex|antigravity|generic, or sdd spec new <feature>"
		if _, err := os.Stat(filepath.Join(a.Dir, ".claude", "settings.json")); err == nil {
			next = "type /sdd help in Claude Code (sdd init --agent claude --check shows what its setup still needs)"
		}
		fmt.Fprintln(a.Stdout, "\nSDD initialized. Next: "+next)
	}
	for _, n := range chosen {
		fmt.Fprintln(a.Stdout, "\n"+agentReady[n])
	}
	return nil
}

// agentReady is what to do once an agent's files are installed.
var agentReady = map[string]string{
	"claude": "Claude Code is set up. Each person on the project installs the Quipu plugin once:\n" +
		"  " + agents.MarketplaceAdd + "   # once per machine\n" +
		"  " + agents.PluginInstall + "\n" +
		"then restarts Claude Code here and starts with /sdd spec <feature or description> (/sdd help lists the rest).",
	"codex": "Codex is set up (experimental: Codex support is frozen at v0.6). Trust this project when Codex asks (it loads .codex/ only in trusted projects),\n" +
		"review and trust the sdd hook with /hooks, then start with $sdd-spec <feature or description>.",
	"antigravity": "Antigravity is set up (experimental: Antigravity support is frozen at v0.6). Trust this folder when agy asks and check the sdd server with /mcp;\n" +
		"then start with /sdd-spec <feature or description>.",
	"generic": "AGENTS.md explains the workflow to your agent (experimental: frozen at v0.6). Register `sdd mcp` (stdio) as an MCP server if your agent supports it.",
}

// initTodo is what `sdd init --check` found still to do.
type initTodo struct {
	missing  bool     // files `sdd init` would create
	snippets bool     // existing files to complete by hand
	differ   bool     // existing files that differ from this version's
	earlier  []string // files an earlier sdd wrote, unchanged: delete them
	obsolete bool     // v0.6 files the plugin replaces
}

// steps says what to do, in order.
func (t initTodo) steps(agent string) []string {
	var out []string
	if t.obsolete {
		out = append(out, "Do what each line marked obsolete says.")
	}
	if len(t.earlier) > 0 {
		out = append(out, fmt.Sprintf("Delete %s (sdd will write the new version).", strings.Join(t.earlier, " and ")))
	}
	if t.snippets {
		out = append(out, "Add the snippets above to the files marked kept.")
	}
	if t.differ {
		out = append(out, "The other files marked kept differ from this version's: keep yours, or delete them to get the new ones.")
	}
	if t.missing || len(t.earlier) > 0 || t.differ {
		cmd := "sdd init"
		if agent != "" {
			cmd += " --agent " + agent
		}
		out = append(out, fmt.Sprintf("Run `%s` to create what is missing.", cmd))
	}
	return out
}

// report prints install results and returns what still needs doing.
func (a *App) report(results []agents.Result) initTodo {
	var todo initTodo
	for _, r := range results {
		switch r.Status {
		case agents.Created:
			fmt.Fprintf(a.Stdout, "created  %s\n", r.File.Path)
		case agents.Present:
			fmt.Fprintf(a.Stdout, "ok       %s\n", r.File.Path)
		case agents.Missing:
			todo.missing = true
			fmt.Fprintf(a.Stdout, "missing  %s\n", r.File.Path)
		case agents.Kept:
			if r.Earlier != "" {
				todo.earlier = append(todo.earlier, r.File.Path)
				fmt.Fprintf(a.Stdout, "kept     %s (written by %s and unchanged: delete it and run `sdd init` again to get the new one)\n", r.File.Path, r.Earlier)
				continue
			}
			fmt.Fprintf(a.Stdout, "kept     %s (exists; not modified)\n", r.File.Path)
			if r.File.Snippet == "" {
				todo.differ = true
			} else {
				todo.snippets = true
				for _, line := range strings.Split(r.File.Snippet, "\n") {
					fmt.Fprintf(a.Stdout, "         %s\n", line)
				}
			}
		}
	}
	return todo
}

// reportObsolete lists the v0.6 Claude Code files the plugin replaces and
// returns whether there were any. They are never deleted here.
func (a *App) reportObsolete() bool {
	old := agents.Obsolete(a.Dir)
	for _, o := range old {
		fmt.Fprintf(a.Stdout, "obsolete %s (from sdd v0.6; the Quipu plugin replaces it: %s)\n", o.Path, o.Action)
	}
	return len(old) > 0
}

func rel(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}
