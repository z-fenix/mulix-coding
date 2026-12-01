package flow

import (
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
		{name: "revisit clarification", from: PhaseBuild, to: PhaseClarify},
		{name: "revisit design", from: PhaseVerify, to: PhaseDesign},
		{name: "revisit tasks", from: PhaseBuild, to: PhaseTasks},
		{name: "archived history", from: PhaseArchive, to: PhaseTasks, archived: true, wantErr: "read-only"},
		{name: "implementation feedback", from: PhaseArchive, to: PhaseBuild, wantErr: "build recovery"},
		{name: "unknown target", from: PhaseArchive, to: "other", wantErr: "amend to specify"},
		{name: "same phase", from: PhaseTasks, to: PhaseTasks, wantErr: "earlier phase"},
		{name: "later phase", from: PhaseClarify, to: PhaseDesign, wantErr: "earlier phase"},
		{name: "unknown current phase", from: "other", to: PhaseDesign, wantErr: "earlier phase"},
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

func TestBeginTaskAmendmentRetainsOnlyFinishedPredecessorProvenance(t *testing.T) {
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	const taskDir = ".mulix/.runtime/preferences/issues"
	s := State{
		Change: "preferences", Branch: "preferences", Phase: PhaseArchive,
		ArtifactLayout: RuntimeIssuesLayout, TasksDir: taskDir,
		DesignTrack: TrackBounded, DesignPath: ".mulix/.runtime/preferences/specs/design.md", DesignApproved: true,
		ClarifySkipped: true, VerifyResult: VerifyPass, VerifyFailures: 2, ArchiveConfirmation: ArchiveConfirmed,
	}
	first := quality.TaskInput{Number: 4, ArtifactInput: quality.ArtifactInput{Path: taskDir + "/04-preserve.md", SHA256: strings.Repeat("a", 64)}}
	second := quality.TaskInput{Number: 2, ArtifactInput: quality.ArtifactInput{Path: taskDir + "/02-revise.md", SHA256: strings.Repeat("b", 64)}}
	kept := quality.RunRecord{ID: "prior-red", Task: 4, Stage: "red", Success: true, Finished: at,
		Snapshot:       quality.Snapshot{Contract: "original-contract", Source: "original-source", Tests: "original-tests"},
		ArtifactInputs: []quality.ArtifactInput{first.ArtifactInput}}
	pending := quality.RunRecord{ID: "pending-retry", Task: 4, Stage: "green", Started: at}
	affected := quality.RunRecord{ID: "affected-check", Task: 2, Stage: "check", Success: true, Finished: at,
		Suites: []quality.SuiteResult{{ID: "unit", Passed: 1, Output: "full stream in scratch", StdoutDigest: "original-stdout"}}}
	final := quality.RunRecord{ID: "prior-verify", Stage: "verify", Success: true, Finished: at}
	s.QualityRuns = []quality.RunRecord{kept, pending, affected, final}
	priorReview := quality.ReviewApproval{Reviewer: "previous-review", At: at.Add(-time.Hour)}
	currentReview := quality.ReviewApproval{Reviewer: "current-review", At: at}
	s.ReviewHistory, s.ReviewApproval = []quality.ReviewApproval{priorReview}, &currentReview
	in := integration.State{
		Target:    integration.Target{Kind: "local", BaseRef: "refs/heads/main", Repository: t.TempDir()},
		Candidate: &integration.Candidate{OID: strings.Repeat("c", 40), ReceiptID: final.ID},
	}
	s.Integration = &in

	const reason = "replace the preference check after preserving the earlier RED"
	s.BeginAmendment(Amendment{
		From: PhaseArchive, To: PhaseTasks, Reason: reason, At: at,
		Before:  quality.AmendmentInputs{PlanPath: taskDir, Tasks: []quality.TaskInput{first, second}},
		TaskSet: &quality.TaskSet{Order: []int{4, 5}, Retired: []quality.TaskInput{second}}, KeepPrefix: 1,
	})
	if s.Change != "preferences" || s.Branch != "preferences" || s.Phase != PhaseTasks || s.VerifyResult != VerifyPending || s.VerifyFailures != 2 || s.ArchiveConfirmation != ArchivePending {
		t.Fatalf("revision abandoned the change, counted a failure, or kept final approval: %+v", s)
	}
	if !s.ClarifySkipped || !s.DesignApproved || s.DesignTrack != TrackBounded || s.DesignPath == "" {
		t.Fatal("a Tasks amendment discarded unmodified upstream approval")
	}
	if !reflect.DeepEqual(s.QualityRuns, []quality.RunRecord{kept}) {
		t.Fatalf("finished predecessor evidence was lost, rewritten or joined by a pending/affected run: %+v", s.QualityRuns)
	}
	a := s.LatestAmendment()
	if a == nil || a.From != PhaseArchive || a.To != PhaseTasks || a.Reason != reason || a.At != at || !a.RetainedDesign || a.DesignTrack != TrackBounded || a.PriorCandidate != in.Candidate.OID {
		t.Fatalf("amendment audit context was lost: %+v", a)
	}
	wantAffected := affected
	wantAffected.Suites = []quality.SuiteResult{{ID: "unit", Passed: 1, StdoutDigest: "original-stdout"}}
	if !reflect.DeepEqual(a.RetiredRuns, []quality.RunRecord{pending, wantAffected, final}) || affected.Suites[0].Output != "full stream in scratch" {
		t.Fatalf("historical observations were dropped, altered, or copied with the full stream: %+v", a.RetiredRuns)
	}
	if s.ReviewApproval != nil || !slices.Equal(s.ReviewHistory, []quality.ReviewApproval{priorReview, currentReview}) {
		t.Fatalf("old review remained active or its lineage was lost: %+v, %+v", s.ReviewApproval, s.ReviewHistory)
	}
	if s.Integration == nil || s.Integration.Target != in.Target || s.Integration.Candidate != nil || !reflect.DeepEqual(s.IntegrationHistory, []integration.State{in}) {
		t.Fatalf("expected to retain only the target and historical preparation: %+v, %+v", s.Integration, s.IntegrationHistory)
	}
}

func TestBeginAmendmentResetsOnlyUpstreamApprovalsItReopens(t *testing.T) {
	for _, tt := range []struct {
		to                     Phase
		keepSkip, retainDesign bool
	}{
		{PhaseSpecify, false, false}, {PhaseClarify, false, true}, {PhaseDesign, true, false}, {PhaseTasks, true, true},
	} {
		t.Run(string(tt.to), func(t *testing.T) {
			const design = ".mulix/.runtime/preferences/specs/design.md"
			s := State{Phase: PhaseBuild, ClarifySkipped: true, DesignApproved: true, DesignTrack: TrackArchitectural, DesignPath: design}
			if s.LatestAmendment() != nil {
				t.Fatal("a new change has amendment history")
			}
			s.BeginAmendment(Amendment{From: PhaseBuild, To: tt.to})
			if s.ClarifySkipped != tt.keepSkip || s.DesignApproved != tt.retainDesign || s.LatestAmendment().RetainedDesign != tt.retainDesign {
				t.Fatalf("unexpected approval retention for %s: %+v", tt.to, s)
			}
			if tt.retainDesign && (s.DesignPath != design || s.DesignTrack != TrackArchitectural) || !tt.retainDesign && (s.DesignPath != "" || s.DesignTrack != "") {
				t.Fatalf("approval and retained design file disagree: %+v", s)
			}
		})
	}
}

func TestQualityProjectKeepsStructuralOrderAcrossLaterContentAmendment(t *testing.T) {
	const root = ".mulix/.runtime/preferences/"
	s := State{
		Change: "preferences", ArtifactLayout: RuntimeIssuesLayout, SpecPath: root + "spec.md",
		TasksDir: root + "issues", DesignPath: root + "specs/design.md", ReportPath: root + "report.md",
		Amendments: []Amendment{
			{TaskSet: &quality.TaskSet{Order: []int{3, 1}}},
			{ApprovedPlan: "new-contract", FirstAffected: 1, Before: quality.AmendmentInputs{Tasks: []quality.TaskInput{{Number: 3}, {Number: 1}}}},
		},
	}
	projectRoot := t.TempDir()
	p := s.QualityProject(projectRoot)
	if p.Root != projectRoot || p.Change != "preferences" || p.SpecPath != root+"spec.md" || p.TasksDir != root+"issues" || p.TasksPath != "" || p.ReportPath != root+"report.md" || p.DesignPath != root+"specs/design.md" {
		t.Fatalf("quality inputs do not identify the owned plan: %+v", p)
	}
	if p.TaskSet == nil || !slices.Equal(p.TaskSet.Order, []int{3, 1}) || p.AmendedContract != "new-contract" || !slices.Equal(p.RetainedTasks, []int{3}) {
		t.Fatalf("later content amendment reset structural order or retained a numeric rather than positional prefix: %+v", p)
	}
	for _, first := range []int{3, 99} {
		s.Amendments[1].FirstAffected = first
		if got := s.QualityProject(projectRoot).RetainedTasks; len(got) != 0 {
			t.Errorf("first affected ID %d produced unsupported retained tasks %v", first, got)
		}
	}
}

func TestArchiveFeedbackRecordsFinalReceiptAndRetainsOnlyTrackablePreparations(t *testing.T) {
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
				s.QualityRuns = []quality.RunRecord{{ID: "older-final", Stage: "verify", Success: true}, {ID: "latest-final", Stage: "verify", Success: true}, {ID: "task-check", Task: 1, Stage: "check", Success: true}}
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
				t.Fatalf("feedback was not tied to the candidate and latest final receipt: %+v", next.ArchiveFeedback)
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
	s.Workflow, s.Phase, s.SpecApproved, s.DesignTrack = WorkflowV2, PhaseTasks, true, TrackBounded
	s.BeginAmendment(Amendment{From: PhaseTasks, To: PhaseSpecify, Reason: "acceptance changed"})
	if s.SpecApproved || s.Phase != PhaseSpecify || s.DesignTrack != TrackBounded {
		t.Fatalf("v2 amendment to specify withdraws the confirmation and keeps the track: %+v", s)
	}
	s = New("words", "")
	s.Workflow, s.Phase, s.SpecApproved, s.DesignTrack = WorkflowV2, PhaseBuild, true, TrackBounded
	s.BeginAmendment(Amendment{From: PhaseBuild, To: PhaseTasks, Reason: "reorder"})
	if !s.SpecApproved {
		t.Fatal("amending tasks keeps the confirmed spec")
	}
}

func TestV2AmendmentTargetsAndTrackRatchet(t *testing.T) {
	for _, to := range []Phase{PhaseSpecify, PhaseDesign, PhaseTasks} {
		s := State{Change: "words", Phase: PhaseBuild, Workflow: WorkflowV2}
		if err := s.CheckAmendmentTarget(to); err != nil {
			t.Errorf("v2 may amend to %s: %v", to, err)
		}
	}
	s := State{Change: "words", Phase: PhaseBuild, Workflow: WorkflowV2}
	if err := s.CheckAmendmentTarget(PhaseClarify); err == nil || !strings.Contains(err.Error(), "no clarify phase") {
		t.Fatalf("v2 has no clarify target: %v", err)
	}
	for _, tc := range []struct {
		workflow   Workflow
		from, want DesignTrack
	}{
		{WorkflowV2, TrackBounded, TrackArchitectural},
		{WorkflowV2, TrackArchitectural, TrackArchitectural},
		{WorkflowV1, TrackBounded, ""},
	} {
		s := New("words", "")
		s.Workflow, s.Phase, s.DesignTrack, s.DesignApproved, s.DesignPath = tc.workflow, PhaseBuild, tc.from, true, "design.md"
		s.BeginAmendment(Amendment{From: PhaseBuild, To: PhaseDesign, Reason: "hidden complexity"})
		if s.DesignTrack != tc.want || s.DesignApproved || s.DesignPath != "" {
			t.Errorf("%s %s amended to design: track %q approved %v path %q, want track %q and a fresh design", tc.workflow, tc.from, s.DesignTrack, s.DesignApproved, s.DesignPath, tc.want)
		}
	}
	v1 := New("words", "")
	v1.Phase, v1.DesignTrack = PhaseTasks, TrackBounded
	v1.BeginAmendment(Amendment{From: PhaseTasks, To: PhaseSpecify, Reason: "acceptance changed"})
	if v1.DesignTrack != "" {
		t.Fatal("v1 keeps reclassifying in design after returning to specify")
	}
}
