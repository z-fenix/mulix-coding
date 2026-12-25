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

// queueRepository is a remote whose main holds one commit, a clone of it, and
// two changes' branches in the clone that each add a file of their own.
func queueRepository(t *testing.T) (remote, clone, first, second string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	if err := os.WriteFile(config, []byte("[user]\n\tname = Mulix Fixture\n\temail = fixture@example.invalid\n[maintenance]\n\tauto = false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	seed := filepath.Join(dir, "seed")
	remote, clone = filepath.Join(dir, "remote.git"), filepath.Join(dir, "clone")
	git(t, dir, "init", "-q", "-b", "main", seed)
	put(t, seed, "shared.txt", "one\n")
	git(t, seed, "add", "-A")
	git(t, seed, "commit", "-q", "-m", "base")
	git(t, dir, "clone", "-q", "--bare", seed, remote)
	git(t, dir, "clone", "-q", remote, clone)
	for _, name := range []string{"first", "second"} {
		git(t, clone, "switch", "-q", "-c", name, "main")
		put(t, clone, name+".txt", name+"\n")
		git(t, clone, "add", "-A")
		git(t, clone, "commit", "-q", "-m", name)
	}
	git(t, clone, "switch", "-q", "main")
	return remote, clone, git(t, clone, "rev-parse", "first"), git(t, clone, "rev-parse", "second")
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// Several changes merge one after another in a worktree of mulix's own, each
// with a merge commit, and one push brings exactly the tested commit to the
// remote's branch (AC-021).
func TestTestedMergesReachTheRemoteInOnePush(t *testing.T) {
	ctx := t.Context()
	remote, clone, first, second := queueRepository(t)
	base := git(t, clone, "rev-parse", "main")
	// The project's hooks are for a person's checkout.
	hooks := t.TempDir()
	for _, hook := range []string{"post-checkout", "pre-merge-commit", "commit-msg", "post-merge"} {
		if err := os.WriteFile(filepath.Join(hooks, hook), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	git(t, clone, "config", "core.hooksPath", hooks)
	tree := filepath.Join(t.TempDir(), "queue")
	if err := AddWorktree(ctx, clone, tree, base); err != nil {
		t.Fatal(err)
	}
	var merges []string
	for _, commit := range []string{first, second} {
		if conflicts, err := Merge(ctx, tree, commit, "Merge a change"); err != nil || conflicts != nil {
			t.Fatalf("merge: %v, %v", conflicts, err)
		}
		merges = append(merges, git(t, tree, "rev-parse", "HEAD"))
	}
	if got, want := git(t, tree, "rev-list", "--first-parent", "--parents", "HEAD"), merges[1]+" "+merges[0]+" "+second+"\n"+merges[0]+" "+base+" "+first+"\n"+base; got != want {
		t.Fatalf("the branch holds\n%s\nwant\n%s", got, want)
	}
	if err := Push(ctx, tree, "origin", merges[1], "main"); err != nil {
		t.Fatal(err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != merges[1] {
		t.Fatalf("the remote is at %s, not at the tested %s", got, merges[1])
	}

	// What the worktree holds goes with it, committed or not.
	put(t, tree, "left.txt", "output\n")
	if err := DiscardWorktree(ctx, clone, tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) || strings.Contains(git(t, clone, "worktree", "list"), "queue") {
		t.Fatalf("the worktree is still there: %v", err)
	}
	if err := DiscardWorktree(ctx, clone, tree); err != nil {
		t.Fatalf("discarding a worktree that is gone: %v", err)
	}
}

// A target branch that moved on is never overwritten, whatever the person
// configured for their own pushes (AC-021).
func TestPushOnlyMovesTheBranchForward(t *testing.T) {
	ctx := t.Context()
	remote, clone, first, second := queueRepository(t)
	git(t, clone, "push", "-q", "origin", first+":refs/heads/main")
	git(t, clone, "config", "remote.origin.push", "+refs/heads/*:refs/heads/*")
	git(t, clone, "config", "push.followTags", "true")
	git(t, clone, "tag", "-a", "-m", "private", "private", second)
	err := Push(ctx, clone, "origin", second, "main")
	if err == nil || !strings.HasPrefix(err.Error(), "git push: ") {
		t.Fatalf("a push over the moved branch: %v", err)
	}
	if got := git(t, remote, "rev-parse", "main"); got != first {
		t.Fatalf("the remote moved to %s", got)
	}
	if err := Push(ctx, clone, "origin", second, "other"); err != nil {
		t.Fatal(err)
	}
	if refs := git(t, remote, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main\nrefs/heads/other" {
		t.Fatalf("the push also sent\n%s", refs)
	}
	// The project's own guard against a push has its say.
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\necho not on a Friday >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "config", "core.hooksPath", hooks)
	if err := Push(ctx, clone, "origin", second, "third"); err == nil || !strings.Contains(err.Error(), "not on a Friday") {
		t.Fatalf("the pre-push hook was passed over: %v", err)
	}
}

// A conflict names its files and leaves the worktree ready for the next merge;
// Reset drops whatever a run left behind, but not what Git ignores.
func TestMergeNamesConflictsAndResetCleansUp(t *testing.T) {
	ctx := t.Context()
	_, clone, first, _ := queueRepository(t)
	for _, name := range []string{"first", "second"} {
		git(t, clone, "switch", "-q", name)
		put(t, clone, "shared.txt", "by "+name+"\n")
		put(t, clone, "über.txt", "by "+name+"\n")
		git(t, clone, "add", "-A")
		git(t, clone, "commit", "-q", "-m", "edit the same files")
	}
	git(t, clone, "switch", "-q", "main")
	tree := filepath.Join(t.TempDir(), "queue")
	if err := AddWorktree(ctx, clone, tree, "main"); err != nil {
		t.Fatal(err)
	}
	if conflicts, err := Merge(ctx, tree, "first", "Merge first"); err != nil || conflicts != nil {
		t.Fatalf("merge: %v, %v", conflicts, err)
	}
	at := git(t, tree, "rev-parse", "HEAD")
	conflicts, err := Merge(ctx, tree, "second", "Merge second")
	if err != nil || strings.Join(conflicts, " ") != "shared.txt über.txt" {
		t.Fatalf("conflicts = %q, %v", conflicts, err)
	}
	if git(t, tree, "rev-parse", "HEAD") != at || git(t, tree, "status", "--porcelain") != "" {
		t.Fatalf("the conflict left the worktree changed:\n%s", git(t, tree, "status"))
	}
	if _, err := Merge(ctx, tree, strings.Repeat("f", 40), "Merge nothing"); err == nil || !strings.HasPrefix(err.Error(), "git merge: ") {
		t.Fatalf("a merge of a missing commit: %v", err)
	}

	put(t, tree, ".gitignore", "deps\n")
	git(t, tree, "add", ".gitignore")
	git(t, tree, "commit", "-q", "-m", "ignore deps")
	ignoring := git(t, tree, "rev-parse", "HEAD")
	put(t, tree, "deps", "installed\n")
	put(t, tree, "output.txt", "left by a test\n")
	put(t, tree, "shared.txt", "edited by a test\n")
	if err := Reset(ctx, tree, ignoring); err != nil {
		t.Fatal(err)
	}
	if status := git(t, tree, "status", "--porcelain", "--ignored"); status != "!! deps" {
		t.Fatalf("reset left %q", status)
	}
	if err := Reset(ctx, tree, first); err != nil || git(t, tree, "rev-parse", "HEAD") != first {
		t.Fatalf("reset to another commit: %v", err)
	}
}
