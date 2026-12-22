package state

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/layout"
)

// A change on a retired workflow fails to load, archived or not, and says
// which release finishes or reads it. The reason does not depend on the rest of
// the record decoding: v2 states hold fields this mulix no longer knows.
func TestLoad_RefusesRetiredAndUnknownWorkflows(t *testing.T) {
	workflowLine := regexp.MustCompile(`(?m)^workflow: v3\n`)
	phaseLine := regexp.MustCompile(`(?m)^phase: specify\n`)
	on := func(workflow string) func([]byte) []byte {
		return func(b []byte) []byte { return workflowLine.ReplaceAll(b, []byte(workflow)) }
	}
	archived := func(b []byte) []byte {
		return []byte(strings.Replace(string(on("workflow: v2\n")(b)), "archived: false\n", "archived: true\n", 1))
	}
	for _, tc := range []struct {
		name    string
		edit    func([]byte) []byte
		want    []string
		retired flow.Workflow
	}{
		{"no workflow", on(""), []string{"follows workflow v1", "an earlier mulix release"}, "v1"},
		{"v1", on("workflow: v1\n"), []string{"follows workflow v1", "an earlier mulix release"}, "v1"},
		{"v2", on("workflow: v2\n"), []string{"follows workflow v2", "finish the change with mulix v0.8.0"}, "v2"},
		{"v2 with its own fields", on("workflow: v2\ndesign_track: bounded\nexecution_method: inline\nautonomous: true\n"), []string{"follows workflow v2"}, "v2"},
		{"archived v2", archived, []string{"follows workflow v2", "the change is archived", "read it with mulix v0.8.0"}, "v2"},
		{"unknown", on("workflow: v4\n"), []string{`unknown workflow "v4"`}, ""},
		{"retired phase", func(b []byte) []byte { return phaseLine.ReplaceAll(b, []byte("phase: design\n")) }, []string{`unknown phase "design"`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			saveEdited(t, root, "x", tc.edit)
			_, err := Load(root, "x")
			if err == nil {
				t.Fatal("Load accepted the change")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Load error = %v, want %q", err, want)
				}
			}
			var retired *RetiredWorkflowError
			if errors.As(err, &retired) != (tc.retired != "") || retired != nil && (retired.Workflow != tc.retired || retired.Archived != (tc.name == "archived v2")) {
				t.Errorf("retired workflow = %+v, want %q", retired, tc.retired)
			}
			if !errors.Is(err, ErrInvalidArtifacts) {
				t.Errorf("errors.Is(err, ErrInvalidArtifacts) = false, want true so the hook fails closed: %v", err)
			}
		})
	}
}

// saveEdited writes a new change's state, changed by edit.
func saveEdited(t *testing.T, root, change string, edit func([]byte) []byte) {
	t.Helper()
	if err := Save(root, flow.New(change, "")); err != nil {
		t.Fatal(err)
	}
	path := PathFor(root, change)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := edit(data)
	if string(edited) == string(data) {
		t.Fatalf("test cannot edit the saved state:\n%s", data)
	}
	if err := os.WriteFile(path, edited, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Only changes v2 has not finished hold an update back: v3 ones go on, and
// archived ones and v1 ones never moved with it.
func TestOpenOnV2ListsOnlyUnarchivedV2Changes(t *testing.T) {
	root := t.TempDir()
	if open, err := OpenOnV2(root); err != nil || len(open) != 0 {
		t.Fatalf("a project without changes: %v, %v", open, err)
	}
	on := func(from, to string) func([]byte) []byte {
		return func(b []byte) []byte { return []byte(strings.Replace(string(b), from, to, 1)) }
	}
	saveEdited(t, root, "b-open", on("workflow: v3\n", "design_track: light\nworkflow: v2\n"))
	saveEdited(t, root, "a-open", on("workflow: v3\n", "workflow: \"v2\"\n"))
	saveEdited(t, root, "old", on("workflow: v3\n", "workflow: v1\n"))
	saveEdited(t, root, "closed", func(b []byte) []byte {
		return on("archived: false\n", "archived: true\n")(on("workflow: v3\n", "workflow: v2\n")(b))
	})
	if err := Save(root, flow.New("current", "")); err != nil {
		t.Fatal(err)
	}
	open, err := OpenOnV2(root)
	if err != nil || !slices.Equal(open, []string{"a-open", "b-open"}) {
		t.Fatalf("OpenOnV2 = %v, %v", open, err)
	}
	unreadable := filepath.Join(root, filepath.FromSlash(layout.ChangeRuntimePath("folder", layout.StateFile)))
	if err := os.MkdirAll(unreadable, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenOnV2(root); err == nil {
		t.Fatal("a state that cannot be read was taken for finished")
	}
}
