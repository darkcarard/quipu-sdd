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
		"created specs/user-signup/fixes/F1.md: fix F1 of user-signup, anchored to AC-002", "`/sdd approve F1`")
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
	contains(t, mustRun(t, dir, ExitOK, "fix", "approve", f, "F1"), "approved fix F1", "the specs do not change", "`/sdd implement user-signup`")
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

// TestAmendmentLane follows an amendment of a merged feature from `sdd amend`
// to `sdd merge`: the spec delta (an added and a retired criterion), the
// approvals that show and check it, the amendment's plan section, its own
// worktree and branch, validation and the merge, after which its groups are
// the feature's.
func TestAmendmentLane(t *testing.T) {
	dir, _, git := validatedProject(t)
	f := sddtest.Feature
	contains(t, mustRun(t, dir, ExitError, "amend", f, "--title", "Too early"), "only a merged feature can take a fix or an amendment")
	mustRun(t, dir, ExitOK, "merge", f)

	contains(t, mustRun(t, dir, ExitOK, "amend", f, "--title", "Timely confirmation"),
		"opened amendment A1 of user-signup", "## Amendment A1", "then the user approves, in order: `/sdd approve plan user-signup`")
	contains(t, mustRun(t, dir, ExitError, "amend", f, "--title", "Another"), "already has a change in progress")
	contains(t, mustRun(t, dir, ExitError, "fix", "new", f, "AC-001", "--title", "x"), "already has a change in progress", "amendment A1")
	contains(t, mustRun(t, dir, ExitOK, "status", f), "validated · amendment A1 drafting", "A1  amendment  drafting  Timely confirmation")

	// The delta: AC-003 retired, AC-004 added. Deleting an ID is still refused.
	spec := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, "specs", f, name))
		return string(b)
	}
	functional := spec("functional.md")
	writeSpec(t, dir, "functional.md", strings.Replace(functional, "- **AC-003:** Given a new account, when it is created, then a confirmation email is sent.", "", 1))
	contains(t, mustRun(t, dir, ExitError, "spec", "approve", f, "--functional"), "AC-003")
	writeSpec(t, dir, "functional.md", strings.Replace(functional,
		"- **AC-003:** Given a new account, when it is created, then a confirmation email is sent.",
		"- ~~AC-003~~ (removed)\n- **AC-004:** Given a new account, when it is created, then a confirmation email is sent within one minute.", 1))
	contains(t, mustRun(t, dir, ExitOK, "spec", "approve", f, "--functional"),
		"amendment A1 adds AC-004 and retires AC-003: what user-signup requires changes", "none if the code already does it", "`/sdd drop A1 user-signup`")
	contains(t, git("log", "-1", "--format=%s", "main"), "sdd(user-signup): approve the functional spec (amendment A1)")
	writeSpec(t, dir, "technical.md", strings.Replace(spec("technical.md"), "| AC-003 | integration | internal/mail |", "| AC-004 | integration | internal/mail |", 1))
	contains(t, mustRun(t, dir, ExitOK, "spec", "approve", f, "--technical"), "part of amendment A1")

	// The plan: earlier groups may only drop the retired ID; the new groups go under the section.
	plan := spec("plan.md")
	plan = strings.Replace(plan, "- covers: [FR-002, AC-003]", "- covers: [FR-002]", 1)
	writeSpec(t, dir, "plan.md", plan)
	contains(t, mustRun(t, dir, ExitError, "plan", "approve", f), "amendment A1 has no groups: approving the plan closes it as spec-only", "AC-004 is added by amendment A1 but none of its tasks covers it")
	plan = strings.Replace(plan, "- motivation: <!-- why the behavior changes, and why it is not a fix or a new feature -->",
		"- motivation: users abandon signup when the mail is late.", 1) + `
## G4: Timely confirmation
- layer: integration
- depends_on: [G3]
- goal: Send the confirmation within a minute.

### T4.1: Send at once
- covers: [FR-002, AC-004]
- retires: [AC-003]
- files: [internal/mail/mail.go, internal/mail/mail_test.go]
- done_when: the mail goes out synchronously
- verify: TestConfirmQuickly
`
	writeSpec(t, dir, "plan.md", strings.Replace(plan, "- covers: [FR-001, AC-001]", "- covers: [FR-001]", 1))
	contains(t, mustRun(t, dir, ExitError, "plan", "approve", f), "the groups approved before amendment A1 changed")
	writeSpec(t, dir, "plan.md", plan)
	contains(t, mustRun(t, dir, ExitOK, "plan", "approve", f), "amendment A1 is approved", "`/sdd implement user-signup`")

	// Its own worktree and branch, with only its groups.
	mustRun(t, dir, ExitOK, "implement", f)
	awt := filepath.Join(dir, ".sdd", "worktrees", f+"-A1")
	contains(t, mustRun(t, dir, ExitOK, "task", "next", f), "Task T4.1: Send at once", "AC-004")
	os.WriteFile(filepath.Join(awt, "internal/mail/mail.go"), []byte("package mail\n\n// sends at once\n"), 0o644)
	os.WriteFile(filepath.Join(awt, "internal/mail/mail_test.go"), []byte("package mail\n// covers: AC-004\n"), 0o644)
	mustRun(t, dir, ExitOK, "task", "done", f)
	contains(t, mustRun(t, dir, ExitOK, "group", "verify", f), "G4 verified and committed", "feat(user-signup): G4 Timely confirmation")
	contains(t, git("-C", awt, "log", "-1", "--format=%B"), "SDD-Group: G4", "SDD-Tasks: T4.1", "SDD-Amendment: A1")
	contains(t, mustRun(t, dir, ExitOK, "approve", "G4"), "approved G4")
	contains(t, mustRun(t, dir, ExitOK, "validate", f), "validation PASSED")
	contains(t, mustRun(t, dir, ExitOK, "merge"), "merged sdd/user-signup-A1 into main")

	// The feature now has four groups, and every check passes on the project.
	out := mustRun(t, dir, ExitOK, "status", f)
	contains(t, out, "G4   approved", "A1  amendment  merged")
	mustRun(t, dir, ExitOK, "sync", "check", f)
	contains(t, mustRun(t, dir, ExitOK, "trace", "user-signup/AC-004"), "G4 Timely confirmation", "internal/mail/mail_test.go")
	contains(t, mustRun(t, dir, ExitOK, "validate", f), "validation PASSED")
}

// TestRewordingAfterMerge covers an edit that changes the text of a merged
// feature's requirements: approving it as an erratum needs --erratum, and the
// alternative is a spec-only amendment, opened over the pending edit, whose
// delta names the changed IDs and which closes with the plan approval.
func TestRewordingAfterMerge(t *testing.T) {
	dir, _, git := validatedProject(t)
	f := sddtest.Feature
	mustRun(t, dir, ExitOK, "merge", f)
	spec := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, "specs", f, name))
		return string(b)
	}
	functional := spec("functional.md")

	// A wording fix of AC-001: refused without --erratum, accepted with it.
	writeSpec(t, dir, "functional.md", strings.Replace(functional, "then an account is created.", "then the account is created.", 1))
	contains(t, mustRun(t, dir, ExitError, "spec", "approve", f, "--functional"),
		"rewords AC-001", "`/sdd approve spec user-signup --erratum`", "sdd amend user-signup")
	contains(t, mustRun(t, dir, ExitOK, "spec", "approve", f, "--functional", "--erratum"),
		"erratum: the phase stays validated", "rewords AC-001 with the same meaning")

	// Narrowing FR-001: the user opens an amendment with the edit already made.
	writeSpec(t, dir, "functional.md", strings.Replace(spec("functional.md"),
		"create an account from an email and a password.", "create an account from a company email and a password.", 1))
	contains(t, mustRun(t, dir, ExitError, "spec", "approve", f, "--functional"), "rewords FR-001")
	contains(t, mustRun(t, dir, ExitOK, "amend", f, "--title", "Company emails only"), "opened amendment A1", "a spec-only amendment")
	// An amendment opened by sdd v0.4 has no base texts: the delta falls back to the approved spec.
	statePath := filepath.Join(dir, ".sdd", "features", f, "state.json")
	st, _ := os.ReadFile(statePath)
	var raw map[string]any
	if err := json.Unmarshal(st, &raw); err != nil {
		t.Fatal(err)
	}
	delete(raw["changes"].([]any)[0].(map[string]any), "base_texts")
	st, _ = json.Marshal(raw)
	os.WriteFile(statePath, st, 0o644)
	contains(t, mustRun(t, dir, ExitOK, "spec", "approve", f, "--functional"),
		"amendment A1 rewords FR-001: it adds and retires no IDs, but the new wording changes what user-signup requires",
		"give A1 no plan groups: approving the plan closes it as spec-only", "If the meaning should stay the same, it is an erratum")
	mustRun(t, dir, ExitOK, "spec", "approve", f, "--technical")
	plan := strings.Replace(spec("plan.md"), "- motivation: <!-- why the behavior changes, and why it is not a fix or a new feature -->",
		"- motivation: the code already rejects other domains; the spec did not say so.", 1)
	writeSpec(t, dir, "plan.md", plan)
	contains(t, mustRun(t, dir, ExitOK, "plan", "approve", f),
		"warning: amendment A1 has no groups", "amendment A1 is approved and closed as spec-only (amendment A1 rewords FR-001)", "nothing to implement")
	contains(t, git("log", "-1", "--format=%s", "main"), "approve the plan (amendment A1)")

	out := mustRun(t, dir, ExitOK, "status", f)
	contains(t, out, "A1  amendment  merged", "Next: nothing: sdd/user-signup was merged into main")
	if strings.Contains(out, "worktrees/user-signup-A1") {
		t.Errorf("a spec-only amendment has no worktree:\n%s", out)
	}
	mustRun(t, dir, ExitOK, "sync", "check", f)
	// The next amendment can be opened.
	contains(t, mustRun(t, dir, ExitOK, "amend", f, "--title", "Next"), "opened amendment A2")
}

// TestErratumBeforeMerge: a wording fix approved with --erratum while the
// feature is on its branch keeps the technical spec and the plan approved and
// the phase where it was; without --erratum the edit reopens drafting.
func TestErratumBeforeMerge(t *testing.T) {
	dir, _, _ := validatedProject(t)
	f := sddtest.Feature
	read := func() string {
		b, _ := os.ReadFile(filepath.Join(state.Layout{Root: dir}.SpecDir(f), "functional.md"))
		return string(b)
	}
	writeSpec(t, dir, "functional.md", strings.Replace(read(), "then an account is created.", "then the account is created.", 1))
	contains(t, mustRun(t, dir, ExitOK, "spec", "approve", f, "--functional", "--erratum"),
		"erratum: the phase stays implemented", "technical.md and plan.md restamped", "/sdd validate user-signup")
	out := mustRun(t, dir, ExitOK, "status", f)
	contains(t, out, "technical.md   approved", "plan.md        approved")

	writeSpec(t, dir, "functional.md", strings.Replace(read(), "- **AC-001:**", "- **AC-004:** Given a user, when they sign up twice, then the second attempt fails.\n- **AC-001:**", 1))
	contains(t, mustRun(t, dir, ExitError, "spec", "approve", f, "--functional", "--erratum"), "an erratum keeps the IDs", "adds AC-004", "approve it without --erratum")
	writeSpec(t, dir, "functional.md", strings.Replace(read(), "- **AC-004:** Given a user, when they sign up twice, then the second attempt fails.\n", "", 1))
	mustRun(t, dir, ExitOK, "validate", f)
	mustRun(t, dir, ExitOK, "merge", f)
}
