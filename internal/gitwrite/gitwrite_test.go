package gitwrite

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Mulix Fixture", "-c", "user.email=fixture@example.invalid", "-c", "maintenance.auto=false"}, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// The commands act on the directory they are given, whatever repository the
// environment names, and say what Git said when it refused.
func TestCommandsChangeTheRepositoryTheyAreGiven(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required")
	}
	ctx, dir := t.Context(), t.TempDir()
	remote, clone, tree := filepath.Join(dir, "remote"), filepath.Join(dir, "clone"), filepath.Join(dir, "tree")
	git(t, dir, "init", "-q", "-b", "main", remote)
	git(t, remote, "commit", "-q", "--allow-empty", "-m", "first")
	git(t, dir, "clone", "-q", remote, clone)
	first := git(t, clone, "rev-parse", "HEAD")
	git(t, remote, "commit", "-q", "--allow-empty", "-m", "second")
	second := git(t, remote, "rev-parse", "HEAD")
	t.Setenv("GIT_DIR", filepath.Join(dir, "elsewhere"))
	at := func(dir, ref string) string {
		t.Helper()
		return git(t, dir, "--git-dir", filepath.Join(dir, ".git"), "rev-parse", ref)
	}

	if err := Fetch(ctx, clone, "origin", "main"); err != nil || at(clone, "refs/remotes/origin/main") != second {
		t.Fatalf("fetch: %v", err)
	}
	if err := Fetch(ctx, clone, "origin", "gone"); err == nil || !strings.HasPrefix(err.Error(), "git fetch: ") || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("fetch of a missing branch: %v", err)
	}
	if err := SwitchDetached(ctx, clone, second); err != nil || at(clone, "HEAD") != second {
		t.Fatalf("switch --detach: %v", err)
	}
	if err := Switch(ctx, clone, "main"); err != nil || at(clone, "HEAD") != first {
		t.Fatalf("switch: %v", err)
	}
	if err := Switch(ctx, clone, "origin/main"); err == nil {
		t.Fatal("switch guessed a branch from a remote")
	}

	os.Unsetenv("GIT_DIR")
	git(t, clone, "worktree", "add", "-q", "-b", "change", tree)
	git(t, tree, "commit", "-q", "--allow-empty", "-m", "unmerged")
	t.Setenv("GIT_DIR", filepath.Join(dir, "elsewhere"))
	if err := DeleteBranch(ctx, clone, "change"); err == nil {
		t.Fatal("deleted a branch a worktree has checked out")
	}
	if err := os.WriteFile(filepath.Join(tree, "notes.txt"), []byte("an idea\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, clone, tree); err == nil {
		t.Fatal("removed a worktree with an untracked file")
	}
	if err := os.Remove(filepath.Join(tree, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, clone, tree); err != nil {
		t.Fatal(err)
	}
	if err := DeleteBranch(ctx, clone, "change"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("the worktree is still there: %v", err)
	}
	os.Unsetenv("GIT_DIR")
	if left := git(t, clone, "branch", "--list", "change"); left != "" {
		t.Fatalf("the branch is still there: %s", left)
	}
}
