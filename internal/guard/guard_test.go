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
	report := Run(t.Context(), root, s, flow.EventSpecComplete)
	if f := failureNamed(report, "acceptance-criteria-present"); f == nil || !strings.Contains(f.Next, "Write the spec at "+s.SpecPath) {
		t.Fatalf("a missing specification must fail its acceptance check: %+v", report)
	}
	missing := s
	missing.SpecPath = ""
	if f := failureNamed(Run(t.Context(), root, missing, flow.EventSpecComplete), "acceptance-criteria-present"); f == nil || !strings.Contains(f.Next, "No spec path") {
		t.Fatal("an unrecorded spec path must fail the acceptance check")
	}
	writeFile(t, root, s.SpecPath, "# Placeholder spec\n")
	if Run(t.Context(), root, s, flow.EventSpecComplete).Passed() {
		t.Fatal("spec without testable acceptance accepted")
	}

	writeFile(t, root, s.SpecPath, fixtureSpec)
	if report := Run(t.Context(), root, s, flow.EventSpecComplete); !report.Passed() {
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
	report := Run(t.Context(), t.TempDir(), flow.New("001-x", ""), flow.EventSpecComplete)
	if report.Passed() || len(report.Results) != 1 || report.Results[0].Name != "not-registered" {
		t.Fatalf("unregistered declared guard must fail: %+v", report)
	}
}

func TestRun_RejectsIllegalPhaseEvent(t *testing.T) {
	for _, event := range []flow.Event{flow.EventBuildComplete, "unknown-event"} {
		report := Run(t.Context(), t.TempDir(), flow.New("001-x", ""), event)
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
			report := Run(t.Context(), t.TempDir(), s, transition.Event)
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
	report := Run(t.Context(), t.TempDir(), flow.New("001-x", ""), flow.EventSpecComplete)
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
	s.Phase = flow.PhaseBuild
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

// approve records the human's confirmation of the change's files as they are.
func approve(t *testing.T, root string, s *flow.State) {
	t.Helper()
	inputs, err := quality.ReadAmendmentInputs(s.QualityProject(root))
	if err != nil {
		t.Fatal(err)
	}
	s.Approval = &flow.Approval{Inputs: inputs}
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
	approve(t, root, &s)
	if report := Run(t.Context(), root, s, flow.EventTasksComplete); !report.Passed() {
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
		if failureNamed(Run(t.Context(), root, s, flow.EventTasksComplete), "tasks-have-task-sections") == nil {
			t.Errorf("%s: the plan passed", tc.name)
		}
		writeFile(t, root, taskPath(s, 2), taskCard(2, "Task 1"))
	}
}

// single-task leaves specify with the confirmed spec as the whole plan, so
// nothing else may hold one and the suites must be declared already.
func TestSingleTaskNeedsAConfirmedSpecThatIsTheWholePlan(t *testing.T) {
	root, s := buildFixture(t)
	s.Phase = flow.PhaseSpecify
	if f := failureNamed(Run(t.Context(), root, s, flow.EventSingleTask), DeliveryApproved); f == nil {
		t.Fatal("an unconfirmed spec left specify")
	}
	approve(t, root, &s)
	if report := Run(t.Context(), root, s, flow.EventSingleTask); !report.Passed() {
		t.Fatalf("a confirmed spec could not become the one task: %+v", report.Failures())
	}
	refused := func(when, want string) {
		t.Helper()
		if f := failureNamed(Run(t.Context(), root, s, flow.EventSingleTask), "spec-is-the-task"); f == nil || !f.BlocksRecovery || !strings.Contains(f.Next, want) {
			t.Errorf("%s: %+v, want a refusal recovery cannot force, naming %q", when, f, want)
		}
	}
	writeFile(t, root, taskPath(s, 1), taskCard(1, "none"))
	refused("a task card", "no task card")
	if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(s.TasksDir))); err != nil {
		t.Fatal(err)
	}
	s.Amendments = []flow.Amendment{{Before: quality.AmendmentInputs{Tasks: []quality.TaskInput{{Number: 1}}}}}
	refused("cards before an amendment", "already has a task plan")
	s.Amendments = nil
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(quality.PolicyPath))); err != nil {
		t.Fatal(err)
	}
	refused("no quality policy", filepath.FromSlash(quality.PolicyPath))
}

// The confirmation covers the exact spec and cards the human read. Entering
// build, publishing and verify-pass all stop once one of them differs, and
// recovery cannot stand in for the human.
func TestDeliveryConfirmationHoldsOnlyForTheConfirmedTexts(t *testing.T) {
	const spec, first, second = "spec.md", "issues/01-value.md", "issues/02-value.md"
	for _, tc := range []struct {
		name, changed string
		phase         flow.Phase
		event         flow.Event
		edit          func(root string, s flow.State)
	}{
		{"spec before a single task", spec, flow.PhaseSpecify, flow.EventSingleTask, func(root string, s flow.State) {
			writeFile(t, root, s.SpecPath, fixtureSpec+"\nOne more promise.\n")
		}},
		{"card before build", second, flow.PhaseTasks, flow.EventTasksComplete, func(root string, s flow.State) {
			writeFile(t, root, taskPath(s, 2), taskCard(2, "Task 1", "And one more thing."))
		}},
		{"spec before build", spec, flow.PhaseTasks, flow.EventTasksComplete, func(root string, s flow.State) {
			writeFile(t, root, s.SpecPath, fixtureSpec+"\nOne more promise.\n")
		}},
		{"card in verify", first, flow.PhaseVerify, flow.EventVerifyPass, func(root string, s flow.State) {
			writeFile(t, root, taskPath(s, 1), taskCard(1, "none", "And one more thing."))
		}},
		{"added card in verify", "issues/03-value.md", flow.PhaseVerify, flow.EventVerifyPass, func(root string, s flow.State) {
			writeFile(t, root, taskPath(s, 3), taskCard(3, "none"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dependencies := []string{"none", "Task 1"}
			if tc.event == flow.EventSingleTask {
				dependencies = nil
			}
			root, s := buildFixture(t, dependencies...)
			s.Phase = tc.phase
			refused := func(want ...string) {
				t.Helper()
				f := failureNamed(Run(t.Context(), root, s, tc.event), DeliveryApproved)
				if f == nil || !f.BlocksRecovery {
					t.Fatalf("the confirmation was not required, or recovery can skip it: %+v", f)
				}
				for _, part := range want {
					if !strings.Contains(f.Next, part) {
						t.Fatalf("the refusal should name %q: %s", part, f.Next)
					}
				}
				if err := CheckApproval(root, s); err == nil || err.Error() != f.Next {
					t.Fatalf("publishing asks a different question: %v", err)
				}
			}
			refused("the human has not confirmed this delivery", "mulix approve")
			approve(t, root, &s)
			if f := failureNamed(Run(t.Context(), root, s, tc.event), DeliveryApproved); f != nil {
				t.Fatalf("the confirmed texts were refused: %+v", f)
			}
			tc.edit(root, s)
			again := "run mulix approve again"
			if tc.phase == flow.PhaseVerify {
				again = "mulix amend"
			}
			refused("changed since the human confirmed", tc.changed, again)
		})
	}
}

// A report or a recorded result is no evidence: verify-pass and archive read
// the final run.
func TestVerifyPassAndArchiveNeedTheFinalRun(t *testing.T) {
	root, s := buildFixture(t, "none")
	s.Phase, s.VerifyResult = flow.PhaseVerify, flow.VerifyPass
	writeFile(t, root, s.ReportPath, "All tests passed (not actually executed).\n")
	if failureNamed(Run(t.Context(), root, s, flow.EventVerifyPass), "verification-evidence-current") == nil {
		t.Fatal("manual pass accepted without runner evidence")
	}
	s.Phase, s.ArchiveConfirmation = flow.PhaseArchive, flow.ArchiveConfirmed
	if failureNamed(Run(t.Context(), root, s, flow.EventArchived), "verification-evidence-current") == nil {
		t.Fatal("unverified change normally archived")
	}
}

func TestRun_ArchiveRequiresExplicitConfirmation(t *testing.T) {
	root := t.TempDir()
	s := flow.New("x", "")
	s.Phase = flow.PhaseArchive
	s.ArchiveConfirmation = flow.ArchivePending

	report := Run(t.Context(), root, s, flow.EventArchived)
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
		if got := checkArchiveConfirmed(t.Context(), "", s); got.Pass != tc.pass || (!got.Pass && !strings.Contains(got.Next, "archive_confirmation confirmed")) {
			t.Errorf("%s: %+v, want pass=%t", tc.name, got, tc.pass)
		}
	}
}
