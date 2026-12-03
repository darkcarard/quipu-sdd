package app

import (
	"os"
	"strings"
	"testing"
)

// TestRouterTopics: every agent subcommand of the plugin's /sdd skill has its
// steps, and the skill names them all.
func TestRouterTopics(t *testing.T) {
	skill, err := os.ReadFile("../../plugin/skills/sdd/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}
	for sub, base := range RouterTopics {
		if !strings.Contains(string(skill), "`"+sub+"`") {
			t.Errorf("the /sdd skill does not name %s", sub)
		}
		if base != "" {
			continue // needs a project for the guide it leads into
		}
		text, err := a.Guide("sdd-"+sub, "")
		if err != nil || !strings.HasPrefix(text, "# /sdd "+sub+":") {
			t.Errorf("guide sdd-%s: %v\n%s", sub, err, text)
		}
	}
}
