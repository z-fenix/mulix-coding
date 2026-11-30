package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// The v2 build skill keeps only its main path; v1 and edge paths load on
// demand from references that exist.
func TestBuildSkillKeepsV2MainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-build SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`tdd`", "mulix handoff", "commit_authorized", "references/v1.md", "references/promotion.md"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-build SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-build", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	v1, err := fs.ReadFile(assets.Skills, "skills/mulix-build/references/v1.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(v1), "test-driven-development") {
		t.Error("the v1 build path keeps test-driven-development")
	}
}

// Both executors load the TDD skill the change's workflow names.
func TestExecutorsChooseTDDSkillByWorkflow(t *testing.T) {
	for _, file := range []string{
		"superpowers/skills/executing-plans/SKILL.md",
		"superpowers/skills/subagent-driven-development/implementer-prompt.md",
	} {
		body, err := fs.ReadFile(assets.Superpowers, file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "`tdd` for a mulix workflow v2 change and `test-driven-development` for v1") {
			t.Errorf("%s should choose the TDD skill by workflow", file)
		}
	}
}
