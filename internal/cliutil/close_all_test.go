package cliutil

import (
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

// After archive, one confirmed plan closes every bound task Issue and then
// the spec Issue. A changed body invalidates the plan, and a failed close
// leaves the local archive as it was.
func TestCloseAllAfterArchiveUsesOneToken(t *testing.T) {
	for _, kind := range []string{"github", "gitlab"} {
		t.Run(kind, func(t *testing.T) {
			f := newTrackerFixtureFor(t, kind)
			f.publishSpec()
			f.writeTwoTasks()
			s := f.load()
			s.Phase = flow.PhaseTasks
			saveStateForTest(t, f.root, s)
			f.publishTasks()

			if out, err := f.run("close", "all", "--change", f.s.Change, "--dry-run"); err == nil || !strings.Contains(err.Error(), "archived") {
				t.Fatalf("batch close must wait for archive: %v\n%s", err, out)
			}
			if out, err := f.run("close", "all", "--dry-run"); err == nil || !strings.Contains(err.Error(), "--change") {
				t.Fatalf("batch close names the archived change explicitly: %v\n%s", err, out)
			}
			s = f.load()
			s.Phase, s.Archived = flow.PhaseArchive, true
			saveStateForTest(t, f.root, s)

			preview := f.success("close", "all", "--change", f.s.Change, "--dry-run")
			issues := f.remote()
			task1, task2, spec := strings.Index(preview, "Close task-1 Issue #"+itoa(issues[1].Number)), strings.Index(preview, "Close task-2 Issue #"+itoa(issues[2].Number)), strings.Index(preview, "Close spec Issue #"+itoa(issues[0].Number))
			if task1 < 0 || task2 < task1 || spec < task2 || strings.Count(preview, "Token: ") != 1 {
				t.Fatalf("the plan should list both tasks, then the spec, under one token:\n%s", preview)
			}
			token := trackerTestToken.FindStringSubmatch(preview)[1]

			changed := append([]fakeHostedIssue(nil), issues...)
			changed[2].Body += "\nEdited after the preview.\n"
			f.setRemote(changed)
			if out, err := f.run("close", "all", "--change", f.s.Change, "--expect", token); err == nil || f.calls("closes") != "" {
				t.Fatalf("a changed Issue must invalidate the plan before any close: %v\n%s", err, out)
			}
			f.setRemote(issues)

			before := f.stateBytes()
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "1")
			if out, err := f.run("close", "all", "--change", f.s.Change, "--expect", token); err == nil || !strings.Contains(err.Error(), "local change state was not modified") {
				t.Fatalf("a failed close must report it and leave the archive: %v\n%s", err, out)
			}
			t.Setenv("MULIX_TRACKER_WORKFLOW_CLOSE_FAIL", "")
			if f.stateBytes() != before || !f.load().Archived {
				t.Fatal("a failed batch close changed the local archive")
			}

			out := f.success("close", "all", "--change", f.s.Change, "--expect", f.token("close", "all", "--change", f.s.Change, "--dry-run"))
			if !strings.Contains(out, "Closed 3 Issues") {
				t.Fatalf("expected all three Issues closed:\n%s", out)
			}
			for _, issue := range f.remote() {
				if issue.Status != "closed" {
					t.Errorf("Issue #%d is still %s", issue.Number, issue.Status)
				}
			}
			if f.stateBytes() != before {
				t.Fatal("closing Issues must not change the local archive")
			}
		})
	}
}
