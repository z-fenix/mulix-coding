package guard

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
)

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
