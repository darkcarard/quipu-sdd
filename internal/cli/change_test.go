//go:build unix

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/sddtest"
)

// TestFixLane follows a fix of a merged feature from `sdd fix new` to
// `sdd merge`: the record and its approval, the fix's own worktree and branch,
// the checks group verify adds (specs untouched, regression test, size), the
// review commands with the fix's ID, validation, merge and trace.
func TestFixLane(t *testing.T) {
	dir, _, git := validatedProject(t)
	f := sddtest.Feature
	contains(t, mustRun(t, dir, ExitError, "fix", "new", f, "AC-002", "--title", "Too early"), "only a merged feature can take a fix")
	mustRun(t, dir, ExitOK, "merge", f)

	contains(t, mustRun(t, dir, ExitError, "fix", "new", f, "AC-099", "--title", "Missing"), "AC-099 is not defined")
	contains(t, mustRun(t, dir, ExitError, "fix", "new", f, "FR-001", "--title", "Not an AC"), "FR-001 is not an acceptance criterion")
	contains(t, mustRun(t, dir, ExitOK, "fix", "new", f, "ac-002", "--title", "Emails differing in case are accepted"),
		"created specs/user-signup/fixes/F1.md: fix F1 of user-signup, anchored to AC-002", "`sdd fix approve user-signup F1`")
	record := filepath.Join(dir, "specs", f, "fixes", "F1.md")
	content, _ := os.ReadFile(record)
	contains(t, string(content), "id: F1", "anchors: [AC-002]", "# F1: Emails differing in case are accepted", "- AC-002 (FR-001): Given an email that is already registered")
	contains(t, mustRun(t, dir, ExitError, "fix", "new", f, "AC-001", "--title", "Another"), "already has a change in progress", "fix F1")
	contains(t, mustRun(t, dir, ExitOK, "status", f), "user-signup", "F1  fix  drafting  Emails differing in case are accepted (AC-002)")
	contains(t, mustRun(t, dir, ExitError, "spec", "lint", f), "`## Observed` is empty")

	// The record must say what happens and which test will catch it.
	contains(t, mustRun(t, dir, ExitError, "fix", "approve", f, "F1"), "`## Observed` is empty", "`## Regression test` is empty", "F1 is not approved")
	filled := strings.Replace(string(content), "<!-- What the code does instead: the input, the result, how to reproduce it. -->", "Ada@example.com signs up after ada@example.com.", 1)
	filled = strings.Replace(filled, "<!-- The test that will reference the criterion (covers: AC-002) and what it checks; it must fail before the fix. -->", "TestSignup_RejectsDuplicateEmailAnyCase.", 1)
	os.WriteFile(record, []byte(filled), 0o644)
	agent := &App{Dir: dir, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Now: time.Now,
		Identity: func(context.Context) (feature.Identity, error) { return feature.Identity{Agent: "claude-code"}, nil }}
	if code := agent.Run(context.Background(), []string{"fix", "approve", f, "F1"}); code == ExitOK {
		t.Fatal("the agent approved a fix")
	}
	contains(t, mustRun(t, dir, ExitOK, "fix", "approve", f, "F1"), "approved fix F1", "the specs do not change", "`sdd implement user-signup`")
	contains(t, git("log", "-1", "--format=%s", "main"), "sdd(user-signup): approve fix F1")
	contains(t, mustRun(t, dir, ExitOK, "fix", "approve", f, "F1"), "already approved")

	// Its own worktree and branch; one group and one task named after it.
	mustRun(t, dir, ExitOK, "implement", f)
	fwt := filepath.Join(dir, ".sdd", "worktrees", f+"-F1")
	contains(t, git("branch", "--list", "sdd/user-signup-F1"), "sdd/user-signup-F1")
	contains(t, mustRun(t, dir, ExitOK, "task", "next", f), "Task F1.1: Emails differing in case are accepted", "AC-002", "Observed: Ada@example.com")
	put := func(rel, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(fwt, rel)), 0o755)
		os.WriteFile(filepath.Join(fwt, rel), []byte(content), 0o644)
	}
	put("internal/signup/service.go", "package signup\n\n// lower-cases emails\n")
	put("specs/user-signup/functional.md", "edited\n")
	mustRun(t, dir, ExitOK, "task", "done", f, "--summary", "Lower-case emails")
	out := mustRun(t, dir, ExitError, "group", "verify", f)
	contains(t, out, "the fix changes specs/user-signup/functional.md", "no regression test: add or change a test with a `covers: AC-002` comment")

	// Back to a valid fix: specs restored, a regression test added; but too big for the limits.
	git("-C", fwt, "checkout", "HEAD~1", "--", "specs/user-signup/functional.md")
	put("internal/signup/case_test.go", "package signup\n\n// covers: AC-002\nfunc TestSignup_RejectsDuplicateEmailAnyCase() {}\n")
	cfg := filepath.Join(dir, "sdd.yaml")
	orig, _ := os.ReadFile(cfg)
	os.WriteFile(cfg, []byte(strings.Replace(string(orig), "fix_max_lines: 150", "fix_max_lines: 1", 1)), 0o644)
	contains(t, mustRun(t, dir, ExitError, "group", "verify", f), "too big for a fix: 1 files and 2 lines changed outside tests (limits: 5 and 1)")
	os.WriteFile(cfg, orig, 0o644)
	contains(t, mustRun(t, dir, ExitOK, "group", "verify", f), "F1 verified and committed", "fix(user-signup): F1 Emails differing in case are accepted")
	msg := git("-C", fwt, "log", "-1", "--format=%B")
	contains(t, msg, "SDD-Feature: user-signup", "SDD-Fix: F1", "SDD-Covers: AC-002")
	if strings.Contains(msg, "SDD-Group") {
		t.Errorf("a fix commit has no group:\n%s", msg)
	}
	contains(t, mustRun(t, dir, ExitOK, "review", "F1", "--no-open"), "Group F1: Emails differing in case are accepted")
	contains(t, mustRun(t, dir, ExitOK, "approve", "F1"), "approved F1")
	contains(t, mustRun(t, dir, ExitError, "revise", f, "-m", "more"), "fix F1 cannot be revised")

	contains(t, mustRun(t, dir, ExitOK, "validate", f), "validation PASSED")
	if _, err := os.Stat(filepath.Join(dir, ".sdd", "features", f, "report-F1.md")); err != nil {
		t.Errorf("report-F1.md: %v", err)
	}
	contains(t, mustRun(t, dir, ExitOK, "merge"), "merged sdd/user-signup-F1 into main")
	if _, err := os.Stat(filepath.Join(dir, "internal", "signup", "case_test.go")); err != nil {
		t.Errorf("the fix is merged into the project: %v", err)
	}
	contains(t, mustRun(t, dir, ExitOK, "status", f), "F1  fix  merged")
	contains(t, mustRun(t, dir, ExitOK, "trace", "user-signup/AC-002"), "fix F1 Emails differing in case are accepted")
	mustRun(t, dir, ExitOK, "sync", "check", f)

	// A second fix can be opened, and dropped.
	contains(t, mustRun(t, dir, ExitOK, "fix", "new", f, "AC-001", "--title", "Another"), "fix F2")
	contains(t, mustRun(t, dir, ExitOK, "fix", "drop", f, "F2"), "dropped fix F2")
	contains(t, mustRun(t, dir, ExitOK, "status", f), "F2  fix  dropped")
	contains(t, mustRun(t, dir, ExitOK, "fix", "new", f, "AC-001", "--title", "Third"), "fix F3")
}
