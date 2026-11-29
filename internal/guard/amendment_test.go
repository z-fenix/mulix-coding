package guard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func beginGuardAmendment(t *testing.T, root string, s *flow.State, to flow.Phase, set *quality.TaskSet, keep int) {
	t.Helper()
	before, err := quality.ReadAmendmentInputs(s.QualityProject(root))
	if err != nil {
		t.Fatal(err)
	}
	s.BeginAmendment(flow.Amendment{From: s.Phase, To: to, Reason: "revise the same approved behavior", Before: before, TaskSet: set, KeepPrefix: keep})
}

func reorderedGuardFixture(t *testing.T) (string, flow.State) {
	t.Helper()
	root, s := nativeGuardFixture(t, "none", "Task 1", "none")
	s.DesignApproved = true
	s.DesignTrack = flow.TrackBounded
	s.DesignPath = ".mulix/.runtime/value/specs/design.md"
	writeFile(t, root, s.DesignPath, "# Approved return value design\n")
	beginGuardAmendment(t, root, &s, flow.PhaseTasks, &quality.TaskSet{Order: []int{1, 3, 2}}, 1)
	writeFile(t, root, nativeGuardTaskPath(s, 3), nativeGuardTask(3, "Task 1")+"Check the value through the public entry point.\n")
	return root, s
}

func TestStructuralAmendmentGuardAcceptsOnlyTheConfirmedScope(t *testing.T) {
	for _, tt := range []struct {
		name    string
		change  func(*testing.T, string, *flow.State)
		wantErr string
	}{
		{name: "reordered suffix with unchanged prefix"},
		{
			name: "changed predecessor", wantErr: "Task 1 is outside",
			change: func(t *testing.T, root string, s *flow.State) {
				writeFile(t, root, nativeGuardTaskPath(*s, 1), nativeGuardTask(1, "none")+"Change the already approved setup.\n")
			},
		},
		{
			name: "rename of a surviving task", wantErr: "surviving Task 2 must keep its path",
			change: func(t *testing.T, root string, s *flow.State) {
				from, to := nativeGuardTaskPath(*s, 2), s.TasksDir+"/02-renamed.md"
				if err := os.Rename(filepath.Join(root, filepath.FromSlash(from)), filepath.Join(root, filepath.FromSlash(to))); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "Task amendment cannot revise the spec", wantErr: "specification changed outside",
			change: func(t *testing.T, root string, s *flow.State) {
				writeFile(t, root, s.SpecPath, acceptanceSpec+"Add an unconfirmed prerequisite.\n")
			},
		},
		{
			name: "unapproved design content", wantErr: "retained design changed",
			change: func(t *testing.T, root string, s *flow.State) {
				writeFile(t, root, s.DesignPath, "# Different design\n")
			},
		},
		{
			name: "retained tasks cannot inherit a reconfigured suite", wantErr: "same quality policy",
			change: func(t *testing.T, root string, _ *flow.State) {
				writeFile(t, root, quality.PolicyPath, strings.Replace(nativeGuardPolicy, "go, test,", "go, test, -short,", 1))
			},
		},
		{
			name: "missing approved task", wantErr: "approved Task 2 is missing",
			change: func(t *testing.T, root string, s *flow.State) {
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(nativeGuardTaskPath(*s, 2)))); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, s := reorderedGuardFixture(t)
			if tt.change != nil {
				tt.change(t, root, &s)
			}
			report := Run(root, s, flow.EventTasksComplete)
			if tt.wantErr == "" {
				if !report.Passed() {
					t.Fatalf("confirmed revision could not leave Tasks: %+v", report.Failures())
				}
				return
			}
			if failure := failureNamed(report, "amendment-current"); failure == nil || !failure.BlocksRecovery || !strings.Contains(failure.Next, tt.wantErr) {
				t.Fatalf("expected non-overridable amendment check for %q, got %+v", tt.wantErr, report.Failures())
			}
		})
	}
}

func TestBuildUsesExactApprovedAmendedTaskDocuments(t *testing.T) {
	root, s := reorderedGuardFixture(t)
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	approved, err := quality.ContractVersion(p, c)
	if err != nil {
		t.Fatal(err)
	}
	s.Phase = flow.PhaseBuild
	if err := CheckAmendment(root, s); err == nil || !strings.Contains(err.Error(), "not the approved revision") {
		t.Fatalf("the draft started Build without approval: %v", err)
	}
	s.LatestAmendment().ApprovedPlan = approved
	if err := CheckAmendment(root, s); err != nil {
		t.Fatalf("approved plan refused: %v", err)
	}
	writeFile(t, root, nativeGuardTaskPath(s, 3), nativeGuardTask(3, "none"))
	rows, _, _, err := HandoffTasks(root, s)
	if err == nil || len(rows) != 0 || !strings.Contains(err.Error(), "not the approved revision") {
		t.Fatalf("handoff recommended work against an edited approved plan: %+v, %v", rows, err)
	}
	writeFile(t, root, nativeGuardTaskPath(s, 3), "## Task 3: Check the value\n")
	if err := CheckAmendment(root, s); err == nil || !strings.Contains(err.Error(), "mulix-tests") {
		t.Fatalf("invalid amended task contract accepted: %v", err)
	}
}

func TestLegacyAmendmentRequiresExplicitTaskOrder(t *testing.T) {
	for _, tt := range []struct {
		name    string
		order   []int
		wantErr string
	}{
		{name: "content amendment", wantErr: "cannot change the task set"},
		{name: "structural order of record", order: []int{2, 1}},
		{name: "order differs from approval", order: []int{2, 3, 1}, wantErr: "must match the approved task IDs"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			s, _ := buildFixture(t, root, twoTasks)
			var set *quality.TaskSet
			if tt.order != nil {
				set = &quality.TaskSet{Order: tt.order}
			}
			beginGuardAmendment(t, root, &s, flow.PhaseTasks, set, 0)
			writeFile(t, root, s.TasksPath, "## Task 2: CLI\n\n## Task 1: Parser\n")
			acceptanceFixture(t, root, &s)
			r := Run(root, s, flow.EventTasksComplete)
			if tt.wantErr == "" {
				if !r.Passed() {
					t.Fatalf("legacy plan rejected explicitly approved nonnumeric order: %+v", r.Failures())
				}
			} else if f := failureNamed(r, "amendment-current"); f == nil || !f.BlocksRecovery || !strings.Contains(f.Next, tt.wantErr) {
				t.Fatalf("legacy plan order was accepted or failed for the wrong reason: %+v", r.Failures())
			}
		})
	}
}

func TestClarificationAmendmentKeepsAcceptanceAndRetainsLegacyDesignApproval(t *testing.T) {
	root := t.TempDir()
	s, _ := buildFixture(t, root, twoTasks)
	s.DesignTrack, s.DesignApproved = flow.TrackBounded, true
	beginGuardAmendment(t, root, &s, flow.PhaseClarify, nil, 0)
	const answer = "\n## Clarifications\n- Q: How is the value exposed? → A: As an integer.\n"
	writeFile(t, root, s.SpecPath, acceptanceSpec+answer)
	if r := Run(root, s, flow.EventClarifyComplete); !r.Passed() {
		t.Fatalf("clarification that kept the existing acceptance was rejected: %+v", r.Failures())
	}
	next, err := flow.Apply(s, flow.EventClarifyComplete)
	if err != nil {
		t.Fatal(err)
	}
	if r := Run(root, next, flow.EventDesignApproved); !r.Passed() {
		t.Fatalf("clarification made previously approved legacy design require retroactive writing: %+v", r.Failures())
	}
	changed := strings.Replace(acceptanceSpec, "returns exactly two", "returns exactly three", 1) + answer
	writeFile(t, root, s.SpecPath, changed)
	if f := failureNamed(Run(root, s, flow.EventClarifyComplete), "amendment-current"); f == nil || !f.BlocksRecovery || !strings.Contains(f.Next, "cannot change acceptance criteria") {
		t.Fatalf("clarification approved new acceptance criteria: %+v", f)
	}
	s.SpecPath = "docs/specs/value/copied-spec.md"
	writeFile(t, root, s.SpecPath, acceptanceSpec+answer)
	if err := CheckAmendment(root, s); err == nil || !strings.Contains(err.Error(), "original specification path") {
		t.Fatalf("clarification approved a different authoritative artifact: %v", err)
	}
}

func TestArchiveFeedbackGuardRequiresAValidTargetAndPendingArchive(t *testing.T) {
	root := t.TempDir()
	s := flow.State{Change: "value", Phase: flow.PhaseArchive}
	if r := Run(root, s, flow.EventArchiveFeedback); r.Passed() {
		t.Fatal("accepted feedback without a confirmed target")
	}
	s.Integration = &integration.State{Target: integration.Target{Kind: "local", Repository: root, BaseRef: "refs/tags/main"}}
	if r := Run(root, s, flow.EventArchiveFeedback); r.Passed() {
		t.Fatal("accepted feedback with a tag instead of the exact target branch")
	}
	s.Integration.Target.BaseRef = "refs/heads/main"
	if r := Run(root, s, flow.EventArchiveFeedback); !r.Passed() {
		t.Fatalf("valid pending archive could not return for feedback: %+v", r.Failures())
	}
	s.Archived = true
	if r := Run(root, s, flow.EventArchiveFeedback); r.Passed() {
		t.Fatal("archived change could reopen on implementation feedback")
	}
}
