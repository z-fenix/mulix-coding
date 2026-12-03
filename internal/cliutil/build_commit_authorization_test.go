package cliutil

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// A v2 change records one local commit authorization in build. It shows in
// state and handoff, and it confirms no integration target, preparation or
// request: those keep their own preview and confirmation.
func TestV2BuildRecordsCommitAuthorizationOnce(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	if out, err := runPresetCLI(t, "new", "commit once"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	statePath := state.PathFor(root, id)
	original, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err == nil {
		t.Fatalf("commit authorization belongs to tasks or build, not specify: %s", out)
	}
	inBuild := regexp.MustCompile(`(?m)^phase: \w+$`).ReplaceAll(original, []byte("phase: build"))
	if err := os.WriteFile(statePath, inBuild, 0o644); err != nil {
		t.Fatal(err)
	}
	show := func() string {
		t.Helper()
		out, err := runPresetCLI(t, "state", "show")
		if err != nil {
			t.Fatalf("state show: %v %s", err, out)
		}
		return out
	}
	if !regexp.MustCompile(`(?m)^commit_authorized: false$`).MatchString(show()) {
		t.Fatalf("v2 state should report no commit authorization yet:\n%s", show())
	}
	if out, err := runPresetCLI(t, "handoff"); err != nil || !strings.Contains(out, "commits: not authorized; ask once before committing task work\n") {
		t.Fatalf("handoff should ask for commit authorization: %v\n%s", err, out)
	}
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "maybe"); err == nil {
		t.Fatalf("commit authorization needs an explicit boolean: %s", out)
	}
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err != nil {
		t.Fatalf("record commit authorization: %v %s", err, out)
	}
	if !regexp.MustCompile(`(?m)^commit_authorized: true$`).MatchString(show()) {
		t.Fatalf("v2 state should report the commit authorization:\n%s", show())
	}
	out, err := runPresetCLI(t, "handoff")
	if err != nil || !strings.Contains(out, "commits: authorized on this change's branch; push, PR and merge need their own approval\n") {
		t.Fatalf("handoff should carry the commit authorization: %v\n%s", err, out)
	}

	// Integration happens in archive; the build authorization carries over
	// but confirms nothing there.
	authorized, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	inArchive := regexp.MustCompile(`(?m)^phase: build$`).ReplaceAll(authorized, []byte("phase: archive"))
	if err := os.WriteFile(statePath, inArchive, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, "integration", "target", "local", "main"); err == nil || !strings.Contains(err.Error(), "--dry-run") {
		t.Fatalf("a target still needs its own preview: %v %s", err, out)
	}
	for _, args := range [][]string{{"integration", "prepare"}, {"integration", "link", "1"}} {
		if out, err := runPresetCLI(t, args...); err == nil || !strings.Contains(err.Error(), "confirm an integration target first") {
			t.Fatalf("%v must still require a confirmed target: %v %s", args, err, out)
		}
	}
	s, err := state.Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Integration != nil || !s.CommitAuthorized {
		t.Fatalf("commit authorization must persist without recording a target: %+v", s)
	}

	v1 := regexp.MustCompile(`(?m)^workflow: v2\n`).ReplaceAll(inBuild, nil)
	if err := os.WriteFile(statePath, v1, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err == nil {
		t.Fatalf("v1 changes keep per-commit authorization: %s", out)
	}
	if strings.Contains(show(), "commit_authorized") {
		t.Fatalf("v1 state show is unchanged:\n%s", show())
	}
}

// The v2 task confirmation can carry the commit authorization, so build does
// not ask again. Other phases still refuse it, and v1 changes keep
// per-commit authorization.
func TestV2TaskConfirmationRecordsCommitAuthorization(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	if out, err := runPresetCLI(t, "new", "commit with tasks"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	statePath := state.PathFor(root, id)
	original, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	phaseLine := regexp.MustCompile(`(?m)^phase: \w+$`)
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(statePath, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, phase := range []string{"design", "archive"} {
		write(phaseLine.ReplaceAll(original, []byte("phase: "+phase)))
		if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err == nil {
			t.Fatalf("commit authorization recorded in %s: %s", phase, out)
		}
	}
	inTasks := phaseLine.ReplaceAll(original, []byte("phase: tasks"))
	write(inTasks)
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err != nil {
		t.Fatalf("record commit authorization with the task confirmation: %v %s", err, out)
	}
	authorized, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	write(phaseLine.ReplaceAll(authorized, []byte("phase: build")))
	out, err := runPresetCLI(t, "handoff")
	if err != nil || !strings.Contains(out, "commits: authorized on this change's branch; push, PR and merge need their own approval\n") {
		t.Fatalf("build should carry the task confirmation's authorization: %v\n%s", err, out)
	}

	write(regexp.MustCompile(`(?m)^workflow: v2\n`).ReplaceAll(inTasks, nil))
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err == nil {
		t.Fatalf("v1 changes keep per-commit authorization: %s", out)
	}
}

// Parallel execution integrates each task as commits, so it needs a v2
// change with commit authorization.
func TestParallelExecutionNeedsCommitAuthorization(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	if out, err := runPresetCLI(t, "new", "parallel"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	statePath := state.PathFor(root, id)
	original, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	inBuild := regexp.MustCompile(`(?m)^phase: \w+$`).ReplaceAll(original, []byte("phase: build"))
	if err := os.WriteFile(statePath, inBuild, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, "state", "set", "execution_method", "parallel"); err == nil || !strings.Contains(out+err.Error(), "commit_authorized") {
		t.Fatalf("parallel accepted without commit authorization: %v %s", err, out)
	}
	if out, err := runPresetCLI(t, "state", "set", "commit_authorized", "true"); err != nil {
		t.Fatalf("authorize commits: %v %s", err, out)
	}
	if out, err := runPresetCLI(t, "state", "set", "execution_method", "parallel"); err != nil {
		t.Fatalf("parallel refused after commit authorization: %v %s", err, out)
	}
	if out, err := runPresetCLI(t, "state", "show"); err != nil || !strings.Contains(out, "execution:     parallel") {
		t.Fatalf("state show: %v %s", err, out)
	}

	v1 := flow.New("legacy-parallel", "")
	v1.Phase = flow.PhaseBuild
	v1.CommitAuthorized = true
	saveStateForTest(t, root, v1)
	if err := state.SetActive(root, v1.Change); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, "state", "set", "execution_method", "parallel"); err == nil || !strings.Contains(out+err.Error(), "workflow v2") {
		t.Fatalf("parallel accepted for a v1 change: %v %s", err, out)
	}
}
