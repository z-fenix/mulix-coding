package scaffold

import (
	"fmt"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

const lightPage = "skills/mulix-using/references/light.md"

// lightSection returns one `## ` section of the light page, whitespace
// collapsed so a rule is found however its lines wrap.
func lightSection(t *testing.T, heading string) string {
	t.Helper()
	_, rest, ok := strings.Cut(readSkillAsset(t, lightPage), "\n## "+heading+"\n")
	if !ok {
		t.Fatalf("%s has no %q section", lightPage, heading)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return strings.Join(strings.Fields(section), " ")
}

// A phase skill sends a light change to its own section of the light page
// (ADR 0016): the path is written once, and only those changes load it.
func TestPhaseSkillsRouteLightChangesToTheirSection(t *testing.T) {
	page := readSkillAsset(t, lightPage)
	for name, sections := range map[string][]string{
		"mulix-specify": {"Specify"},
		"mulix-build":   {"Build", "Upgrade"},
		"mulix-verify":  {"Verify"},
		"mulix-archive": {"Pull request"},
	} {
		rel := "skills/" + name + "/SKILL.md"
		for _, section := range sections {
			anchor := strings.ReplaceAll(strings.ToLower(section), " ", "-")
			requireSkillText(t, rel, readSkillAsset(t, rel), "](../mulix-using/references/light.md#"+anchor+")")
			requireSkillText(t, lightPage, page, "\n## "+section+"\n")
		}
	}
	// The limit the page and the specify skill name is the one light-ready checks.
	texts := mulixSkillTexts(t)
	limit := fmt.Sprintf("at most %s ACs cover it", map[int]string{5: "five"}[quality.MaxLightCriteria])
	requireSkillText(t, lightPage, texts[lightPage], limit, "one task delivers it", "its impact is bounded")
	requireSkillText(t, "mulix-specify", texts["skills/mulix-specify/SKILL.md"], limit, "one task delivers it", "`light-ready`", "when in doubt, the higher class")
}

// Every change to product code is at least a light one; only documentation and
// chores may skip registration (AC-020).
func TestUsingLimitsWhatShipsWithoutAChange(t *testing.T) {
	const rel = "skills/mulix-using/SKILL.md"
	requireSkillText(t, rel, mulixSkillTexts(t)[rel],
		"Only pure documentation, or a chore that touches no product code, may ship without a registered change",
		"Everything else is at least a [light change](references/light.md)",
		"`light-ready` (light: to build)",
	)
}

// A light change asks only an open product question and shows its criteria for
// the first time in the PR, so the spec says why it is light.
func TestLightSpecifyLeavesWithoutAStop(t *testing.T) {
	section := lightSection(t, "Specify")
	requireSkillText(t, lightPage, section,
		"light-spec-template", "Ask only about product behavior", "wait for that answer", "With nothing open, go on",
		"mulix state transition light-ready", "the reason for each of the three conditions", "the Issue the request came from",
	)
	for _, other := range []string{"spec_approved", "tracker publish"} {
		if strings.Contains(section, other) {
			t.Errorf("a light change's specify should not need %q", other)
		}
	}
}

// A light build takes no receipts, and both build and verify stop to upgrade a
// change that outgrew its conditions (AC-019).
func TestLightBuildAndVerifyStopToUpgrade(t *testing.T) {
	requireSkillText(t, lightPage, lightSection(t, "Build"),
		"`tdd`", "the project's own test commands instead of `mulix test run`", "Dropping or weakening one", "ask the human first",
	)
	texts := mulixSkillTexts(t)
	requireSkillText(t, "mulix-build", texts["skills/mulix-build/SKILL.md"], "stop to [upgrade]", "as soon as it outgrows a condition")
	requireSkillText(t, "mulix-verify", texts["skills/mulix-verify/SKILL.md"], "may have to stop and upgrade")
	requireSkillText(t, lightPage, lightSection(t, "Verify"), "If one no longer holds, [upgrade](#upgrade)")
	requireSkillText(t, lightPage, lightSection(t, "Upgrade"),
		"mulix amend specify --reason", "The human confirms it", "`design-skipped` or `spec-complete`",
		"--stage check --reason \"built while the change was light", "never break working code to get a RED",
	)
	const amendment = "skills/mulix-using/references/amendment.md"
	requireSkillText(t, amendment, texts[amendment], "A light change can return only to `specify`", "](light.md#upgrade)")
}

// A light verify maps, reviews, then runs once; the Spec axis opens every
// mapped test, since no RED vouches for any (AC-017).
func TestLightVerifyReviewsEveryMappedTestThenRunsOnce(t *testing.T) {
	section := lightSection(t, "Verify")
	last := -1
	for _, step := range []string{"Write the acceptance mapping", "Run the two-axis review", "opens **every** mapped test: does it assert the AC", "run `mulix verify` once"} {
		at := strings.Index(section, step)
		if at <= last {
			t.Errorf("a light verify should reach %q after the step before it", step)
		}
		last = at
	}
	requireSkillText(t, lightPage, section, "Skip `mulix verify --named`")
}

// The PR is where the human first sees a light change's criteria (AC-018).
func TestLightPullRequestCarriesWhatTheMergeConfirms(t *testing.T) {
	requireSkillText(t, lightPage, lightSection(t, "Pull request"),
		"every AC in the spec's words, with its result from the final run", "**Classification:** light, and why", "`Closes #N` for the Issue the request came from", "whose `## Parent` is the PR",
	)
}
