package decision

import (
	"strings"
	"testing"

	"github.com/darkcarard/quipu-sdd/internal/diag"
)

func errorsOf(ds diag.List) []string {
	var out []string
	for _, d := range ds {
		if d.Severity == diag.Error {
			out = append(out, d.String())
		}
	}
	return out
}

func TestParseProblems(t *testing.T) {
	tests := []struct {
		name, file, content, want string
	}{
		{"bad name", "ADR-1.md", "---\nid: ADR-1\n---\n", "file name must be"},
		{"id mismatch", "ADR-001-x.md", "---\nid: ADR-002\ntitle: X\nstatus: proposed\n---\n## Context\n## Decision\n## Consequences\n", "file name says ADR-001"},
		{"bad status", "ADR-001-x.md", "---\nid: ADR-001\ntitle: X\nstatus: done\n---\n## Context\n## Decision\n## Consequences\n", `status "done"`},
		{"missing section", "ADR-001-x.md", "---\nid: ADR-001\ntitle: X\nstatus: proposed\n---\n## Context\n## Decision\n", "missing section ## Consequences"},
		{"no frontmatter", "DAR-001-x.md", "# x\n", "missing frontmatter"},
		{"bad supersedes", "ADR-001-x.md", "---\nid: ADR-001\ntitle: X\nstatus: proposed\nsupersedes: FR-001\n---\n## Context\n## Decision\n## Consequences\n", "not an ADR-### ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Parse(RelDir+"/"+tt.file, []byte(tt.content))
			if got := strings.Join(errorsOf(r.Diags), "\n"); !strings.Contains(got, tt.want) {
				t.Errorf("errors %q do not mention %q", got, tt.want)
			}
		})
	}
}
