package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/feature"
)

const amendUsage = `sdd amend <feature> --title "<change>" | amend drop <feature> <A#> [--force]`

// runAmend opens or drops an amendment of a merged feature (docs/design/M9.md).
func (a *App) runAmend(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return a.usageErr(amendUsage)
	}
	switch args[0] {
	case "drop":
		return a.runDrop(ctx, "amend", args[1:])
	case "-h", "--help", "help":
		fmt.Fprintln(a.Stdout, "usage: "+amendUsage)
		return nil
	}
	fs := a.newFlagSet("amend")
	title := fs.String("title", "", "one line that names the change of behavior (required)")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(*title) == "" {
		return a.usageErr(amendUsage)
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	o, err := p.OpenAmendment(ctx, pos[0], *title)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "opened amendment %s of %s (its section is at the end of specs/%s/plan.md)\n\nNext: %s\n", o.ID, o.Feature, o.Feature, o.Next)
	return nil
}

const fixUsage = `sdd fix new <feature> <AC-###>... --title "<defect>" | fix approve <feature> <F#> | fix drop <feature> <F#> [--force]`

// runFix handles the fix lane of a merged (or baseline) feature (docs/design/M9.md).
func (a *App) runFix(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return a.usageErr(fixUsage)
	}
	switch args[0] {
	case "new":
		fs := a.newFlagSet("fix new")
		title := fs.String("title", "", "one line that names the defect (required)")
		pos, err := parseArgs(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) < 2 || strings.TrimSpace(*title) == "" {
			return a.usageErr(`sdd fix new <feature> <AC-###>... --title "<defect>"`)
		}
		p, err := a.open()
		if err != nil {
			return err
		}
		c, err := p.NewFix(ctx, pos[0], pos[1:], *title)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.Stdout, "created %s: fix %s of %s, anchored to %s\n\nNext: %s\n", c.File, c.ID, c.Feature, strings.Join(c.Anchors, ", "), c.Next)
		return nil
	case "approve":
		fs := a.newFlagSet("fix approve")
		pos, err := parseArgs(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) != 2 {
			return a.usageErr("sdd fix approve <feature> <F#>")
		}
		p, err := a.open()
		if err != nil {
			return err
		}
		r, err := p.ApproveFix(ctx, pos[0], pos[1])
		for _, d := range r.Diagnostics.Diagnostics {
			fmt.Fprintf(a.Stdout, "%s:%d: %s: %s\n", d.File, d.Line, d.Severity, d.Message)
		}
		if errors.Is(err, feature.ErrBlocked) {
			return fmt.Errorf("%s is not approved: fix the errors above in %s", r.ID, r.File)
		}
		if err != nil {
			return err
		}
		if r.AlreadyApproved {
			fmt.Fprintf(a.Stdout, "%s is already approved\n", r.File)
			return nil
		}
		fmt.Fprintf(a.Stdout, "approved fix %s (%s)\n", r.ID, r.File)
		fmt.Fprintf(a.Stdout, "It is a fix: the code changes to meet %s and the specs do not change. If the expected behavior is not what %s says, drop it (`sdd fix drop %s %s`) and make it an amendment.\n",
			strings.Join(r.Anchors, ", "), strings.Join(r.Anchors, ", "), r.Feature, r.ID)
		switch {
		case r.CommitNote != "":
			fmt.Fprintf(a.Stdout, "warning: %s\n", r.CommitNote)
		case r.Commit != "":
			fmt.Fprintf(a.Stdout, "committed the specs and records (%s)\n", shortSHA(r.Commit))
		}
		fmt.Fprintf(a.Stdout, "\nNext: %s\n", r.Next)
		return nil
	case "drop":
		return a.runDrop(ctx, "fix", args[1:])
	case "-h", "--help", "help":
		fmt.Fprintln(a.Stdout, "usage: "+fixUsage)
		return nil
	}
	return a.usageErr(fixUsage)
}

// runDrop closes an open fix or amendment without merging it.
func (a *App) runDrop(ctx context.Context, kind string, args []string) error {
	fs := a.newFlagSet(kind + " drop")
	force := fs.Bool("force", false, "drop uncommitted changes in its worktree")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return a.usageErr(fmt.Sprintf("sdd %s drop <feature> <ID> [--force]", kind))
	}
	p, err := a.open()
	if err != nil {
		return err
	}
	msg, err := p.DropChange(ctx, pos[0], kindName(kind), pos[1], *force)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.Stdout, msg)
	return nil
}

func kindName(cmd string) string {
	if cmd == "amend" {
		return "amendment"
	}
	return "fix"
}

func shortSHA(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}
