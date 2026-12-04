package decide

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/decision"
	"github.com/darkcarard/quipu-sdd/internal/diag"
	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/sddtest"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

var (
	human = feature.Identity{Name: "Ada", Email: "ada@example.com"}
	agent = feature.Identity{Agent: "claude-code"}
	now   = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
)

// repo makes a git repository with one commit and returns its layout.
func repo(t *testing.T) state.Layout {
	t.Helper()
	dir := t.TempDir()
	g := workspace.Git{Dir: dir}
	ctx := context.Background()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Ada"},
		{"config", "user.email", "ada@example.com"}, {"config", "commit.gpgsign", "false"},
		{"commit", "-q", "--allow-empty", "-m", "init"}} {
		if _, err := g.Run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	return state.Layout{Root: dir}
}

// fill writes the required sections of a decision so it lints clean.
func fill(t *testing.T, r *decision.Record) {
	t.Helper()
	b, err := os.ReadFile(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	sections := map[decision.Kind][]string{decision.ADR: {"Context", "Decision", "Consequences"},
		decision.DAR: {"Question", "Criteria", "Alternatives", "Evaluation", "Recommendation"}}
	for _, sec := range sections[r.Kind] {
		body := "Some text."
		if sec == "Evaluation" {
			body = "| Alternative | Cost | Total |\n|---|---|---|\n| A | 4 | 4 |"
		}
		s = strings.Replace(s, "## "+sec+"\n", "## "+sec+"\n\n"+body+"\n", 1)
	}
	if err := os.WriteFile(r.Path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func errorsOf(ds diag.List) []string {
	var out []string
	for _, d := range ds {
		if d.Severity == diag.Error {
			out = append(out, d.String())
		}
	}
	return out
}

func load(t *testing.T, l state.Layout) *decision.Set {
	t.Helper()
	s, err := decision.Load(l)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNewNumbersAndTemplates(t *testing.T) {
	l := state.Layout{Root: t.TempDir()}
	e := Env{Layout: l, Who: agent, Now: now}
	dar, err := New(e, decision.DAR, "Stack de la V1", NewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	adr, err := New(e, decision.ADR, "Go + SQLite + htmx", NewOptions{DAR: dar.ID})
	if err != nil {
		t.Fatal(err)
	}
	adr2, err := New(e, decision.ADR, "Second", NewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ got, want string }{
		{dar.Rel, "specs/decisions/DAR-001-stack-de-la-v1.md"},
		{adr.Rel, "specs/decisions/ADR-001-go-sqlite-htmx.md"},
		{adr2.ID, "ADR-002"},
		{adr.Status, decision.Proposed},
		{adr.DAR, "DAR-001"},
		{adr.Date, "2026-12-04"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if errs := errorsOf(adr.Diags); len(errs) > 0 {
		t.Errorf("a new ADR must have no errors, only empty-section warnings: %v", errs)
	}
	if _, err := New(e, decision.ADR, "Again", NewOptions{DAR: "DAR-009"}); !errors.Is(err, decision.ErrNotFound) {
		t.Errorf("unknown dar: got %v", err)
	}
	if _, err := New(e, decision.DAR, "x", NewOptions{Supersedes: []string{"ADR-001"}}); err == nil {
		t.Error("a DAR cannot supersede")
	}
	if _, err := New(e, decision.ADR, "x", NewOptions{Supersedes: []string{"ADR-001"}}); err == nil || !strings.Contains(err.Error(), "only an accepted ADR") {
		t.Errorf("superseding a proposed ADR: got %v", err)
	}
}

func TestApprove(t *testing.T) {
	ctx := context.Background()
	l := repo(t)
	e := Env{Layout: l, Who: human, Now: now}
	dar, _ := New(e, decision.DAR, "Stack", NewOptions{})
	adr, err := New(e, decision.ADR, "Go stack", NewOptions{DAR: dar.ID})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Approve(ctx, Env{Layout: l, Who: agent, Now: now}, adr.ID); !errors.Is(err, ErrHumanOnly) {
		t.Errorf("agent approval: got %v", err)
	}
	if _, err := Approve(ctx, e, dar.ID); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Errorf("approving a DAR: got %v", err)
	}
	if _, err := Approve(ctx, e, "ADR-009"); !errors.Is(err, decision.ErrNotFound) {
		t.Errorf("unknown ADR: got %v", err)
	}
	if got := load(t, l).Pending(); len(got) != 1 || got[0].ID != adr.ID {
		t.Errorf("pending = %v, want the proposed ADR", got)
	}

	fill(t, adr)
	fill(t, dar)
	r, err := Approve(ctx, e, adr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.DAR != dar.ID || r.Commit == "" || r.Erratum {
		t.Errorf("result = %+v", r)
	}
	s := load(t, l)
	got, _ := s.Get(adr.ID)
	d, _ := s.Get(dar.ID)
	if got.Status != decision.Accepted || d.ADR != adr.ID {
		t.Errorf("status %q, dar.adr %q", got.Status, d.ADR)
	}
	if a := s.State.Approvals[adr.ID]; a.Hash != got.Hash || a.By != human.String() {
		t.Errorf("approval = %+v, file hash %s", a, got.Hash)
	}
	if errs := errorsOf(s.Check()); len(errs) > 0 {
		t.Errorf("check after approval: %v", errs)
	}
	g := workspace.Git{Dir: l.Root}
	files, err := g.Run(ctx, "show", "--name-only", "--format=%s", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sdd(decisions): accept ADR-001 Go stack", adr.Rel, dar.Rel, ".sdd/decisions/state.json", ".sdd/decisions/journal.jsonl"} {
		if !strings.Contains(files, want) {
			t.Errorf("commit lacks %q:\n%s", want, files)
		}
	}
	if _, err := Approve(ctx, e, adr.ID); !errors.Is(err, ErrAlreadyApproved) {
		t.Errorf("second approval: got %v", err)
	}

	// An edit after the acceptance is reported, and approving again is an erratum.
	b, _ := os.ReadFile(got.Path)
	if err := os.WriteFile(got.Path, []byte(strings.Replace(string(b), "Some text.", "Some text, reworded.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	s = load(t, l)
	if errs := strings.Join(errorsOf(s.Check()), "\n"); !strings.Contains(errs, "edited after it was accepted") {
		t.Errorf("check after edit: %q", errs)
	}
	if p := s.Pending(); len(p) != 1 {
		t.Errorf("an edited accepted ADR is pending: %v", p)
	}
	r, err = Approve(ctx, e, adr.ID)
	if err != nil || !r.Erratum {
		t.Fatalf("erratum: %+v, %v", r, err)
	}
	if a := load(t, l).State.Approvals[adr.ID]; a.Errata != 1 {
		t.Errorf("errata = %d", a.Errata)
	}
}

func TestSupersede(t *testing.T) {
	ctx := context.Background()
	l := repo(t)
	e := Env{Layout: l, Who: human, Now: now}
	old, _ := New(e, decision.ADR, "Postgres", NewOptions{})
	fill(t, old)
	if _, err := Approve(ctx, e, old.ID); err != nil {
		t.Fatal(err)
	}
	next, err := New(e, decision.ADR, "SQLite", NewOptions{Supersedes: []string{old.ID}})
	if err != nil {
		t.Fatal(err)
	}
	fill(t, next)
	r, err := Approve(ctx, e, next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Superseded) != 1 || r.Superseded[0] != old.ID {
		t.Errorf("superseded = %v", r.Superseded)
	}
	s := load(t, l)
	o, _ := s.Get(old.ID)
	if o.Status != decision.Superseded || o.SupersededBy != next.ID {
		t.Errorf("old ADR: status %q, superseded_by %q", o.Status, o.SupersededBy)
	}
	if errs := errorsOf(s.Check()); len(errs) > 0 {
		t.Errorf("check after superseding: %v", errs)
	}
	if _, err := Approve(ctx, e, old.ID); !errors.Is(err, ErrAlreadyApproved) {
		t.Errorf("approving a superseded ADR again: %v", err)
	}
}

func TestCheckApprovals(t *testing.T) {
	l := state.Layout{Root: t.TempDir()}
	e := Env{Layout: l, Who: agent, Now: now}
	r, _ := New(e, decision.ADR, "Faked", NewOptions{})
	fill(t, r)
	b, _ := os.ReadFile(r.Path)
	// The agent cannot accept an ADR by editing its status.
	if err := os.WriteFile(r.Path, []byte(strings.Replace(string(b), "status: proposed", "status: accepted", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decision.Dir(l), "notes.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := load(t, l)
	all := s.Check()
	if errs := strings.Join(errorsOf(all), "\n"); !strings.Contains(errs, "was never approved") {
		t.Errorf("faked acceptance not reported: %q", errs)
	}
	if !strings.Contains(fmtList(all), "specs/decisions/notes.md: warning: not a decision") {
		t.Errorf("stray file not reported:\n%s", fmtList(all))
	}
	if len(s.Pending()) != 0 {
		t.Error("a faked acceptance is not pending approval")
	}
}

func fmtList(ds diag.List) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintln(&b, d)
	}
	return b.String()
}

func TestDecisionsAreNotAFeature(t *testing.T) {
	l := state.Layout{Root: t.TempDir()}
	if _, err := New(Env{Layout: l, Who: agent, Now: now}, decision.ADR, "X", NewOptions{}); err != nil {
		t.Fatal(err)
	}
	names, err := feature.List(l)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 0 {
		t.Errorf("features = %v, want none", names)
	}
	if err := feature.ValidName("decisions"); err == nil {
		t.Error("decisions must be a reserved feature name")
	}
}

func TestNewNumbersAfterInlineADRs(t *testing.T) {
	l := state.Layout{Root: t.TempDir()}
	dir := l.SpecDir(sddtest.Feature)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The fixture defines ADR-001 inline; a second inline one is ADR-007.
	tech := strings.Replace(sddtest.Technical, "## Risks", "### ADR-007: Later choice\n- **Context:** c.\n- **Decision:** d.\n- **Consequences:** e.\n\n## Risks", 1)
	for name, body := range map[string]string{"functional.md": sddtest.Functional, "technical.md": tech} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := InlineADRs(l); !slices.Contains(got, "ADR-001") || !slices.Contains(got, "ADR-007") {
		t.Fatalf("inline ADRs = %v", got)
	}
	adr, err := New(Env{Layout: l, Who: agent, Now: now}, decision.ADR, "Project-wide", NewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if adr.ID != "ADR-008" {
		t.Errorf("a project ADR must not reuse an inline ID: got %s, want ADR-008", adr.ID)
	}
	dar, err := New(Env{Layout: l, Who: agent, Now: now}, decision.DAR, "Question", NewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if dar.ID != "DAR-001" {
		t.Errorf("DARs are numbered on their own: got %s", dar.ID)
	}
}
