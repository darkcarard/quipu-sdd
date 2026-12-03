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
var humanOnly = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])sdd(?:\.exe)?\s+((?:spec|plan|fix)\s+approve|(?:fix|amend|quick)\s+drop|approve|revise|resume|clean|merge)\b`)

// Guard returns why a shell command must not run when an agent issues it, or
// "" when it may. Text a heredoc feeds to a command that only stores it (a
// note written with cat, a commit message) is not checked, unless the command
// line also names a shell or interpreter that could run it; neither is a
// Python or Node script fed by a heredoc that cannot start processes (one that
// edits a file and only mentions the command in a string). Asking for help
// (`sdd approve --help`) is allowed: it only prints the usage.
func Guard(command string) string {
	if data, rest := stripDataHeredocs(command); data != command && !interpreter.MatchString(rest) {
		command = data
	}
	deny := func(name string) string {
		name = strings.NewReplacer("'", " ", "\"", " ", ",", " ").Replace(name)
		return fmt.Sprintf("`sdd %s` belongs to the user: do not run it in any form (wrappers included). Ask the user to run it themselves.", strings.Join(strings.Fields(name), " "))
	}
	for _, m := range humanOnly.FindAllStringSubmatchIndex(command, -1) {
		if helpArg.MatchString(command[m[1]:]) {
			continue
		}
		return deny(command[m[2]:m[3]])
	}
	if m := humanOnlyArgv.FindStringSubmatch(command); m != nil {
		return deny(m[1])
	}
	return ""
}

// humanOnlyArgv finds a human-only command written as an argument list, as a
// script passes it to a process call: ['sdd', 'approve', …].
var humanOnlyArgv = regexp.MustCompile(`["'](?:[^"'\s]*/)?sdd(?:\.exe)?["']\s*,\s*["']((?:spec|plan|fix)["']\s*,\s*["']approve|(?:fix|amend|quick)["']\s*,\s*["']drop|approve|revise|resume|clean|merge)["']`)

// helpArg matches the text after a human-only command whose first argument
// asks for its usage.
var helpArg = regexp.MustCompile(`^\s+(?:-h|--help|-help|help)(?:$|[\s;&|)])`)

// scriptOwners are interpreters whose heredoc scripts are checked for a way
// to start processes, rather than always treated as runnable.
var scriptOwners = map[string]bool{"python": true, "python3": true, "node": true}

// spawns finds a Python or Node construct that can run another program (or
// load code that could): a script without one only computes and edits files.
var spawns = regexp.MustCompile(`subprocess|\bos\s*\.\s*(?:system|popen|exec\w*|spawn\w*|posix_spawn\w*|fork\w*)|\bpty\b|__import__|importlib|\beval\s*\(|\bexec\s*\(|\bcompile\s*\(|getattr\s*\(|child_process|process\s*\.\s*binding|\bFunction\s*\(|\bimport\s*\(|\brequire\s*\(\s*[^'"\s]|ctypes|multiprocessing|asyncio\s*\.\s*create_subprocess`)

// interpreter finds a command that could run text it is given (a shell, eval,
// xargs, a scripting language, a remote shell).
var interpreter = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])(?:bash|sh|zsh|dash|ksh|fish|eval|source|exec|xargs|python[0-9.]*|perl|ruby|node|ssh)(?:$|[^A-Za-z0-9_.-])`)

// heredoc finds a heredoc operator (not a here-string) and its delimiter.
var heredoc = regexp.MustCompile(`(?:^|[^<])<<(-?)[ \t]*(?:'([^'\n]+)'|"([^"\n]+)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)

// dataCommands only store or send what a heredoc feeds them.
var dataCommands = map[string]bool{"cat": true, "tee": true, "git": true, "gh": true}

// stripDataHeredocs removes the bodies of the heredocs that feed a data
// command (cat, tee, git, gh), or a Python or Node script that cannot start
// processes, when their output is not piped on; every other heredoc is kept.
// An unterminated heredoc is kept. rest is the result without the lines that
// start those scripts, for the interpreter check.
func stripDataHeredocs(command string) (stripped, rest string) {
	lines := strings.Split(command, "\n")
	var out, others []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		out = append(out, line)
		script := false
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
				others = append(others, lines[i:]...)
				return strings.Join(out, "\n"), strings.Join(others, "\n")
			}
			body := lines[i+1 : end]
			who, piped := owner(line[:op]), strings.Contains(line[m[1]:], "|")
			safeScript := scriptOwners[who] && !piped && !spawns.MatchString(strings.Join(body, "\n"))
			if safeScript {
				script = true
			} else if !dataCommands[who] || piped {
				out = append(out, body...)
				others = append(others, body...)
			}
			out = append(out, lines[end])
			i = end
		}
		if !script {
			others = append(others, line)
		}
	}
	return strings.Join(out, "\n"), strings.Join(others, "\n")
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
