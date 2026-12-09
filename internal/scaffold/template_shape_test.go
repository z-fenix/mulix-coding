package scaffold

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// A project that rewrote the pre-v0.4.0 spec template meets the new one: the
// conflict names the retired writing and points at the new skeleton, and
// --accept takes only a resolution the spec parser can read.
func TestUpdate_RetiredTemplateConflictAndShapedAccept(t *testing.T) {
	root := t.TempDir()
	incoming, err := fs.ReadFile(assets.Templates, "templates/spec-template.md")
	if err != nil {
		t.Fatal(err)
	}
	var res UpdateResult
	oldVendor := "# Feature Specification: [FEATURE]\n\n## Problem Statement\n\n[Who is affected.]\n\n## Acceptance\n\n```mulix-acceptance\ncriteria: []\n```\n"
	if err := updateManagedFileForTest(t, &res, UpdateOptions{Root: root}, specTemplateRel, oldVendor); err != nil {
		t.Fatal(err)
	}
	local := "# Feature Specification: [功能名]\n\n<!-- 保持章节顺序 -->\n\n## Problem Statement\n\n[谁受影响、现在做不到什么]\n\n## Acceptance\n\n```mulix-acceptance\ncriteria:\n  - id: AC-001\n```\n"
	writeProjectFile(t, root, specTemplateRel, local)

	for _, pass := range []string{"first update", "retry"} {
		res = UpdateResult{}
		if err := updateManagedFileForTest(t, &res, UpdateOptions{Root: root}, specTemplateRel, string(incoming)); err != nil {
			t.Fatal(err)
		}
		if len(res.Conflicted) != 1 {
			t.Fatalf("%s: expected one conflict, got %+v", pass, res)
		}
		line := res.Conflicted[0]
		for _, want := range []string{"the local template uses a retired format", "a retired `mulix-acceptance` fence", "template comments", "`Spec: <outcome>`", "/incoming.md and carry the project's prompts into its sections"} {
			if !strings.Contains(line, want) {
				t.Errorf("%s: conflict line lacks %q:\n%s", pass, want, line)
			}
		}
	}
	run, err := newUpdateRun(UpdateOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	candidate := run.state.Pending[specTemplateRel].Candidate
	if got := readProjectFile(t, root, path.Join(path.Dir(candidate), "incoming.md")); got != string(incoming) {
		t.Fatal("the named incoming.md is not the new skeleton")
	}

	accept := func() error {
		t.Helper()
		run, err := newUpdateRun(UpdateOptions{Root: root, Accept: []string{specTemplateRel}})
		if err != nil {
			t.Fatal(err)
		}
		if err := run.validateAcceptance(specTemplateRel, managedFile{Rel: specTemplateRel, Data: incoming}); err != nil {
			return err
		}
		return run.acceptPending(specTemplateRel, managedFile{Rel: specTemplateRel, Data: incoming})
	}
	// Keeping the retired rewrite is refused, problem by problem.
	err = accept()
	if err == nil || !strings.Contains(err.Error(), "does not have the shape mulix reads") || !strings.Contains(err.Error(), "the pending update is kept") || !strings.Contains(err.Error(), "User Stories needs") {
		t.Fatalf("a retired resolution was accepted: %v", err)
	}
	if run, _ := newUpdateRun(UpdateOptions{Root: root}); run.state.Pending[specTemplateRel].Candidate != candidate {
		t.Fatal("a refused acceptance dropped the pending update")
	}
	if got := readProjectFile(t, root, ".mulix/.installed/"+specTemplateRel); got != oldVendor {
		t.Fatal("a refused acceptance advanced the baseline")
	}

	// The new skeleton carrying the project's prompts is accepted.
	resolved := strings.Replace(string(incoming), "[The problem from the user's perspective.]", "[谁受影响、现在做不到什么]", 1)
	writeProjectFile(t, root, specTemplateRel, resolved)
	if err := accept(); err != nil {
		t.Fatalf("a shaped resolution was refused: %v", err)
	}
	if got := readProjectFile(t, root, specTemplateRel); got != resolved {
		t.Fatal("acceptance rewrote the resolution")
	}
	if got := readProjectFile(t, root, ".mulix/.installed/"+specTemplateRel); got != string(incoming) {
		t.Fatal("acceptance did not advance the baseline")
	}
}

// A task template conflict whose local copy already has the current shape
// gets the plain conflict line.
func TestUpdate_ShapedTemplateConflictNamesNoRetiredFormat(t *testing.T) {
	root := t.TempDir()
	incoming, err := fs.ReadFile(assets.Templates, "templates/issue-task-template.md")
	if err != nil {
		t.Fatal(err)
	}
	var res UpdateResult
	if err := updateManagedFileForTest(t, &res, UpdateOptions{Root: root}, taskTemplateRel, "# [area]: [behavior]\n\n## What to build\n\n[old]\n\n## Acceptance criteria\n\n- [ ] AC-001 [text]\n\n## Blocked by\n\nNone (can start immediately)\n"); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, root, taskTemplateRel, "# [领域]: [行为]\n\n## What to build\n\n[项目提示]\n\n## Acceptance criteria\n\n- [ ] AC-001 [规格原文]\n\n## Blocked by\n\nNone (can start immediately)\n")
	res = UpdateResult{}
	if err := updateManagedFileForTest(t, &res, UpdateOptions{Root: root}, taskTemplateRel, string(incoming)); err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicted) != 1 || strings.Contains(res.Conflicted[0], "retired format") {
		t.Fatalf("a shaped local template was called retired: %+v", res)
	}
}
