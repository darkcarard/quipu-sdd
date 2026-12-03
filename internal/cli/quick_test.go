package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/quick"
	"github.com/darkcarard/quipu-sdd/internal/sddtest"
	"github.com/darkcarard/quipu-sdd/internal/state"
	"github.com/darkcarard/quipu-sdd/internal/workspace"
)

// quickProject is a git project with sdd set up, verification commands for
// quick changes in sdd.yaml, and a test that covers a criterion.
func quickProject(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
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
	cfg, _ := os.ReadFile(filepath.Join(dir, "sdd.yaml"))
	cfg = []byte(strings.Replace(string(cfg), "  build: \"\"\n  lint: \"\"\n  test: \"\"\n",
		"  build: test ! -f BUILD_FAIL\n  lint: \"true\"\n  test: \"true\"\n", 1))
	os.WriteFile(filepath.Join(dir, "sdd.yaml"), cfg, 0o644)
	os.WriteFile(filepath.Join(dir, "signup_test.go"), []byte("package x\n\n// covers: AC-001\nfunc TestSignup() {}\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "init")
	return dir, git
}

func TestQuickLane(t *testing.T) {
	dir, git := quickProject(t)
	wt := filepath.Join(dir, ".sdd", "worktrees", "quick-Q1")
	put := func(wt, rel, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(wt, rel)), 0o755)
		os.WriteFile(filepath.Join(wt, rel), []byte(content), 0o644)
	}

	contains(t, mustRun(t, dir, ExitOK, "quick", "new", "Rename", "the", "helper"),
		"opened quick change Q1: Rename the helper", "worktree: .sdd/worktrees/quick-Q1 (branch sdd/quick-Q1)",
		"build: test ! -f BUILD_FAIL", "group_verify with feature Q1")
	contains(t, mustRun(t, dir, ExitError, "group", "verify", "Q1"), "there are no changes in .sdd/worktrees/quick-Q1 yet")

	put(wt, "helper.go", "package x\n")
	put(wt, "BUILD_FAIL", "")
	contains(t, mustRun(t, dir, ExitError, "quick", "verify", "Q1"), "build:", "FAILED", "call group_verify with Q1 again")
	os.Remove(filepath.Join(wt, "BUILD_FAIL"))
	contains(t, mustRun(t, dir, ExitOK, "group", "verify", "Q1"), "Q1 verified and committed", "helper.go", "/sdd approve Q1")
	contains(t, mustRun(t, dir, ExitOK, "status"), "Quick changes:", "Q1   awaiting-review  Rename the helper")
	contains(t, mustRun(t, dir, ExitOK, "status", "q1"), "Quick change Q1: Rename the helper  [awaiting-review]", "Files:    helper.go")
	contains(t, mustRun(t, dir, ExitOK, "review", "Q1", "--diff"), "Verification:", "build:", "helper.go", "+package x")

	// The agent cannot approve, revise or drop it.
	var out bytes.Buffer
	agent := &App{Dir: dir, Stdout: &out, Stderr: &out,
		Identity: func(context.Context) (feature.Identity, error) { return feature.Identity{Agent: "claude-code"}, nil }}
	for _, args := range [][]string{{"approve", "Q1"}, {"revise", "Q1", "-m", "x"}, {"quick", "drop", "Q1"}} {
		if code := agent.Run(context.Background(), args); code == ExitOK {
			t.Errorf("an agent ran sdd %s", strings.Join(args, " "))
		}
	}

	// Revise through the prompt: the agent gets the feedback and continues.
	_, r := typePrompt(t, dir, "/sdd revise Q1 name it helpers.go")
	if r.Decision != "" || !strings.Contains(r.Specific.Context, "name it helpers.go") || !strings.Contains(r.Specific.Context, "group_verify with feature Q1") {
		t.Fatalf("revise: %+v", r)
	}
	contains(t, mustRun(t, dir, ExitOK, "status", "Q1"), "[in-progress]", "Feedback from the user (revision 1): name it helpers.go")
	git("-C", wt, "mv", "helper.go", "helpers.go")
	mustRun(t, dir, ExitOK, "group", "verify", "Q1")

	// `/sdd approve` with nothing else waiting approves and merges it.
	_, r = typePrompt(t, dir, "/sdd approve")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Approved quick change Q1") || !strings.Contains(r.Reason, "merged it into main (fast-forward") {
		t.Fatalf("approve: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "helpers.go")); err != nil {
		t.Error("the change was not merged into the project checkout")
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Error("the worktree was not removed")
	}
	if !strings.Contains(r.Reason, "removed its worktree and its branch") || git("branch", "--list", "sdd/quick-Q1") != "" {
		t.Errorf("the merged branch was not deleted: %s", r.Reason)
	}
	contains(t, git("log", "--format=%s%n%b", "-2"), "chore(quick): record Q1 approved", "chore(quick): Q1 Rename the helper", "SDD-Quick: Q1")
	if s := git("status", "--porcelain"); s != "" {
		t.Errorf("records left uncommitted:\n%s", s)
	}
	journal, _ := os.ReadFile(quick.JournalFile(state.Layout{Root: dir}))
	for _, action := range []string{"quick.new", "quick.verify", "quick.revise", "quick.approve"} {
		if !strings.Contains(string(journal), `"action":"`+action+`"`) {
			t.Errorf("journal has no %s", action)
		}
	}
	if !journalHas(string(journal), "quick.approve", "prompt") {
		t.Error("the approval must be journaled via prompt")
	}
	contains(t, mustRun(t, dir, ExitError, "approve", "Q1"), "Q1 is merged")
}

func TestQuickLaneEscalates(t *testing.T) {
	dir, _ := quickProject(t)
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"covers line", map[string]string{"signup_test.go": "package x\n\nfunc TestSignup() {}\n"}, "edits or removes a `covers:` line in signup_test.go"},
		{"specs", map[string]string{"specs/x/functional.md": "# x\n"}, "changes specs/x/functional.md"},
		{"size", map[string]string{"a.go": "a\n", "b.go": "b\n", "c.go": "c\n", "d.go": "d\n", "e.go": "e\n", "f.go": "f\n", "f_test.go": "t\n"},
			"is too big for a quick change: 6 files and 6 lines changed outside tests (limits: 5 and 150"},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id := "Q" + string(rune('1'+i))
			mustRun(t, dir, ExitOK, "quick", "new", c.name)
			wt := filepath.Join(dir, ".sdd", "worktrees", "quick-"+id)
			for rel, content := range c.files {
				os.MkdirAll(filepath.Dir(filepath.Join(wt, rel)), 0o755)
				os.WriteFile(filepath.Join(wt, rel), []byte(content), 0o644)
			}
			contains(t, mustRun(t, dir, ExitError, "group", "verify", id), "not quick: it "+c.want, "stop: this is not a quick change")
			_, r := typePrompt(t, dir, "/sdd drop "+id+" --force")
			if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Dropped quick change "+id) {
				t.Fatalf("drop: %+v", r)
			}
		})
	}
}

func TestQuickCommandsFromTheTechnicalSpecs(t *testing.T) {
	dir := gitProject(t) // sdd.yaml has no commands; the approved technical spec has
	contains(t, mustRun(t, dir, ExitOK, "quick", "new", "Bump a dependency"), "build: test ! -f BUILD_FAIL", "test: test ! -f TEST_FAIL")
}

func TestQuickChangeInTheTrace(t *testing.T) {
	dir, _, _ := validatedProject(t)
	mustRun(t, dir, ExitOK, "merge", sddtest.Feature)
	mustRun(t, dir, ExitOK, "quick", "new", "Comment the user type")
	wt := filepath.Join(dir, ".sdd", "worktrees", "quick-Q1")
	os.WriteFile(filepath.Join(wt, "internal/signup/user.go"), []byte("// Package signup registers users.\npackage signup\n"), 0o644)
	mustRun(t, dir, ExitOK, "group", "verify", "Q1")
	mustRun(t, dir, ExitOK, "approve", "Q1")
	contains(t, mustRun(t, dir, ExitOK, "trace", "AC-001"), "quick:", "Q1 Comment the user type")
	if strings.Contains(mustRun(t, dir, ExitOK, "trace", "AC-003"), "quick:") {
		t.Error("AC-003's files were not touched by Q1")
	}
	contains(t, mustRun(t, dir, ExitOK, "trace", "Q1"), "Quick change Q1: Comment the user type  [merged]", "Files:    internal/signup/user.go", "Merged:   into main", "by Ada <ada@example.com>")
}
