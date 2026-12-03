package mcpserver

import (
	"context"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// upgradeNote is added to tool results once the sdd binary on disk is no
// longer the one this server runs (`go install` replaced it): the agent keeps
// talking to the old version until the MCP server is restarted.
const upgradeNote = "note: sdd was upgraded after this MCP server started, so these results come from the old version. Ask the user to restart the agent session (in Claude Code, reconnecting with `/mcp` may not restart a plugin's server)."

// executable returns the path of the running binary and its file info at
// start, or "" when it cannot be found.
func executable() (string, os.FileInfo) {
	path, err := os.Executable()
	if err != nil {
		return "", nil
	}
	path = strings.TrimSuffix(path, " (deleted)")
	info, err := os.Stat(path)
	if err != nil {
		return "", nil
	}
	return path, info
}

// upgraded reports whether the file at path is no longer the one in start.
func upgraded(path string, start os.FileInfo) bool {
	if path == "" || start == nil {
		return false
	}
	now, err := os.Stat(path)
	return err == nil && !os.SameFile(start, now)
}

// warnUpgrades appends upgradeNote to every tool result after an upgrade.
func warnUpgrades(path string, start os.FileInfo) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if method != "tools/call" || !upgraded(path, start) {
				return res, err
			}
			if r, ok := res.(*mcp.CallToolResult); ok && r != nil {
				r.Content = append(r.Content, &mcp.TextContent{Text: upgradeNote})
			}
			return res, err
		}
	}
}
