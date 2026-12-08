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
// does not know, fails to load (ADR 0007). Native state keeps reporting
// ErrInvalidArtifacts so callers fail closed on it.
func TestLoad_RefusesRetiredAndUnknownWorkflows(t *testing.T) {
	workflowLine := regexp.MustCompile(`(?m)^workflow: v2\n`)
	phaseLine := regexp.MustCompile(`(?m)^phase: specify\n`)
	for _, tc := range []struct {
		name, want string
		native     bool
		edit       func([]byte) []byte
	}{
		{"no workflow", "follows workflow v1", false, func(b []byte) []byte { return workflowLine.ReplaceAll(b, nil) }},
		{"v1 native", "follows workflow v1", true, func(b []byte) []byte { return workflowLine.ReplaceAll(b, []byte("workflow: v1\n")) }},
		{"unknown", `unknown workflow "v3"`, false, func(b []byte) []byte { return workflowLine.ReplaceAll(b, []byte("workflow: v3\n")) }},
		{"unknown native", `unknown workflow "v3"`, true, func(b []byte) []byte { return workflowLine.ReplaceAll(b, []byte("workflow: v3\n")) }},
		{"retired phase", `unknown phase "clarify"`, false, func(b []byte) []byte { return phaseLine.ReplaceAll(b, []byte("phase: clarify\n")) }},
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
			if tc.native {
				edited = append(edited, []byte("artifact_layout: "+flow.RuntimeIssuesLayout+"\n")...)
			}
			if err := os.WriteFile(path, edited, 0o644); err != nil {
				t.Fatal(err)
			}
			_, err = Load(root, "x")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want %q", err, tc.want)
			}
			if got := errors.Is(err, ErrInvalidArtifacts); got != tc.native {
				t.Fatalf("errors.Is(err, ErrInvalidArtifacts) = %v, want %v: %v", got, tc.native, err)
			}
		})
	}
}
