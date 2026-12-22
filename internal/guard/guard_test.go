package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func TestRun_SpecCompleteNeedsTheSpec(t *testing.T) {
	root := t.TempDir()
	s := flow.New("x", "")
	report := Run(root, s, flow.EventSpecComplete)
	if f := failureNamed(report, "acceptance-criteria-present"); f == nil || !strings.Contains(f.Next, "Write the spec at "+s.SpecPath) {
		t.Fatalf("a missing specification must fail its acceptance check: %+v", report)
	}
	missing := s
	missing.SpecPath = ""
	if f := failureNamed(Run(root, missing, flow.EventSpecComplete), "acceptance-criteria-present"); f == nil || !strings.Contains(f.Next, "No spec path") {
		t.Fatal("an unrecorded spec path must fail the acceptance check")
	}
	writeFile(t, root, s.SpecPath, "# Placeholder spec\n")
	if Run(root, s, flow.EventSpecComplete).Passed() {
		t.Fatal("spec without testable acceptance accepted")
	}

	writeFile(t, root, s.SpecPath, fixtureSpec)
	s.SpecApproved, s.DesignTrack = true, flow.TrackArchitectural
	if report := Run(root, s, flow.EventSpecComplete); !report.Passed() {
		t.Fatalf("expected guard to pass, failures: %+v", report.Failures())
	}
}

func TestRun_UsesDeclaredGuardRefs(t *testing.T) {
	original := flow.Table
	flow.Table = append([]flow.Transition(nil), original...)
	t.Cleanup(func() { flow.Table = original })
	for i := range flow.Table {
		if flow.Table[i].Event == flow.EventSpecComplete {
			flow.Table[i].GuardRefs = []string{"not-registered"}
		}
	}
	report := Run(t.TempDir(), flow.New("001-x", ""), flow.EventSpecComplete)
	if report.Passed() || len(report.Results) != 1 || report.Results[0].Name != "not-registered" {
		t.Fatalf("unregistered declared guard must fail: %+v", report)
	}
}

func TestRun_RejectsIllegalPhaseEvent(t *testing.T) {
	for _, event := range []flow.Event{flow.EventBuildComplete, "unknown-event"} {
		report := Run(t.TempDir(), flow.New("001-x", ""), event)
		if report.Passed() || len(report.Results) != 1 || report.Results[0].Name != "legal-transition" {
			t.Fatalf("illegal event %q must fail before readiness checks: %+v", event, report)
		}
	}
}

func TestRun_AllTransitionsUseDeclaredOrder(t *testing.T) {
	for _, transition := range flow.Table {
		t.Run(string(transition.From)+"/"+string(transition.Event), func(t *testing.T) {
			s := flow.New("001-x", "")
			s.Phase = transition.From
			report := Run(t.TempDir(), s, transition.Event)
			if len(report.Results) != len(transition.GuardRefs) {
				t.Fatalf("got %d results for %v", len(report.Results), transition.GuardRefs)
			}
			seen := map[string]bool{}
			for i, name := range transition.GuardRefs {
				if seen[name] {
					t.Fatalf("duplicate guard %q", name)
				}
				seen[name] = true
				if report.Results[i].Name != name {
					t.Fatalf("result %d = %q, want %q", i, report.Results[i].Name, name)
				}
			}
		})
	}
}

func TestRun_LegalTransitionWithNoGuardsPasses(t *testing.T) {
	original := flow.Table
	flow.Table = append([]flow.Transition(nil), original...)
	t.Cleanup(func() { flow.Table = original })
	for i := range flow.Table {
		if flow.Table[i].Event == flow.EventSpecComplete {
			flow.Table[i].GuardRefs = nil
		}
	}
	report := Run(t.TempDir(), flow.New("001-x", ""), flow.EventSpecComplete)
	if !report.Passed() || len(report.Results) != 0 {
		t.Fatalf("explicit empty guard list should pass: %+v", report)
	}
}

func TestGuardRegistry_CoversEveryDeclaredCheck(t *testing.T) {
	used := map[string]bool{}
	for _, transition := range flow.Table {
		for _, name := range transition.GuardRefs {
			if checksByName[name] == nil {
				t.Fatalf("transition %q references unregistered guard %q", transition.Event, name)
			}
			used[name] = true
		}
	}
	for name := range checksByName {
		if !used[name] {
			t.Fatalf("unreferenced guard %q", name)
		}
	}
}

// writeFile writes rel (slash-separated) under root.
func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

const fixtureSpec = "# Spec: value returns two\n\n## Problem Statement\n\nCallers cannot get two.\n\n## Solution\n\nReturn two.\n\n## User Stories\n\n1. As a caller, I want two, so that I can use it.\n\n## Acceptance criteria\n\n- **AC-001** (US 1) Value returns exactly two.\n\n## Implementation Decisions\n\n- The value module returns two.\n\n## Testing Decisions\n\n- **Value seam**: the public function.\n\n## Out of Scope\n\n- Other values.\n\n## Further Notes\n\n- None.\n"

const fixturePolicy = "schema: mulix.quality.v1\nsuites:\n  - id: unit\n    command: [go, test, -json, -count=1, ./...]\n    cwd: .\n    format: go-json\n"

func taskTitle(id int) string {
	return fmt.Sprintf("value: check %d still returns two", id)
}

// taskCard writes a task card. dependency is "none" or a list such as
// "Task 1, Task 2", written as the blockers' titles; prose joins What to build.
func taskCard(id int, dependency string, prose ...string) string {
	blocked := quality.NoBlockers + "\n"
	if dependency != "none" {
		blocked = ""
		for item := range strings.SplitSeq(dependency, ", ") {
			var n int
			if _, err := fmt.Sscanf(item, "Task %d", &n); err != nil {
				panic("bad fixture dependency " + item)
			}
			blocked += "- " + taskTitle(n) + "\n"
		}
	}
	what := strings.Join(append([]string{"Check that Value still returns two."}, prose...), "\n")
	return "# " + taskTitle(id) + "\n\n## What to build\n\n" + what + "\n\n## Acceptance criteria\n\n" +
		"- [ ] AC-001 Value returns exactly two.\n\n## Blocked by\n\n" + blocked
}

func taskPath(s flow.State, id int) string {
	return fmt.Sprintf("%s/%02d-value.md", s.TasksDir, id)
}

// buildFixture is a change in build whose plan has one task per dependency.
func buildFixture(t *testing.T, dependencies ...string) (root string, s flow.State) {
	t.Helper()
	root = t.TempDir()
	s = flow.New("value", "")
	s.Phase, s.ExecutionMethod = flow.PhaseBuild, flow.ExecInline
	writeFile(t, root, s.SpecPath, fixtureSpec)
	writeFile(t, root, quality.PolicyPath, fixturePolicy)
	writeFile(t, root, "go.mod", "module fixture\n\ngo 1.27.0\n")
	writeFile(t, root, "value.go", "package fixture\nfunc Value() int { return 2 }\n")
	writeFile(t, root, "value_test.go", "package fixture\nimport \"testing\"\nfunc TestValue(t *testing.T) { if Value() != 2 { t.Fatal(\"expected Value() to be two\") } }\n")
	for i, dep := range dependencies {
		writeFile(t, root, taskPath(s, i+1), taskCard(i+1, dep))
	}
	return root, s
}

func failureNamed(report Report, name string) *Result {
	for _, f := range report.Failures() {
		if f.Name == name {
			return &f
		}
	}
	return nil
}

func TestRun_TasksCompleteReadsTheTaskCards(t *testing.T) {
	root, s := buildFixture(t, "none", "Task 1")
	s.Phase = flow.PhaseTasks
	if report := Run(root, s, flow.EventTasksComplete); !report.Passed() {
		t.Fatalf("expected pass, failures: %+v", report.Failures())
	}
	for _, tc := range []struct {
		name string
		edit func()
	}{
		{"unmapped card", func() { writeFile(t, root, taskPath(s, 2), "## Task 2: no sections\n") }},
		{"unknown blocker", func() {
			writeFile(t, root, taskPath(s, 2), strings.Replace(taskCard(2, "Task 1"), taskTitle(1), "value: not planned", 1))
		}},
		{"gapped numbering", func() { writeFile(t, root, taskPath(s, 4), taskCard(4, "none")) }},
		{"no cards", func() {
			if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(s.TasksDir))); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		tc.edit()
		if failureNamed(Run(root, s, flow.EventTasksComplete), "tasks-have-task-sections") == nil {
			t.Errorf("%s: the plan passed", tc.name)
		}
		writeFile(t, root, taskPath(s, 2), taskCard(2, "Task 1"))
	}
}

func designFixture() flow.State {
	s := flow.New("001-x", "")
	s.Phase = flow.PhaseDesign
	s.DesignTrack = flow.TrackBounded
	s.DesignApproved = true
	return s
}

func TestRun_DesignApprovedPassesForApprovedBoundedDesign(t *testing.T) {
	root := t.TempDir()
	s := designFixture()
	s.DesignPath = ".mulix/.runtime/001-x/specs/short-design.md"
	writeFile(t, root, s.DesignPath, "# Approved bounded design\n")
	if report := Run(root, s, flow.EventDesignApproved); !report.Passed() {
		t.Fatalf("expected pass, failures: %+v", report.Failures())
	}
}

func TestRun_DesignApprovedRequiresTrack(t *testing.T) {
	root := t.TempDir()
	s := designFixture()
	s.DesignTrack = ""
	if failureNamed(Run(root, s, flow.EventDesignApproved), "design-approved") == nil {
		t.Fatal("expected design-approved to fail without a classified track")
	}
}

func TestRun_DesignApprovedRequiresExplicitApproval(t *testing.T) {
	root := t.TempDir()
	s := designFixture()
	s.DesignApproved = false
	if failureNamed(Run(root, s, flow.EventDesignApproved), "design-approved") == nil {
		t.Fatal("expected design-approved to fail without an explicit approval")
	}
}

func TestRun_DesignApprovedArchitecturalNeedsDesignDocInRuntime(t *testing.T) {
	root := t.TempDir()
	s := designFixture()
	s.DesignTrack = flow.TrackArchitectural

	if failureNamed(Run(root, s, flow.EventDesignApproved), "design-approved") == nil {
		t.Fatal("expected the architectural track to require a design doc")
	}

	// A design doc outside the change's runtime specs dir doesn't count.
	writeFile(t, root, "docs/login-design.md", "# Design\n")
	s.DesignPath = "docs/login-design.md"
	if failureNamed(Run(root, s, flow.EventDesignApproved), "design-approved") == nil {
		t.Fatal("expected a design doc outside .mulix/.runtime/<change>/specs/ to be rejected")
	}

	writeFile(t, root, ".mulix/.runtime/001-x/specs/2026-01-01-login-design.md", "# Design\n")
	s.DesignPath = ".mulix/.runtime/001-x/specs/2026-01-01-login-design.md"
	if report := Run(root, s, flow.EventDesignApproved); !report.Passed() {
		t.Fatalf("expected pass with the design doc in place, failures: %+v", report.Failures())
	}
}

// The execution method defaults from the track (ADR 0010); only an
// unclassified change with no recorded method fails.
func TestRun_BuildCompleteUsesTheTracksExecutionMethod(t *testing.T) {
	root, s := buildFixture(t, "none")
	s.ExecutionMethod, s.DesignTrack = "", ""
	if failureNamed(Run(root, s, flow.EventBuildComplete), "execution-method-chosen") == nil {
		t.Fatal("expected execution-method-chosen to fail with no method and no track")
	}
	for track, want := range map[flow.DesignTrack]flow.ExecutionMethod{flow.TrackBounded: flow.ExecInline, flow.TrackArchitectural: flow.ExecSubagentDriven} {
		s.DesignTrack = track
		if s.Execution() != want || failureNamed(Run(root, s, flow.EventBuildComplete), "execution-method-chosen") != nil {
			t.Fatalf("%s should default to %s, got %q", track, want, s.Execution())
		}
	}
	s.ExecutionMethod = flow.ExecParallel
	if s.Execution() != flow.ExecParallel {
		t.Fatal("a recorded method wins over the default")
	}
}

// design-skipped records the bounded track, but never moves a confirmed or
// amended architectural change down; spec-complete always records
// architectural.
func TestSpecifyExitsRecordTheDesignTrack(t *testing.T) {
	root := t.TempDir()
	s := flow.New("001-x", "")
	s.DesignTrack = flow.TrackArchitectural
	if failureNamed(Run(root, s, flow.EventDesignSkipped), "design-track-bounded") != nil {
		t.Fatal("an unconfirmed architectural spec may still be reclassified bounded")
	}
	s.SpecApproved = true
	if failureNamed(Run(root, s, flow.EventDesignSkipped), "design-track-bounded") == nil {
		t.Fatal("a confirmed architectural change must not take design-skipped")
	}
	next, err := flow.Apply(flow.New("001-x", ""), flow.EventDesignSkipped)
	if err != nil || next.DesignTrack != flow.TrackBounded {
		t.Fatalf("design-skipped must record bounded: %v %+v", err, next.DesignTrack)
	}
	bounded := flow.New("001-x", "")
	bounded.DesignTrack = flow.TrackBounded
	next, err = flow.Apply(bounded, flow.EventSpecComplete)
	if err != nil || next.DesignTrack != flow.TrackArchitectural {
		t.Fatalf("spec-complete must record architectural: %v %+v", err, next.DesignTrack)
	}
}

// A report or a recorded result is no evidence: verify-pass and archive read
// the final run.
func TestVerifyPassAndArchiveNeedTheFinalRun(t *testing.T) {
	root, s := buildFixture(t, "none")
	s.Phase, s.VerifyResult = flow.PhaseVerify, flow.VerifyPass
	writeFile(t, root, s.ReportPath, "All tests passed (not actually executed).\n")
	if failureNamed(Run(root, s, flow.EventVerifyPass), "verification-evidence-current") == nil {
		t.Fatal("manual pass accepted without runner evidence")
	}
	s.Phase, s.ArchiveConfirmation = flow.PhaseArchive, flow.ArchiveConfirmed
	if failureNamed(Run(root, s, flow.EventArchived), "verification-evidence-current") == nil {
		t.Fatal("unverified change normally archived")
	}
}

func TestRun_ArchiveRequiresExplicitConfirmation(t *testing.T) {
	root := t.TempDir()
	s := flow.New("x", "")
	s.Phase = flow.PhaseArchive
	s.ArchiveConfirmation = flow.ArchivePending

	report := Run(root, s, flow.EventArchived)
	if report.Passed() {
		t.Fatal("expected guard to fail without explicit archive confirmation")
	}
}

func TestArchiveConfirmedTakesTheForgeRequestAsTheChoice(t *testing.T) {
	forge := integration.Target{Kind: "github", BaseRef: "refs/heads/main"}
	local := integration.Target{Kind: "local", BaseRef: "refs/heads/main"}
	for _, tc := range []struct {
		name         string
		confirmation flow.ArchiveConfirmation
		in           *integration.State
		pass         bool
	}{
		{"no integration", flow.ArchivePending, nil, false},
		{"forge without a linked request", flow.ArchivePending, &integration.State{Target: forge}, false},
		{"forge with a linked request", flow.ArchivePending, &integration.State{Target: forge, Request: &integration.Request{ID: "PR_1", Number: "5"}}, true},
		{"local merge", flow.ArchivePending, &integration.State{Target: local, Request: &integration.Request{ID: "PR_1", Number: "5"}}, false},
		{"local merge confirmed", flow.ArchiveConfirmed, &integration.State{Target: local}, true},
	} {
		s := flow.New("x", "")
		s.Phase, s.ArchiveConfirmation, s.Integration = flow.PhaseArchive, tc.confirmation, tc.in
		if got := checkArchiveConfirmed("", s); got.Pass != tc.pass || (!got.Pass && !strings.Contains(got.Next, "archive_confirmation confirmed")) {
			t.Errorf("%s: %+v, want pass=%t", tc.name, got, tc.pass)
		}
	}
}
