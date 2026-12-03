package cli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var minorVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)\.\d+$`)

// sessionStartReply answers the plugin's SessionStart hook: nothing when this
// binary's minor version matches the plugin's, otherwise a message for the
// user saying which one to update. Development builds (dev, git describe or
// pseudo-versions) are never reported.
func sessionStartReply(plugin, binary string) []byte {
	p, b := minorVersion.FindStringSubmatch(plugin), minorVersion.FindStringSubmatch(binary)
	if p == nil || b == nil || (p[1] == b[1] && p[2] == b[2]) {
		return nil
	}
	n := func(s string) int { i, _ := strconv.Atoi(s); return i }
	older := n(b[1]) < n(p[1]) || (n(b[1]) == n(p[1]) && n(b[2]) < n(p[2]))
	fix := "update the binary: go install github.com/darkcarard/quipu-sdd/cmd/sdd@latest"
	if !older {
		fix = "update the plugin: claude plugin update quipu@quipu-sdd"
	}
	msg := fmt.Sprintf("Quipu: the plugin is %s but sdd is %s; %s", strings.TrimPrefix(plugin, "v"), strings.TrimPrefix(binary, "v"), fix)
	return jsonLine(map[string]any{"systemMessage": msg})
}
