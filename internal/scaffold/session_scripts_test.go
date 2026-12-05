package scaffold

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

var sessionTestBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mulix-script-binary-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	name := "mulix"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	sessionTestBin = filepath.Join(dir, name)
	args := []string{"build"}
	if scriptRaceEnabled {
		args = append(args, "-race")
	}
	args = append(args, "-o", sessionTestBin, "./cmd/mulix")
	cmd := exec.Command("go", args...)
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "script CLI build: %v\n%s", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(2)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func scriptEnv(id string) []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if strings.EqualFold(key, "PATH") || strings.EqualFold(key, "MULIX_SESSION_ID") {
			continue
		}
		env = append(env, item)
	}
	env = append(env, "PATH="+filepath.Dir(sessionTestBin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if id != "" {
		env = append(env, "MULIX_SESSION_ID="+id)
	}
	return env
}
func scriptCommand(ctx context.Context, root, id, script string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "bash", append([]string{filepath.ToSlash(script)}, args...)...)
	cmd.Dir = root
	cmd.Env = scriptEnv(id)
	return cmd
}
func sessionScriptFixture(t *testing.T) (string, string, *sessionctx.Store) {
	t.Helper()
	root, skills := ledgerFixture(t, HostClaude)
	for _, id := range []string{"X", "Y"} {
		s := flow.New(id, "")
		s.Phase = flow.PhaseBuild
		if err := state.Save(root, s); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, "docs", "changes", id, "tasks.md")
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("# Plan\n\n## Task 1: First\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := sessionctx.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMode(context.Background(), sessionctx.Session); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ id, change string }{{"A", "X"}, {"B", "Y"}} {
		target, err := s.PrepareSelection(context.Background(), sessionctx.Identity{Value: v.id, Present: true}, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Select(context.Background(), target, v.change); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.SetActive(root, "Y"); err != nil {
		t.Fatal(err)
	}
	return root, skills, s
}
func runtimeFiles(t *testing.T, root string) []string {
	t.Helper()
	base := filepath.Join(root, ".mulix", ".runtime")
	var paths []string
	if err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(base, path)
		if err == nil {
			paths = append(paths, rel)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return paths
}
func TestSessionScripts_TwoBindingsProduceSeparateRuntimeDirs(t *testing.T) {
	root, skills, _ := sessionScriptFixture(t)
	for _, v := range []struct{ id, change string }{{"A", "X"}, {"B", "Y"}} {
		cmd := scriptCommand(context.Background(), root, v.id, filepath.Join(root, skills, "subagent-driven-development", "scripts", "sdd-workspace"), "docs/changes/"+v.change+"/tasks.md")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("workspace: %v %s", err, out)
		}
		if !strings.Contains(filepath.ToSlash(string(out)), "/.mulix/.runtime/"+v.change+"/sdd/tasks") {
			t.Fatalf("wrong workspace: %s", out)
		}
		if _, err := os.Stat(filepath.Join(root, ".mulix", ".runtime", v.change, "sdd", "tasks", "plan-path")); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSessionScripts_BadBindingFailsWithoutCreatingSharedArtifacts(t *testing.T) {
	root, skills, _ := sessionScriptFixture(t)
	p := filepath.Join(root, ".mulix", "sessions", fmt.Sprintf("%x.json", sha256.Sum256([]byte("A"))))
	if err := os.WriteFile(p, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	before := runtimeFiles(t, root)
	cmd := scriptCommand(context.Background(), root, "A", filepath.Join(root, skills, "subagent-driven-development", "scripts", "sdd-workspace"), "docs/changes/X/tasks.md")
	out, err := cmd.CombinedOutput()
	after := runtimeFiles(t, root)
	if err == nil || !slices.Equal(before, after) {
		t.Fatalf("script hid error or wrote artifacts: %v %s", err, out)
	}
}

func TestSessionScripts_NestedRootAndSpaceInPath(t *testing.T) {
	root, _, _ := sessionScriptFixture(t)
	inner := filepath.Join(root, "nested project")
	if _, err := Init(InitOptions{Root: inner, Hosts: []Host{HostCodex}}); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(inner, flow.New("inner", "")); err != nil {
		t.Fatal(err)
	}
	if err := state.SetActive(inner, "inner"); err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(inner, "tasks.md")
	if err := os.WriteFile(plan, []byte("# Plan"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := scriptCommand(context.Background(), inner, "", filepath.Join(inner, ".agents", "skills", "subagent-driven-development", "scripts", "sdd-workspace"), "tasks.md")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(filepath.ToSlash(string(out)), "nested project/.mulix/.runtime/inner/sdd/tasks") {
		t.Fatalf("nested root: %v %s", err, out)
	}
}
func TestVendorPatches_ResolveContextInsteadOfReadingActive(t *testing.T) {
	source := os.Getenv("MULIX_SUPERPOWERS_SOURCE")
	if source == "" {
		t.Skip("set MULIX_SUPERPOWERS_SOURCE to matching upstream for regeneration proof")
	}
	repo := t.TempDir()
	// Local ignored files are especially easy to include accidentally when
	// copying a checkout rather than materializing its pinned tree.
	checkout := filepath.Join(repo, "upstream checkout")
	if out, err := exec.Command("git", "clone", "--quiet", "--no-hardlinks", source, checkout).CombinedOutput(); err != nil {
		t.Fatalf("clone pinned source: %v %s", err, out)
	}
	exclude := filepath.Join(checkout, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("/skills/executing-plans/local-note.md\n"), 0600); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, checkout, "skills/executing-plans/local-note.md", "local ignored note\n")
	source = checkout
	scripts := filepath.Join(repo, "scripts")
	if err := os.MkdirAll(scripts, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "sync-superpowers.sh"))
	if err != nil {
		t.Fatal(err)
	}
	copyScript := filepath.Join(scripts, "sync-superpowers.sh")
	if err := os.WriteFile(copyScript, data, 0700); err != nil {
		t.Fatal(err)
	}
	// The sync uses its own overlay; copy that too into the disposable repository.
	if err := os.CopyFS(filepath.Join(scripts, "superpowers-overrides"), os.DirFS(filepath.Join("..", "..", "scripts", "superpowers-overrides"))); err != nil {
		t.Fatal(err)
	}
	vendorRoot := filepath.Join(repo, "assets", "superpowers")
	if err := os.MkdirAll(vendorRoot, 0700); err != nil {
		t.Fatal(err)
	}
	before := filepath.Join(vendorRoot, "VERSION")
	if err := os.WriteFile(before, []byte("previous bundle\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sync := func() ([]byte, error) {
		return exec.Command("bash", filepath.ToSlash(copyScript), filepath.ToSlash(source)).CombinedOutput()
	}
	drifted := strings.Replace(string(data), "Enumerate subagent transcripts", "Intentional test drift", 1)
	if drifted == string(data) {
		t.Fatal("test cannot inject patch drift")
	}
	if err := os.WriteFile(copyScript, []byte(drifted), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := sync(); err == nil || !strings.Contains(string(out), "patch matched") {
		t.Fatalf("expected a rejected exact patch: %v %s", err, out)
	}
	if got, err := os.ReadFile(before); err != nil || string(got) != "previous bundle\n" {
		t.Fatalf("failed sync changed the live tree: %q %v", got, err)
	}
	if err := os.WriteFile(copyScript, data, 0700); err != nil {
		t.Fatal(err)
	}
	out, err := sync()
	if err != nil {
		t.Fatalf("regeneration: %v %s", err, out)
	}
	if got, err := os.ReadFile(before); err != nil || strings.TrimSpace(string(got)) != "7.0.2" {
		t.Fatalf("published wrong version: %q %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(vendorRoot, "skills", "executing-plans", "local-note.md")); !os.IsNotExist(err) {
		t.Fatalf("ignored checkout file was published: %v", err)
	}
	snapshot := func() []string {
		t.Helper()
		var entries []string
		err := filepath.WalkDir(vendorRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(vendorRoot, p)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			entries = append(entries, fmt.Sprintf("%s:%x", rel, sha256.Sum256(b)))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return entries
	}
	first := snapshot()
	if out, err := sync(); err != nil || !slices.Equal(first, snapshot()) {
		t.Fatalf("same pinned input did not regenerate byte-for-byte: %v %s", err, out)
	}
	root, _, _ := sessionScriptFixture(t)
	sdd := filepath.Join(repo, "assets", "superpowers", "skills", "subagent-driven-development", "scripts", "sdd-workspace")
	out, err = scriptCommand(context.Background(), root, "A", sdd, "docs/changes/X/tasks.md").CombinedOutput()
	if err != nil || !strings.Contains(filepath.ToSlash(string(out)), "/.mulix/.runtime/X/sdd/tasks") {
		t.Fatalf("regenerated workspace: %v %s", err, out)
	}
}
