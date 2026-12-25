package cliutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func (f trackerFixture) load() flow.State {
	f.t.Helper()
	s, err := state.Load(f.root, f.s.Change)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f trackerFixture) stateBytes() string {
	f.t.Helper()
	return trackerRead(f.t, state.PathFor(f.root, f.s.Change))
}

func (f trackerFixture) calls(name string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.fake, name))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return string(b)
}

func (f trackerFixture) assertSyncBlocked(event string) {
	f.t.Helper()
	before, writes := f.stateBytes(), f.calls("posts")+f.calls("closes")
	if out, err := runPresetCLI(f.t, "guard", event); err == nil || !strings.Contains(err.Error(), "tracker sync") {
		f.t.Errorf("guard did not block %s on remote sync: %v\n%s", event, err, out)
	}
	if out, err := runPresetCLI(f.t, "state", "transition", event, "--force", "--reason", "recover fixture"); err == nil || !strings.Contains(err.Error(), "tracker sync") || strings.Contains(out, "readiness overridden") {
		f.t.Errorf("forced %s bypassed remote sync or ran readiness first: %v\n%s", event, err, out)
	}
	if f.stateBytes() != before || f.calls("posts")+f.calls("closes") != writes {
		f.t.Errorf("failed %s changed phase, readiness/evidence, or provider state", event)
	}
}

// confirm records the human's confirmation of the change's files as they are.
func (f trackerFixture) confirm() {
	f.t.Helper()
	s := f.load()
	confirmForTest(f.t, f.root, &s)
	saveStateForTest(f.t, f.root, s)
}

func (f trackerFixture) writeTwoTasks() {
	f.t.Helper()
	qualityCLIFile(f.t, f.root, f.s.TasksDir+"/01-value.md", issueTaskText(1, "Implement Value", "code", "TestValue"))
	qualityCLIFile(f.t, f.root, f.s.TasksDir+"/02-existing.md", issueTaskText(2, "Check Existing", "verification", "TestExisting"))
	qualityCLIFile(f.t, f.root, quality.PolicyPath, issueTaskPolicy)
}

func TestRemoteSyncBlocksForcedAdvance(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		phase      flow.Phase
		event      flow.Event
		setup      func(trackerFixture)
	}{
		{"unverified target", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) { f.writeTwoTasks() }},
		{"verified but unpublished", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.writeTwoTasks()
			s := f.load()
			s.Tracker.Target.ProjectID = "42"
			saveStateForTest(f.t, f.root, s)
		}},
		{"create is pending", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.writeTwoTasks()
			f.toTasks()
			f.confirm()
			f.t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "10")
			if _, err := f.run("publish"); err == nil || f.posts() != 1 {
				f.t.Fatal("fixture did not establish a pending create")
			}
		}},
		{"unreachable project", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			f.t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "1")
		}},
		{"wrong GitLab pin despite numeric Issue still resolvable", "gitlab", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			f.t.Setenv("MULIX_TRACKER_WORKFLOW_PROJECT", "77")
		}},
		{"missing Issue", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			f.setRemote(nil)
		}},
		{"Issue number reused", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			issues := f.remote()
			issues[0].ID++
			f.setRemote(issues)
		}},
		{"remote drift", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			issues := f.remote()
			issues[0].Body += "\nNew requirement.\n"
			f.setRemote(issues)
		}},
		{"local drift", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			qualityCLIFile(f.t, f.root, f.s.SpecPath, fakeTrackerSpec+"\nUnpublished answers.\n")
		}},
		{"task binding is pending", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.writeTwoTasks()
			f.toTasks()
			f.confirm()
			f.t.Setenv("MULIX_TRACKER_WORKFLOW_LOST_NUMBER", "12")
			if _, err := f.run("publish"); err == nil || f.posts() != 3 || f.load().Tracker.Issues[2].Published() {
				f.t.Fatal("fixture did not leave the last slot pending")
			}
		}},
		{"extra published task whose file was removed", "github", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			if err := os.Remove(filepath.Join(f.root, f.s.TasksDir, "02-existing.md")); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"bound task moved with identical content", "gitlab", flow.PhaseTasks, flow.EventTasksComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			if err := os.Rename(filepath.Join(f.root, f.s.TasksDir, "02-existing.md"), filepath.Join(f.root, f.s.TasksDir, "02-renamed.md")); err != nil {
				f.t.Fatal(err)
			}
		}},
		{"Build cannot audit an override past task drift", "github", flow.PhaseBuild, flow.EventBuildComplete, func(f trackerFixture) {
			f.publishTwoTasks()
			issues := f.remote()
			issues[2].Body += "\nUnreviewed edit.\n"
			f.setRemote(issues)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTrackerFixtureFor(t, tc.kind)
			tc.setup(f)
			s := f.load()
			s.Phase = tc.phase
			confirmForTest(t, f.root, &s) // of the files as they are, drifted or not
			saveStateForTest(t, f.root, s)
			if tc.phase != flow.PhaseBuild && !guard.Run(t.Context(), f.root, s, tc.event).Passed() {
				t.Fatalf("fixture did not satisfy ordinary readiness: %+v", guard.Run(t.Context(), f.root, s, tc.event).Failures())
			}
			f.assertSyncBlocked(string(tc.event))
		})
	}
}

func TestRemoteSyncRejectsEditorSaveDuringRead(t *testing.T) {
	for _, args := range [][]string{{"guard", "tasks-complete"}, {"state", "transition", "tasks-complete"}, {"state", "transition", "tasks-complete", "--force", "--reason", "recovery"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			f := newTrackerFixture(t)
			f.publishTwoTasks()
			s := f.load()
			before, writes := f.stateBytes(), f.calls("posts")+f.calls("closes")
			t.Setenv("MULIX_TRACKER_WORKFLOW_EDIT_ON_GET", filepath.Join(f.root, s.SpecPath))
			out, err := runPresetCLI(t, args...)
			if err == nil || !strings.Contains(err.Error(), "tracker sync") || strings.Contains(out, "readiness overridden") {
				t.Fatalf("editor save passed verified snapshot check: %v\n%s", err, out)
			}
			if f.stateBytes() != before || f.calls("posts")+f.calls("closes") != writes {
				t.Fatal("editor save changed state or wrote remotely")
			}
		})
	}
}

func TestRecheckTrackerInputsDetectsTaskSetChanges(t *testing.T) {
	for _, mutation := range []string{"edit", "rename", "add", "remove"} {
		t.Run(mutation, func(t *testing.T) {
			f := newTrackerFixture(t)
			f.writeTwoTasks()
			s := f.load()
			spec, err := quality.ReadProjectFile(f.root, s.SpecPath)
			if err != nil {
				t.Fatal(err)
			}
			tasks, err := quality.ReadTaskSnapshotInputs(s.QualityProject(f.root))
			if err != nil {
				t.Fatal(err)
			}
			verified := []verifiedTrackerSnapshot{{doc: quality.TaskDocument{Path: s.SpecPath, Markdown: spec}}}
			for _, doc := range tasks {
				verified = append(verified, verifiedTrackerSnapshot{doc: doc})
			}
			if err := recheckTrackerInputs(f.root, s, verified); err != nil {
				t.Fatal(err)
			}
			first := filepath.Join(f.root, filepath.FromSlash(tasks[0].Path))
			switch mutation {
			case "edit":
				err = os.WriteFile(first, append(tasks[0].Markdown, '\n'), 0644)
			case "rename":
				err = os.Rename(first, filepath.Join(filepath.Dir(first), "01-renamed.md"))
			case "add":
				err = os.WriteFile(filepath.Join(filepath.Dir(first), "03-new.md"), []byte("draft"), 0644)
			case "remove":
				err = os.Remove(first)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := recheckTrackerInputs(f.root, s, verified); err == nil {
				t.Fatalf("%s accepted", mutation)
			}
		})
	}
}

func TestRemoteSyncLeavesLocalReadinessOverridable(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishTwoTasks()
	if err := os.Remove(filepath.Join(f.root, quality.PolicyPath)); err != nil {
		t.Fatal(err)
	}
	before := f.stateBytes()
	if out, err := runPresetCLI(t, "guard", "tasks-complete"); err == nil || strings.Contains(err.Error(), "tracker sync") || !strings.Contains(out, "quality policy") || f.stateBytes() != before {
		t.Errorf("missing policy should be reported as ordinary read-only readiness: %v\n%s", err, out)
	}
	issues := f.remote()
	drifted := append([]fakeHostedIssue(nil), issues...)
	drifted[2].Body += "Unapplied remote edit.\n"
	f.setRemote(drifted)
	f.assertSyncBlocked("tasks-complete")
	f.setRemote(issues)
	const reason = "recover the local fixture with missing policy"
	if out, err := runPresetCLI(t, "state", "transition", "tasks-complete", "--force", "--reason", reason); err != nil {
		t.Fatalf("synced snapshots should allow ordinary readiness recovery: %v\n%s", err, out)
	}
	s := f.load()
	if s.Phase != flow.PhaseBuild || len(s.GuardOverrides) != 1 || s.GuardOverrides[0].Reason != reason || s.FinalRun != nil || len(s.TaskCommits) != 0 || f.posts() != 3 || f.calls("closes") != "" {
		t.Fatalf("ordinary override changed evidence or wrote to the tracker: phase=%s overrides=%v commits=%v", s.Phase, s.GuardOverrides, s.TaskCommits)
	}
}

// Before build the plan is a draft the human has yet to confirm, published or
// not. From build on a published text changes only through its Issue or an
// amendment, whichever name reaches the file.
func TestWorkflowProtectsPublishedTextsFromBuildOn(t *testing.T) {
	f := newTrackerFixture(t)
	decide := func(tool, rel string, want bool) {
		t.Helper()
		payload := fmt.Appendf(nil, `{"tool_name":%q,"tool_input":{"file_path":%q}}`, tool, rel)
		d := evaluatePreToolUse(t.Context(), f.root, payload).Decision
		if d.Allow != want || !want && !strings.Contains(d.Next, "mulix amend") {
			t.Errorf("%s %s: got %+v, want allow=%v (or how to change a published text)", tool, rel, d, want)
		}
	}
	decide("Write", f.s.SpecPath, true)
	qualityCommand(t, "state", "transition", "spec-complete")
	f.writeTwoTasks()
	first := f.s.TasksDir + "/01-value.md"
	texts := []string{f.s.SpecPath, first, f.s.TasksDir + "/02-existing.md"}
	for _, rel := range texts {
		decide("Edit", rel, true)
	}
	f.publish()
	for _, rel := range texts {
		decide("Edit", rel, true)
	}
	qualityCommand(t, "state", "transition", "tasks-complete")
	for _, rel := range texts {
		decide("Write", rel, false)
		decide("Edit", rel, false)
		decide("Read", rel, true)
	}
	alias := f.s.TasksDir + "/01-VALUE.md"
	original := filepath.Join(f.root, filepath.FromSlash(first))
	aliased := filepath.Join(f.root, filepath.FromSlash(alias))
	if _, err := os.Stat(aliased); os.IsNotExist(err) {
		// Model an alias that reaches the same file even on a case-sensitive FS.
		if err := os.Link(original, aliased); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	decide("Edit", alias, false)
}

// The tracker's Issues are checked again before verify-pass and archive, and
// only an archived change's Issues are closed.
func TestIssuesAreCheckedAgainAndCloseAfterTheArchive(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			host := "claude"
			if kind == "gitlab" {
				host = "codex"
			}
			f := fakeTrackerProject(t)
			qualityCommand(t, "_setup", "--host", host, "--tracker", kind, "--hostname", "tracker.example.test", "--project", "team/project")
			qualityCommand(t, "new", "Deliver value", "--global")
			id, err := state.Active(f.root)
			if err != nil || id == "" {
				t.Fatalf("new change not selected: %q %v", id, err)
			}
			f.s.Change = id
			f.s = f.load()
			t.Setenv("MULIX_TRACKER_WORKFLOW_CHANGE", id)
			qualityCLIFile(t, f.root, f.s.SpecPath, fakeTrackerSpec)
			// Test both a retained session binding and global fallback after archive.
			qualityCommand(t, "context", "mode", "session")
			if kind == "github" {
				qualityCommand(t, "state", "select", id)
			}
			denyClose := func(want string, args ...string) {
				t.Helper()
				before, writes := f.stateBytes(), f.calls("closes")+f.calls("comments")
				if out, err := f.run(append([]string{"close"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("close %v: %v, want %q\n%s", args, err, want, out)
				}
				if f.stateBytes() != before || f.calls("closes")+f.calls("comments") != writes {
					t.Fatalf("rejected close %v changed the change or the tracker", args)
				}
			}
			qualityCommand(t, "state", "transition", "spec-complete")
			f.writeTwoTasks()
			f.publish()
			qualityCommand(t, "state", "transition", "tasks-complete")
			qualityCLIFile(t, f.root, "go.mod", "module fixture\n\ngo 1.27.0\n")
			qualityCLIFile(t, f.root, "value_test.go", `package fixture
import "testing"
func TestValue(t *testing.T) { if Value()!=2 { t.Fatal("Value must equal two") } }
func TestExisting(t *testing.T) { if Value()!=2 { t.Fatal("Existing caller requires two") } }
func TestFinal(t *testing.T) { if Value()+1!=3 { t.Fatal("Composed result must be three") } }
`)
			buildValue(t, f.root)
			finishTask(t, f.root, 2)
			denyClose("archive", "--change", id) // a finished task closes nothing
			qualityCommand(t, "state", "transition", "build-complete")
			qualityCLIFile(t, f.root, f.s.ReportPath, "# Fixture review\n"+issueAcceptanceMap+"```mulix-review\nreviewer: test fixture reviewer\nresult: approved\naxes:\n  standards: approved\n  spec: approved\nblocking: []\n```\n")
			qualityCommand(t, "verify")
			issues := f.remote()
			changed := append([]fakeHostedIssue(nil), issues...)
			changed[2].Body += "\nOut-of-band change.\n"
			f.setRemote(changed)
			f.assertSyncBlocked("verify-pass")
			f.setRemote(issues)
			recordFixtureReview(t)
			qualityCommand(t, "state", "transition", "verify-pass")
			prepareLocalArchiveFixture(t, f.root)
			denyClose("archive", "--change", id) // the archive phase is not the archive
			f.setRemote(changed)
			f.assertSyncBlocked("archived")
			f.setRemote(issues)
			qualityCommand(t, "state", "transition", "archived")
			if active, _ := state.Active(f.root); active != "" || !f.load().Archived || f.calls("closes") != "" {
				t.Fatal("archive did not finish locally or closed an Issue by itself")
			}
			denyClose("--change ID")
			if kind == "github" {
				// An archived change is no route around another active binding.
				qualityCommand(t, "new", "Other work", "--session-id", "different-session")
				denyClose("select it first", "--change", id, "--session-id", "different-session")
			}
			changed = append([]fakeHostedIssue(nil), issues...)
			changed[0].ID++ // never close a replacement at the same number
			f.setRemote(changed)
			denyClose("Issue", "--change", id)
			f.setRemote(issues)
			before := f.stateBytes()
			f.success("close", "--change", id)
			for _, issue := range f.remote() {
				if issue.Status != "closed" {
					t.Errorf("Issue #%d is still %s", issue.Number, issue.Status)
				}
			}
			if f.stateBytes() != before || f.posts() != 3 {
				t.Fatal("closing changed the archived state or created an Issue")
			}
		})
	}
}

func TestTrackerVerifyFailRemainsLocalRecovery(t *testing.T) {
	for _, phase := range []flow.Phase{flow.PhaseVerify, flow.PhaseArchive} {
		t.Run(string(phase), func(t *testing.T) {
			f := newTrackerFixture(t)
			s := f.load()
			s.Phase, s.VerifyResult = phase, flow.VerifyFail
			saveStateForTest(t, f.root, s)
			t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "yes")
			qualityCommand(t, "guard", "verify-fail")
			qualityCommand(t, "state", "transition", "verify-fail")
			if got := f.load(); got.Phase != flow.PhaseBuild || got.VerifyFailures != 1 || f.calls("calls") != "" {
				t.Fatalf("local recovery failed or called remote: %+v, %s", got, f.calls("calls"))
			}
		})
	}
}

func TestMarkdownChangeContinuesWithoutProvider(t *testing.T) {
	f := newTrackerFixture(t)
	t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "yes")
	f.writeTwoTasks()
	f.toTasks()
	markdown := setupIssueQualityCLI(t, f.root, "local", flow.PhaseTasks)
	for _, item := range []struct{ change, kind string }{{markdown.Change, "markdown"}, {f.s.Change, "github"}} {
		qualityCommand(t, "state", "select", item.change)
		if out := qualityCommand(t, "state", "show"); !strings.Contains(out, "tracker:       "+item.kind+"\n") {
			t.Errorf("change %s has no tracker mode for the phase skill: %s", item.change, out)
		}
		out := qualityCommand(t, "approve")
		if publishes := strings.Contains(out, "mulix tracker publish"); publishes != (item.kind == "github") {
			t.Errorf("approve names the wrong next step for a %s change:\n%s", item.kind, out)
		}
		if item.change == f.s.Change {
			f.assertSyncBlocked("tasks-complete")
			continue
		}
		qualityCommand(t, "state", "transition", "tasks-complete")
		for _, args := range [][]string{{"publish"}, {"close", "--change", item.change}} {
			if _, err := f.run(args...); err == nil {
				t.Fatalf("a local change has no Issue to %s", args[0])
			}
		}
	}
	if f.calls("calls") != "" {
		t.Fatal("a local change or an unverified target invoked a remote")
	}
}
