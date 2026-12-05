package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// The build skill keeps only its main path; edge paths load on demand from
// references that exist.
func TestBuildSkillKeepsMainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-build SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`tdd`", "mulix handoff", "commit_authorized", "references/promotion.md", "references/parallel.md"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-build SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-build", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	if strings.Contains(string(body), "references/v1.md") || strings.Contains(string(body), "workflow: v1") {
		t.Error("the build skill no longer routes to the retired v1 flow")
	}
}

// Both executors load Matt Pocock's tdd; superpowers' test-driven-development
// is no longer vendored.
func TestExecutorsLoadTDD(t *testing.T) {
	for _, file := range []string{
		"superpowers/skills/executing-plans/SKILL.md",
		"superpowers/skills/subagent-driven-development/implementer-prompt.md",
	} {
		body, err := fs.ReadFile(assets.Superpowers, file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "`tdd`") || strings.Contains(string(body), "test-driven-development") {
			t.Errorf("%s should load tdd only", file)
		}
	}
}

// The executors leave the whole-change review to verify and integration to
// archive: they report their rulings and hand back to mulix-build.
func TestExecutorsDeferFinalReviewToVerify(t *testing.T) {
	for _, file := range []string{
		"superpowers/skills/executing-plans/SKILL.md",
		"superpowers/skills/subagent-driven-development/references/final-review.md",
	} {
		body, err := fs.ReadFile(assets.Superpowers, file)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Under mulix, skip the final whole-branch review", "`Final review: deferred to mulix verify`", "Rulings I made", "Return to the mulix-build phase skill"} {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s should contain %q", file, want)
			}
		}
		for _, stale := range []string{"code-reviewer.md", "Use finishing-a-development-branch", "Workflow v1"} {
			if strings.Contains(string(body), stale) {
				t.Errorf("%s still runs the retired executor review or finish: %q", file, stale)
			}
		}
	}
	sdd, err := fs.ReadFile(assets.Superpowers, "superpowers/skills/subagent-driven-development/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sdd), "defers the whole-change review to `mulix verify`") || strings.Contains(string(sdd), "Use finishing-a-development-branch") {
		t.Error("subagent-driven-development should defer its final review and hand back to mulix-build")
	}
	build, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(build), "Finish the executor's review") || !strings.Contains(string(build), "one two-axis review in verify") {
		t.Error("the v2 build path leaves the whole-change review to verify")
	}
}

// The verify skill keeps only its main path and records both axes.
func TestVerifySkillKeepsMainPathShort(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-verify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(body), "\n"); lines > 80 {
		t.Errorf("mulix-verify SKILL.md has %d lines, want at most 80", lines)
	}
	for _, want := range []string{"`two-axis-review`", "standards: approved", "spec: approved", "uncommitted and untracked"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-verify SKILL.md should mention %s", want)
		}
	}
	// two-axis-review reviews uncommitted and untracked changes itself (#62),
	// so v2 needs neither a worktree package nor a commit-only range.
	if strings.Contains(string(body), "review-package") || strings.Contains(string(body), "...HEAD") {
		t.Error("v2 verify should hand the whole candidate to two-axis-review")
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-verify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}
