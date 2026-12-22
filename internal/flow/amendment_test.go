package flow

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func TestCheckAmendmentTargetRequiresEarlierUnarchivedScope(t *testing.T) {
	for _, tt := range []struct {
		name     string
		from, to Phase
		archived bool
		wantErr  string
	}{
		{name: "revise accepted scope", from: PhaseArchive, to: PhaseSpecify},
		{name: "revisit tasks", from: PhaseBuild, to: PhaseTasks},
		{name: "archived history", from: PhaseArchive, to: PhaseTasks, archived: true, wantErr: "read-only"},
		{name: "implementation feedback", from: PhaseArchive, to: PhaseBuild, wantErr: "build recovery"},
		{name: "unknown target", from: PhaseArchive, to: "other", wantErr: "amend to specify"},
		{name: "same phase", from: PhaseTasks, to: PhaseTasks, wantErr: "earlier phase"},
		{name: "later phase", from: PhaseSpecify, to: PhaseTasks, wantErr: "earlier phase"},
		{name: "retired design phase", from: PhaseBuild, to: "design", wantErr: "amend to specify or tasks"},
		{name: "unknown current phase", from: "other", to: PhaseTasks, wantErr: "earlier phase"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := State{Change: "preferences", Phase: tt.from, Archived: tt.archived}
			err := s.CheckAmendmentTarget(tt.to)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("CheckAmendmentTarget(%q) from %q = %v, want error containing %q", tt.to, tt.from, err, tt.wantErr)
			}
		})
	}
}

func TestBeginTaskAmendmentKeepsOnlyThePredecessorsCommits(t *testing.T) {
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	const taskDir = ".mulix/.runtime/preferences/issues"
	s := State{
		Change: "preferences", Branch: "preferences", Phase: PhaseArchive,
		TasksDir: taskDir, SpecApproved: true,
		VerifyResult: VerifyPass, VerifyFailures: 2, ArchiveConfirmation: ArchiveConfirmed,
	}
	first := quality.TaskInput{Number: 4, ArtifactInput: quality.ArtifactInput{Path: taskDir + "/04-preserve.md", SHA256: strings.Repeat("a", 64)}}
	second := quality.TaskInput{Number: 2, ArtifactInput: quality.ArtifactInput{Path: taskDir + "/02-revise.md", SHA256: strings.Repeat("b", 64)}}
	kept, affected := strings.Repeat("1", 40), strings.Repeat("2", 40)
	s.TaskCommits = map[int]string{4: kept, 2: affected}
	final := quality.RunRecord{ID: "prior-verify", Success: true, Finished: at,
		Suites: []quality.SuiteResult{{ID: "unit", Passed: 1, Output: "full stream in scratch", StdoutDigest: "original-stdout"}}}
	s.FinalRun = &final
	priorReview := quality.ReviewApproval{Verdict: "previous-review", At: at.Add(-time.Hour)}
	currentReview := quality.ReviewApproval{Verdict: "current-review", At: at}
	s.ReviewHistory, s.ReviewApproval = []quality.ReviewApproval{priorReview}, &currentReview
	in := integration.State{
		Target:    integration.Target{Kind: "local", BaseRef: "refs/heads/main", Repository: t.TempDir()},
		Candidate: &integration.Candidate{OID: strings.Repeat("c", 40), ReceiptID: final.ID},
	}
	s.Integration = &in

	const reason = "replace the preference check and keep the finished setup"
	s.BeginAmendment(Amendment{
		From: PhaseArchive, To: PhaseTasks, Reason: reason, At: at,
		Before:  quality.AmendmentInputs{PlanPath: taskDir, Tasks: []quality.TaskInput{first, second}},
		TaskSet: &quality.TaskSet{Order: []int{4, 5}, Retired: []quality.TaskInput{second}}, KeepPrefix: 1,
	})
	if s.Change != "preferences" || s.Branch != "preferences" || s.Phase != PhaseTasks || s.VerifyResult != VerifyPending || s.VerifyFailures != 2 || s.ArchiveConfirmation != ArchivePending {
		t.Fatalf("revision abandoned the change, counted a failure, or kept final approval: %+v", s)
	}
	if !s.SpecApproved {
		t.Fatal("a Tasks amendment discarded the unmodified spec's confirmation")
	}
	if !maps.Equal(s.TaskCommits, map[int]string{4: kept}) || s.FinalRun != nil {
		t.Fatalf("only the retained predecessor stays finished: %v, %+v", s.TaskCommits, s.FinalRun)
	}
	a := s.LatestAmendment()
	if a == nil || a.From != PhaseArchive || a.To != PhaseTasks || a.Reason != reason || a.At != at || a.PriorCandidate != in.Candidate.OID {
		t.Fatalf("amendment audit context was lost: %+v", a)
	}
	want := final
	want.Suites = []quality.SuiteResult{{ID: "unit", Passed: 1, StdoutDigest: "original-stdout"}}
	if !reflect.DeepEqual(a.RetiredRun, &want) || final.Suites[0].Output != "full stream in scratch" {
		t.Fatalf("the replaced final run was dropped, altered, or copied with the full stream: %+v", a.RetiredRun)
	}
	if s.ReviewApproval != nil || !slices.Equal(s.ReviewHistory, []quality.ReviewApproval{priorReview, currentReview}) {
		t.Fatalf("old review remained active or its lineage was lost: %+v, %+v", s.ReviewApproval, s.ReviewHistory)
	}
	if s.Integration == nil || s.Integration.Target != in.Target || s.Integration.Candidate != nil || !reflect.DeepEqual(s.IntegrationHistory, []integration.State{in}) {
		t.Fatalf("expected to retain only the target and historical preparation: %+v, %+v", s.Integration, s.IntegrationHistory)
	}
}

func TestQualityProjectKeepsStructuralOrderAcrossLaterContentAmendment(t *testing.T) {
	const root = ".mulix/.runtime/preferences/"
	s := New("preferences", "")
	s.Amendments = []Amendment{
		{TaskSet: &quality.TaskSet{Order: []int{3, 1}}},
		{ApprovedPlan: "new-contract", FirstAffected: 1, Before: quality.AmendmentInputs{Tasks: []quality.TaskInput{{Number: 3}, {Number: 1}}}},
	}
	projectRoot := t.TempDir()
	p := s.QualityProject(projectRoot)
	if p.Root != projectRoot || p.Change != "preferences" || p.SpecPath != root+"spec.md" || p.TasksDir != root+"issues" || p.ReportPath != root+"report.md" {
		t.Fatalf("quality inputs do not identify the owned plan: %+v", p)
	}
	if p.TaskSet == nil || !slices.Equal(p.TaskSet.Order, []int{3, 1}) {
		t.Fatalf("later content amendment reset the structural order: %+v", p)
	}
	// The prefix follows the plan's order, not the task numbers.
	for first, want := range map[int]int{1: 1, 3: 0, 99: 0} {
		s.Amendments[1].FirstAffected = first
		if got := s.LatestAmendment().RetainedPrefix(); len(got) != want || want == 1 && got[0].Number != 3 {
			t.Errorf("first affected ID %d retains %v", first, got)
		}
	}
}

func TestArchiveFeedbackRecordsTheFinalRunAndRetainsOnlyTrackablePreparations(t *testing.T) {
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	base := State{Change: "preferences", Phase: PhaseArchive, VerifyFailures: 3, VerifyResult: VerifyPass, ArchiveConfirmation: ArchiveConfirmed}
	for _, tt := range []struct {
		name        string
		kind        string
		candidate   bool
		linked      bool
		wantHistory bool
	}{
		{name: "unprepared", kind: "local"},
		{name: "prepared local", kind: "local", candidate: true, wantHistory: true},
		{name: "unlinked forge", kind: "github", candidate: true},
		{name: "linked forge", kind: "github", candidate: true, linked: true, wantHistory: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := base
			prepared := integration.State{Target: integration.Target{Kind: tt.kind, BaseRef: "refs/heads/main"}}
			wantFeedback := ArchiveFeedback{Reason: "Keep existing preferences on write failure", At: at}
			if tt.candidate {
				prepared.Candidate = &integration.Candidate{OID: strings.Repeat("d", 40), ReceiptID: "latest-final"}
				wantFeedback.CandidateOID, wantFeedback.VerificationID = prepared.Candidate.OID, "latest-final"
				s.FinalRun = &quality.RunRecord{ID: "latest-final", Success: true}
			}
			if tt.linked {
				prepared.Request = &integration.Request{ID: "203", Number: "8"}
			}
			s.Integration = &prepared
			s.RecordArchiveFeedback(wantFeedback.Reason, at)
			next, err := Apply(s, EventArchiveFeedback)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(next.ArchiveFeedback, []ArchiveFeedback{wantFeedback}) {
				t.Fatalf("feedback was not tied to the candidate and the final run: %+v", next.ArchiveFeedback)
			}
			if next.Phase != PhaseBuild || next.VerifyFailures != 3 || next.VerifyResult != VerifyPending || next.ArchiveConfirmation != ArchivePending || next.Integration == nil || next.Integration.Target != prepared.Target || next.Integration.Candidate != nil || next.Integration.Request != nil {
				t.Fatalf("feedback did not reopen the same pending change cleanly: %+v", next)
			}
			if tt.wantHistory && !reflect.DeepEqual(next.IntegrationHistory, []integration.State{prepared}) || !tt.wantHistory && len(next.IntegrationHistory) != 0 {
				t.Fatalf("wrong historical preparation retention: %+v", next.IntegrationHistory)
			}
		})
	}
}

// Returning to specify reopens the spec, so its confirmation no longer holds.
func TestAmendingToSpecifyWithdrawsSpecConfirmation(t *testing.T) {
	s := New("words", "")
	s.Phase, s.SpecApproved = PhaseTasks, true
	s.BeginAmendment(Amendment{From: PhaseTasks, To: PhaseSpecify, Reason: "acceptance changed"})
	if s.SpecApproved || s.Phase != PhaseSpecify {
		t.Fatalf("amendment to specify withdraws the confirmation: %+v", s)
	}
	if s.LatestAmendment().Reason != "acceptance changed" {
		t.Fatal("the amendment was not recorded")
	}
	s = New("words", "")
	s.Phase, s.SpecApproved = PhaseBuild, true
	s.BeginAmendment(Amendment{From: PhaseBuild, To: PhaseTasks, Reason: "reorder"})
	if !s.SpecApproved {
		t.Fatal("amending tasks keeps the confirmed spec")
	}
}
