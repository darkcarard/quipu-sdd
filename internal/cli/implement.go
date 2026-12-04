package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/agents"
	"github.com/darkcarard/quipu-sdd/internal/app"
	"github.com/darkcarard/quipu-sdd/internal/diffview"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/version"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// oneFeature parses exactly one positional argument (the feature) and the flags defined on fs.
func (a *App) oneFeature(fs *flag.FlagSet, args []string, usage string) (string, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return "", err
	}
	if len(pos) != 1 {
		return "", a.usageErr(usage)
	}
	return pos[0], nil
}

// optionalTarget parses at most one positional argument (a feature or a group
// ID; empty when omitted) and the flags defined on fs.
func (a *App) optionalTarget(fs *flag.FlagSet, args []string, usage string) (string, error) {
	pos, err := parseArgs(fs, args)
	if err != nil {
		return "", err
	}
	if len(pos) > 1 {
		return "", a.usageErr(usage)
	}
	if len(pos) == 0 {
		return "", nil
	}
	return pos[0], nil
}

func (a *App) runImplement(ctx context.Context, args []string) error {
	fs := a.newFlagSet("implement")
	arg, err := a.oneFeature(fs, args, "sdd implement <feature>")
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	name, err := p.Resolve(arg)
	if err != nil {
		return err
	}
	s, err := p.StartImplement(ctx, name)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatStarted(s, name))
	return nil
}

func (a *App) runTask(ctx context.Context, args []string) error {
	const usage = `sdd task next <feature>
       sdd task done <feature> [--summary "<what was done>"]`
	if len(args) == 0 || (args[0] != "next" && args[0] != "done") {
		return a.usageErr(usage)
	}
	fs := a.newFlagSet("task " + args[0])
	summary := fs.String("summary", "", "one-line summary of the finished task")
	arg, err := a.oneFeature(fs, args[1:], usage)
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	if args[0] == "next" {
		n, err := p.TaskNext(ctx, arg)
		if err != nil {
			return err
		}
		fmt.Fprint(a.Stdout, app.FormatNext(n))
		return nil
	}
	d, err := p.TaskDone(ctx, arg, *summary)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatDone(d))
	if !d.Passed {
		return errFailed
	}
	return nil
}

func (a *App) runGroup(ctx context.Context, args []string) error {
	const usage = "sdd group verify <feature | Q#>"
	if len(args) == 0 || args[0] != "verify" {
		return a.usageErr(usage)
	}
	fs := a.newFlagSet("group verify")
	arg, err := a.oneFeature(fs, args[1:], usage)
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	if app.IsQuickID(arg) {
		return a.quickVerify(ctx, p, arg)
	}
	v, err := p.GroupVerify(ctx, arg)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatVerified(v))
	if !v.Passed {
		return errFailed
	}
	return nil
}

const reviewUsage = "sdd review [<group> | <feature> | <Q#>] [--diff | --no-open | --context]"

func (a *App) runReview(ctx context.Context, args []string) error {
	fs := a.newFlagSet("review")
	diff := fs.Bool("diff", false, "print the full diff here instead of opening it in an editor")
	noOpen := fs.Bool("no-open", false, "do not open the diff in an editor; show only the summary")
	brief := fs.Bool("context", false, "print the brief for an agent review: of the group (what /sdd expert-review uses), or with a feature, a deep review of it (what /sdd deep-review uses)")
	arg, err := a.optionalTarget(fs, args, reviewUsage)
	if err != nil {
		return err
	}
	if *brief && (*diff || *noOpen) {
		return a.usageErr(reviewUsage)
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	if app.IsQuickID(arg) {
		if *brief {
			return a.usageErr(reviewUsage)
		}
		return a.quickReview(ctx, p, arg, *diff, *noOpen)
	}
	if *brief {
		var text string
		if arg == "" || app.IsGroupID(arg) {
			text, err = p.GroupReviewBrief(ctx, "", arg)
		} else {
			text, err = p.ReviewContext(ctx, arg)
		}
		if err != nil {
			return err
		}
		fmt.Fprint(a.Stdout, text)
		return nil
	}
	var editor, why string
	if !*diff && !*noOpen {
		editor, why = diffview.Find(p.Config.ReviewEditor(), a.DiffEnv)
	}
	r, err := p.Review(ctx, arg, *diff || (editor == "" && !*noOpen))
	if err != nil {
		return err
	}
	var note string
	if editor != "" {
		name := filepath.Base(editor)
		wt := workspace.Open(r.Worktree, "")
		wt.Exclude = r.Exclude
		res, err := diffview.Open(ctx, diffview.Request{Editor: editor, Worktree: wt,
			Base: r.Base, Dir: diffview.ScratchDir(filepath.Base(r.Worktree), r.Group.ID)})
		switch {
		case err != nil:
			fmt.Fprintf(a.Stderr, "warning: could not open the diff in %s: %v\n", name, err)
			if r, err = p.Review(ctx, arg, true); err != nil {
				return err
			}
		case res.Total > res.Opened:
			note = fmt.Sprintf("Opened the first %d of %d changed files side by side in %s (all of them: `/sdd review %s --diff`).", res.Opened, res.Total, name, r.Group.ID)
		case res.Total == 1:
			note = "Opened the changed file side by side in " + name + "."
		default:
			note = fmt.Sprintf("Opened %d changed files side by side in %s.", res.Opened, name)
		}
	} else if why != "" {
		note = "Showing the diff here: " + why + "."
	}
	fmt.Fprint(a.Stdout, app.FormatReview(r, note))
	return nil
}

func (a *App) runApproveGroup(ctx context.Context, args []string) error {
	fs := a.newFlagSet("approve")
	arg, err := a.optionalTarget(fs, args, "sdd approve [<group> | <feature> | <Q#> | <ADR-###>]")
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	if app.IsDecisionID(arg) {
		return a.approveDecision(ctx, p, arg)
	}
	if app.IsQuickID(arg) {
		r, err := p.QuickApprove(ctx, arg)
		if err != nil {
			return err
		}
		fmt.Fprint(a.Stdout, app.FormatQuickApproved(r))
		return nil
	}
	r, err := p.ApproveGroup(ctx, arg)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "approved %s\n", r.Group)
	if r.Review != "" {
		fmt.Fprintf(a.Stdout, "committed its review report (%s)\n", app.ShortSHA(r.Review))
	}
	if r.Note != "" {
		fmt.Fprintf(a.Stdout, "note: %s\n", r.Note)
	}
	fmt.Fprintf(a.Stdout, "\nNext: %s\n", r.Next)
	return nil
}

func (a *App) runRevise(ctx context.Context, args []string) error {
	fs := a.newFlagSet("revise")
	msg := fs.String("m", "", "what the agent should change (required)")
	const usage = `sdd revise [<group> | <feature> | <Q#>] -m "<feedback>"`
	arg, err := a.optionalTarget(fs, args, usage)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*msg) == "" {
		fmt.Fprintln(a.Stderr, "feedback is required: say with -m what the agent should change")
		return a.usageErr(usage)
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	if app.IsQuickID(arg) {
		c, err := p.QuickRevise(ctx, arg, *msg)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Stdout, "%s is back in progress with your feedback (revision %d).\n\nNext: %s\n", c.ID, c.Revisions, c.Next())
		return nil
	}
	g, err := p.Revise(ctx, arg, *msg)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "%s is back in progress with your feedback (revision %d).\n\nNext: %s; the agent gets the feedback from task_next.\n", g.ID, g.Revisions, feature.Skill("implement", g.Feature))
	return nil
}

func (a *App) runMerge(ctx context.Context, args []string) error {
	fs := a.newFlagSet("merge")
	arg, err := a.optionalTarget(fs, args, "sdd merge [<feature>]")
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	r, err := p.Merge(ctx, arg)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatMerged(r))
	return nil
}

func (a *App) runResume(ctx context.Context, args []string) error {
	fs := a.newFlagSet("resume")
	discard := fs.Bool("discard", false, "discard the interrupted task's uncommitted changes (default: keep them for the agent)")
	force := fs.Bool("force-unlock", false, "remove the feature lock even if another process holds it")
	arg, err := a.oneFeature(fs, args, "sdd resume <feature> [--discard] [--force-unlock]")
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	r, err := p.Resume(ctx, arg, *discard, *force)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatResumed(r))
	return nil
}

func (a *App) runClean(ctx context.Context, args []string) error {
	fs := a.newFlagSet("clean")
	force := fs.Bool("force", false, "remove the worktree even with uncommitted changes")
	arg, err := a.oneFeature(fs, args, "sdd clean <feature> [--force]")
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	msg, err := p.Clean(ctx, arg, *force)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.Stdout, msg)
	return nil
}

func (a *App) runValidate(ctx context.Context, args []string) error {
	fs := a.newFlagSet("validate")
	arg, err := a.oneFeature(fs, args, "sdd validate <feature>")
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	r, err := p.Validate(ctx, arg)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatValidation(r))
	if !r.Passed {
		return errFailed
	}
	return nil
}

// runHook answers the agent's hooks. pre-tool-use (Claude Code, Codex,
// Antigravity): a Bash call that runs a human-only command, even inside a
// wrapper, is denied; it needs no project. user-prompt-submit (Claude Code):
// a prompt that starts with `/sdd <human action>` is carried out as the user.
// session-start <plugin version> (the Claude Code plugin): reports a plugin
// and binary of different minor versions.
func (a *App) runHook(ctx context.Context, args []string) error {
	const usage = "sdd hook pre-tool-use|user-prompt-submit|session-start <plugin version>   (reads the hook's JSON on stdin)"
	if len(args) == 2 && args[0] == "session-start" {
		if reply := sessionStartReply(args[1], version.Version); reply != nil {
			_, err := a.Stdout.Write(reply)
			return err
		}
		return nil
	}
	if len(args) != 1 || (args[0] != "pre-tool-use" && args[0] != "user-prompt-submit") {
		return a.usageErr(usage)
	}
	in, err := readHookInput(a.Stdin)
	if err != nil || in == nil {
		return err
	}
	var reply []byte
	if args[0] == "pre-tool-use" {
		reply = agents.HookReply(in)
	} else {
		reply = a.runUserPromptSubmit(ctx, in)
	}
	if reply != nil {
		_, err = a.Stdout.Write(reply)
	}
	return err
}
