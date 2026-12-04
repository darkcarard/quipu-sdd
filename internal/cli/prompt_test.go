//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/darkcarard/quipu-sdd/internal/feature"
	"github.com/darkcarard/quipu-sdd/internal/sddtest"
	"github.com/darkcarard/quipu-sdd/internal/state"
)

func TestPromptCommand(t *testing.T) {
	tests := []struct {
		prompt, action, rest string
		ok                   bool
	}{
		{"/sdd approve G1", "approve", "G1", true},
		{"  /quipu:sdd revise G1 rename it\nand test it", "revise", "G1 rename it\nand test it", true},
		{"/sdd approve", "approve", "", true},
		{"/sdd\tmerge  checkout ", "merge", "checkout", true},
		{"/sdd drop F1", "drop", "F1", true},
		{"/sdd status", "", "", false},
		{"/sdd spec checkout", "", "", false},
		{"/sdd", "", "", false},
		{"/sddapprove G1", "", "", false},
		{"/sdd implement checkout", "", "", false},
		{"please run /sdd approve G1", "", "", false},
		{"sdd approve G1", "", "", false},
	}
	for _, tt := range tests {
		action, rest, ok := promptCommand(tt.prompt)
		if action != tt.action || rest != tt.rest || ok != tt.ok {
			t.Errorf("promptCommand(%q) = %q, %q, %v; want %q, %q, %v", tt.prompt, action, rest, ok, tt.action, tt.rest, tt.ok)
		}
	}
}

// promptReply is the parsed reply of the UserPromptSubmit hook.
type promptReply struct {
	Decision      string `json:"decision"`
	Reason        string `json:"reason"`
	SystemMessage string `json:"systemMessage"`
	Specific      struct {
		Event   string `json:"hookEventName"`
		Context string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// typePrompt runs the UserPromptSubmit hook as if the user typed prompt in
// the agent, in dir. It returns the raw reply ("" when the prompt passes
// untouched) and its parsed form.
func typePrompt(t *testing.T, dir, prompt string) (string, promptReply) {
	t.Helper()
	return typePromptAs(t, dir, prompt, func(context.Context) (feature.Identity, error) {
		return feature.Identity{Name: "Ada", Email: "ada@example.com"}, nil
	})
}

// typePromptAs is typePrompt with identity; nil reads it from git config.
func typePromptAs(t *testing.T, dir, prompt string, identity func(context.Context) (feature.Identity, error)) (string, promptReply) {
	t.Helper()
	in, _ := json.Marshal(map[string]string{"prompt": prompt, "cwd": dir, "hook_event_name": "UserPromptSubmit"})
	var out, errOut bytes.Buffer
	a := &App{Dir: t.TempDir(), Stdin: bytes.NewReader(in), Stdout: &out, Stderr: &errOut, Identity: identity,
		Now: func() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) },
	}
	if code := a.Run(context.Background(), []string{"hook", "user-prompt-submit"}); code != ExitOK {
		t.Fatalf("hook exit %d: %s", code, errOut.String())
	}
	var r promptReply
	if out.Len() > 0 {
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatalf("hook reply is not JSON: %v\n%s", err, out.String())
		}
	}
	return out.String(), r
}

func TestPromptHookIgnoresOtherPrompts(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"hello", "/sdd spec checkout", "/sdd status", "quote: /sdd approve G1"} {
		if raw, _ := typePrompt(t, dir, p); raw != "" {
			t.Errorf("%q must pass untouched, got %s", p, raw)
		}
	}
	// Outside a project the action is blocked with the reason, not passed to the model.
	_, r := typePrompt(t, dir, "/sdd approve G1")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✘ /sdd approve:") {
		t.Errorf("outside a project: %+v", r)
	}
}

func TestPromptHookApprovesSpecs(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, ExitOK, "init")
	_, r := typePrompt(t, dir, "/sdd approve")
	if r.Decision != "block" || !strings.Contains(r.Reason, "nothing is waiting for your approval") {
		t.Errorf("nothing waiting: %+v", r)
	}
	mustRun(t, dir, ExitOK, "spec", "new", sddtest.Feature)
	writeSpec(t, dir, "functional.md", sddtest.Functional)

	_, r = typePrompt(t, dir, "/sdd approve plan")
	if r.Decision != "block" || !strings.Contains(r.Reason, "plan is not waiting for your approval") {
		t.Errorf("plan not waiting: %+v", r)
	}
	_, r = typePrompt(t, dir, "/sdd approve")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Approved functional spec · user-signup\n→ Next: draft the technical spec with your agent (`/sdd tech user-signup`)") ||
		!strings.Contains(r.Reason, "approved specs/user-signup/functional.md") {
		t.Errorf("approve functional: %+v", r)
	}
	writeSpec(t, dir, "technical.md", sddtest.Technical)
	_, r = typePrompt(t, dir, "/quipu:sdd approve tech "+sddtest.Feature)
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Approved technical spec · user-signup") {
		t.Errorf("approve technical: %+v", r)
	}
	journal, _ := os.ReadFile(filepath.Join(dir, ".sdd", "features", sddtest.Feature, "journal.jsonl"))
	if n := strings.Count(string(journal), `"via":"prompt"`); n < 2 {
		t.Errorf("approvals typed in the prompt must be journaled via prompt (%d found):\n%s", n, journal)
	}
	log, _ := os.ReadFile(filepath.Join(dir, ".sdd", "features", sddtest.Feature, "log.md"))
	contains(t, string(log), "user:ada@example.com (via prompt)")

	// A failed approval is blocked with the reason and the lint output.
	writeSpec(t, dir, "plan.md", "# broken\n")
	_, r = typePrompt(t, dir, "/sdd approve plan")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✘ Could not approve plan · user-signup") {
		t.Errorf("broken plan: %+v", r)
	}
}

func TestPromptHookGroupReview(t *testing.T) {
	dir := gitProject(t)
	f := sddtest.Feature
	wt := filepath.Join(dir, ".sdd", "worktrees", f)
	mustRun(t, dir, ExitOK, "implement", f)
	mustRun(t, dir, ExitOK, "task", "next", f)
	os.MkdirAll(filepath.Join(wt, "internal", "signup"), 0o755)
	os.WriteFile(filepath.Join(wt, "internal", "signup", "user.go"), []byte("x\n"), 0o644)
	mustRun(t, dir, ExitOK, "task", "done", f, "--summary", "User entity")
	mustRun(t, dir, ExitOK, "group", "verify", f)

	// Review: the diff (no editor in tests) is the block reason.
	_, r := typePrompt(t, dir, "/sdd review G1")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Review of G1 · user-signup") || !strings.Contains(r.Reason, "internal/signup/user.go") {
		t.Errorf("review: %+v", r)
	}
	_, r = typePrompt(t, dir, "/sdd approve G2")
	if r.Decision != "block" || !strings.Contains(r.Reason, "G2 is not waiting for your approval") {
		t.Errorf("approve G2: %+v", r)
	}
	_, r = typePrompt(t, dir, "/sdd revise G1")
	if r.Decision != "block" || !strings.Contains(r.Reason, "say what the agent should change") {
		t.Errorf("revise without feedback: %+v", r)
	}

	// Revise passes the prompt on: the agent continues with the feedback.
	_, r = typePrompt(t, dir, "/sdd revise G1 Add a doc comment\nto the User type")
	if r.Decision != "" || r.Specific.Event != "UserPromptSubmit" || r.SystemMessage != "✔ Sent G1 back to the agent · user-signup" {
		t.Fatalf("revise: %+v", r)
	}
	contains(t, r.Specific.Context, "Add a doc comment\nto the User type", "call task_next for user-signup", "do not run any sdd command")
	contains(t, mustRun(t, dir, ExitOK, "task", "next", f), "The user asked for changes:", "Add a doc comment")
	mustRun(t, dir, ExitOK, "group", "verify", f)

	// Approving a group with more groups to go also hands back to the agent.
	_, r = typePrompt(t, dir, "/sdd approve")
	if r.Decision != "" || r.SystemMessage != "✔ Approved G1 · user-signup" {
		t.Fatalf("approve G1: %+v", r)
	}
	contains(t, r.Specific.Context, "approved G1 of user-signup", "call task_next for user-signup", "approved G1")
	journal, _ := os.ReadFile(state.Layout{Root: dir}.JournalFile(f))
	for _, action := range []string{"group.revise", "group.approve"} {
		if !journalHas(string(journal), action, "prompt") {
			t.Errorf("%s must be journaled via prompt:\n%s", action, journal)
		}
	}
}

// journalHas reports whether a journal line records action with via.
func journalHas(journal, action, via string) bool {
	for _, line := range strings.Split(journal, "\n") {
		if strings.Contains(line, `"action":"`+action) && strings.Contains(line, `"via":"`+via+`"`) {
			return true
		}
	}
	return false
}

func TestPromptHookMergeFixAndDrop(t *testing.T) {
	dir, _, git := validatedProject(t)
	f := sddtest.Feature
	_, r := typePrompt(t, dir, "/sdd merge")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Merged\n→ Next: nothing: sdd/user-signup was merged") {
		t.Fatalf("merge: %+v", r)
	}
	contains(t, git("log", "-1", "--format=%s", "main"), "sdd(user-signup)")

	mustRun(t, dir, ExitOK, "fix", "new", f, "AC-002", "--title", "Emails differing in case are accepted")
	record := filepath.Join(dir, "specs", f, "fixes", "F1.md")
	content, _ := os.ReadFile(record)
	filled := strings.Replace(string(content), "<!-- What the code does instead: the input, the result, how to reproduce it. -->", "Ada@example.com signs up after ada@example.com.", 1)
	filled = strings.Replace(filled, "<!-- The test that will reference the criterion (covers: AC-002) and what it checks; it must fail before the fix. -->", "TestSignup_RejectsDuplicateEmailAnyCase.", 1)
	os.WriteFile(record, []byte(filled), 0o644)

	_, r = typePrompt(t, dir, "/sdd approve F1")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Approved fix F1 · user-signup") || !strings.Contains(r.Reason, "approved fix F1") {
		t.Fatalf("approve fix: %+v", r)
	}
	_, r = typePrompt(t, dir, "/sdd drop A1")
	if r.Decision != "block" || !strings.Contains(r.Reason, "no feature has amendment A1 in progress") {
		t.Errorf("drop A1: %+v", r)
	}
	_, r = typePrompt(t, dir, "/sdd drop f1")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Dropped fix F1 · user-signup") {
		t.Errorf("drop F1: %+v", r)
	}
	journal, _ := os.ReadFile(state.Layout{Root: dir}.JournalFile(f))
	for _, action := range []string{"fix.approve", "change.drop"} {
		if !journalHas(string(journal), action, "prompt") {
			t.Errorf("%s must be journaled via prompt", action)
		}
	}
}

func TestSessionStartReply(t *testing.T) {
	tests := []struct{ plugin, binary, want string }{
		{"0.7.0", "v0.7.3", ""},
		{"0.7.0", "dev", ""},
		{"0.7.0", "v0.6.0-12-gabc1234", ""},
		{"0.7.0", "v0.6.2", "update the binary"},
		{"0.7.0", "v0.10.0", "update the plugin"},
		{"0.10.0", "v0.9.1", "update the binary"},
	}
	for _, tt := range tests {
		got := string(sessionStartReply(tt.plugin, tt.binary))
		if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("sessionStartReply(%s, %s) = %q, want %q", tt.plugin, tt.binary, got, tt.want)
		}
	}
}

// TestRouterSkillNamesEveryAction keeps the plugin's /sdd skill in step with
// the hook's human actions.
func TestRouterSkillNamesEveryAction(t *testing.T) {
	b, err := os.ReadFile("../../plugin/skills/sdd/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range promptActions {
		contains(t, string(b), "`"+a+"`")
	}
}

func TestLeadPutsNextFirst(t *testing.T) {
	cases := []struct{ body, want string }{
		{"approved x\nphase: y\n\nNext: do z", "✔ A\n→ Next: do z\n\napproved x\nphase: y"},
		{"Next: do z", "✔ A\n→ Next: do z"},
		{"no next here", "✔ A\n\nno next here"},
		{"", "✔ A"},
	}
	for _, c := range cases {
		if got := lead("✔ A", c.body); got != c.want {
			t.Errorf("lead(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

// TestPromptFromARemovedWorktree: the session's directory can be a worktree
// that an earlier action removed; the hook then works from its parent.
func TestPromptFromARemovedWorktree(t *testing.T) {
	dir, _ := quickProject(t)
	mustRun(t, dir, ExitOK, "quick", "new", "Gone")
	gone := filepath.Join(dir, ".sdd", "worktrees", "quick-Q1", "internal")
	_, r := typePromptAs(t, gone, "/sdd drop Q1", nil)
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Dropped quick change Q1") {
		t.Fatalf("drop: %+v", r)
	}
	_, r = typePromptAs(t, gone, "/sdd drop Q1", nil)
	if !strings.HasPrefix(r.Reason, "✘") || strings.Contains(r.Reason, "git config") {
		t.Fatalf("second drop: %+v", r)
	}
}

// TestPromptCommandIsTheFirstLine: lines after a human action are a comment,
// never arguments; revise keeps them as feedback.
func TestPromptCommandIsTheFirstLine(t *testing.T) {
	dir, _ := quickProject(t)
	mustRun(t, dir, ExitOK, "quick", "new", "Comment")
	_, r := typePrompt(t, dir, "/sdd drop Q1\nQ2 too, and --force")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Dropped quick change Q1") || !strings.Contains(r.Reason, "only the first line is the command") {
		t.Fatalf("drop: %+v", r)
	}
}

func TestPromptHookApprovesDecisions(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, ExitOK, "init")
	mustRun(t, dir, ExitOK, "decision", "new", "adr", "Use SQLite")
	path := filepath.Join(dir, "specs", "decisions", "ADR-001-use-sqlite.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	filled := strings.NewReplacer("## Context\n", "## Context\n\nOne user.\n", "## Decision\n", "## Decision\n\nSQLite.\n",
		"## Consequences\n", "## Consequences\n\nOne file.\n").Replace(string(b))
	if err := os.WriteFile(path, []byte(filled), 0o644); err != nil {
		t.Fatal(err)
	}
	_, r := typePrompt(t, dir, "/sdd approve adr-002")
	if r.Decision != "block" || !strings.Contains(r.Reason, "adr-002 is not waiting for your approval") {
		t.Errorf("unknown ADR: %+v", r)
	}
	// Another approval waits too: /sdd approve alone asks which one.
	mustRun(t, dir, ExitOK, "spec", "new", sddtest.Feature)
	writeSpec(t, dir, "functional.md", sddtest.Functional)
	_, r = typePrompt(t, dir, "/sdd approve")
	if r.Decision != "block" || !strings.Contains(r.Reason, "several things are waiting for your approval (ADR-001; functional spec · user-signup)") {
		t.Errorf("several waiting: %+v", r)
	}
	_, r = typePrompt(t, dir, "/sdd approve adr-001")
	if r.Decision != "block" || !strings.HasPrefix(r.Reason, "✔ Approved ADR-001\n→ Next: technical specs can rely on it: `- ADR-001: Use SQLite`") ||
		!strings.Contains(r.Reason, "accepted ADR-001") {
		t.Errorf("approve ADR: %+v", r)
	}
	journal, _ := os.ReadFile(filepath.Join(dir, ".sdd", "decisions", "journal.jsonl"))
	contains(t, string(journal), `"action":"decision.approve"`, `"via":"prompt"`)
}
