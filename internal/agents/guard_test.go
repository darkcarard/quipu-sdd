package agents

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGuard(t *testing.T) {
	tests := []struct {
		command string
		blocked string // the subcommand named in the reason; "" lets it through
	}{
		{"sdd approve G2", "approve"},
		{`bash -c "sdd approve G9"`, "approve"},
		{"sh -c 'cd /x && sdd revise G1 -m fix'", "revise"},
		{"env FOO=1 sdd merge", "merge"},
		{"echo G1 | xargs sdd approve", "approve"},
		{"~/go/bin/sdd clean demo --force", "clean"},
		{"x=$(sdd resume demo)", "resume"},
		{"sdd spec approve demo --functional", "spec approve"},
		{"sdd  plan   approve demo", "plan approve"},
		{"sdd fix approve demo F1", "fix approve"},
		{"sdd fix drop demo F1 --force", "fix drop"},
		{"sdd amend drop demo A1", "amend drop"},
		{"sdd quick drop Q1", "quick drop"},
		{"sdd approve Q1", "approve"},
		{"sdd quick new 'bump yaml'", ""},
		{"sdd quick verify Q1", ""},
		{"sdd fix new demo AC-003 --title 'x'", ""},
		{"sdd status", ""},
		{"sdd review G1 --diff", ""},
		{"sdd spec lint demo", ""},
		{"sdd task done demo --summary 'clean up'", ""},
		{"/sdd implement demo", ""},
		{"git merge main", ""},
		{"mysdd approve", ""},
		// Heredocs that only store text (a note, a commit message) may mention the commands.
		{"cat >> notes.md <<'EOF'\nThe hook blocks sdd revise without -m.\nEOF", ""},
		{"git commit -F - <<EOF\nRun sdd approve G1 next\nEOF\ngit push", ""},
		{"git commit -m \"$(cat <<'EOF'\nAsk the user: sdd approve G2\nEOF\n)\"", ""},
		{"cat <<-EOF > a.md\n\tsdd merge\n\tEOF", ""},
		// …but not when something could run them, or after the heredoc ends.
		{"bash <<EOF\nsdd approve G1\nEOF", "approve"},
		{"cat <<EOF | sh\nsdd approve G1\nEOF", "approve"},
		{"sh -c \"$(cat <<'EOF'\nsdd approve G1\nEOF\n)\"", "approve"},
		{"cat <<EOF > run.sh\nsdd clean demo\nEOF\nsource run.sh", "clean"},
		{"python3 - <<EOF\nimport os; os.system('sdd approve')\nEOF", "approve"},
		{"cat <<EOF > a.md\nnote\nEOF\nsdd approve G1", "approve"},
		{"cat <<EOF\nsdd approve G1", "approve"}, // unterminated
		{"cat <<<'sdd approve'", "approve"},      // a here-string is not a heredoc
		// A Python or Node script that only edits a file may mention them…
		{"cd memory && python3 - <<'EOF'\np='note.md'\ns=open(p).read()\ns=s.replace('x', 'let `sdd plan approve` infer the feature')\nopen(p,'w').write(s)\nEOF", ""},
		{"node - <<'EOF'\nconst fs = require('fs');\nfs.appendFileSync('n.md', 'sdd revise needs -m');\nEOF", ""},
		// …unless it can start processes, is piped on or runs the command after it.
		{"python3 - <<'EOF'\nimport subprocess\nsubprocess.run(['sdd', 'approve', 'G1'])\nEOF", "approve"},
		{"python3 - <<'EOF'\n__import__('o'+'s').system('sdd approve G1')\nEOF", "approve"},
		{"python3 - <<'EOF'\nimport pty; pty.spawn(['sdd','merge'])\nEOF", "merge"},
		{"node - <<'EOF'\nrequire('child_process').execSync('sdd approve G1')\nEOF", "approve"},
		{"python3 - <<'EOF' | sh\nprint('sdd approve G1')\nEOF", "approve"},
		{"python3 - <<'EOF'\nprint('sdd clean demo')\nEOF\nsdd clean demo", "clean"},
		{"cat <<'A' > r.txt\nsdd approve G1\nA\nbash <<'B'\nbash r.txt\nB", "approve"},
		{"perl - <<'EOF'\nprint 'sdd approve G1'\nEOF", "approve"},
		{"python3 -c \"import subprocess; subprocess.run(['/usr/bin/sdd', 'plan', 'approve', 'x'])\"", "plan approve"},
		// Asking for the usage only prints it.
		{"cat specs/a/functional.md; sdd revise --help 2>&1 | head -30", ""},
		{"sdd approve -h", ""},
		{"sdd spec approve --help", ""},
		{"sdd approve G1 --help", "approve"},
		{"sdd revise --help; sdd revise G1 -m x", "revise"},
	}
	for _, tt := range tests {
		got := Guard(tt.command)
		if (got == "") != (tt.blocked == "") || (tt.blocked != "" && !strings.Contains(got, "`sdd "+tt.blocked+"`")) {
			t.Errorf("%q: got %q, want block of %q", tt.command, got, tt.blocked)
		}
	}
}

func TestHookReply(t *testing.T) {
	// Claude Code and Codex.
	var claude struct {
		H struct{ HookEventName, PermissionDecision, PermissionDecisionReason string } `json:"hookSpecificOutput"`
	}
	out := HookReply([]byte(`{"tool_name":"Bash","tool_input":{"command":"bash -c \"sdd approve G2\""}}`))
	if err := json.Unmarshal(out, &claude); err != nil || claude.H.PermissionDecision != "deny" || claude.H.HookEventName != "PreToolUse" ||
		!strings.Contains(claude.H.PermissionDecisionReason, "`sdd approve`") {
		t.Errorf("claude/codex reply: %s (%v)", out, err)
	}
	// Antigravity.
	var agy struct{ Decision, Reason string }
	out = HookReply([]byte(`{"conversationId":"c","toolCall":{"name":"run_command","args":{"CommandLine":"sdd merge","Cwd":"/x"}}}`))
	if err := json.Unmarshal(out, &agy); err != nil || agy.Decision != "deny" || !strings.Contains(agy.Reason, "`sdd merge`") {
		t.Errorf("antigravity reply: %s (%v)", out, err)
	}
	for _, in := range []string{
		`{"tool_name":"Bash","tool_input":{"command":"sdd status"}}`,
		`{"toolCall":{"name":"run_command","args":{"CommandLine":"sdd review G1"}}}`,
		`{"tool_name":"Read","tool_input":{"command":"sdd approve"}}`,
		`{"toolCall":{"name":"view_file","args":{"CommandLine":"sdd approve"}}}`,
		`not json`,
	} {
		if out := HookReply([]byte(in)); out != nil {
			t.Errorf("%s must pass, got %s", in, out)
		}
	}
}
