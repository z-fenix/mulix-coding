package scaffold

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

func readSkillAsset(t *testing.T, rel string) string {
	t.Helper()
	body, err := fs.ReadFile(assets.Skills, rel)
	if err != nil {
		t.Fatal(err)
	}
	// Skills follow the checkout's line endings (CRLF on Windows).
	return strings.ReplaceAll(string(body), "\r\n", "\n")
}

func requireSkillText(t *testing.T, rel, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s should mention %q", rel, want)
		}
	}
}

// ADR 0006: v2 verify runs the suite before the two-axis review, briefs each
// axis to review directly, and sends blocking findings back to build.
func TestVerifySkillTestsBeforeReviewAndReturnsBlocksToBuild(t *testing.T) {
	const rel = "skills/mulix-verify/SKILL.md"
	body := readSkillAsset(t, rel)
	mapping, run, review := strings.Index(body, "## Acceptance\nmapping"), strings.Index(body, "run `mulix verify`"), strings.Index(body, "Invoke `two-axis-review`")
	if mapping < 0 || mapping > run {
		t.Errorf("%s should write the acceptance mapping before running mulix verify", rel)
	}
	if run < 0 || review < 0 || run > review {
		t.Errorf("%s should run mulix verify before invoking two-axis-review", rel)
	}
	requireSkillText(t, rel, body,
		"no further agents",                    // recursion guard for each axis
		"acceptance results",                   // Spec axis input
		"open its citation",                    // findings are checked before they block
		"deferred",                             // judgement calls are recorded, not blocking
		"result: blocked",                      // blocked verdict
		"verify-fail",                          // back to build
		"revision",                             // incremental re-review start
		"references/review-verdict.md",         // disclosed classification rules
		"only inside the `mulix-review` fence", // report edits stale the receipt
	)

	const ref = "skills/mulix-verify/references/review-verdict.md"
	verdict := readSkillAsset(t, ref)
	requireSkillText(t, ref, verdict,
		"**Blocking finding**", "**Deferred**", "behavior beyond the spec", "amendment",
		"waiver", "spec: AC-", "second blocked review",
	)
}

// The fix for a blocked review is one batch under the owning Task IDs.
func TestBuildSkillFixesBlockedReviewInOneBatch(t *testing.T) {
	const rel = "skills/mulix-build/SKILL.md"
	requireSkillText(t, rel, readSkillAsset(t, rel), "references/review-fix.md", "blocked review")

	const ref = "skills/mulix-build/references/review-fix.md"
	requireSkillText(t, ref, readSkillAsset(t, ref),
		"one fresh implementer", "whatever `execution_method`", "/clear", "mulix handoff",
		"--stage red", "--stage green", "Task ID", "amendment", "build-complete",
	)
}

func TestArchiveEvidenceListsDeferredFindings(t *testing.T) {
	const rel = "skills/mulix-archive/SKILL.md"
	requireSkillText(t, rel, readSkillAsset(t, rel), "`deferred` findings")
}
