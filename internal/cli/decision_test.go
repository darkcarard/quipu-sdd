package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	contains(t, mustRun(t, dir, ExitError, "approve", "ADR-001"), "already approved")
	contains(t, mustRun(t, dir, ExitError, "approve", "DAR-001"), "is an analysis and is not approved")
	if _, err := os.Stat(filepath.Join(dir, "specs", "decisions")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mustRun(t, dir, ExitOK, "status"), "decisions") {
		t.Error("specs/decisions is not a feature")
	}
}
