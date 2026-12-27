package gitwrite

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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
	for _, event := range []string{"post-checkout", "pre-merge-commit"} {
		git(t, clone, "config", "hook.person.event", event)
		git(t, clone, "config", "hook.person.command", "exit 1 #")
	}
	// A person may look at part of the project only; the queue tests all.
	git(t, clone, "sparse-checkout", "set", "--no-cone", "/shared.txt")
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
	if files := git(t, tree, "ls-files", "-t"); files != "H first.txt\nH second.txt\nH shared.txt" {
		t.Fatalf("the worktree holds\n%s", files)
	}
	if _, err := Merge(ctx, tree, first, "Merge it again"); err == nil || !strings.Contains(err.Error(), "holds it already") {
		t.Fatalf("merging a commit the branch holds: %v", err)
	}
	if err := Push(ctx, tree, "origin", "main", base, merges[1]); err != nil {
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

// The push moves the branch from the commit the work began on, or not at all,
// whatever the person configured for their own pushes (AC-021).
func TestPushOnlyMovesTheBranchForward(t *testing.T) {
	ctx := t.Context()
	remote, clone, first, second := queueRepository(t)
	base := git(t, clone, "rev-parse", "main")
	git(t, clone, "config", "remote.origin.push", "+refs/heads/*:refs/heads/*")
	git(t, clone, "config", "push.followTags", "true")
	git(t, clone, "tag", "-a", "-m", "private", "private", second)
	git(t, remote, "config", "receive.denyDeleteCurrent", "ignore")
	at := func() string { return git(t, remote, "for-each-ref", "--format=%(refname) %(objectname)") }

	// It moved on, was wound back, and is gone.
	git(t, clone, "branch", "-q", "stacked", first)
	git(t, clone, "switch", "-q", "stacked")
	git(t, clone, "commit", "-q", "--allow-empty", "-m", "on first")
	stacked := git(t, clone, "rev-parse", "HEAD")
	for name, tc := range map[string]struct{ now, base, commit string }{
		"moved on":             {first, base, second},
		"moved on to its work": {first, base, stacked},
		"wound back":           {base, first, stacked},
		"gone":                 {"", base, second},
		"nothing to push":      {base, base, ""},
		"backwards":            {first, first, base},
		"no move":              {base, base, base},
	} {
		git(t, clone, "push", "-q", "--force", "origin", tc.now+":refs/heads/main")
		before := at()
		if err := Push(ctx, clone, "origin", "main", tc.base, tc.commit); err == nil {
			t.Errorf("%s: the push went through", name)
		}
		if after := at(); after != before {
			t.Errorf("%s: the remote went from %q to %q", name, before, after)
		}
		if tc.now == "" {
			git(t, clone, "push", "-q", "origin", base+":refs/heads/main")
		}
	}

	// The project's own guard against a push has its say.
	git(t, clone, "push", "-q", "--force", "origin", base+":refs/heads/main")
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\necho not on a Friday >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "config", "core.hooksPath", hooks)
	if err := Push(ctx, clone, "origin", "main", base, second); err == nil || !strings.Contains(err.Error(), "not on a Friday") {
		t.Fatalf("the pre-push hook was passed over: %v", err)
	}
	git(t, clone, "config", "--unset", "core.hooksPath")
	if err := Push(ctx, clone, "origin", "main", base, second); err != nil {
		t.Fatal(err)
	}
	if refs := at(); refs != "refs/heads/main "+second {
		t.Fatalf("the push also sent\n%s", refs)
	}
}

// A command that a hook holds up ends when its time is over.
func TestACommandEndsInTime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ending a hook's shell with its children needs process groups")
	}
	_, clone, _, second := queueRepository(t)
	hooks := t.TempDir()
	if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\nsleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "config", "core.hooksPath", hooks)
	started := time.Now()
	err := runWith(t.Context(), clone, time.Second, nil, "push", "--quiet", "origin", second+":refs/heads/main")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 30*time.Second {
		t.Fatalf("after %s: %v", time.Since(started), err)
	}
}

// Whatever state a run left its worktree in, the next one starts clean, and
// nobody else's worktree is touched.
func TestDiscardOnlyTakesTheQueuesWorktree(t *testing.T) {
	ctx := t.Context()
	_, clone, _, _ := queueRepository(t)
	person := filepath.Join(t.TempDir(), "person")
	git(t, clone, "worktree", "add", "-q", "--detach", person)
	away := person + "-unmounted"
	if err := os.Rename(person, away); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(tree string) error{
		"whole":            func(string) error { return nil },
		"without its .git": func(tree string) error { return os.Remove(filepath.Join(tree, ".git")) },
		"locked and broken": func(tree string) error {
			git(t, clone, "worktree", "lock", tree)
			return os.Remove(filepath.Join(tree, ".git"))
		},
		"locked and gone": func(tree string) error { git(t, clone, "worktree", "lock", tree); return os.RemoveAll(tree) },
	} {
		tree := filepath.Join(t.TempDir(), "queue")
		if err := AddWorktree(ctx, clone, tree, "main"); err != nil {
			t.Fatal(err)
		}
		if err := spoil(tree); err != nil {
			t.Fatal(err)
		}
		if err := DiscardWorktree(ctx, clone, tree); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := AddWorktree(ctx, clone, tree, "main"); err != nil {
			t.Errorf("%s: a new one at the same place: %v", name, err)
		}
	}
	if err := os.Rename(away, person); err != nil {
		t.Fatal(err)
	}
	git(t, person, "status") // still a worktree
	for _, path := range []string{clone, filepath.Dir(clone)} {
		if err := DiscardWorktree(ctx, clone, path); err == nil {
			t.Fatalf("%s was discarded", path)
		}
	}
	git(t, clone, "status")
}

// A merge that a killed run left open is not taken for the next change's
// conflict, and Reset drops it.
func TestAnUnfinishedMergeIsNotTheNextOnes(t *testing.T) {
	ctx := t.Context()
	_, clone, first, second := queueRepository(t)
	git(t, clone, "switch", "-q", "first")
	put(t, clone, "second.txt", "by first\n")
	git(t, clone, "add", "-A")
	git(t, clone, "commit", "-q", "-m", "the same file")
	git(t, clone, "switch", "-q", "main")
	tree := filepath.Join(t.TempDir(), "queue")
	if err := AddWorktree(ctx, clone, tree, "first"); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", tree, "merge", "-q", second).CombinedOutput(); err == nil {
		t.Fatalf("the merge has no conflict: %s", out)
	}
	if conflicts, err := Merge(ctx, tree, first, "Merge first"); err == nil || conflicts != nil {
		t.Fatalf("conflicts = %q, %v", conflicts, err)
	}
	if err := Reset(ctx, tree, first); err != nil {
		t.Fatal(err)
	}
	if status := git(t, tree, "status", "--porcelain"); status != "" || git(t, tree, "rev-parse", "HEAD") != first {
		t.Fatalf("reset left %q", status)
	}
	if conflicts, err := Merge(ctx, tree, second, "Merge second"); err != nil || conflicts != nil {
		t.Fatalf("conflicts = %q, %v", conflicts, err)
	}
}

// Two sides that moved the same directory conflict without an unmerged file.
func TestADirectoryConflictIsAConflict(t *testing.T) {
	ctx := t.Context()
	_, clone, _, _ := queueRepository(t)
	commit := func(message string) { git(t, clone, "add", "-A"); git(t, clone, "commit", "-q", "-m", message) }
	if err := os.Mkdir(filepath.Join(clone, "old"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		put(t, filepath.Join(clone, "old"), name, strings.Repeat(name+"\n", 20))
	}
	commit("a directory")
	git(t, clone, "switch", "-q", "-c", "split")
	for _, name := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(clone, "new-"+name), 0700); err != nil {
			t.Fatal(err)
		}
		git(t, clone, "mv", "old/"+name, "new-"+name+"/"+name)
	}
	commit("split it")
	git(t, clone, "switch", "-q", "main")
	put(t, filepath.Join(clone, "old"), "c", "c\n")
	commit("add to it")
	tree := filepath.Join(t.TempDir(), "queue")
	if err := AddWorktree(ctx, clone, tree, "main"); err != nil {
		t.Fatal(err)
	}
	conflicts, err := Merge(ctx, tree, "split", "Merge the split")
	if err != nil || len(conflicts) != 1 || !strings.HasPrefix(conflicts[0], "(directory rename split)") {
		t.Fatalf("conflicts = %q, %v", conflicts, err)
	}
	if status := git(t, tree, "status", "--porcelain"); status != "" {
		t.Fatalf("the conflict left %q", status)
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
	// How a person resolved the same conflict before does not count.
	git(t, clone, "config", "rerere.enabled", "true")
	git(t, clone, "config", "rerere.autoUpdate", "true")
	git(t, clone, "switch", "-q", "--detach", "first")
	if out, err := exec.Command("git", "-C", clone, "merge", "-q", "second").CombinedOutput(); err == nil {
		t.Fatalf("the merge has no conflict: %s", out)
	}
	put(t, clone, "shared.txt", "resolved\n")
	put(t, clone, "über.txt", "resolved\n")
	git(t, clone, "add", "-A")
	git(t, clone, "commit", "-q", "-m", "resolved by hand")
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

// Another fetch of the same branch may hold its reference for a moment.
func TestFetchWaitsForAnother(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	remote, clone := filepath.Join(t.TempDir(), "remote"), filepath.Join(t.TempDir(), "clone")
	git(t, t.TempDir(), "init", "-q", "-b", "main", remote)
	git(t, remote, "commit", "-q", "--allow-empty", "-m", "one")
	git(t, remote, "clone", "-q", remote, clone)
	git(t, remote, "commit", "-q", "--allow-empty", "-m", "two")
	lock := filepath.Join(clone, ".git", "refs", "remotes", "origin", "main.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { _ = os.Remove(lock) })
	if err := Fetch(t.Context(), clone, "origin", "main"); err != nil {
		t.Fatal(err)
	}
	if got, want := git(t, clone, "rev-parse", "origin/main"), git(t, remote, "rev-parse", "main"); got != want {
		t.Fatalf("origin/main = %s, want %s", got, want)
	}
	if err := Fetch(t.Context(), clone, "origin", "gone"); err == nil || !strings.Contains(err.Error(), "refs/heads/gone") {
		t.Fatalf("a branch that is not there: %v", err)
	}
}
