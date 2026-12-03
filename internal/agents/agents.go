// Package agents holds the integration files that `sdd init --agent <name>`
// installs for a coding agent, and installs them without ever modifying a
// file that already exists.
package agents

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

//go:embed files
var files embed.FS

// Names lists the supported agents.
var Names = []string{"claude", "codex", "antigravity", "generic"}

// DeniedCommands are the human-only commands the agent must not run.
var DeniedCommands = []string{"sdd spec approve", "sdd plan approve", "sdd approve", "sdd revise", "sdd resume", "sdd clean", "sdd merge",
	"sdd fix approve", "sdd fix drop", "sdd amend drop", "sdd quick drop"}

// File is one integration file.
type File struct {
	// Path is relative to the project root, with forward slashes.
	Path    string
	Content []byte
	// satisfied reports whether an existing file already provides what this
	// file would (nil: only identical content does).
	satisfied func(existing []byte) bool
	// Snippet is what to add by hand when the file exists but lacks the integration.
	Snippet string
	// earlier names the sdd version that wrote an existing file, when the
	// file is exactly what that version wrote (so it can be deleted and
	// written anew); "" otherwise.
	earlier func(existing []byte) string
}

// OwnFile is a file the user is expected to edit (sdd.yaml): once it
// exists, whatever it holds is theirs and counts as present.
func OwnFile(path string, content []byte) File {
	return File{Path: path, Content: content, satisfied: func([]byte) bool { return true }}
}

// Files returns the integration files of an agent. workflow is the text of the
// workflow guide, embedded in AGENTS.md.
func Files(agent, workflow string) ([]File, error) {
	switch agent {
	case "claude":
		return claudeFiles()
	case "codex":
		return codexFiles(workflow)
	case "antigravity":
		return antigravityFiles(workflow)
	case "generic":
		return []File{agentsMD(workflow)}, nil
	}
	return nil, fmt.Errorf("unknown agent %q (supported: %s)", agent, strings.Join(Names, ", "))
}

func agentsMD(workflow string) File {
	b, _ := files.ReadFile("files/generic/AGENTS.md")
	content := strings.Replace(string(b), "{{workflow}}", strings.TrimPrefix(strings.TrimSpace(workflow), "# Working with sdd\n\n"), 1)
	return File{Path: "AGENTS.md", Content: []byte(content),
		Snippet: "Add a section that tells agents to run `sdd guide workflow` and follow it."}
}

// skillVars fill the placeholders of the shared skill sources, which only the
// frozen agents use now (Claude Code has the plugin's /sdd): Codex and
// Antigravity read the skill's input from the user's request.
var skillVars = map[string]map[string]string{
	"agents": {
		"{{args}}":     "as given in the user's request (none if they gave none)",
		"{{tell}}":     "sdd commands to run in their terminal (`sdd approve G2`), and this skill to continue (`$sdd-implement` in Codex, `/sdd-implement` in Antigravity)",
		"{{reviewer}}": "If you can hand work to a subagent, give it the steps below with the group (and the feature, if given), so the review runs in its own context; otherwise do them yourself.",
	},
}

// skills renders the shared skills under dir (".agents/skills").
func skills(dir, family string) ([]File, error) {
	var out []File
	err := fs.WalkDir(files, "files/skills", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		content := string(b)
		for k, v := range skillVars[family] {
			content = strings.ReplaceAll(content, k, v)
		}
		out = append(out, File{Path: dir + "/" + strings.TrimPrefix(p, "files/skills/"), Content: []byte(content),
			Snippet: "This file differs from the built-in version; delete it and run `sdd init` with the same --agent again to install the current one."})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

// hookConfig is the PreToolUse hook entry for agents that share Claude Code's
// hooks format (Claude Code, Codex).
var hookConfig = map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": HookCommand}}}

func hasHookCommand(b []byte) bool { return bytes.Contains(b, []byte(HookCommand)) }

// The Claude Code plugin: published by this repository's marketplace
// (.claude-plugin/marketplace.json), its files under plugin/.
const (
	Marketplace   = "quipu-sdd"
	PluginID      = "quipu@" + Marketplace
	PluginInstall = "claude plugin install " + PluginID + " --scope project"
	// MarketplaceAdd registers the marketplace on a machine (once per person).
	MarketplaceAdd = "claude plugin marketplace add darkcarard/quipu-sdd"
	// PluginTools matches the tools of the plugin's sdd MCP server.
	PluginTools = "mcp__plugin_quipu_sdd__*"
)

// claudeFiles is the project's part of the Claude Code integration: the
// settings that declare the marketplace and enable the plugin (skill, hooks,
// MCP server and reviewer come with the plugin), allow its MCP tools and keep
// human-only commands away from the agent. The guard hook stays in the
// project settings, so the gate holds even for someone who has not installed
// the plugin yet.
func claudeFiles() ([]File, error) {
	var deny []string
	for _, c := range DeniedCommands {
		deny = append(deny, "Bash("+c+" *)")
	}
	allow := []string{PluginTools, "Bash(sdd implement *)", "Bash(sdd validate *)"}
	perms := map[string]any{"allow": allow, "deny": deny}
	hooks := map[string]any{"PreToolUse": []any{hookConfig}}
	markets := map[string]any{Marketplace: map[string]any{"source": map[string]any{"source": "github", "repo": "darkcarard/quipu-sdd"}}}
	enabled := map[string]any{PluginID: true}
	settings := map[string]any{"permissions": perms, "hooks": hooks, "extraKnownMarketplaces": markets, "enabledPlugins": enabled}
	return []File{{
		Path: ".claude/settings.json", Content: mustJSON(settings),
		satisfied: func(b []byte) bool {
			var m struct {
				Permissions struct {
					Allow []string `json:"allow"`
					Deny  []string `json:"deny"`
				} `json:"permissions"`
				Markets map[string]json.RawMessage `json:"extraKnownMarketplaces"`
				Enabled map[string]bool            `json:"enabledPlugins"`
			}
			if json.Unmarshal(b, &m) != nil || !hasHookCommand(b) || m.Markets[Marketplace] == nil || !m.Enabled[PluginID] ||
				!slices.Contains(m.Permissions.Allow, PluginTools) {
				return false
			}
			for _, d := range deny {
				if !slices.Contains(m.Permissions.Deny, d) {
					return false
				}
			}
			return true
		},
		earlier: v06Settings,
		Snippet: "Add the Quipu marketplace and plugin:\n  \"extraKnownMarketplaces\": " + indentJSON(markets) +
			",\n  \"enabledPlugins\": " + indentJSON(enabled) +
			"\nthese rules under \"permissions\" (the deny rules keep approvals human-only):\n  \"allow\": " + indentJSON(allow) +
			",\n  \"deny\": " + indentJSON(deny) +
			"\nand this hook under \"hooks\" (it also blocks those commands inside wrappers such as bash -c):\n  \"PreToolUse\": [" + indentJSON(hookConfig) + "]",
	}}, nil
}

func indentJSON(v any) string {
	return strings.ReplaceAll(strings.TrimSpace(string(mustJSON(v))), "\n", "\n  ")
}

// v06DeniedCommands are the commands sdd v0.6 (and earlier) denied in
// .claude/settings.json.
var v06DeniedCommands = []string{"sdd spec approve", "sdd plan approve", "sdd approve", "sdd revise", "sdd resume", "sdd clean", "sdd merge",
	"sdd fix approve", "sdd fix drop", "sdd amend drop"}

// v06Settings returns "sdd v0.6" when a .claude/settings.json holds only
// what sdd v0.6 (or an earlier version) wrote: the sdd MCP tools allowed,
// some of its deny rules, and its guard hook.
func v06Settings(b []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	for k := range m {
		if k != "permissions" && k != "hooks" {
			return ""
		}
	}
	if h, ok := m["hooks"]; ok {
		var got, want any
		if json.Unmarshal(h, &got) != nil || json.Unmarshal(mustJSON(map[string]any{"PreToolUse": []any{hookConfig}}), &want) != nil ||
			string(mustJSON(got)) != string(mustJSON(want)) {
			return ""
		}
	}
	var perms map[string][]string
	if json.Unmarshal(m["permissions"], &perms) != nil {
		return ""
	}
	for k, rules := range perms {
		switch k {
		case "allow":
			if !slices.Equal(rules, []string{"mcp__sdd__*"}) {
				return ""
			}
		case "deny":
			for _, r := range rules {
				c, ok := strings.CutPrefix(r, "Bash(")
				if c, ok = strings.CutSuffix(c, " *)"); !ok || !slices.Contains(v06DeniedCommands, c) {
					return ""
				}
			}
		default:
			return ""
		}
	}
	return "sdd v0.6"
}

// Old is a v0.6 file, or an entry in one, that the Quipu plugin replaces.
type Old struct {
	Path   string // the file, or the directory with a trailing slash
	Action string // what to do: "delete it", or which entry to remove
}

// Obsolete lists what an earlier `sdd init --agent claude` (v0.6) installed
// that the Quipu plugin now provides: the /sdd-* skills, the reviewer
// subagent, the sdd entry of .mcp.json and the setting that enabled it.
// They are reported, never deleted.
func Obsolete(root string) []Old {
	var out []Old
	entries, _ := fs.ReadDir(files, "files/skills")
	for _, e := range entries {
		if p := ".claude/skills/" + e.Name(); exists(filepath.Join(root, p)) {
			out = append(out, Old{p + "/", "delete it"})
		}
	}
	if p := ".claude/agents/sdd-reviewer.md"; exists(filepath.Join(root, p)) {
		out = append(out, Old{p, "delete it"})
	}
	if b, err := os.ReadFile(filepath.Join(root, ".mcp.json")); err == nil && hasServer(b) {
		act := `remove its "sdd" server`
		if onlySdd(b, "mcpServers") {
			act = "delete it (the sdd server is all it has)"
		}
		out = append(out, Old{".mcp.json", act})
	}
	if b, err := os.ReadFile(filepath.Join(root, ".claude/settings.local.json")); err == nil && enablesServer(b) {
		act := `remove "sdd" from its enabledMcpjsonServers`
		if onlySdd(b, "enabledMcpjsonServers") {
			act = "delete it (that setting is all it has)"
		}
		out = append(out, Old{".claude/settings.local.json", act})
	}
	return out
}

// onlySdd reports whether a JSON object has a single key, key, whose value
// (an object or a list) holds only "sdd".
func onlySdd(b []byte, key string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil || len(m) != 1 || m[key] == nil {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(m[key], &obj) == nil {
		return len(obj) == 1 && obj["sdd"] != nil
	}
	var list []string
	return json.Unmarshal(m[key], &list) == nil && slices.Equal(list, []string{"sdd"})
}

// hasServer reports whether an mcpServers JSON file registers the sdd server.
func hasServer(b []byte) bool {
	var m struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	return json.Unmarshal(b, &m) == nil && m.MCPServers["sdd"] != nil
}

// enablesServer reports whether Claude Code settings enable the sdd server of .mcp.json.
func enablesServer(b []byte) bool {
	var m struct {
		Enabled []string `json:"enabledMcpjsonServers"`
	}
	return json.Unmarshal(b, &m) == nil && slices.Contains(m.Enabled, "sdd")
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

const codexConfig = `# sdd (Quipu): the MCP server. Codex loads project config only in trusted projects.
[mcp_servers.sdd]
command = "sdd"
args = ["mcp"]
# The sdd tools never approve anything (approvals are not MCP tools).
default_tools_approval_mode = "auto"
`

const codexRules = `# sdd (Quipu): approvals, reviews and merges belong to the user.
# The hook in .codex/hooks.json also blocks them inside wrappers such as bash -c.
prefix_rule(
    pattern = ["sdd", ["approve", "revise", "resume", "clean", "merge"]],
    decision = "forbidden",
    justification = "sdd approvals, reviews and merges belong to the user: ask them to run it",
    match = ["sdd approve G2", "sdd merge demo"],
    not_match = ["sdd review G2", "sdd status"],
)

prefix_rule(
    pattern = ["sdd", ["spec", "plan", "fix"], "approve"],
    decision = "forbidden",
    justification = "sdd approvals belong to the user: ask them to run it",
    match = ["sdd spec approve demo --functional", "sdd plan approve demo", "sdd fix approve demo F1"],
)

prefix_rule(
    pattern = ["sdd", ["fix", "amend", "quick"], "drop"],
    decision = "forbidden",
    justification = "dropping a fix, an amendment or a quick change belongs to the user: ask them to run it",
    match = ["sdd fix drop demo F1", "sdd amend drop demo A1", "sdd quick drop Q1"],
)
`

func codexFiles(workflow string) ([]File, error) {
	out, err := skills(".agents/skills", "agents")
	if err != nil {
		return nil, err
	}
	out = append(out, agentsMD(workflow),
		File{Path: ".codex/config.toml", Content: []byte(codexConfig),
			satisfied: func(b []byte) bool { return bytes.Contains(b, []byte("[mcp_servers.sdd]")) },
			Snippet:   "Add the sdd MCP server:\n" + strings.TrimSpace(codexConfig)},
		File{Path: ".codex/hooks.json", Content: mustJSON(map[string]any{"hooks": map[string]any{"PreToolUse": []any{hookConfig}}}),
			satisfied: hasHookCommand,
			Snippet:   "Add this hook under \"hooks\" (it blocks human-only sdd commands, also inside wrappers):\n  \"PreToolUse\": [" + strings.TrimSpace(string(mustJSON(hookConfig))) + "]"},
		File{Path: ".codex/rules/sdd.rules", Content: []byte(codexRules),
			Snippet: "This file differs from the built-in version; delete it and run `sdd init --agent codex` again to install the current one."},
	)
	return out, nil
}

func antigravityFiles(workflow string) ([]File, error) {
	out, err := skills(".agents/skills", "agents")
	if err != nil {
		return nil, err
	}
	server := map[string]any{"command": "sdd", "args": []string{"mcp"}}
	// Antigravity's hooks.json is keyed by hook name, with the shell tool
	// named run_command; `sdd hook` answers in its format.
	hook := map[string]any{"PreToolUse": []any{map[string]any{"matcher": "run_command",
		"hooks": []any{map[string]any{"type": "command", "command": HookCommand}}}}}
	out = append(out, agentsMD(workflow),
		File{Path: ".agents/mcp_config.json", Content: mustJSON(map[string]any{"mcpServers": map[string]any{"sdd": server}}),
			satisfied: hasServer,
			Snippet:   "Add this server under \"mcpServers\":\n  \"sdd\": " + string(mustJSON(server))},
		File{Path: ".agents/hooks.json", Content: mustJSON(map[string]any{"sdd-guard": hook}),
			satisfied: hasHookCommand,
			Snippet:   "Add this hook (it blocks human-only sdd commands, also inside wrappers):\n  \"sdd-guard\": " + strings.TrimSpace(string(mustJSON(hook)))},
	)
	return out, nil
}

func mustJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// Status of a file after Install.
type Status string

const (
	Created Status = "created" // written now
	Present Status = "present" // already there with the integration
	Kept    Status = "kept"    // exists without the integration: left untouched, see Snippet
	Missing Status = "missing" // check only: would be created
)

// Result reports what happened to one file.
type Result struct {
	File   File
	Status Status
	// Earlier is set on a kept file that an earlier sdd wrote and nobody
	// changed since ("sdd v0.6"): deleting it lets `sdd init` write the new one.
	Earlier string
}

// Install creates the missing files under root. An existing file is never
// modified. With check, nothing is written and missing files are reported.
func Install(root string, list []File, check bool) ([]Result, error) {
	var out []Result
	for _, f := range list {
		path := filepath.Join(root, filepath.FromSlash(f.Path))
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			ok := bytes.Equal(b, f.Content) || (f.satisfied != nil && f.satisfied(b))
			switch {
			case ok:
				out = append(out, Result{File: f, Status: Present})
			case f.earlier != nil:
				out = append(out, Result{File: f, Status: Kept, Earlier: f.earlier(b)})
			default:
				out = append(out, Result{File: f, Status: Kept})
			}
			continue
		case !errors.Is(err, os.ErrNotExist):
			return out, err
		}
		if check {
			out = append(out, Result{File: f, Status: Missing})
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return out, err
		}
		if err := writeNew(path, f.Content); err != nil {
			return out, err
		}
		out = append(out, Result{File: f, Status: Created})
	}
	return out, nil
}

// writeNew creates path; it fails rather than overwrite a file created meanwhile.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
