package feature

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/journal"
	"github.com/darkcarard/quipu-sdd/internal/markdown"
	"github.com/darkcarard/quipu-sdd/internal/spec"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workflow"
)

var (
	// ErrRewording is returned when a merged feature's functional erratum
	// rewords FRs or ACs and the user did not confirm it keeps their meaning.
	ErrRewording = errors.New("the erratum changes the text of requirements")
	// ErrNotChangeable is returned when a fix or an amendment is opened on a
	// feature that is neither merged nor (for a fix) a baseline.
	ErrNotChangeable = errors.New("only a merged feature can take a fix or an amendment")
	// ErrChangeOpen is returned when a feature already has a fix or an amendment in progress.
	ErrChangeOpen = errors.New("the feature already has a change in progress")
	// ErrNoChange is returned when a change does not exist or is not in a state the action allows.
	ErrNoChange = errors.New("no such change")
)

// FixRel returns the path of a fix record, relative to the project root.
func FixRel(feature, id string) string { return "specs/" + feature + "/fixes/" + id + ".md" }

// Fix is a parsed fix record (specs/<feature>/fixes/F#.md).
type Fix struct {
	ID         string
	Title      string
	Anchors    []string
	Observed   string
	Cause      string
	Regression string
	Rel        string
	Hash       string
}

// FixSections are the record's level-2 sections, in order.
var FixSections = []string{"Expected", "Observed", "Cause", "Regression test"}

// LoadFix reads and lints the record of fix id. The diagnostics are the
// record's lint findings; errors block its approval.
func (f *Feature) LoadFix(id string) (*Fix, diag.List, error) {
	rel := FixRel(f.Name, id)
	content, err := os.ReadFile(filepath.Join(f.Layout.Root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, nil, err
	}
	fx := &Fix{ID: id, Rel: rel, Hash: workflow.Hash(content)}
	var ds diag.List
	add := func(line int, format string, args ...any) {
		ds = append(ds, diag.Diagnostic{Severity: diag.Error, File: rel, Line: line, Message: fmt.Sprintf(format, args...)})
	}
	doc, err := markdown.Parse(content)
	if err != nil {
		add(1, "%v", err)
		return fx, ds, nil
	}
	var fm struct {
		ID      string   `yaml:"id"`
		Anchors []string `yaml:"anchors"`
	}
	if err := yaml.Unmarshal([]byte(doc.Frontmatter), &fm); err != nil {
		add(doc.FrontmatterLine, "frontmatter: %v", err)
	}
	if fm.ID != id {
		add(doc.FrontmatterLine, "frontmatter id is %q, expected %s", fm.ID, id)
	}
	for _, a := range fm.Anchors {
		fx.Anchors = append(fx.Anchors, strings.ToUpper(strings.TrimSpace(a)))
	}
	if len(fx.Anchors) == 0 {
		add(doc.FrontmatterLine, "anchors is empty: list the acceptance criteria the code does not meet")
	}
	for _, msg := range f.anchorProblems(fx.Anchors) {
		add(doc.FrontmatterLine, "%s", msg)
	}
	for _, s := range doc.Sections(1) {
		if t, ok := strings.CutPrefix(s.Title, id+":"); ok {
			fx.Title = strings.TrimSpace(t)
		}
	}
	if fx.Title == "" {
		add(0, "missing the heading `# %s: <title>`", id)
	}
	found := map[string]markdown.Section{}
	for _, s := range doc.Sections(2) {
		found[s.Title] = s
	}
	text := func(name string) string {
		var out []string
		for _, l := range found[name].Body {
			if t := strings.TrimSpace(l.Text); t != "" {
				out = append(out, t)
			}
		}
		return strings.Join(out, "\n")
	}
	for _, name := range []string{"Observed", "Regression test"} {
		if _, ok := found[name]; !ok {
			add(0, "missing the section `## %s`", name)
		} else if text(name) == "" {
			add(found[name].Line, "`## %s` is empty", name)
		}
	}
	fx.Observed, fx.Cause, fx.Regression = text("Observed"), text("Cause"), text("Regression test")
	return fx, ds, nil
}

// anchorProblems checks that every anchor is an active acceptance criterion of the feature.
func (f *Feature) anchorProblems(anchors []string) []string {
	var out []string
	for _, a := range anchors {
		if spec.KindOf(a) != spec.KindAC {
			out = append(out, fmt.Sprintf("%s is not an acceptance criterion: a fix is anchored to the AC the code does not meet", a))
			continue
		}
		if f.Functional == nil {
			out = append(out, "functional.md is missing")
			break
		}
		c, ok := f.Functional.Criterion(a)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s is not defined in specs/%s/functional.md", a, f.Name))
		case c.Retired:
			out = append(out, fmt.Sprintf("%s is retired: a fix cannot restore retired behavior (that is an amendment)", a))
		}
	}
	return out
}

// changeable checks that the feature can take a change of kind.
func (f *Feature) changeable(kind string) error {
	switch {
	case f.Merged():
	case kind == state.Fix && f.Baseline() && f.Phase == workflow.Baselined:
	default:
		return fmt.Errorf("%w: %s is in phase %s (next: %s)", ErrNotChangeable, f.Name, f.Phase, f.Next())
	}
	if c := f.State.OpenChange(); c != nil {
		return fmt.Errorf("%w: %s %s (%s) is %s; finish it or drop it with `sdd %s drop %s %s`",
			ErrChangeOpen, c.Kind, c.ID, c.Title, c.Phase, changeCommand(c.Kind), f.Name, c.ID)
	}
	return nil
}

func changeCommand(kind string) string {
	if kind == state.Amendment {
		return "amend"
	}
	return "fix"
}

// NewFix opens fix F# of a merged or baseline feature: it writes its record,
// with the text of the anchored criteria filled in, and records the change.
// It returns the change and the record's path relative to the project root.
func (f *Feature) NewFix(anchors []string, title string, who Identity, now time.Time) (*state.Change, string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, "", errors.New("a fix needs a title: one line that names the defect")
	}
	if err := f.changeable(state.Fix); err != nil {
		return nil, "", err
	}
	var ids []string
	for _, a := range anchors {
		if a = strings.ToUpper(strings.TrimSpace(a)); a != "" && !slices.Contains(ids, a) {
			ids = append(ids, a)
		}
	}
	if len(ids) == 0 {
		return nil, "", errors.New("a fix needs at least one anchor: the acceptance criterion the code does not meet")
	}
	if probs := f.anchorProblems(ids); len(probs) > 0 {
		return nil, "", errors.New(strings.Join(probs, "; "))
	}
	id := f.State.NextChangeID(state.Fix)
	rel := FixRel(f.Name, id)
	path := filepath.Join(f.Layout.Root, filepath.FromSlash(rel))
	if _, err := os.Stat(path); err == nil {
		return nil, "", fmt.Errorf("%s already exists", rel)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, "", err
	}
	if err := state.WriteFileAtomic(path, []byte(f.fixTemplate(id, title, ids)), 0o644); err != nil {
		return nil, "", err
	}
	f.State.Changes = append(f.State.Changes, state.Change{ID: id, Kind: state.Fix, Title: title, Phase: workflow.ChangeDrafting,
		Anchors: ids, OpenedBy: who.String(), OpenedAt: now.UTC()})
	if err := f.SaveState(); err != nil {
		return nil, "", err
	}
	_ = f.record(journal.Event{Actor: who.Actor(), Via: who.Via, Phase: string(f.Phase), Action: "fix.new", Status: journal.Info,
		IDs: append([]string{id}, ids...), Detail: title})
	return f.State.Change(id), rel, nil
}

func (f *Feature) fixTemplate(id, title string, anchors []string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "---\nid: %s\nanchors: [%s]\n---\n\n# %s: %s\n\n## Expected\n", id, strings.Join(anchors, ", "), id, title)
	for _, a := range anchors {
		c, _ := f.Functional.Criterion(a)
		fmt.Fprintf(&sb, "- %s (%s): %s\n", a, c.RequirementID, c.Text)
	}
	sb.WriteString(`
## Observed
<!-- What the code does instead: the input, the result, how to reproduce it. -->

## Cause
<!-- Optional: what you found in the code. -->

## Regression test
<!-- The test that will reference the criterion (covers: ` + anchors[0] + `) and what it checks; it must fail before the fix. -->
`)
	return sb.String()
}

// ApproveFix approves the record of fix id, which also approves its
// classification: the code changes to meet the anchored criteria and the specs
// do not change. Human-only.
func (f *Feature) ApproveFix(id string, who Identity, now time.Time) (*Fix, diag.List, error) {
	if who.Agent != "" {
		return nil, nil, ErrHumanOnly
	}
	c := f.State.Change(id)
	if c == nil || c.Kind != state.Fix {
		return nil, nil, fmt.Errorf("%w: %s has no fix %s", ErrNoChange, f.Name, id)
	}
	if !c.Open() || (c.Phase != workflow.ChangeDrafting && c.Phase != workflow.ChangeApproved) {
		return nil, nil, fmt.Errorf("%s is %s: only a fix that has not started can be approved", c.ID, c.Phase)
	}
	fx, ds, err := f.LoadFix(c.ID)
	if err != nil {
		return nil, nil, err
	}
	if c.Approval != nil && c.Approval.Hash == fx.Hash {
		return fx, ds, ErrAlreadyApproved
	}
	if ds.HasErrors() {
		return fx, ds, ErrBlocked
	}
	c.Approval = &workflow.Approval{Hash: fx.Hash, By: who.String(), At: now.UTC(), IDs: fx.Anchors}
	c.Anchors, c.Title, c.Phase = fx.Anchors, fx.Title, workflow.ChangeApproved
	if err := f.SaveState(); err != nil {
		return fx, ds, err
	}
	return fx, ds, f.record(journal.Event{Actor: who.Actor(), Via: who.Via, Phase: string(f.Phase), Action: "fix.approve", Status: journal.Info,
		IDs: append([]string{c.ID}, c.Anchors...), Hashes: map[string]string{"fix": fx.Hash},
		Detail: fmt.Sprintf("%s approved by %s", fx.Rel, who)})
}
