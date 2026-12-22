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

// ADR 0017: verify maps the criteria, reviews on two axes, then runs every
// suite once; it briefs each axis to review directly and sends blocking
// findings back to build (ADR 0006).
func TestVerifySkillReviewsBeforeTheOneRunAndReturnsBlocksToBuild(t *testing.T) {
	const rel = "skills/mulix-verify/SKILL.md"
	body := readSkillAsset(t, rel)
	mapping, list, review, final := strings.Index(body, "Write the acceptance mapping"), strings.Index(body, "Run `mulix handoff` again"), strings.Index(body, "Two-axis review of the changes"), strings.Index(body, "**Approved:** run `mulix verify` once")
	if mapping < 0 || mapping > list {
		t.Errorf("%s should write the acceptance mapping before listing it", rel)
	}
	if list < 0 || review < 0 || list > review {
		t.Errorf("%s should list the mapping before the review", rel)
	}
	if final < 0 || final < review {
		t.Errorf("%s should run the final mulix verify after the review", rel)
	}
	requireSkillText(t, rel, body,
		"starts no further agents",                   // recursion guard for each axis
		"the task files, and the acceptance mapping", // Spec axis input
		"The full commit messages: `git log <fixed-point>..HEAD`",
		"An amendment starts over, with both axes",
		"open **every** mapped test: one that does not assert its AC, or that would still pass without the behaviour", // no recorded RED vouches for one (ADR 0018)
		"The report holds only this mapping, the result of a constitution gate, the review verdict, each red run's cause and the suites that did not run",
		"No suite runs before the review",            // no named run (ADR 0017)
		"suite, in its scope, and every mapped test", // the check the named run made
		"Open the citation of each finding",          // findings are checked before they block
		"deferred",                                   // judgement calls are recorded, not blocking
		"result: blocked",                            // blocked verdict
		"verify-fail",                                // back to build
		"Run the Spec sub-agent alone",               // a re-review (ADR 0018)
		"every blocking finding of the round before", // Standards ones too
		"revision",                             // incremental re-review start
		"references/review-verdict.md",         // disclosed classification rules
		"only inside the `mulix-review` fence", // other report edits stale the final run
		"references/runs.md",                   // disclosed run mechanics
		"only a human may waive",               // baseline waivers (ADR 0015)
		"Only a human may choose",              // after a second blocked review
		"references/waivers.md",                // the record before the question
		"#evidence-before-claims",              // embedded verification-before-completion rule
	)
	const runs = "skills/mulix-verify/references/runs.md"
	requireSkillText(t, runs, readSkillAsset(t, runs),
		"the closest names the suite did run", "the review stays\napproved and the suites that passed are reused", "**`named tests that did not run`**", "**`preflight failed`** is not a test result", "verification lock", "unstable", "--fresh",
		"never passed", "MULIX_INCLUDE_TESTS", "`reported no scope`", "`quality policy base … is not a commit`",
	)

	// Waiving takes the baseline record before the question, and never reads
	// as a full pass (ADR 0015).
	const waivers = "skills/mulix-verify/references/waivers.md"
	text := readSkillAsset(t, waivers)
	requireSkillText(t, waivers, text,
		"Only a human waives; the delivery confirmation does not", "--issue N", "Never report it as all tests passing", "MULIX_WAIVED_TESTS",
	)
	if record, ask := strings.Index(text, "`mulix baseline run --checkout DIR`"), strings.Index(text, "Ask the human"); record < 0 || ask < record {
		t.Errorf("%s should take the baseline record before asking the human", waivers)
	}

	const ref = "skills/mulix-verify/references/review-verdict.md"
	verdict := readSkillAsset(t, ref)
	requireSkillText(t, ref, verdict,
		"**Blocking finding**", "**Deferred**", "behavior beyond the spec", "amendment",
		"waiver", "spec: AC-", "second blocked review",
		"leave `standards` out", "resolved:", "word for word",
		// A human decides after it, and mulix waits for that (ADR 0015).
		"mulix review --decide fix --reason", "mulix review --decide waive --reason", "never your own",
	)
}

// Only a human lets a change owe a suite, only for a missing environment; the
// request names what did not run, and archive waits for the suite (ADR 0017).
func TestOwedSuitesNeedAHumanAndArePaidBeforeArchive(t *testing.T) {
	texts := mulixSkillTexts(t)
	const verify, runs = "skills/mulix-verify/SKILL.md", "skills/mulix-verify/references/runs.md"
	requireSkillText(t, verify, texts[verify], "only a human may [owe it](references/owed.md)")
	requireSkillText(t, runs, texts[runs], "[owe the suite](owed.md)", "untested, never passed")

	const owed = "skills/mulix-verify/references/owed.md"
	requireSkillText(t, owed, texts[owed],
		"**Only a human accepts that; the delivery confirmation does not.**",
		"A suite that can run is never owed", "ran and failed on this very content", "every AC needs a test that passes before",
		"Never report it as every suite passing", "`mulix integration prepare` list them",
		"## Pay it after the merge", "Archive waits until each owed suite passed", "has no waiver", "Fix it in a new change",
	)
	steps := []string{"**Bring the environment up**", "**Ask the human", "`mulix owed accept --suite ID", "`mulix owed run --checkout DIR`", "`mulix state transition archived`"}
	for i := 1; i < len(steps); i++ {
		if before, after := strings.Index(texts[owed], steps[i-1]), strings.Index(texts[owed], steps[i]); before < 0 || after < before {
			t.Errorf("%s should put %q before %q", owed, steps[i-1], steps[i])
		}
	}

	const archive = "skills/mulix-archive/SKILL.md"
	requireSkillText(t, archive, texts[archive], "each `Not run before the merge` line of `integration prepare`", "references/owed.md#pay-it-after-the-merge", "there is no forced archive")
}

// Only a spec gap, a standards breach with an effect, or an unresolved
// constitution gate blocks; every other breach is deferred.
func TestReviewBlocksOnlyOnSpecGapsAndHarmfulBreaches(t *testing.T) {
	texts := mulixSkillTexts(t)
	const ref = "skills/mulix-verify/references/review-verdict.md"
	requireSkillText(t, ref, texts[ref],
		"A spec requirement is missing or implemented wrongly",
		"affects behavior, data, security, performance or an architecture boundary",
		"A gate the constitution requires is unresolved",
		"Every other breach of a documented standard",
		"Don't fix it after an approval",
	)
	if strings.Contains(texts[ref], "the diff breaks a documented project standard (cite the file and rule), or") {
		t.Errorf("%s still blocks on every documented standard", ref)
	}

	// A blocked review's batch takes the deferred breaches along.
	const fix = "skills/mulix-build/references/review-fix.md"
	requireSkillText(t, fix, texts[fix],
		"every `deferred` breach of a documented standard", "in the same batch", "Leave the judgement calls",
		"no blocking finding, there is no batch",
	)

	// A rule deferred twice is one a static check should hold.
	const archive = "skills/mulix-archive/SKILL.md"
	requireSkillText(t, archive, texts[archive], "propose a static check", "deferred for the second time")
}

// A failed final run gets its cause in the report, outside the section the
// runner rewrites and before the next run.
func TestFailedFinalRunRecordsItsCause(t *testing.T) {
	texts := mulixSkillTexts(t)
	const rel = "skills/mulix-verify/SKILL.md"
	requireSkillText(t, rel, texts[rel], "Red: [record the cause](references/runs.md)")
	const runs = "skills/mulix-verify/references/runs.md"
	requireSkillText(t, runs, texts[runs],
		"`## Final run failures`", "`change`", "`existing`", "`environment`", "`unknown`", "before you run anything again",
	)
}

// The fix for a blocked review is one batch under the owning Task IDs.
func TestBuildSkillFixesBlockedReviewInOneBatch(t *testing.T) {
	const rel = "skills/mulix-build/SKILL.md"
	requireSkillText(t, rel, readSkillAsset(t, rel), "references/review-fix.md", "blocked review")

	const ref = "skills/mulix-build/references/review-fix.md"
	requireSkillText(t, ref, readSkillAsset(t, ref),
		"one fresh implementer", "serially on the", "/clear", "mulix handoff",
		"watch it fail", "Task ID", "amendment", "build-complete",
	)
}

func TestArchiveEvidenceListsDeferredFindings(t *testing.T) {
	const rel = "skills/mulix-archive/SKILL.md"
	requireSkillText(t, rel, readSkillAsset(t, rel), "`deferred` findings", "each suite's scope", "waived failure")
}
