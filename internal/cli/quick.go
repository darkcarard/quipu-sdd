package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/app"
	"github.com/darkcarard/quipu-sdd/internal/diffview"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

const quickUsage = `sdd quick new "<title>" | verify <Q#> | drop <Q#> [--force] | list`

// runQuick handles the quick lane: small changes no spec describes.
func (a *App) runQuick(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return a.usageErr(quickUsage)
	}
	fs := a.newFlagSet("quick " + args[0])
	force := fs.Bool("force", false, "drop: discard uncommitted changes in its worktree")
	pos, err := parseArgs(fs, args[1:])
	if err != nil {
		return err
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	switch {
	case args[0] == "new" && len(pos) > 0:
		s, err := p.NewQuick(ctx, strings.Join(pos, " "))
		if err != nil {
			return err
		}
		fmt.Fprint(a.Stdout, app.FormatQuickStarted(s))
	case args[0] == "verify" && len(pos) == 1:
		return a.quickVerify(ctx, p, pos[0])
	case args[0] == "drop" && len(pos) == 1:
		msg, err := p.QuickDrop(ctx, pos[0], *force)
		if err != nil {
			return err
		}
		fmt.Fprintln(a.Stdout, msg)
	case args[0] == "list" && len(pos) == 0:
		all, err := p.QuickList()
		if err != nil {
			return err
		}
		if len(all) == 0 {
			fmt.Fprintln(a.Stdout, "no quick changes")
		}
		for _, c := range all {
			fmt.Fprintf(a.Stdout, "%-4s %-16s %s\n", c.ID, c.Phase, c.Title)
		}
	default:
		return a.usageErr(quickUsage)
	}
	return nil
}

func (a *App) quickVerify(ctx context.Context, p *app.App, id string) error {
	v, err := p.QuickVerify(ctx, id)
	if err != nil {
		return err
	}
	fmt.Fprint(a.Stdout, app.FormatQuickVerified(v))
	if !v.Passed {
		return errFailed
	}
	return nil
}

func (a *App) quickReview(ctx context.Context, p *app.App, id string, diff, noOpen bool) error {
	var editor, why string
	if !diff && !noOpen {
		editor, why = diffview.Find(p.Config.ReviewEditor(), a.DiffEnv)
	}
	r, err := p.ReviewQuick(ctx, id, diff || (editor == "" && !noOpen))
	if err != nil {
		return err
	}
	var note string
	switch {
	case r.Change.CommitSHA == "":
		note = "Nothing to review yet: the agent has not verified it."
	case editor != "":
		name := filepath.Base(editor)
		res, err := diffview.Open(ctx, diffview.Request{Editor: editor, Worktree: workspace.Open(r.Worktree, ""),
			Base: r.Change.BaseSHA, Head: r.Change.CommitSHA, Dir: diffview.ScratchDir(filepath.Base(r.Worktree), r.Change.ID)})
		if err != nil {
			fmt.Fprintf(a.Stderr, "warning: could not open the diff in %s: %v\n", name, err)
			if r, err = p.ReviewQuick(ctx, id, true); err != nil {
				return err
			}
		} else {
			note = fmt.Sprintf("Opened %d changed file(s) side by side in %s.", res.Opened, name)
		}
	case why != "":
		note = "Showing the diff here: " + why + "."
	}
	fmt.Fprint(a.Stdout, app.FormatQuickReview(r, note))
	return nil
}
