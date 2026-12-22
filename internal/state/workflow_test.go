package state

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

// State that follows the retired workflow v1, or names a workflow this mulix
// does not know, fails to load, and callers fail closed on it.
func TestLoad_RefusesRetiredAndUnknownWorkflows(t *testing.T) {
	workflowLine := regexp.MustCompile(`(?m)^workflow: v2\n`)
	phaseLine := regexp.MustCompile(`(?m)^phase: specify\n`)
	for _, tc := range []struct {
		name, want string
		edit       func([]byte) []byte
	}{
		{"no workflow", "follows workflow v1", func(b []byte) []byte { return workflowLine.ReplaceAll(b, nil) }},
		{"v1", "follows workflow v1", func(b []byte) []byte { return workflowLine.ReplaceAll(b, []byte("workflow: v1\n")) }},
		{"unknown", `unknown workflow "v3"`, func(b []byte) []byte { return workflowLine.ReplaceAll(b, []byte("workflow: v3\n")) }},
		{"retired phase", `unknown phase "clarify"`, func(b []byte) []byte { return phaseLine.ReplaceAll(b, []byte("phase: clarify\n")) }},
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
			edited := tc.edit(data)
			if string(edited) == string(data) {
				t.Fatalf("test cannot edit the saved state:\n%s", data)
			}
			if err := os.WriteFile(path, edited, 0o644); err != nil {
				t.Fatal(err)
			}
			_, err = Load(root, "x")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want %q", err, tc.want)
			}
			if !errors.Is(err, ErrInvalidArtifacts) {
				t.Fatalf("errors.Is(err, ErrInvalidArtifacts) = false: %v", err)
			}
		})
	}
}
