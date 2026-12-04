package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darkcarard/quipu-sdd/internal/sddtest"

	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

func TestDecisions(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	g := workspace.Git{Dir: dir}
	git := func(args ...string) string {
		t.Helper()
		out, err := g.Run(ctx, args...)
		if err != nil {
			t.Fatalf("git %s: %v", strings.Join(args, " "), err)
		}
		return out
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Ada"},
		{"config", "user.email", "ada@example.com"}, {"config", "commit.gpgsign", "false"}} {
		git(args...)
	}
	mustRun(t, dir, ExitOK, "init", "--agent", "claude")
	git("add", ".")
	git("commit", "-q", "-m", "init")

	contains(t, mustRun(t, dir, ExitOK, "decision", "new", "dar", "Stack", "de", "la", "V1"),
		"created  specs/decisions/DAR-001-stack-de-la-v1.md (DAR-001)")
	contains(t, mustRun(t, dir, ExitOK, "decision", "new", "adr", "--dar", "DAR-001", "Go + SQLite + htmx"),
		"created  specs/decisions/ADR-001-go-sqlite-htmx.md (ADR-001)", "/sdd approve ADR-001")
	contains(t, mustRun(t, dir, ExitOK, "status"), "Decisions awaiting your approval:", "ADR-001  proposed: Go + SQLite + htmx", "Next: /sdd approve ADR-001")
	contains(t, mustRun(t, dir, ExitOK, "trace", "DAR-001"), "DAR-001  Stack de la V1", "└─ resolved:   not yet")
	contains(t, mustRun(t, dir, ExitOK, "spec", "lint", "decisions"), "2 files checked")
	contains(t, mustRun(t, dir, ExitOK, "decision", "list"),
		"ADR-001  proposed", "DAR-001  analysis", "Awaiting your approval: ADR-001",
		"specs/decisions/ADR-001-go-sqlite-htmx.md:", "section ## Context is empty")

	// A broken link blocks the acceptance; the list reports it as an error.
	path := filepath.Join(dir, "specs", "decisions", "ADR-001-go-sqlite-htmx.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), `dar: "DAR-001"`, `dar: "DAR-002"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	contains(t, mustRun(t, dir, ExitError, "decision", "list"), "dar: DAR-002 does not exist", "1 error(s)")
	contains(t, mustRun(t, dir, ExitError, "sync", "check"), "specs/decisions/ADR-001-go-sqlite-htmx.md: error: dar: DAR-002 does not exist")
	contains(t, mustRun(t, dir, ExitError, "spec", "lint"), "dar: DAR-002 does not exist")
	contains(t, mustRun(t, dir, ExitError, "approve", "ADR-001"), "approval blocked by errors", "DAR-002 does not exist")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}

	contains(t, mustRun(t, dir, ExitError, "approve", "ADR-001"), "empty sections (## Context, ## Decision, ## Consequences): fill them in")
	filled := strings.NewReplacer("## Context\n", "## Context\n\nThe app runs on a phone at the gym.\n",
		"## Decision\n", "## Decision\n\nWe will use Go, SQLite and htmx.\n",
		"## Consequences\n", "## Consequences\n\nThe V1 needs a connection.\n").Replace(string(b))
	if err := os.WriteFile(path, []byte(filled), 0o644); err != nil {
		t.Fatal(err)
	}
	contains(t, mustRun(t, dir, ExitOK, "approve", "ADR-001"),
		"accepted ADR-001", "resolved DAR-001 → ADR-001", "committed the decision records")
	contains(t, git("log", "-1", "--format=%s"), "sdd(decisions): accept ADR-001 Go + SQLite + htmx")
	contains(t, mustRun(t, dir, ExitOK, "decision", "list"), "ADR-001  accepted", "DAR-001  → ADR-001")
	if strings.Contains(mustRun(t, dir, ExitOK, "status"), "awaiting your approval") {
		t.Error("an accepted ADR is not pending")
	}
	contains(t, mustRun(t, dir, ExitOK, "trace", "ADR-001"), "ADR-001  Go + SQLite + htmx  (specs/decisions/ADR-001-go-sqlite-htmx.md)",
		"├─ status:     accepted, approved by Ada <ada@example.com>", "├─ analysis:   DAR-001 Stack de la V1", "└─ features:   none yet")
	contains(t, mustRun(t, dir, ExitOK, "trace", "DAR-001"), "└─ resolved:   ADR-001 Go + SQLite + htmx")
	contains(t, mustRun(t, dir, ExitError, "trace", "ADR-009"), "ADR-009 is not a project decision")
	contains(t, mustRun(t, dir, ExitError, "approve", "ADR-001"), "already approved")
	contains(t, mustRun(t, dir, ExitError, "approve", "DAR-001"), "is an analysis and is not approved")
	if _, err := os.Stat(filepath.Join(dir, "specs", "decisions")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mustRun(t, dir, ExitOK, "status"), "decisions") {
		t.Error("specs/decisions is not a feature")
	}

	// A feature whose technical spec defines ADR-001 inline (pre-v0.8) is
	// traced alongside the project decision; one that references it is listed.
	mustRun(t, dir, ExitOK, "spec", "new", sddtest.Feature)
	writeSpec(t, dir, "functional.md", sddtest.Functional)
	writeSpec(t, dir, "technical.md", sddtest.Technical)
	contains(t, mustRun(t, dir, ExitOK, "trace", "ADR-001"), "└─ features:   none yet", "Defined inline by older technical specs:", "Store bcrypt hashes")
	inline := "### ADR-001: Store bcrypt hashes\n- **Context:** passwords must not be stored in clear.\n- **Decision:** bcrypt with cost 12.\n- **Consequences:** slower logins.\n"
	if !strings.Contains(sddtest.Technical, inline) {
		t.Fatal("fixture changed: update the inline ADR")
	}
	writeSpec(t, dir, "technical.md", strings.Replace(sddtest.Technical, inline, "- ADR-001: Go + SQLite + htmx\n", 1))
	out := mustRun(t, dir, ExitOK, "trace", "ADR-001")
	contains(t, out, "└─ features:   user-signup (.sdd/worktrees/user-signup/specs/user-signup/technical.md:")
	if strings.Contains(out, "Defined inline") {
		t.Errorf("a reference is not an inline definition:\n%s", out)
	}
}

func TestDecisionNumberedAfterInlineADRs(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, ExitOK, "init")
	mustRun(t, dir, ExitOK, "spec", "new", sddtest.Feature)
	writeSpec(t, dir, "functional.md", sddtest.Functional)
	writeSpec(t, dir, "technical.md", sddtest.Technical) // defines ADR-001 inline
	contains(t, mustRun(t, dir, ExitOK, "decision", "new", "adr", "Project-wide"),
		"(ADR-002)", "note: numbered after ADR-001, the highest ADR an older technical spec defines inline")
	if out := mustRun(t, dir, ExitOK, "decision", "new", "adr", "Another"); strings.Contains(out, "note:") {
		t.Errorf("ADR-003 follows a project ADR: no note expected\n%s", out)
	}
}
