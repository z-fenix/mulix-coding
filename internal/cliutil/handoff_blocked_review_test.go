package cliutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

type handoffBlockedView struct {
	Next          string `json:"next"`
	ReviewBlocked *struct {
		Reviewer string   `json:"reviewer"`
		Revision string   `json:"revision"`
		Axes     []string `json:"axes"`
		Blocking []string `json:"blocking"`
		Status   string   `json:"status"`
	} `json:"review_blocked"`
	ReReview *struct {
		Since string   `json:"since"`
		Files []string `json:"files"`
		Notes []string `json:"notes"`
	} `json:"re_review"`
}

func readHandoffBlocked(t *testing.T) handoffBlockedView {
	t.Helper()
	out := qualityCommand(t, "handoff", "--json")
	var v handoffBlockedView
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("handoff JSON: %v\n%s", err, out)
	}
	return v
}

// #71: after a blocked review, handoff lists its findings and the revision it
// reviewed, through the fix and the incremental re-review, until an approval
// replaces it.
func TestHandoffListsBlockedReviewUntilApproved(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	if v := readHandoffBlocked(t); v.ReviewBlocked != nil {
		t.Fatalf("handoff listed a blocked review before one was recorded: %+v", v.ReviewBlocked)
	}
	blocked := twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding)
	appendQualityCLIFile(t, root, qualityReportPath, "\n"+blocked)
	recordFixtureReview(t)
	reviewed := deliveryGit(t, root, "rev-parse", "HEAD")

	v := readHandoffBlocked(t)
	if b := v.ReviewBlocked; b == nil || b.Status != "unfixed" || b.Revision != reviewed || b.Reviewer != "independent test reviewer" ||
		len(b.Blocking) != 1 || !strings.Contains(b.Blocking[0], "AC-001") || len(b.Axes) != 1 || b.Axes[0] != "spec" {
		t.Fatalf("verify handoff did not list the blocked review: %+v", v.ReviewBlocked)
	}
	if !strings.Contains(v.Next, "verify-fail") {
		t.Fatalf("verify handoff did not send the blocked review back to build: %s", v.Next)
	}

	qualityCommand(t, "state", "transition", "verify-fail")
	v = readHandoffBlocked(t)
	if v.ReviewBlocked == nil || v.ReviewBlocked.Status != "unfixed" || !strings.Contains(v.Next, "1 blocking finding") {
		t.Fatalf("build handoff did not ask to fix the blocking findings: %+v, %s", v.ReviewBlocked, v.Next)
	}
	text := qualityCommand(t, "handoff")
	for _, want := range []string{"blocked review: 1 blocking finding by \"independent test reviewer\" at revision " + reviewed, "axes: spec", "  - AC-001: Value ignores the requested input (spec FR-001)", "unfixed"} {
		if !strings.Contains(text, want) {
			t.Fatalf("handoff text lacks %q:\n%s", want, text)
		}
	}

	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n// fixed after the blocked review\n")
	if v = readHandoffBlocked(t); v.ReviewBlocked == nil || v.ReviewBlocked.Status != "awaiting-re-review" || len(v.ReviewBlocked.Blocking) != 1 {
		t.Fatalf("handoff dropped the findings once the content changed: %+v", v.ReviewBlocked)
	}
	finishTask(t, root, 1)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCommand(t, "verify")
	v = readHandoffBlocked(t)
	if v.ReviewBlocked == nil || v.ReviewBlocked.Status != "awaiting-re-review" || !strings.Contains(v.Next, "since revision "+reviewed) {
		t.Fatalf("verify handoff did not start the incremental re-review from the reviewed revision: %+v, %s", v.ReviewBlocked, v.Next)
	}
	if r := v.ReReview; r == nil || r.Since != reviewed || !slices.Equal(r.Files, []string{"value.go"}) {
		t.Fatalf("verify handoff did not list the fix to re-review: %+v", r)
	}

	report, err := os.ReadFile(filepath.Join(root, qualityReportPath))
	if err != nil {
		t.Fatal(err)
	}
	// The recorded findings stay whatever the report says by then; only who
	// found them is read from it.
	qualityCLIFile(t, root, qualityReportPath, strings.Replace(string(report), "Value ignores the requested input", "Value ignores another input", 1))
	if v = readHandoffBlocked(t); v.ReviewBlocked == nil || v.ReviewBlocked.Status != "awaiting-re-review" || v.ReviewBlocked.Reviewer != "" ||
		len(v.ReviewBlocked.Blocking) != 1 || !strings.Contains(v.ReviewBlocked.Blocking[0], "the requested input") {
		t.Fatalf("handoff trusted a changed report verdict: %+v", v.ReviewBlocked)
	}
	qualityCLIFile(t, root, qualityReportPath, strings.Replace(string(report), blocked, twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"+resolved("AC-001: Value ignores the requested input (spec FR-001)")), 1))
	recordFixtureReview(t)
	if v = readHandoffBlocked(t); v.ReviewBlocked != nil || strings.Contains(qualityCommand(t, "handoff"), "blocked review") {
		t.Fatalf("handoff still listed a blocked review after approval: %+v", v.ReviewBlocked)
	}
}

// An amendment answers the block: the next review is a first one, on both axes.
func TestHandoffStartsOverAfterAnAmendedReview(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	appendQualityCLIFile(t, root, qualityReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
	recordFixtureReview(t)
	if _, err := state.Update(t.Context(), root, "quality", func(s *flow.State) error {
		s.ReviewBlocked.Amended = true
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 2}\n// built on the revised plan\n")
	v := readHandoffBlocked(t)
	if v.ReviewBlocked == nil || v.ReviewBlocked.Status != "amended" || v.ReReview != nil || strings.Contains(strings.ToLower(v.Next), "re-review") {
		t.Fatalf("an amended block still asks for a re-review: %+v %+v, %s", v.ReviewBlocked, v.ReReview, v.Next)
	}
	if text := qualityCommand(t, "handoff"); !strings.Contains(text, "the next review covers the whole change, on both axes") {
		t.Fatalf("handoff does not say what the next review covers:\n%s", text)
	}
}

func TestHandoffOmitsBlockedReviewOfArchivedChange(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	appendQualityCLIFile(t, root, qualityReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
	recordFixtureReview(t)
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	s.Archived = true
	saveStateForTest(t, root, s)
	if v := readHandoffBlocked(t); v.ReviewBlocked != nil {
		t.Fatalf("archived handoff listed a blocked review: %+v", v.ReviewBlocked)
	}
}

func TestHandoffBlockedReviewWithoutComparableContent(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	appendQualityCLIFile(t, root, qualityReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, "blocking:\n  - 'standards: missing doc comment'\n  - 'spec: AC-001 value lost'\n"))
	recordFixtureReview(t)
	s, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	s.ReviewBlocked.Revision = "" // reviewed outside a repository
	saveStateForTest(t, root, s)
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(s.SpecPath))); err != nil {
		t.Fatal(err)
	}
	v := readHandoffBlocked(t)
	if v.ReviewBlocked == nil || v.ReviewBlocked.Status != "unknown" || len(v.ReviewBlocked.Blocking) != 2 {
		t.Fatalf("blocked review without comparable content = %+v", v.ReviewBlocked)
	}
	if v.Next != "Re-review incrementally since the blocked review, on the Spec axis: state what became of each listed finding, review only the changes since, then record the verdict." {
		t.Fatalf("re-review without a revision: %s", v.Next)
	}
	out := qualityCommand(t, "handoff")
	for _, want := range []string{"blocked review: 2 blocking findings by \"independent test reviewer\" (unknown)\n", "  - spec: AC-001 value lost\n", "  note: the current content could not be compared"} {
		if !strings.Contains(out, want) {
			t.Fatalf("handoff text lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "at revision") {
		t.Fatalf("handoff invented a revision:\n%s", out)
	}
}
