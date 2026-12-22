package hook

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
)

func TestDecideContext_WindowsAliasesAndCaseUseSamePolicy(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path identity")
	}
	raw := t.TempDir()
	if err := os.MkdirAll(filepath.Join(raw, ".mulix", "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := flow.New("X", "")
	s.Phase = flow.PhaseBuild
	r := sessionctx.Resolved{Root: root, Mode: sessionctx.Session, Change: "X", Phase: s.Phase, State: &s}
	for _, p := range []string{".MULIX/SESSIONS/a.json", ".mulix/active", ".mulix/.runtime/X/STATE.YAML"} {
		d := DecideContext(root, r, Request{ToolName: "Write", ToolInput: ToolInput{FilePath: filepath.Join(raw, filepath.FromSlash(p))}})
		if d.Allow {
			t.Fatalf("control alias allowed: %s (raw=%s root=%s)", p, raw, root)
		}
	}
}

// The project's root may be reached by another name, such as a link or a
// Windows short name: what the phase allows and denies stays the same. Only a
// change's runtime files need the plain path.
func TestDecideContext_RootAliasKeepsThePolicy(t *testing.T) {
	raw := t.TempDir() // itself an alias on macOS and on Windows runners
	if err := os.MkdirAll(filepath.Join(raw, ".mulix"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(raw, ".mulix", "domain.json"), []byte(`{"glossary": ["docs/GLOSSARY.md"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(raw, link); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := flow.New("X", "")
	r := sessionctx.Resolved{Root: root, Mode: sessionctx.Session, Change: "X", Phase: s.Phase, State: &s}
	for _, alias := range []string{root, raw, link} {
		for path, want := range map[string]bool{"docs/GLOSSARY.md": true, "docs/other.md": false, ".mulix/active": false} {
			target := filepath.Join(alias, filepath.FromSlash(path))
			if d := DecideContext(root, r, Request{ToolName: "Write", ToolInput: ToolInput{FilePath: target}}); d.Allow != want {
				t.Errorf("%s: want allow=%t, got %+v", target, want, d)
			}
		}
	}
	spec := filepath.Join(root, ".mulix", ".runtime", "X", "spec.md")
	if d := DecideContext(root, r, Request{ToolName: "Write", ToolInput: ToolInput{FilePath: spec}}); !d.Allow {
		t.Errorf("the change's own spec denied: %+v", d)
	}
}
