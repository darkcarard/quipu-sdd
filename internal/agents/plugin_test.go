package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The Claude Code plugin lives in the repository (plugin/, published by
// .claude-plugin/marketplace.json); these tests keep it in step with the code.
const repo = "../.."

func readJSON(t *testing.T, rel string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, rel))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
}

func TestPluginManifests(t *testing.T) {
	var market struct {
		Name    string
		Plugins []struct{ Name, Source string }
	}
	readJSON(t, ".claude-plugin/marketplace.json", &market)
	if market.Name != Marketplace || len(market.Plugins) != 1 || PluginID != market.Plugins[0].Name+"@"+market.Name {
		t.Fatalf("marketplace %+v does not publish %s", market, PluginID)
	}
	root := filepath.Join(repo, market.Plugins[0].Source)
	var plugin struct{ Name, Version string }
	readJSON(t, filepath.Join(market.Plugins[0].Source, ".claude-plugin/plugin.json"), &plugin)
	if plugin.Name != "quipu" || plugin.Version == "" {
		t.Fatalf("plugin.json = %+v", plugin)
	}

	var hooks struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string }
		}
	}
	readJSON(t, filepath.Join(market.Plugins[0].Source, "hooks/hooks.json"), &hooks)
	command := func(event string) string {
		if len(hooks.Hooks[event]) != 1 || len(hooks.Hooks[event][0].Hooks) != 1 {
			t.Fatalf("hooks.json: want one %s hook: %+v", event, hooks.Hooks[event])
		}
		return hooks.Hooks[event][0].Hooks[0].Command
	}
	if c := command("UserPromptSubmit"); c != "sdd hook user-prompt-submit" {
		t.Errorf("UserPromptSubmit runs %q", c)
	}
	if c := command("SessionStart"); !strings.HasPrefix(c, "sdd hook session-start "+plugin.Version+" ") {
		t.Errorf("SessionStart must pass the plugin version %s: %q", plugin.Version, c)
	}
	if _, ok := hooks.Hooks["PreToolUse"]; ok {
		t.Error("the PreToolUse guard belongs in the project settings (it must hold without the plugin)")
	}

	var mcp struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
		} `json:"mcpServers"`
	}
	readJSON(t, filepath.Join(market.Plugins[0].Source, ".mcp.json"), &mcp)
	if s := mcp.MCPServers["sdd"]; s.Command != "sdd" || strings.Join(s.Args, " ") != "mcp" {
		t.Errorf(".mcp.json = %+v", mcp)
	}
	// Plugin MCP tools are named mcp__plugin_<plugin>_<server>__<tool>.
	if want := "mcp__plugin_" + plugin.Name + "_sdd__*"; PluginTools != want {
		t.Errorf("PluginTools = %s, want %s", PluginTools, want)
	}
	reviewer, err := os.ReadFile(filepath.Join(root, "agents", "sdd-reviewer.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reviewer), strings.TrimSuffix(PluginTools, "*")+"review_context") {
		t.Errorf("sdd-reviewer must be allowed the plugin's review_context tool")
	}
}

func TestV06Settings(t *testing.T) {
	hook := `"hooks":{"PreToolUse":[{"hooks":[{"command":"sdd hook pre-tool-use","type":"command"}],"matcher":"Bash"}]}`
	cases := []struct {
		name, json string
		want       bool
	}{
		{"as written", `{` + hook + `,"permissions":{"allow":["mcp__sdd__*"],"deny":["Bash(sdd approve *)","Bash(sdd amend drop *)"]}}`, true},
		{"before the hook", `{"permissions":{"allow":["mcp__sdd__*"],"deny":["Bash(sdd approve *)"]}}`, true},
		{"a rule of the user's", `{"permissions":{"allow":["mcp__sdd__*","Bash(go test *)"]}}`, false},
		{"another setting", `{"model":"opus","permissions":{"allow":["mcp__sdd__*"]}}`, false},
		{"another hook", `{"hooks":{"PreToolUse":[{"hooks":[{"command":"lint","type":"command"}],"matcher":"Bash"}]}}`, false},
		{"not json", `{`, false},
	}
	for _, c := range cases {
		if got := v06Settings([]byte(c.json)) != ""; got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestObsoleteSaysWhatToRemove(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)
	os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte(`{"mcpServers":{"sdd":{"command":"sdd"},"db":{"command":"db"}}}`), 0o644)
	os.WriteFile(filepath.Join(dir, ".claude/settings.local.json"), []byte(`{"enabledMcpjsonServers":["sdd","db"]}`), 0o644)
	got := Obsolete(dir)
	want := []Old{{".mcp.json", `remove its "sdd" server`}, {".claude/settings.local.json", `remove "sdd" from its enabledMcpjsonServers`}}
	if !slices.Equal(got, want) {
		t.Errorf("Obsolete = %v, want %v", got, want)
	}
}
