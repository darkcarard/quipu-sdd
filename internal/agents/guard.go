package agents

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// HookCommand is the command the agents' PreToolUse hooks run.
const HookCommand = "sdd hook pre-tool-use"

// humanOnly finds a human-only sdd command anywhere in a shell command line,
// so wrappers (bash -c "…", env, xargs, $(…), a path to the binary) do not hide it.
var humanOnly = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])sdd(?:\.exe)?\s+((?:spec|plan|fix)\s+approve|(?:fix|amend)\s+drop|approve|revise|resume|clean|merge)\b`)

// Guard returns why a shell command must not run when an agent issues it, or
// "" when it may. Text a heredoc feeds to a command that only stores it (a
// note written with cat, a commit message) is not checked, unless the command
// line also names a shell or interpreter that could run it.
func Guard(command string) string {
	if data := stripDataHeredocs(command); data != command && !interpreter.MatchString(data) {
		command = data
	}
	m := humanOnly.FindStringSubmatch(command)
	if m == nil {
		return ""
	}
	return fmt.Sprintf("`sdd %s` belongs to the user: do not run it in any form (wrappers included). Ask the user to run it themselves.", strings.Join(strings.Fields(m[1]), " "))
}

// interpreter finds a command that could run text it is given (a shell, eval,
// xargs, a scripting language, a remote shell).
var interpreter = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])(?:bash|sh|zsh|dash|ksh|fish|eval|source|exec|xargs|python[0-9.]*|perl|ruby|node|ssh)(?:$|[^A-Za-z0-9_.-])`)

// heredoc finds a heredoc operator (not a here-string) and its delimiter.
var heredoc = regexp.MustCompile(`(?:^|[^<])<<(-?)[ \t]*(?:'([^'\n]+)'|"([^"\n]+)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)

// dataCommands only store or send what a heredoc feeds them.
var dataCommands = map[string]bool{"cat": true, "tee": true, "git": true, "gh": true}

// stripDataHeredocs removes the bodies of the heredocs that feed a data
// command (cat, tee, git, gh) whose output is not piped on, keeping every other
// heredoc. An unterminated heredoc is kept.
func stripDataHeredocs(command string) string {
	lines := strings.Split(command, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		out = append(out, line)
		for _, m := range heredoc.FindAllStringSubmatchIndex(line, -1) {
			op := m[0]
			if line[op] != '<' {
				op++ // the character before the operator
			}
			delim := ""
			for k := 2; k <= 4; k++ {
				if m[2*k] >= 0 {
					delim = line[m[2*k]:m[2*k+1]]
				}
			}
			dash := m[3] > m[2]
			end := i + 1
			for end < len(lines) {
				l := lines[end]
				if dash {
					l = strings.TrimLeft(l, "\t")
				}
				if l == delim {
					break
				}
				end++
			}
			if end == len(lines) {
				out = append(out, lines[i+1:]...)
				return strings.Join(out, "\n")
			}
			if !dataCommands[owner(line[:op])] || strings.Contains(line[m[1]:], "|") {
				out = append(out, lines[i+1:end]...)
			}
			out = append(out, lines[end])
			i = end
		}
	}
	return strings.Join(out, "\n")
}

// owner returns the name of the command a heredoc operator belongs to, given
// the text before it on its line.
func owner(before string) string {
	if k := strings.LastIndexAny(before, ";&|(`{"); k >= 0 {
		before = before[k+1:]
	}
	for _, w := range strings.Fields(before) {
		if strings.Contains(w, "=") && !strings.HasPrefix(w, "-") {
			continue // a variable assignment
		}
		return path.Base(w)
	}
	return ""
}

// HookReply answers one PreToolUse hook call, given its JSON input. It
// understands the Claude Code and Codex format (tool_name "Bash",
// tool_input.command) and the Antigravity one (toolCall.name "run_command",
// toolCall.args.CommandLine), and replies in the same format. It returns nil
// to let the call through. Hooks run on the agent's tool calls only, never on
// commands the user types, which is what tells the two apart.
func HookReply(input []byte) []byte {
	var in struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
		ToolCall *struct {
			Name string `json:"name"`
			Args struct {
				CommandLine string `json:"CommandLine"`
			} `json:"args"`
		} `json:"toolCall"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var reply map[string]any
	switch {
	case in.ToolCall != nil && in.ToolCall.Name == "run_command":
		if reason := Guard(in.ToolCall.Args.CommandLine); reason != "" {
			reply = map[string]any{"decision": "deny", "reason": reason}
		}
	case in.ToolName == "Bash":
		if reason := Guard(in.ToolInput.Command); reason != "" {
			reply = map[string]any{"hookSpecificOutput": map[string]any{
				"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}}
		}
	}
	if reply == nil {
		return nil
	}
	b, _ := json.Marshal(reply)
	return append(b, '\n')
}
