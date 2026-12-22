package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// Edge paths of build load on demand from references that exist.
func TestBuildSkillLinksItsEdgePaths(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-build/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"tdd"`, "mulix handoff", "The delivery confirmation covers this change's commits and worktrees", "references/promotion.md", "references/review-fix.md"} {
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

// What an implementer writes lies where the hook lets it, and its brief names
// the files its worktree lacks.
func TestBuildSkillPlacesWhatImplementersWrite(t *testing.T) {
	const rel = "skills/mulix-build/SKILL.md"
	requireSkillText(t, rel, mulixSkillTexts(t)[rel],
		"under `verification/` in `mulix context show --field scratch-dir`",
		"first commit what the earlier phases changed outside `.mulix/.runtime/`",
		"in a fresh temporary directory (`mktemp -d`) outside the project and the scratch directory",
		"absolute paths to its ticket and the spec in the change's own checkout",
		"A Karate ticket's scenarios are the exception",
		"every `mulix` command runs in the change's own checkout",
	)
}

// A behavior's documents change with it, before the change leaves build (ADR
// 0017): the review no longer sends every outdated one back.
func TestBuildSkillUpdatesDocumentsBeforeItAdvances(t *testing.T) {
	const rel = "skills/mulix-build/SKILL.md"
	body := mulixSkillTexts(t)[rel]
	requireSkillText(t, rel, body, "every command, field, default and term this change altered", "Fix each document it made wrong or incomplete", "with none to fix, say why in your report")
	if docs, leave := strings.Index(body, "**Update the documents.**"), strings.Index(body, "`mulix state transition build-complete`"); docs < 0 || leave < docs {
		t.Errorf("%s should update the documents before build-complete", rel)
	}
}

// The first review hands the whole candidate to both axes and records them.
func TestVerifySkillReviewsTheWholeCandidate(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-verify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"parallel sub-agents", "standards: approved", "spec: approved", "`git diff --merge-base <fixed-point>` plus the untracked files"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-verify SKILL.md should mention %s", want)
		}
	}
	// Upstream's diff holds uncommitted and untracked changes itself (#62), so
	// verify needs neither a worktree package nor a commit-only range.
	if strings.Contains(string(body), "review-package") || strings.Contains(string(body), "...HEAD") {
		t.Error("verify should review the whole candidate")
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-verify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}
