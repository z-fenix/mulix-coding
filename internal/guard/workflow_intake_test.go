package guard

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

func TestClarificationExitRequiresRecordAndNoBlocker(t *testing.T) {
	for _, tc := range []struct {
		name, spec     string
		complete, skip bool
	}{
		{"empty heading", "## Clarifications\n### Session 2026-11-28\n", false, true},
		{"comment and fenced example", "## Clarifications\n<!--\n- This is only a placeholder.\n-->\n````markdown\n```\n- example answer\n```\n````\n", false, true},
		{"header quoted in an example", "```\n## Clarifications\n- Example answer\n```\n", false, true},
		{"legacy decision", "## Clarifications\n- Errors leave existing data unchanged.\n", true, true},
		{"approved answers", "## Clarifications\n### Session 2026-11-28\n- Q: Retention? → A: Keep for sixty days.\n", true, true},
		{"unanswered question", "## Clarifications\n- Q: Retention? → A: [answer]\n- Another choice was confirmed.\n", false, false},
		{"unresolved marker", "- FR-001: [NEEDS CLARIFICATION: retention]\n## Clarifications\n- Errors leave existing data unchanged.\n", false, false},
		{"hidden marker", "<!-- NEEDS CLARIFICATION: example -->\n```\nNEEDS CLARIFICATION: sample\n```\n## Clarifications\n- Errors leave existing data unchanged.\n", true, true},
		{"record after a different heading", "## Clarifications\n\n## Requirements\n- Retain records.\n", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s := flow.New("001-x", "")
			s.Phase, s.SpecPath, s.ClarifySkipped = flow.PhaseClarify, "docs/specs/001-x/spec.md", true
			writeFile(t, root, s.SpecPath, tc.spec)
			for _, outcome := range []struct {
				event flow.Event
				want  bool
			}{{flow.EventClarifyComplete, tc.complete}, {flow.EventClarifySkipped, tc.skip}} {
				if report := Run(root, s, outcome.event); report.Passed() != outcome.want {
					t.Errorf("%s pass=%v, want %v; %+v", outcome.event, report.Passed(), outcome.want, report.Failures())
				}
			}
			s.ClarifySkipped = false
			if Run(root, s, flow.EventClarifySkipped).Passed() {
				t.Fatal("an unapproved skip passed")
			}
		})
	}
}

func TestDesignApprovedRequiresOwnedNonblankBoundedDesign(t *testing.T) {
	root := t.TempDir()
	s := designFixture()
	owned := ".mulix/.runtime/001-x/specs/short-design.md"
	outside := ".mulix/.runtime/another/specs/short-design.md"
	writeFile(t, root, outside, "# Design for another change\n")
	for _, candidate := range []string{"", owned, outside} {
		s.DesignPath = candidate
		if Run(root, s, flow.EventDesignApproved).Passed() {
			t.Errorf("accepted nonexistent or other-owned design %q", candidate)
		}
	}
	s.DesignPath = owned
	writeFile(t, root, owned, " \r\n\t\n")
	if Run(root, s, flow.EventDesignApproved).Passed() {
		t.Fatal("accepted a blank short design")
	}
	if runtime.GOOS != "windows" {
		link := ".mulix/.runtime/001-x/specs/linked-design.md"
		if err := os.Symlink(filepath.Join(root, outside), filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
		s.DesignPath = link
		if Run(root, s, flow.EventDesignApproved).Passed() {
			t.Fatal("accepted a linked design")
		}
	}
	s.DesignPath = owned
	writeFile(t, root, owned, "# Short design\nScope: retain current contract.\nAcceptance: cover return value.\n")
	if result := Run(root, s, flow.EventDesignApproved); !result.Passed() {
		t.Fatalf("owned design rejected: %+v", result.Failures())
	}
	s.DesignApproved = false
	if Run(root, s, flow.EventDesignApproved).Passed() {
		t.Fatal("writing a design bypassed explicit approval")
	}
}
