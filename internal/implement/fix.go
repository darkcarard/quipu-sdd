package implement

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/plan"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// FixPlan is the plan of a fix: one group, named after the fix, with one task
// (<fix>.1) that covers the anchored criteria.
func FixPlan(c *state.Change, fx *feature.Fix) *plan.Plan {
	anchors := strings.Join(c.Anchors, ", ")
	var desc []string
	if fx != nil {
		for _, p := range [][2]string{{"Observed", fx.Observed}, {"Cause", fx.Cause}, {"Regression test", fx.Regression}} {
			if p[1] != "" {
				desc = append(desc, p[0]+": "+p[1])
			}
		}
	}
	t := plan.Task{
		ID: c.ID + ".1", Title: c.Title, Covers: c.Anchors, Description: strings.Join(desc, "\n"),
		DoneWhen: fmt.Sprintf("the code meets %s, and a test that references it (`covers: %s`) fails without the fix and passes with it", anchors, c.Anchors[0]),
		Verify:   "the regression test",
	}
	return &plan.Plan{Groups: []plan.Group{{ID: c.ID, Title: c.Title, Goal: "make the code meet " + anchors + " without changing the specs",
		Tasks: []plan.Task{t}}}}
}

func (s *Session) fixing() bool { return s.Change != nil && s.Change.Kind == state.Fix }

var (
	coversLine = regexp.MustCompile(`(?i)covers:\s*(.*)`)
	coversID   = regexp.MustCompile(`\b(?:([a-z0-9]+(?:-[a-z0-9]+)*)/)?(AC-\d{3})\b`)
	anyID      = regexp.MustCompile(`\b(?:([a-z0-9]+(?:-[a-z0-9]+)*)/)?((?:FR|NFR|AC)-\d{3})\b`)
)

// fixProblems runs the checks a fix must pass besides build, lint and test
// (docs/design/M9.md): it leaves the specs alone, adds a regression test that
// references an anchored criterion, and stays within the size limits.
func (s *Session) fixProblems(ctx context.Context, wt *workspace.Worktree, base string) ([]string, error) {
	var probs []string
	changes, err := wt.Changes(ctx, base, "")
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		if strings.HasPrefix(c.Path, "specs/") || strings.HasPrefix(c.Path, ".sdd/") {
			probs = append(probs, fmt.Sprintf("the fix changes %s: a fix never changes specs/ or .sdd/; if the spec must change, this is an amendment", c.Path))
		}
	}

	diff, err := wt.Diff(ctx, base)
	if err != nil {
		return nil, err
	}
	regression := false
	for _, line := range strings.Split(diff, "\n") {
		if !strings.HasPrefix(line, "+") || strings.HasPrefix(line, "+++") {
			continue
		}
		m := coversLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		for _, id := range coversID.FindAllStringSubmatch(m[1], -1) {
			if (id[1] == "" || id[1] == s.F.Name) && slices.Contains(s.Change.Anchors, id[2]) {
				regression = true
			}
		}
	}
	if !regression {
		probs = append(probs, fmt.Sprintf("no regression test: add or change a test with a `covers: %s` comment that fails without the fix", s.Change.Anchors[0]))
	}

	stats, err := wt.NumStat(ctx, base)
	if err != nil {
		return nil, err
	}
	maxFiles, maxLines := s.Limits.FixMaxFiles, s.Limits.FixMaxLines
	if maxFiles == 0 {
		maxFiles = 5
	}
	if maxLines == 0 {
		maxLines = 150
	}
	files, lines := 0, 0
	for _, st := range stats {
		if isTestFile(filepath.Join(wt.Dir, filepath.FromSlash(st.Path))) {
			continue
		}
		files++
		lines += st.Added + st.Deleted
	}
	if files > maxFiles || lines > maxLines {
		probs = append(probs, fmt.Sprintf("too big for a fix: %d files and %d lines changed outside tests (limits: %d and %d); split it, raise limits.fix_max_files/fix_max_lines in sdd.yaml, or, if the behavior changes, make it an amendment",
			files, lines, maxFiles, maxLines))
	}
	return probs, nil
}

// isTestFile reports whether a file references a criterion (`covers:`): such
// files are tests and do not count toward a fix's size.
func isTestFile(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && coversLine.Match(data)
}

// Drop closes the session's change without merging it: its worktree is
// removed (uncommitted changes block it unless force is set), its branch is
// kept, and its ID is never reused. Human-only.
func Drop(ctx context.Context, s *Session, force bool) (string, error) {
	if err := s.human(); err != nil {
		return "", err
	}
	c := s.Change
	if c == nil || !c.Open() {
		return "", fmt.Errorf("%w: %s has no fix or amendment in progress", feature.ErrNoChange, s.F.Name)
	}
	msg := fmt.Sprintf("dropped %s %s", c.Kind, c.ID)
	if wt := workspace.Open(s.worktreeDir(), workspace.Branch(s.name())); wt.Exists() {
		if !force {
			dirty, err := wt.Changed(ctx)
			if err != nil {
				return "", err
			}
			if len(dirty) > 0 {
				return "", fmt.Errorf("the worktree of %s has %s: to discard them too, type `/sdd drop %s --force`", c.ID, workspace.Uncommitted(dirty), c.ID)
			}
		}
		if err := workspace.Remove(ctx, s.F.Layout.Root, wt.Dir, force); err != nil {
			return "", err
		}
		msg += fmt.Sprintf("; removed its worktree, branch %s is kept", wt.Branch)
	}
	c.Dropped = &state.Stamp{By: s.Who.String(), At: s.Now.UTC()}
	c.Phase = workflow.ChangeDropped
	_ = s.F.Record(journal.Event{Actor: s.Who.Actor(), Via: s.Who.Via, Phase: string(s.F.Phase), Action: "change.drop", Status: journal.Info,
		IDs: []string{c.ID}, Detail: c.Title})
	return msg, s.save()
}
