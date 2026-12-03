package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/config"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/quick"
	"github.com/darkcarard/quipu-sdd/internal/trace"
	"github.com/darkcarard/quipu-sdd/internal/verify"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// quickLock serializes every operation on quick changes.
const quickLock = "quick"

// IsQuickID reports whether arg names a quick change (Q3).
func IsQuickID(arg string) bool { return quick.IsID(arg) }

func (a *App) quickEnv(ctx context.Context) (quick.Env, error) {
	who, err := a.identity(ctx)
	if err != nil {
		return quick.Env{}, err
	}
	return quick.Env{Layout: a.Layout, Who: who, Now: a.now(), Limits: a.Config.Limits, Commands: a.QuickCommands()}, nil
}

// QuickCommands are the verification commands of quick changes: those in
// sdd.yaml, and for each one left empty, the command every approved
// technical spec that declares it agrees on.
func (a *App) QuickCommands() config.Commands {
	c := a.Config.Commands
	names, _ := feature.List(a.Layout)
	agreed := map[string]string{}
	conflict := map[string]bool{}
	for _, n := range names {
		f, err := feature.Load(a.Layout, a.Config, n)
		if err != nil || f.Technical == nil || !approved(f.State.Approvals, workflow.Technical) {
			continue
		}
		tc := f.Technical.Commands
		for k, v := range map[string]string{"build": tc.Build, "lint": tc.Lint, "test": tc.Test} {
			v = strings.TrimSpace(v)
			switch {
			case v == "":
			case agreed[k] == "":
				agreed[k] = v
			case agreed[k] != v:
				conflict[k] = true
			}
		}
	}
	pick := func(set, k string) string {
		if strings.TrimSpace(set) != "" || conflict[k] {
			return set
		}
		return agreed[k]
	}
	c.Build, c.Lint, c.Test = pick(c.Build, "build"), pick(c.Lint, "lint"), pick(c.Test, "test")
	return c
}

// quickOp loads a quick change under the lock and runs fn on it.
func (a *App) quickOp(ctx context.Context, id string, fn func(e quick.Env, c *quick.Change) error) error {
	e, err := a.quickEnv(ctx)
	if err != nil {
		return err
	}
	return a.withLock(quickLock, func() error {
		c, err := quick.Load(a.Layout, id)
		if err != nil {
			return err
		}
		return fn(e, c)
	})
}

// QuickStarted is the result of NewQuick: what the agent needs to make the change.
type QuickStarted struct {
	Change   *quick.Change
	Commands config.Commands
	Next     string
}

// NewQuick opens a quick change on its own worktree and branch.
func (a *App) NewQuick(ctx context.Context, title string) (out QuickStarted, err error) {
	e, err := a.quickEnv(ctx)
	if err != nil {
		return out, err
	}
	if e.Commands.Build == "" && e.Commands.Test == "" {
		return out, errors.New("no verification commands for quick changes: set commands.build and commands.test in sdd.yaml (or approve a technical spec that declares them)")
	}
	err = a.withLock(quickLock, func() error {
		out.Change, err = quick.New(ctx, e, title)
		return err
	})
	if err != nil {
		return out, err
	}
	out.Commands = e.Commands
	out.Next = fmt.Sprintf("make the change in %s (only there), then call group_verify with feature %s", filepath.Join(a.Root, out.Change.Worktree), out.Change.ID)
	return out, nil
}

// QuickVerify runs a quick change's checks and verification commands.
func (a *App) QuickVerify(ctx context.Context, id string) (out quick.Verified, err error) {
	err = a.quickOp(ctx, id, func(e quick.Env, c *quick.Change) (err error) { out, err = quick.Verify(ctx, e, c); return })
	return
}

// QuickApproved is the result of QuickApprove.
type QuickApproved struct {
	quick.Approved
	Record string // the commit of the record, if any
	Note   string
}

// QuickApprove approves a verified quick change and merges it. Human-only.
func (a *App) QuickApprove(ctx context.Context, id string) (out QuickApproved, err error) {
	err = a.quickOp(ctx, id, func(e quick.Env, c *quick.Change) (err error) {
		if out.Approved, err = quick.Approve(ctx, e, c); err != nil {
			return err
		}
		out.Record, out.Note = a.commitQuickRecords(ctx, fmt.Sprintf("chore(quick): record %s approved", c.ID), c.ID)
		return nil
	})
	return
}

// QuickRevise sends a quick change back to the agent. Human-only.
func (a *App) QuickRevise(ctx context.Context, id, feedback string) (out *quick.Change, err error) {
	err = a.quickOp(ctx, id, func(e quick.Env, c *quick.Change) error { out = c; return quick.Revise(e, c, feedback) })
	return
}

// QuickDrop closes a quick change without merging it. Human-only.
func (a *App) QuickDrop(ctx context.Context, id string, force bool) (msg string, err error) {
	err = a.quickOp(ctx, id, func(e quick.Env, c *quick.Change) (err error) {
		if msg, err = quick.Drop(ctx, e, c, force); err != nil {
			return err
		}
		if _, note := a.commitQuickRecords(ctx, fmt.Sprintf("chore(quick): record %s dropped", c.ID), c.ID); note != "" {
			msg += "\nnote: " + note
		}
		return nil
	})
	return
}

// Quick returns one quick change.
func (a *App) Quick(id string) (*quick.Change, error) { return quick.Load(a.Layout, id) }

// QuickList returns every quick change.
func (a *App) QuickList() ([]*quick.Change, error) { return quick.List(a.Layout) }

// commitQuickRecords commits .sdd/quick in the project checkout. It never
// fails the operation: a problem comes back as a note.
func (a *App) commitQuickRecords(ctx context.Context, subject, id string) (sha, note string) {
	msg := workspace.CommitMessage(subject, workspace.Trailers{Quick: id})
	sha, err := workspace.Git{Dir: a.Root}.CommitPaths(ctx, msg, ".sdd/quick")
	switch {
	case errors.Is(err, workspace.ErrNotRepo):
		return "", "not a git repository: the quick change's record was not committed"
	case err != nil:
		return "", fmt.Sprintf("the record was not committed (%v): commit .sdd/quick yourself", err)
	}
	return sha, ""
}

// QuickReview is what the user reviews before approving a quick change.
type QuickReview struct {
	Change   *quick.Change
	Worktree string
	Diff     string // the full diff, when asked for
	Stat     string
}

// ReviewQuick shows a quick change: its commit, verification and changes.
func (a *App) ReviewQuick(ctx context.Context, id string, diff bool) (out QuickReview, err error) {
	c, err := quick.Load(a.Layout, id)
	if err != nil {
		return out, err
	}
	out.Change, out.Worktree = c, a.Layout.WorktreeDir(quick.Name(c.ID))
	head := c.CommitSHA
	if head == "" {
		return out, nil
	}
	g := workspace.Git{Dir: a.Root}
	if out.Stat, err = g.Run(ctx, "diff", "--stat", c.BaseSHA, head); err != nil {
		return out, err
	}
	if diff {
		out.Diff, err = g.Run(ctx, "diff", c.BaseSHA, head)
	}
	return out, err
}

// FormatQuickStarted renders NewQuick's result for the agent.
func FormatQuickStarted(s QuickStarted) string {
	var sb strings.Builder
	c := s.Change
	fmt.Fprintf(&sb, "opened quick change %s: %s\nworktree: %s (branch %s)\n", c.ID, c.Title, c.Worktree, c.Branch)
	for _, k := range [][2]string{{"build", s.Commands.Build}, {"lint", s.Commands.Lint}, {"test", s.Commands.Test}} {
		if k[1] != "" {
			fmt.Fprintf(&sb, "%s: %s\n", k[0], k[1])
		}
	}
	sb.WriteString("Rules: no specified behavior changes; never edit specs/, .sdd/ or a `covers:` line; new tests are fine; stay within the size limits.\n")
	fmt.Fprintf(&sb, "Next: %s\n", s.Next)
	return sb.String()
}

// FormatQuickVerified renders a quick change's verification.
func FormatQuickVerified(v quick.Verified) string {
	var sb strings.Builder
	for _, p := range v.Problems {
		fmt.Fprintf(&sb, "not quick: %s\n", p)
	}
	sb.WriteString(verify.Summary(v.Results))
	if v.Passed {
		fmt.Fprintf(&sb, "\n%s verified and committed: %s (%s)\n", v.ID, ShortSHA(v.Commit), strings.Join(v.Files, ", "))
	}
	if v.Next != "" {
		fmt.Fprintf(&sb, "Next: %s\n", v.Next)
	}
	return sb.String()
}

// FormatQuick renders one quick change, for status and the agent.
func FormatQuick(c *quick.Change) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Quick change %s: %s  [%s]\n", c.ID, c.Title, c.Phase)
	fmt.Fprintf(&sb, "Branch:   %s\n", c.Branch)
	if c.Open() {
		fmt.Fprintf(&sb, "Worktree: %s\n", c.Worktree)
	}
	if c.CommitSHA != "" {
		fmt.Fprintf(&sb, "Commit:   %s\n", ShortSHA(c.CommitSHA))
	}
	if len(c.Files) > 0 {
		fmt.Fprintf(&sb, "Files:    %s\n", strings.Join(c.Files, ", "))
	}
	if c.Feedback != "" {
		fmt.Fprintf(&sb, "Feedback from the user (revision %d): %s\n", c.Revisions, c.Feedback)
	}
	fmt.Fprintf(&sb, "Next: %s\n", c.Next())
	return sb.String()
}

// FormatQuickReview renders a quick change's review for the user.
func FormatQuickReview(r QuickReview, note string) string {
	var sb strings.Builder
	sb.WriteString(FormatQuick(r.Change))
	if r.Change.Verification != "" {
		sb.WriteString("\nVerification:\n" + r.Change.Verification)
	}
	if r.Stat != "" {
		sb.WriteString("\nChanges:\n" + r.Stat + "\n")
	}
	if r.Diff != "" {
		sb.WriteString("\n" + r.Diff + "\n")
	}
	if note != "" {
		sb.WriteString("\n" + note + "\n")
	}
	return sb.String()
}

// FormatQuickApproved renders QuickApprove's result.
func FormatQuickApproved(r QuickApproved) string {
	var sb strings.Builder
	how := "merge commit"
	if r.FF {
		how = "fast-forward"
	}
	fmt.Fprintf(&sb, "approved %s and merged it into %s (%s, %s)\n", r.ID, r.Into, how, ShortSHA(r.SHA))
	switch {
	case r.Removed && r.BranchDeleted:
		sb.WriteString("removed its worktree and its branch\n")
	case r.Removed:
		sb.WriteString("removed its worktree (the branch is kept)\n")
	}
	if r.Warning != "" {
		fmt.Fprintf(&sb, "warning: %s\n", r.Warning)
	}
	if r.Note != "" {
		fmt.Fprintf(&sb, "note: %s\n", r.Note)
	}
	return sb.String()
}

func approved(m map[workflow.Artifact]workflow.Approval, a workflow.Artifact) bool {
	_, ok := m[a]
	return ok
}

// FormatOpenQuick lists the quick changes in progress, for `sdd status`.
func FormatOpenQuick(all []*quick.Change) string {
	var sb strings.Builder
	for _, c := range all {
		if !c.Open() {
			continue
		}
		if sb.Len() == 0 {
			sb.WriteString("\nQuick changes:\n")
		}
		fmt.Fprintf(&sb, "  %-4s %-16s %s\n       Next: %s\n", c.ID, c.Phase, c.Title, c.Next())
	}
	return sb.String()
}

// quickGuide is the quick lane's guide with this project's limits and
// commands, and the quick change named by arg (Q#), if any.
func (a *App) quickGuide(arg string) (string, error) {
	b, err := guides.ReadFile("guides/quick.md")
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.Write(b)
	l, c := a.Config.Limits, a.QuickCommands()
	fmt.Fprintf(&sb, "\n## This project\n\n- Limits: %d files, %d lines (tests excluded).\n", orDefault(l.QuickMaxFiles, 5), orDefault(l.QuickMaxLines, 150))
	if c.Build == "" && c.Test == "" {
		sb.WriteString("- No verification commands: ask the user to set `commands.build` and `commands.test` in `sdd.yaml` first.\n")
	} else {
		fmt.Fprintf(&sb, "- Commands: build `%s`, lint `%s`, test `%s`.\n", c.Build, c.Lint, c.Test)
	}
	if IsQuickID(arg) {
		q, err := a.Quick(arg)
		if err != nil {
			return "", err
		}
		sb.WriteString("\n## This quick change\n\n" + FormatQuick(q))
	}
	return sb.String(), nil
}

func orDefault(n, def int) int {
	if n <= 0 {
		return def
	}
	return n
}

// linkQuick adds to each entry the merged quick changes that touched a file
// of its commits.
func (a *App) linkQuick(ctx context.Context, entries []trace.Entry) {
	qs, err := quick.List(a.Layout)
	if err != nil || len(qs) == 0 {
		return
	}
	g := workspace.Git{Dir: a.Root}
	for i, e := range entries {
		files := map[string]bool{}
		for _, c := range e.Commits {
			sha, _, _ := strings.Cut(c, " ")
			out, err := g.Run(ctx, "diff-tree", "--no-commit-id", "--name-only", "-r", sha)
			if err != nil {
				continue
			}
			for _, f := range strings.Split(out, "\n") {
				files[f] = true
			}
		}
		for _, q := range qs {
			if q.Merged == nil {
				continue
			}
			for _, f := range q.Files {
				if files[f] {
					entries[i].Quick = append(entries[i].Quick, q.ID+" "+q.Title)
					break
				}
			}
		}
	}
}

// TraceQuick renders a quick change for `sdd trace Q3`: its record, commit and files.
func (a *App) TraceQuick(ctx context.Context, id string) (string, error) {
	q, err := a.Quick(id)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString(FormatQuick(q))
	if q.Merged != nil {
		by := q.Merged.By
		if q.Approved != nil {
			by = q.Approved.By // the user's name and email, as in a feature's approvals
		}
		fmt.Fprintf(&sb, "Merged:   into %s at %s by %s\n", q.Merged.Into, ShortSHA(q.Merged.SHA), by)
	}
	return sb.String(), nil
}
