package cliutil

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// taskReceipt reads a task's latest valid GREEN/CHECK receipt from the active
// change's state, as the transition guards do. It stands in for the retired
// `mulix test receipt` (ADR 0010): the ledger line names no receipt.
func taskReceipt(t *testing.T, n int) (string, error) {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	change, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := state.Load(root, change)
	if err != nil {
		t.Fatal(err)
	}
	if s.Phase != flow.PhaseBuild || s.Archived {
		return "", fmt.Errorf("task receipt checks for closure require an active build phase")
	}
	p := s.QualityProject(root)
	c, err := quality.LoadContract(p)
	if err != nil {
		return "", err
	}
	r, err := quality.ValidateTaskReceipt(p, c, s.QualityRuns, n)
	return r.ID, err
}

func mustTaskReceipt(t *testing.T, n int) string {
	t.Helper()
	id, err := taskReceipt(t, n)
	if err != nil {
		t.Fatalf("task %d receipt: %v", n, err)
	}
	return id
}

func rejectTaskReceipt(t *testing.T, n int, reason string) {
	t.Helper()
	if id, err := taskReceipt(t, n); err == nil || !strings.Contains(err.Error(), reason) {
		t.Fatalf("task %d receipt = %q, %v; want an error containing %q", n, id, err, reason)
	}
}
