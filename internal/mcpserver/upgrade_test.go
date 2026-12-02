package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWarnUpgrades(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "sdd")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	start, _ := os.Stat(bin)
	h := warnUpgrades(bin, start)(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	call := func() string {
		res, _ := h(context.Background(), "tools/call", nil)
		var sb strings.Builder
		for _, c := range res.(*mcp.CallToolResult).Content {
			sb.WriteString(c.(*mcp.TextContent).Text)
		}
		return sb.String()
	}
	if out := call(); strings.Contains(out, "upgraded") {
		t.Fatalf("note before an upgrade: %q", out)
	}
	// go install writes a new file and renames it over the old one.
	tmp := bin + ".new"
	if err := os.WriteFile(tmp, []byte("v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, bin); err != nil {
		t.Fatal(err)
	}
	if out := call(); !strings.Contains(out, "sdd was upgraded after this MCP server started") {
		t.Fatalf("no note after an upgrade: %q", out)
	}
}
