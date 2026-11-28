package cliutil

import (
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func TestExplicitClarificationBlockerCannotBeForcedPastDesign(t *testing.T) {
	root := chdirTemp(t)
	initMulixRoot(t, root)
	s := flow.New("clarification", "")
	s.Phase, s.SpecPath = flow.PhaseClarify, "docs/specs/clarification/spec.md"
	qualityCLIFile(t, root, s.SpecPath, "# Specification\n- FR-001: [NEEDS CLARIFICATION: retention period]\n\n## Clarifications\n- Error output is plain text.\n")
	for _, event := range []string{"clarify-complete", "clarify-skipped"} {
		t.Run(event, func(t *testing.T) {
			saveStateForTest(t, root, s)
			if err := state.SetActive(root, s.Change); err != nil {
				t.Fatal(err)
			}
			before := trackerRead(t, state.PathFor(root, s.Change))
			rejectDeliveryCommand(t, "NEEDS CLARIFICATION", "state", "transition", event, "--force", "--reason", "fixture recovery")
			if trackerRead(t, state.PathFor(root, s.Change)) != before {
				t.Fatal("recorded clarification blocker was treated as recoverable readiness")
			}
		})
	}
}
