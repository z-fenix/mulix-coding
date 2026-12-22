package cliutil

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const archiveResultOID = "0123456789abcdef0123456789abcdef01234567"

// archiveTrackerFixture publishes the spec and two tasks, then archives the
// change after a merged request (#5 or !5) with the given review findings.
func archiveTrackerFixture(t *testing.T, kind, deferred string) trackerFixture {
	t.Helper()
	f := newTrackerFixtureFor(t, kind)
	f.publishSpec()
	f.writeTwoTasks()
	s := f.load()
	s.Phase = flow.PhaseTasks
	saveStateForTest(t, f.root, s)
	f.publishTasks()

	qualityCLIFile(t, f.root, f.s.ReportPath, "```mulix-review\nreviewer: fixture reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n"+deferred+"```\n")
	s = f.load()
	s.Phase, s.Archived = flow.PhaseArchive, true
	forge := s.Tracker.Target
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s.Integration = &integration.State{
		Target:    integration.Target{Kind: kind, BaseRef: "refs/heads/main", Forge: &forge},
		Candidate: &integration.Candidate{OID: archiveResultOID, ReceiptID: strings.Repeat("a", 32), Checkout: strings.Repeat("b", 64), Contract: strings.Repeat("c", 64), Tests: strings.Repeat("d", 64)},
		Request:   &integration.Request{ID: "77", Number: "5"},
		Evidence:  &integration.Evidence{ResultOID: archiveResultOID, ReceiptID: strings.Repeat("e", 32), Observed: now, MergedAt: now},
	}
	saveStateForTest(t, f.root, s)
	return f
}

// The archive writes Matt's timeline under one token (ADR 0009): a
// needs-triage Issue for the deferred findings, a Landed comment and closure
// for each task still open, then the spec's summary and closure. Issues the
// merged request closed are left alone, and a rerun plans only what is
// missing.
func TestCloseAllWritesTheArchiveTimeline(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := archiveTrackerFixture(t, kind, "deferred:\n  - axis: standards\n    finding: 'possible Feature Envy in value.go'\n  - axis: spec\n    finding: 'AC-001 checks one literal'\n    waiver: 'accepted for this change'\n")
			change := []string{"close", "all", "--change", f.s.Change}
			if out, err := f.run("close", "all", "--dry-run"); err == nil || !strings.Contains(err.Error(), "--change") {
				t.Fatalf("closing names the archived change explicitly: %v\n%s", err, out)
			}

			// The merged request closed task-1 through its Closes line.
			issues := f.remote()
			spec, task1, task2 := issues[0], issues[1], issues[2]
			issues[1].Status = "closed"
			f.setRemote(issues)

			request := "(PR #5)"
			if kind == "gitlab" {
				request = "(MR !5)"
			}
			landed := "Landed in " + archiveResultOID + " " + request + "."
			preview := f.success(append(change, "--dry-run")...)
			for _, want := range []string{
				"Create the follow-up Issue with label needs-triage",
				"Title: Review follow-ups: value returns two",
				"## Parent\n  \n  Spec: value returns two #" + itoa(spec.Number) + "\n",
				"- **standards**: possible Feature Envy in value.go\n",
				"- **spec**: AC-001 checks one literal (waived: accepted for this change)\n",
				"Comment \"" + landed + "\" on task-2 Issue #" + itoa(task2.Number) + "\nClose task-2 Issue #" + itoa(task2.Number),
				"Comment the summary on spec Issue #" + itoa(spec.Number) + "\nClose spec Issue #" + itoa(spec.Number),
			} {
				if !strings.Contains(preview, want) {
					t.Fatalf("preview lacks %q:\n%s", want, preview)
				}
			}
			if strings.Contains(preview, "task-1") || strings.Count(preview, "Token: ") != 1 {
				t.Fatalf("an Issue the request closed gets no comment or closure:\n%s", preview)
			}
			token := trackerTestToken.FindStringSubmatch(preview)[1]

			writes := func() string { return f.calls("posts") + f.calls("comments") + f.calls("closes") }
			published := writes()
			changed := f.remote()
			changed[2].Body += "\nEdited after the preview.\n"
			f.setRemote(changed)
			if out, err := f.run(append(change, "--expect", token)...); err == nil || writes() != published {
				t.Fatalf("a changed Issue must invalidate the plan before any write: %v\n%s", err, out)
			}
			f.setRemote(issues)

			// A failed closure stops the timeline after the task's comment.
			before := f.stateBytes()
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "1")
			if out, err := f.run(append(change, "--expect", token)...); err == nil || !strings.Contains(err.Error(), "local change state was not modified") {
				t.Fatalf("a failed close must report it and leave the archive: %v\n%s", err, out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "")
			if f.stateBytes() != before || !f.load().Archived {
				t.Fatal("a failed timeline write changed the local archive")
			}
			if out, err := f.run(append(change, "--expect", token)...); err == nil || !strings.Contains(err.Error(), "stale") {
				t.Fatalf("the created follow-up Issue must stale the old plan: %v\n%s", err, out)
			}

			retry := f.success(append(change, "--dry-run")...)
			triage := f.remote()[3]
			if !strings.Contains(retry, "Follow-up Issue #"+itoa(triage.Number)+" already exists") || strings.Contains(retry, "Comment \"Landed") ||
				!strings.Contains(retry, "Close task-2 Issue #"+itoa(task2.Number)) {
				t.Fatalf("a rerun must reuse the follow-up Issue and the posted comment:\n%s", retry)
			}
			out := f.success(append(change, "--expect", trackerTestToken.FindStringSubmatch(retry)[1])...)
			if !strings.Contains(out, "Archive timeline written; local change state unchanged") {
				t.Fatalf("unexpected output:\n%s", out)
			}

			issues = f.remote()
			if len(issues) != 4 || !slices.Equal(issues[3].Labels, []string{TriageLabel}) || issues[3].Status != "open" || issues[3].Title != "Review follow-ups: value returns two" {
				t.Fatalf("expected one open needs-triage Issue, got %+v", issues)
			}
			if issues[1].Status != "closed" || len(issues[1].Notes) != 0 {
				t.Fatalf("the Issue the request closed must be left alone: %+v", issues[1])
			}
			b := f.load().Tracker
			if issues[2].Status != "closed" || issues[2].Reason != "" || !slices.Equal(issues[2].Notes, []string{b.EventMarker("landed") + "\n" + landed}) {
				t.Fatalf("task-2 needs one Landed comment and a completed closure: %+v", issues[2])
			}
			summary := b.EventMarker("summary") + "\n" + strings.TrimSuffix(landed, ".") + ", with its tasks:\n\n" +
				"- #" + itoa(task1.Number) + " value: Implement Value\n- #" + itoa(task2.Number) + " value: Check Existing\n\n" +
				"Follow-ups: #" + itoa(triage.Number) + " collects the findings the review deferred or waived.\n"
			if issues[0].Status != "closed" || !slices.Equal(issues[0].Notes, []string{summary}) {
				t.Fatalf("the spec needs its summary, then its closure:\n%+v\nwant summary:\n%s", issues[0], summary)
			}
			if f.stateBytes() != before {
				t.Fatal("writing the timeline must not change the local archive")
			}
			if out, err := f.run(append(change, "--dry-run")...); err == nil || !strings.Contains(err.Error(), "nothing left to write") {
				t.Fatalf("a finished timeline plans nothing: %v\n%s", err, out)
			}
		})
	}
}

// Without deferred findings no follow-up Issue is needed, so the missing
// needs-triage label does not matter, and the summary says so.
func TestCloseAllWithoutDeferredFindings(t *testing.T) {
	f := archiveTrackerFixture(t, "github", "")
	s := f.load()
	s.OwedPayments = []quality.OwedPayment{{Suite: "legacy", Commit: archiveResultOID, Definition: strings.Repeat("f", 64), Passed: 1, At: s.Integration.Evidence.Observed}}
	saveStateForTest(t, f.root, s)
	t.Setenv("MULIX_TRACKER_WORKFLOW_NO_TRIAGE_LABEL", "1")
	preview := f.success("close", "all", "--change", f.s.Change, "--dry-run")
	if strings.Contains(preview, "follow-up Issue") || strings.Count(preview, "Comment \"Landed in") != 2 {
		t.Fatalf("expected both tasks and no follow-up Issue:\n%s", preview)
	}
	f.success("close", "all", "--change", f.s.Change, "--expect", trackerTestToken.FindStringSubmatch(preview)[1])
	issues := f.remote()
	if len(issues) != 3 || len(issues[0].Notes) != 1 || !strings.HasSuffix(issues[0].Notes[0], "\nFollow-ups: none; the review deferred no findings.\n") {
		t.Fatalf("expected the summary to report no follow-ups: %+v", issues)
	}
	if !strings.Contains(issues[0].Notes[0], "\nSuites that did not run before the merge and passed after it:\n\n- `legacy` passed on "+archiveResultOID+": passed 1, skipped 0\n") {
		t.Fatalf("the summary hides the owed suite: %q", issues[0].Notes[0])
	}
	for _, issue := range issues {
		if issue.Status != "closed" {
			t.Errorf("Issue #%d is still %s", issue.Number, issue.Status)
		}
	}
}

// A follow-up Issue needs the needs-triage label, and at most one Issue may
// carry the change's follow-up marker.
func TestCloseAllFollowUpPreconditions(t *testing.T) {
	deferred := "deferred:\n  - axis: spec\n    finding: 'AC-001 checks one literal'\n"
	f := archiveTrackerFixture(t, "gitlab", deferred)
	change := []string{"close", "all", "--change", f.s.Change, "--dry-run"}
	t.Setenv("MULIX_TRACKER_WORKFLOW_NO_TRIAGE_LABEL", "1")
	if out, err := f.run(change...); err == nil || !strings.Contains(err.Error(), "setup-mulix") || !strings.Contains(err.Error(), TriageLabel) {
		t.Fatalf("a missing label must point to setup: %v\n%s", err, out)
	}
	t.Setenv("MULIX_TRACKER_WORKFLOW_NO_TRIAGE_LABEL", "")

	marker := f.load().Tracker.EventMarker("triage")
	issues := f.remote()
	for i := range 2 {
		issues = append(issues, fakeHostedIssue{ID: 990 + i, Number: 90 + i, NodeID: "I_dup_" + itoa(i), Repo: fakeTrackerRepoURL, Title: "Review follow-ups", Body: marker + "\nCopy.\n", Status: "open"})
	}
	f.setRemote(issues)
	if out, err := f.run(change...); err == nil || !strings.Contains(err.Error(), "2 Issues carry the change's follow-up marker") {
		t.Fatalf("duplicate follow-up Issues must stop the plan: %v\n%s", err, out)
	}
}

// Closing needs the archive and its integration record.
func TestCloseAllRequiresTheArchivedIntegration(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishSpec()
	change := []string{"close", "all", "--change", f.s.Change, "--dry-run"}
	if out, err := f.run(change...); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("closing must wait for archive: %v\n%s", err, out)
	}
	s := f.load()
	s.Phase, s.Archived = flow.PhaseArchive, true
	saveStateForTest(t, f.root, s)
	if out, err := f.run(change...); err == nil || !strings.Contains(err.Error(), "integration record") {
		t.Fatalf("closing must report where the change landed: %v\n%s", err, out)
	}
}

func TestLandedLineQualifiesAnotherProject(t *testing.T) {
	issues := tracker.Target{Kind: "github", Host: "github.com", Project: "team/issues", ProjectID: "1"}
	forge := tracker.Target{Kind: "github", Host: "github.com", Project: "team/code", ProjectID: "2"}
	s := flow.State{Tracker: &tracker.ChangeBinding{Target: issues}, Integration: &integration.State{
		Target: integration.Target{Kind: "github", Forge: &forge}, Request: &integration.Request{Number: "9"}, Evidence: &integration.Evidence{ResultOID: archiveResultOID}}}
	if got := landedLine(s); got != "Landed in "+archiveResultOID+" (PR team/code#9)." {
		t.Fatalf("landedLine = %q", got)
	}
	s.Integration.Target = integration.Target{Kind: "local"}
	s.Integration.Request = nil
	if got := landedLine(s); got != "Landed in "+archiveResultOID+"." {
		t.Fatalf("local landedLine = %q", got)
	}
}

// A request on the tracker's own host and provider closes the spec and every
// active task Issue when merged; retired and unpublished slots are skipped.
func TestClosingLinesNameEveryActiveIssue(t *testing.T) {
	issues := tracker.Target{Kind: "github", Host: "github.com", Project: "team/project", ProjectID: "1"}
	forge := issues
	s := flow.State{
		Tracker: &tracker.ChangeBinding{Target: issues, Issues: map[int]tracker.IssueBinding{
			0: {ID: "100", Number: "10"}, 1: {ID: "101", Number: "11"}, 2: {ID: "102", Number: "12"}, 3: {ID: "103", Number: "13"}, 4: {Path: "draft.md"},
		}},
		Integration: &integration.State{Target: integration.Target{Kind: "github", Forge: &forge}},
		Amendments:  []flow.Amendment{{TaskSet: &quality.TaskSet{Order: []int{3, 1, 4}, Retired: []quality.TaskInput{{Number: 2}}}}},
	}
	var out bytes.Buffer
	printClosingLines(&out, closingLines(s))
	if want := "Put these lines in the request body so merging it closes the Issues:\nCloses #10\nCloses #11\nCloses #13\n"; out.String() != want {
		t.Fatalf("closing lines:\n%s\nwant:\n%s", out.String(), want)
	}

	forge.Project = "team/code"
	if got := closingLines(s); !slices.Equal(got, []string{"Closes team/project#10", "Closes team/project#11", "Closes team/project#13"}) {
		t.Fatalf("another project needs qualified references: %q", got)
	}
	for name, edit := range map[string]func(*flow.State){
		"other host":     func(s *flow.State) { forge.Host = "github.example.test" },
		"other provider": func(s *flow.State) { forge.Kind = "gitlab" },
		"local target":   func(s *flow.State) { s.Integration.Target = integration.Target{Kind: "local"} },
		"markdown":       func(s *flow.State) { s.Tracker = &tracker.ChangeBinding{Target: tracker.Target{Kind: "markdown"}} },
	} {
		forge = issues
		copied := s
		copied.Integration = &integration.State{Target: integration.Target{Kind: "github", Forge: &forge}}
		edit(&copied)
		out.Reset()
		printClosingLines(&out, closingLines(copied))
		if out.Len() != 0 {
			t.Errorf("%s: a merge there cannot close the Issues, got:\n%s", name, out.String())
		}
	}
}
