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
		"No suite runs before the review",                   // no named run (ADR 0017)
		"suite, in its scope, and every mapped test",        // the check the named run made
		"Open the citation and the grounds of each finding", // findings are checked before they block
		"deferred",                     // judgement calls are recorded, not blocking
		"result: blocked",              // blocked verdict
		"verify-fail",                  // back to build
		"Run the Spec sub-agent alone", // a re-review (ADR 0018)
		"every blocking finding of the round before", // Standards ones too
		"revision",                             // incremental re-review start
		"references/review-verdict.md",         // disclosed classification rules
		"only inside the `mulix-review` fence", // other report edits stale the final run
		"references/runs.md",                   // disclosed run mechanics
		"only a human may waive",               // baseline waivers (ADR 0015)
		"Only a human may choose",              // after a third blocked re-review (ADR 0019)
		"references/waivers.md",                // the record before the question
		"#evidence-before-claims",              // embedded verification-before-completion rule
	)
	const runs = "skills/mulix-verify/references/runs.md"
	requireSkillText(t, runs, readSkillAsset(t, runs),
		"the closest names the suite did run", "the review stays\napproved and the suites that passed are reused", "**`named tests that did not run`**", "**`preflight failed`** is not a test result", "verification lock", "--fresh",
		"never passed", "MULIX_INCLUDE_TESTS", "`reported no scope`", "`quality policy base … is not a commit`",
	)

	// mulix runs a failed suite again itself; the agent takes a failure without
	// a second attempt as the change's, and hands the mark on (ADR 0019).
	requireSkillText(t, runs, readSkillAsset(t, runs),
		"**A suite that fails runs once more by itself**", "Take `none` as a failure\nof this change until you have evidence", "**`Unstable`** marks a suite that failed and then passed on the same content", "`mulix integration prepare` prints\nfor the PR",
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
		"waiver", "spec: AC-", "When the third re-review blocks too",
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
	requireSkillText(t, archive, texts[archive], "every line that `integration prepare` prints for whoever merges, `Not run before the merge` and `Unstable` among them", "references/owed.md#pay-it-after-the-merge", "there is no forced archive")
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

// A finding that some input goes wrong blocks only on grounds, which the
// reviewers are asked for; security, permissions and money need none (ADR 0019).
func TestAWrongResultBlocksOnlyOnGrounds(t *testing.T) {
	texts := mulixSkillTexts(t)
	const ref = "skills/mulix-verify/references/review-verdict.md"
	requireSkillText(t, ref, texts[ref],
		"an existing sample, test data or an example in the spec",
		"steps that a user or an upstream system can take through a public interface",
		"Without grounds it is deferred",
		"security, permissions or money needs none",
	)
	const verify, taskReview = "skills/mulix-verify/SKILL.md", "skills/mulix-build/references/task-review.md"
	requireSkillText(t, verify, texts[verify], "Give both briefs, and a re-review's, the [grounds]", "#grounds")
	requireSkillText(t, taskReview, texts[taskReview], "review-verdict.md#grounds")
}

// A product question the spec leaves open and that is easy to undo does not
// stop the change: the PR lists the ruling first and the merge accepts it (ADR 0019).
func TestProvisionalRulingsReachTheMerge(t *testing.T) {
	texts := mulixSkillTexts(t)
	requireSkillText(t, sharedRules, texts[sharedRules],
		"`Provisional: <decision>; instead: <the alternative>; to undo: <what it takes>`",
		"the human's yes to merging accepts them",
		"finish the work that does not depend on it",
	)
	for _, asks := range []string{"changes what the spec states", "migrates or deletes data", "a public interface or a permission boundary", "spends money"} {
		if !strings.Contains(texts[sharedRules], asks) {
			t.Errorf("%s does not say that a ruling that %s still waits", sharedRules, asks)
		}
	}
	const build, archive = "skills/mulix-build/SKILL.md", "skills/mulix-archive/SKILL.md"
	requireSkillText(t, build, texts[build], "`Provisional:`")
	requireSkillText(t, archive, texts[archive], "**Provisional rulings**, first of all", "every `Provisional:` line", "change what the human overrules before the merge")
	if body := texts[archive]; strings.Index(body, "**Provisional rulings**") > strings.Index(body, "**Summary:**") {
		t.Errorf("%s does not put the provisional rulings first", archive)
	}
}

// Each ticket of several is reviewed as it lands, which holds nothing up and
// replaces no review; the target branch comes in before the first review (ADR 0019).
func TestBuildReviewsEachTicketAndMergesTheTargetFirst(t *testing.T) {
	texts := mulixSkillTexts(t)
	const build, ref = "skills/mulix-build/SKILL.md", "skills/mulix-build/references/task-review.md"
	requireSkillText(t, build, texts[build],
		"[review the ticket](references/task-review.md)", "in the background", "do not wait for it",
		"[check your own work](references/task-review.md#one-ticket)",
		"**Merge the target branch**, before the first review only", "Later, merge it only when the PR conflicts", "one two-axis review in verify",
	)
	requireSkillText(t, ref, texts[ref],
		"one fresh Spec reviewer", "starts no further agents", "back to the implementer that built it",
		"before `build-complete`", "It is no gate", "mulix records nothing", "## One ticket",
		// The ticket's Issue closes then; the spec's waits for the archive.
		"close the ticket's Issue once its findings are settled: `mulix tracker close --task N`", "stays open until the change is archived",
		"What verify later finds in a closed ticket is fixed under the spec, without reopening it",
	)
	if body := texts[build]; strings.Index(body, "**Merge the target branch**") > strings.Index(body, "mulix state transition build-complete") {
		t.Errorf("%s merges the target only after leaving build", build)
	}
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
