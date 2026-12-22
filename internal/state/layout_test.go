package state

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

// A change on an earlier artifact layout fails to load, archived or not, and
// says how to get on: an unarchived one is finished with an earlier mulix or
// registered again, an archived one is read with an earlier mulix. The refusal
// does not depend on the rest of the record decoding, so later field changes
// cannot hide its reason.
func TestLoad_RefusesRetiredLayouts(t *testing.T) {
	if flow.RuntimeIssuesLayout != "runtime-issues-v2" {
		t.Fatalf("new changes pin %q, want runtime-issues-v2", flow.RuntimeIssuesLayout)
	}
	for _, tc := range []struct {
		name     string
		layout   string
		archived bool
		extra    string
		want     []string
	}{
		{"unarchived", "artifact_layout: runtime-issues-v1\n", false, "", []string{"runtime-issues-v1", "earlier mulix release", "mulix new"}},
		{"archived", "artifact_layout: runtime-issues-v1\n", true, "", []string{"runtime-issues-v1", "archived", "earlier mulix release"}},
		{"undecodable rest", "artifact_layout: runtime-issues-v1\n", false, "retired_field: true\n", []string{"runtime-issues-v1"}},
		{"one tasks.md", "", false, "tasks_path: docs/changes/x/tasks.md\n", []string{"one tasks.md", "earlier mulix release", "mulix new"}},
		{"archived tasks.md", "", true, "", []string{"one tasks.md", "archived", "earlier mulix release"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := Save(root, flow.New("x", "")); err != nil {
				t.Fatal(err)
			}
			path := PathFor(root, "x")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			edited := strings.Replace(string(data), "artifact_layout: "+flow.RuntimeIssuesLayout+"\n", tc.layout, 1)
			if edited == string(data) {
				t.Fatalf("test cannot change the saved layout:\n%s", data)
			}
			if tc.archived {
				edited = strings.Replace(edited, "archived: false\n", "archived: true\n", 1)
				if !strings.Contains(edited, "archived: true\n") {
					t.Fatalf("test cannot mark the saved state archived:\n%s", data)
				}
			}
			edited += tc.extra
			if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err = Load(root, "x")
			if err == nil {
				t.Fatal("Load accepted a change on a retired layout")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Load error = %v, want it to mention %q", err, want)
				}
			}
			if !errors.Is(err, ErrInvalidArtifacts) {
				t.Errorf("errors.Is(err, ErrInvalidArtifacts) = false, want true so the hook fails closed: %v", err)
			}
		})
	}
}
