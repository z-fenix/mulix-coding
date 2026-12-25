package cliutil

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// reviewRounds drives a v2 change through blocked reviews and fixes.
type reviewRounds struct {
	t     *testing.T
	root  string
	fixes int
}

func newReviewRounds(t *testing.T) *reviewRounds {
	t.Helper()
	r := &reviewRounds{t: t, root: chdirTemp(t)}
	prepareV2Verification(t, r.root)
	return r
}

// review records a verdict that replaces the report's.
func (r *reviewRounds) review(verdict string) string {
	r.t.Helper()
	r.write(verdict)
	return qualityCommand(r.t, "review")
}

func (r *reviewRounds) write(verdict string) {
	r.t.Helper()
	qualityCLIFile(r.t, r.root, qualityReportPath, issueAcceptanceMap+verdict)
}

func (r *reviewRounds) load() flow.State {
	r.t.Helper()
	s, err := state.Load(r.root, "quality")
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

// refused requires a command to fail, naming each want, without changing state.
func (r *reviewRounds) refused(want []string, args ...string) {
	r.t.Helper()
	path := state.PathFor(r.root, "quality")
	before := trackerRead(r.t, path)
	out, err := runPresetCLI(r.t, args...)
	if err == nil {
		r.t.Fatalf("%v passed:\n%s", args, out)
	}
	for _, w := range want {
		if !strings.Contains(out+err.Error(), w) {
			r.t.Fatalf("%v lacks %q: %v\n%s", args, w, err, out)
		}
	}
	if trackerRead(r.t, path) != before {
		r.t.Fatalf("%v changed state", args)
	}
}

// fix returns to build, changes the source, commits it for the task and comes
// back to verify.
func (r *reviewRounds) fix() {
	r.t.Helper()
	r.fixes++
	qualityCommand(r.t, "state", "transition", "verify-fail")
	qualityCLIFile(r.t, r.root, "value.go", fmt.Sprintf("package fixture\nfunc Value() int {return 2}\n// fix %d\n", r.fixes))
	finishTask(r.t, r.root, 1)
	qualityCommand(r.t, "state", "transition", "build-complete")
}

var decisionChoices = []string{"a human decides", "mulix review --decide fix", "mulix review --decide waive", "mulix amend"}

// blockedWith is a review that blocks on finding and saw the earlier ones fixed.
func blockedWith(finding string, earlier ...string) string {
	findings := "blocking:\n  - '" + finding + "'\n"
	if len(earlier) > 0 {
		findings += resolved(earlier...)
	}
	return twoAxisVerdict("blocked", specAxisBlocked, findings)
}

func (r *reviewRounds) handoff() (v struct {
	Next          string `json:"next"`
	ReviewBlocked struct {
		Round          int                    `json:"round"`
		AwaitsDecision bool                   `json:"awaits_decision"`
		Decision       quality.ReviewDecision `json:"decision"`
	} `json:"review_blocked"`
}) {
	r.t.Helper()
	out := qualityCommand(r.t, "handoff", "--json")
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		r.t.Fatalf("handoff JSON: %v\n%s", err, out)
	}
	return v
}

// The first review and two re-reviews return to build on their own when they
// block (ADR 0019). From the third re-review on mulix stops until a human
// decided, and each fix decision covers one round (ADR 0015).
func TestReviewStopsForAHumanAtTheThirdReReview(t *testing.T) {
	r := newReviewRounds(t)
	first := blockedWith("AC-001: Value ignores the requested input")
	if out := r.review(first); !strings.Contains(out, "round 1; no tests were run. Return to build") {
		t.Fatalf("first round: %s", out)
	}
	r.refused([]string{"only a review that blocks again"}, "review", "--decide", "fix", "--reason", "go on")
	// Recording the same verdict again is no new round.
	if out := r.review(first); !strings.Contains(out, "round 1;") {
		t.Fatalf("the same review counted twice: %s", out)
	}

	earlier := "AC-001: Value ignores the requested input"
	for round := 2; round <= 3; round++ {
		r.fix()
		finding := fmt.Sprintf("AC-001: Value ignores input %d", round)
		if out := r.review(blockedWith(finding, earlier)); !strings.Contains(out, fmt.Sprintf("round %d; no tests were run. Return to build", round)) || strings.Contains(out, "Stop: ") {
			t.Fatalf("round %d: %s", round, out)
		}
		if v := r.handoff(); v.ReviewBlocked.Round != round || v.ReviewBlocked.AwaitsDecision || !strings.Contains(v.Next, "verify-fail") {
			t.Fatalf("handoff in round %d: %+v", round, v)
		}
		if show := qualityCommand(t, "state", "show"); !strings.Contains(show, fmt.Sprintf("  round:       %d\n  next:        Return to build with mulix state transition verify-fail.\n", round)) {
			t.Fatalf("state show in round %d:\n%s", round, show)
		}
		earlier = finding
	}

	r.fix()
	const still = "AC-001: Value still ignores the requested input"
	second := blockedWith(still, earlier)
	out := r.review(second)
	for _, want := range append([]string{"round 4;", "Stop: "}, decisionChoices...) {
		if !strings.Contains(out, want) {
			t.Fatalf("the third re-review lacks %q:\n%s", want, out)
		}
	}
	r.review(second)
	r.refused(decisionChoices, "state", "transition", "verify-fail")
	r.refused([]string{"cannot force", "a human decides"}, "state", "transition", "verify-fail", "--force", "--reason", "just go on")
	r.write(twoAxisVerdict("approved", bothAxesApproved, "blocking: []\n"))
	r.refused(append([]string{"cannot record the approval"}, decisionChoices...), "review")
	r.refused([]string{"the report must still hold it"}, "review", "--decide", "fix", "--reason", "go on")
	r.write(second)
	if out := qualityCommand(t, "status"); !strings.Contains(out, "; next: Stop: ") || !strings.Contains(out, "\nwaiting for the human: ") {
		t.Fatalf("status does not ask for the human:\n%s", out)
	}
	if v := r.handoff(); v.ReviewBlocked.Round != 4 || !v.ReviewBlocked.AwaitsDecision || !strings.HasPrefix(v.Next, "Stop: ") || !strings.Contains(v.Next, "--decide waive") {
		t.Fatalf("handoff does not stop: %+v", v)
	}
	show := qualityCommand(t, "state", "show")
	for _, want := range append([]string{"  round:       4 (awaits the human's decision)\n"}, decisionChoices...) {
		if !strings.Contains(show, want) {
			t.Fatalf("state show lacks %q:\n%s", want, show)
		}
	}
	for _, args := range [][]string{{"--decide", ""}, {"--reason", "go on"}, {"--decide", "amend", "--reason", "go on"}, {"--decide", "fix"}} {
		r.refused([]string{"--decide"}, append([]string{"review"}, args...)...)
	}

	// One more round, on the human's word.
	if out := qualityCommand(t, "review", "--decide", "fix", "--reason", "the input is one line away"); !strings.Contains(out, `round 4 of the review of quality: fix, because "the input is one line away"`) || !strings.Contains(out, "verify-fail") {
		t.Fatalf("decision: %s", out)
	}
	r.review(second)
	if out := qualityCommand(t, "status"); strings.Contains(out, "waiting for the human") {
		t.Fatalf("status asks for the human again:\n%s", out)
	}
	if v := r.handoff(); v.ReviewBlocked.AwaitsDecision || v.ReviewBlocked.Decision.Choice != quality.DecideFix || v.ReviewBlocked.Decision.Reason != "the input is one line away" || !strings.Contains(v.Next, "verify-fail") {
		t.Fatalf("handoff after the decision: %+v", v)
	}
	if show := qualityCommand(t, "state", "show"); !strings.Contains(show, "  round:       4\n  decision:    fix, because \"the input is one line away\"\n") {
		t.Fatalf("state show does not name the decision:\n%s", show)
	}
	if text := qualityCommand(t, "handoff"); !strings.Contains(text, "  round: 4\n  decision: fix, because \"the input is one line away\"\n") {
		t.Fatalf("handoff does not name the decision:\n%s", text)
	}
	r.write(twoAxisVerdict("approved", bothAxesApproved, "blocking: []\n"))
	r.refused([]string{"nothing changed since the blocked review"}, "review")
	r.write(second)

	r.fix()
	if out := r.review(blockedWith("AC-001: Value ignores zero", still)); !strings.Contains(out, "round 5;") || !strings.Contains(out, "Stop: ") {
		t.Fatalf("the round after the decision: %s", out)
	}
	r.refused(decisionChoices, "state", "transition", "verify-fail")
	qualityCommand(t, "review", "--decide", "fix", "--reason", "last try")
	r.fix()
	r.review(twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"+resolved("AC-001: Value ignores zero")))
	if s := r.load(); s.ReviewBlocked != nil || s.ReviewApproval == nil {
		t.Fatalf("the approval kept the rounds: %+v", s.ReviewBlocked)
	}
	// After an approval the count starts over.
	qualityCLIFile(t, r.root, "value.go", "package fixture\nfunc Value() int {return 2}\n// edited after approval\n")
	if out := r.review(first); !strings.Contains(out, "round 1;") {
		t.Fatalf("round after an approval: %s", out)
	}
}

// Whichever axis found it, an earlier blocking finding needs a stated result
// before a re-review of the spec axis alone is recorded (AC-015).
func TestReReviewStatesWhatBecameOfEveryFinding(t *testing.T) {
	r := newReviewRounds(t)
	const standards, spec = "standards: SECURITY.md forbids this input; value.go:2", "spec: AC-001 ignores the requested input"
	r.review(twoAxisVerdict("blocked", "axes:\n  standards: blocked\n  spec: blocked\n", "blocking:\n  - '"+standards+"'\n  - '"+spec+"'\n"))
	r.fix()
	r.write(twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"))
	r.refused([]string{"what became of these blocking findings", "- " + standards, "- " + spec}, "review")
	r.write(twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"+resolved(spec)))
	r.refused([]string{"- " + standards}, "review")
	r.review(twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"+resolved(spec, standards)))
	if s := r.load(); s.ReviewBlocked != nil || s.ReviewApproval == nil || !s.ReviewApproval.Committed {
		t.Fatalf("the re-review was not recorded: %+v, %+v", s.ReviewBlocked, s.ReviewApproval)
	}
}

// A human may decide before mulix stops for them. Waived findings must reach
// deferred with the human's reason before the approval counts (ADR 0015).
func TestWaivedReviewFindingsMoveToDeferred(t *testing.T) {
	r := newReviewRounds(t)
	r.review(blockedWith("AC-001: Value ignores the requested input"))
	r.fix()
	const findings = "blocking:\n  - 'spec: AC-001 ignores zero'\n  - 'spec: AC-001 ignores one'\n"
	blocked := twoAxisVerdict("blocked", specAxisBlocked, findings+resolved("AC-001: Value ignores the requested input"))
	r.review(blocked)
	const reason = "no caller passes them"
	out := qualityCommand(t, "review", "--decide", "waive", "--reason", reason)
	if !strings.Contains(out, "waive, because \""+reason+"\"") || !strings.Contains(out, "- spec: AC-001 ignores zero\n- spec: AC-001 ignores one\n") {
		t.Fatalf("waive: %s", out)
	}
	r.refused([]string{"the human waived the blocking findings"}, "state", "transition", "verify-fail")
	if v := r.handoff(); !strings.Contains(v.Next, "from blocking to deferred") || len(v.ReviewBlocked.Decision.Waived) != 2 {
		t.Fatalf("handoff after the waiver: %+v", v)
	}

	r.write(twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - axis: spec\n    finding: 'AC-001 ignores zero'\n    waiver: '"+reason+"'\n  - axis: spec\n    finding: 'AC-001 ignores one'\n"))
	r.refused([]string{"- spec: AC-001 ignores one"}, "review")
	if text := qualityCommand(t, "handoff"); !strings.Contains(text, "  - spec: AC-001 ignores one\n") {
		t.Fatalf("handoff lost the waived findings once the report moved them:\n%s", text)
	}
	r.review(twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - axis: spec\n    finding: 'AC-001 ignores zero'\n    waiver: '"+reason+"'\n  - axis: spec\n    finding: 'AC-001 ignores one'\n    waiver: '"+reason+"'\n"))
	if s := r.load(); s.ReviewBlocked != nil || s.ReviewApproval == nil {
		t.Fatalf("the waived review was not approved: %+v", s.ReviewBlocked)
	}
}

// The rounds that return to build on their own do not end the human's chance to
// decide: they may waive the findings while the fix is under way (ADR 0019).
func TestAHumanMayWaiveWhileTheFixIsUnderWay(t *testing.T) {
	r := newReviewRounds(t)
	r.review(blockedWith("AC-001: Value ignores the requested input"))
	qualityCommand(t, "state", "transition", "verify-fail")
	r.refused([]string{"only a review that blocks again"}, "review", "--decide", "waive", "--reason", "too early")
	qualityCLIFile(t, r.root, "value.go", "package fixture\nfunc Value() int {return 2}\n// first fix\n")
	finishTask(t, r.root, 1)
	qualityCommand(t, "state", "transition", "build-complete")
	r.review(blockedWith("AC-001: Value ignores zero", "AC-001: Value ignores the requested input"))
	qualityCommand(t, "state", "transition", "verify-fail")

	if out := qualityCommand(t, "review", "--decide", "fix", "--reason", "worth a round"); strings.Contains(out, "verify-fail") || !strings.Contains(out, "Go on with the fix") {
		t.Fatalf("a fix decision in build: %s", out)
	}
	const reason = "no caller passes zero"
	if out := qualityCommand(t, "review", "--decide", "waive", "--reason", reason); !strings.Contains(out, "mulix state transition build-complete") || !strings.Contains(out, "from blocking to deferred") {
		t.Fatalf("a waiver in build: %s", out)
	}
	r.refused([]string{"in verify or archive"}, "review")
	qualityCommand(t, "state", "transition", "build-complete")
	r.write(twoAxisVerdict("approved", bothAxesApproved, "blocking: []\n"))
	r.refused([]string{"- AC-001: Value ignores zero"}, "review")
	r.review(twoAxisVerdict("approved", bothAxesApproved, "blocking: []\ndeferred:\n  - axis: spec\n    finding: 'AC-001: Value ignores zero'\n    waiver: '"+reason+"'\n"))
	if s := r.load(); s.ReviewBlocked != nil || s.ReviewApproval == nil {
		t.Fatalf("the waived review was not approved: %+v", s.ReviewBlocked)
	}
}

// A red final run is no way past the stop; an amendment is one, and starts the count over (AC-019, AC-022).
func TestRepeatedBlockStopsARedRunUntilAnAmendment(t *testing.T) {
	root, s, _, _ := waiverInVerify(t)
	load := func() flow.State {
		t.Helper()
		loaded, err := state.Load(root, s.Change)
		if err != nil {
			t.Fatal(err)
		}
		return loaded
	}
	report := trackerRead(t, filepath.Join(root, filepath.FromSlash(s.ReportPath)))
	if !strings.Contains(report, fixtureReview) {
		t.Fatalf("the fixture's report changed:\n%s", report)
	}
	qualityCLIFile(t, root, s.ReportPath, strings.Replace(report, fixtureReview, blockedWith("AC-001: still wrong"), 1))
	recordFixtureReview(t)
	if got := load(); got.VerifyResult != flow.VerifyFail {
		t.Fatalf("the final run is not red: %s", got.VerifyResult)
	}
	for round := 2; round <= 4; round++ {
		qualityCommand(t, "guard", "verify-fail")
		if err := os.WriteFile(filepath.Join(root, "notes.txt"), fmt.Appendf(nil, "other content %d\n", round), 0600); err != nil {
			t.Fatal(err)
		}
		recordFixtureReview(t)
	}
	rejectDeliveryCommand(t, "blocked-review-decided", "state", "transition", "verify-fail")

	confirmAmendment(t, "tasks", "--reason", "the criterion was wrong")
	if b := load().ReviewBlocked; b == nil || b.Rounds() != 0 || b.AwaitsDecision() {
		t.Fatalf("block after the amendment: %+v", b)
	}
	if show := qualityCommand(t, "state", "show"); !strings.Contains(show, "  round:       0 (an amendment since then started the count over)\n") {
		t.Fatalf("state show after the amendment:\n%s", show)
	}
}
