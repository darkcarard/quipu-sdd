package validate

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/trace"
	"github.com/darkcarard/quipu-sdd/internal/verify"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// ChangeReportRel is the validation report of a change, relative to the project root.
func ChangeReportRel(feature, id string) string {
	return ".sdd/features/" + feature + "/report-" + id + ".md"
}

// ValidateChange validates a fix or an amendment whose work is approved: it
// runs the integration command in the change's worktree and every sync check
// of the feature, checks the change's commits, writes report-<ID>.md and, when
// everything passes, moves the change to validated.
func ValidateChange(ctx context.Context, f *feature.Feature, c *state.Change, who feature.Identity, now time.Time, opts verify.Options) (Result, error) {
	var out Result
	switch c.Phase {
	case workflow.Implemented, workflow.Validated:
	default:
		return out, fmt.Errorf("%s %s is %s: validation needs its work approved (next: %s)", c.Kind, c.ID, c.Phase, f.Next())
	}
	if f.Technical == nil {
		return out, fmt.Errorf("technical.md is missing")
	}
	name := f.Name + "-" + c.ID
	wt, _, err := workspace.Ensure(ctx, f.Layout.Root, f.Layout.WorktreeDir(name), name)
	if err != nil {
		return out, err
	}
	out.Head, _ = wt.Head(ctx)

	jr, err := f.Journal()
	if err != nil {
		return out, err
	}
	started, err := jr.Start(journal.Event{Actor: who.Actor(), Via: who.Via, RunID: c.RunID, Phase: string(f.Phase), Action: "change.validate", IDs: []string{c.ID}})
	if err != nil {
		return out, err
	}
	results, ok := verify.Run(ctx, wt.Dir, opts, verify.Step{Name: "integration", Command: f.Technical.Commands.Integration})
	out.Integration, out.Skipped = results, len(results) == 0

	_, codeDs, err := Index(ctx, f)
	if err != nil {
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
		return out, err
	}
	commitDs, err := checkChangeCommits(ctx, f, c, wt)
	if err == nil && c.Kind == state.Amendment {
		var testDs diag.List
		testDs, err = checkAmendmentTests(ctx, f, c, wt)
		commitDs = append(commitDs, testDs...)
	}
	if err != nil {
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
		return out, err
	}
	out.Diagnostics = append(append(f.Sync(), codeDs...), commitDs...).Sorted()
	if out.Skipped {
		out.Diagnostics = append(out.Diagnostics, diag.Diagnostic{Severity: diag.Warning, File: f.Files[workflow.Technical].Rel,
			Message: "commands.integration is empty: no integration tests were run"})
	}
	out.Passed = ok && !out.Diagnostics.HasErrors()

	out.Report = ChangeReportRel(f.Name, c.ID)
	report := renderChange(f, c, out, who, now)
	if err := state.WriteFileAtomic(f.Layout.Root+"/"+out.Report, []byte(report), 0o644); err != nil {
		_, _ = jr.End(started, journal.Failed, journal.Event{Detail: err.Error()})
		return out, err
	}
	errs, warns := out.Diagnostics.Count()
	status := journal.Completed
	if !out.Passed {
		status = journal.Failed
	}
	if _, err := jr.End(started, status, journal.Event{Hashes: map[string]string{"report": workflow.Hash([]byte(report))},
		Detail: fmt.Sprintf("%s: integration %s, %d errors, %d warnings", verdict(out.Passed), integrationStatus(out), errs, warns)}); err != nil {
		return out, err
	}
	_ = f.RenderLog()
	if out.Passed {
		c.ValidatedSHA, c.Phase = out.Head, workflow.Validated
		if err := f.SaveState(); err != nil {
			return out, err
		}
		out.Next = f.Next()
	} else {
		out.Next = fmt.Sprintf("fix the problems in %s, then run `/sdd validate %s` again", out.Report, f.Name)
	}
	return out, nil
}

// checkChangeCommits checks the change's branch: one commit per group of the
// change with matching trailers, and no commit made outside sdd.
func checkChangeCommits(ctx context.Context, f *feature.Feature, c *state.Change, wt *workspace.Worktree) (diag.List, error) {
	if len(c.Groups) == 0 || c.Groups[0].BaseSHA == "" {
		return nil, nil
	}
	commits, err := wt.Log(ctx, c.Groups[0].BaseSHA)
	if err != nil {
		return nil, err
	}
	where := "branch " + wt.Branch
	var ds diag.List
	for _, cm := range commits {
		if cm.Trailers["SDD-Feature"] == "" {
			ds = append(ds, diag.Diagnostic{Severity: diag.Warning, File: where,
				Message: fmt.Sprintf("commit %s %q has no SDD trailers: it was made outside sdd", short(cm.SHA), cm.Subject)})
		}
	}
	key := "SDD-Group"
	if c.Kind == state.Fix {
		key = "SDD-Fix"
	}
	for _, g := range c.Groups {
		n := 0
		for _, cm := range commits {
			if cm.Trailers["SDD-Feature"] == f.Name && cm.Trailers[key] == g.ID {
				n++
			}
		}
		if n != 1 {
			ds = append(ds, diag.Diagnostic{Severity: diag.Error, File: where,
				Message: fmt.Sprintf("%s has %d commits with %s: %s trailers; it is squashed into exactly one", g.ID, n, key, g.ID)})
		}
	}
	return ds, nil
}

// checkAmendmentTests requires every AC the amendment's tasks cover to be
// referenced by a test: unqualified in a file the amendment changed, or
// qualified with the feature anywhere.
func checkAmendmentTests(ctx context.Context, f *feature.Feature, c *state.Change, wt *workspace.Worktree) (diag.List, error) {
	if len(c.Groups) == 0 || c.Groups[0].BaseSHA == "" {
		return nil, nil
	}
	names, err := workspace.Git{Dir: wt.Dir}.Run(ctx, "diff", "--name-only", c.Groups[0].BaseSHA, "HEAD")
	if err != nil {
		return nil, err
	}
	changed := map[string]bool{}
	for _, n := range strings.Split(names, "\n") {
		changed[n] = true
	}
	refs, err := ScanTests(ctx, wt.Dir)
	if err != nil {
		return nil, err
	}
	tested := map[string]bool{}
	for _, r := range refs {
		for _, id := range r.IDs {
			q, plain, qualified := strings.Cut(id, "/")
			switch {
			case qualified && q == f.Name:
				tested[plain] = true
			case !qualified && changed[r.File]:
				tested[id] = true
			}
		}
	}
	var ds diag.List
	for _, g := range f.AmendmentPlan(c.ID).Groups {
		for _, t := range g.Tasks {
			for _, id := range t.Covers {
				if strings.HasPrefix(id, "AC-") && !tested[id] {
					ds = append(ds, diag.Diagnostic{Severity: diag.Error, File: "branch " + wt.Branch,
						Message: fmt.Sprintf("%s (covered by %s) is not referenced by any test the amendment changed (`covers: %s`)", id, t.ID, id)})
					tested[id] = true // report once
				}
			}
		}
	}
	return ds, nil
}

// withChanges adds to links the commits of the feature's merged fixes, under
// the criteria they anchor to.
func withChanges(links trace.Links, f *feature.Feature) trace.Links {
	for _, c := range f.State.Changes {
		if c.Kind != state.Fix || c.Merged == nil {
			continue
		}
		for _, g := range c.Groups {
			if g.CommitSHA == "" {
				continue
			}
			label := fmt.Sprintf("%s fix %s %s", short(g.CommitSHA), c.ID, c.Title)
			for _, id := range c.Anchors {
				links.Commits[id] = append(links.Commits[id], label)
			}
		}
	}
	return links
}

func renderChange(f *feature.Feature, c *state.Change, r Result, who feature.Identity, now time.Time) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Validation report: %s %s %s\n\n", f.Name, c.Kind, c.ID)
	fmt.Fprintf(&sb, "- Result: **%s**\n", verdict(r.Passed))
	fmt.Fprintf(&sb, "- %s %s: %s\n", c.Kind, c.ID, c.Title)
	if len(c.Anchors) > 0 {
		fmt.Fprintf(&sb, "- Anchored to %s\n", strings.Join(c.Anchors, ", "))
	}
	fmt.Fprintf(&sb, "- Validated by %s at %s\n", who, now.UTC().Format(time.RFC3339))
	fmt.Fprintf(&sb, "- Branch `%s` at `%s`\n", workspace.Branch(f.Name+"-"+c.ID), short(r.Head))
	sb.WriteString("\n## Integration tests\n\n")
	if r.Skipped {
		sb.WriteString("No `integration` command is declared in the technical spec.\n")
	} else {
		sb.WriteString("```text\n" + verify.Summary(r.Integration) + "```\n")
	}
	sb.WriteString("\n## Consistency checks\n\n")
	if len(r.Diagnostics) == 0 {
		sb.WriteString("No problems found.\n")
	}
	for _, d := range r.Diagnostics {
		fmt.Fprintf(&sb, "- %s\n", d)
	}
	sb.WriteString("\n## Groups\n\n| Group | Status | Commit |\n|---|---|---|\n")
	for _, g := range c.Groups {
		fmt.Fprintf(&sb, "| %s | %s | `%s` |\n", g.ID, g.Status, short(g.CommitSHA))
	}
	return sb.String()
}
