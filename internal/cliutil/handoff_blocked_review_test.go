package cliutil

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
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

func closeFixtureTask(t *testing.T, root string) {
	t.Helper()
	id := mustTaskReceipt(t, 1)
	qualityCLIFile(t, root, ".mulix/.runtime/quality/sdd/tasks/progress.md",
		fmt.Sprintf("# SDD progress — plan: docs/changes/quality/tasks.md\n- Task 1: complete (receipt %s)\n", id))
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
	appendQualityCLIFile(t, root, blockedReportPath, "\n"+blocked)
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
	closeFixtureTask(t, root)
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
	qualityCommand(t, "test", "run", "--task", "1", "--stage", "green")
	closeFixtureTask(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCommand(t, "verify")
	v = readHandoffBlocked(t)
	if v.ReviewBlocked == nil || v.ReviewBlocked.Status != "awaiting-re-review" || !strings.Contains(v.Next, "since revision "+reviewed) {
		t.Fatalf("verify handoff did not start the incremental re-review from the reviewed revision: %+v, %s", v.ReviewBlocked, v.Next)
	}

	report, err := os.ReadFile(filepath.Join(root, blockedReportPath))
	if err != nil {
		t.Fatal(err)
	}
	// State binds the verdict by digest; a report that now says something else
	// leaves the recorded findings unknown rather than inventing them.
	qualityCLIFile(t, root, blockedReportPath, strings.Replace(string(report), "Value ignores the requested input", "Value ignores another input", 1))
	if v = readHandoffBlocked(t); v.ReviewBlocked == nil || v.ReviewBlocked.Status != "unknown" || len(v.ReviewBlocked.Blocking) != 0 {
		t.Fatalf("handoff trusted a changed report verdict: %+v", v.ReviewBlocked)
	}
	qualityCLIFile(t, root, blockedReportPath, strings.Replace(string(report), blocked, twoAxisVerdict("approved", bothAxesApproved, "blocking: []\n"), 1))
	recordFixtureReview(t)
	if v = readHandoffBlocked(t); v.ReviewBlocked != nil || strings.Contains(qualityCommand(t, "handoff"), "blocked review") {
		t.Fatalf("handoff still listed a blocked review after approval: %+v", v.ReviewBlocked)
	}
}

func TestHandoffOmitsBlockedReviewOfArchivedChange(t *testing.T) {
	root := chdirTemp(t)
	prepareV2Verification(t, root)
	qualityCommand(t, "verify")
	appendQualityCLIFile(t, root, blockedReportPath, "\n"+twoAxisVerdict("blocked", specAxisBlocked, oneBlockingFinding))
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
	root := t.TempDir()
	s := setupQualityCLI(t, root, "quality")
	s.Workflow = "v2"
	s.SpecPath = "docs/specs/quality/missing.md"
	s.ReviewBlocked = &quality.ReviewBlock{Reviewer: "independent reviewer", Blocking: []string{"standards: missing doc comment", "spec: AC-001 value lost"}}
	b := readBlockedReview(root, s)
	if b == nil || b.Status != "unknown" || !strings.Contains(b.Note, "could not be compared") {
		t.Fatalf("blocked review without comparable content = %+v", b)
	}

	v := handoffView{Change: "quality", Phase: "verify", ReviewBlocked: b, Next: "unchanged"}
	nextAfterBlockedReview(&v)
	if v.Next != "Re-review incrementally since the blocked review: confirm each listed finding is resolved, review only the changes since, then record the verdict." {
		t.Fatalf("re-review without a revision: %s", v.Next)
	}
	var out strings.Builder
	if err := printHandoff(&out, v); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"blocked review: 2 blocking findings by \"independent reviewer\" (unknown)\n", "  - spec: AC-001 value lost\n", "  note: the current content could not be compared"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("handoff text lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "at revision") || strings.Contains(out.String(), "axes:") {
		t.Fatalf("handoff invented a revision or axes:\n%s", out.String())
	}
}
