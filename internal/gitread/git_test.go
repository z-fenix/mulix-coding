package gitread_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// Run fixture commands without gitread so expected OIDs and paths are independent.
func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "maintenance.auto=false"}, args...)...)
	for _, entry := range cmd.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ALLOW_PROTOCOL=",
		"GIT_DEFAULT_REF_FORMAT=files", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=author@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=committer@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitWorktree(t *testing.T) (root, oid string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root = filepath.Join(t.TempDir(), "worktree with spaces")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, root, "init", "-q", "--template=", "--object-format=sha1", "-b", "main")
	fixtureGit(t, root, "commit", "-qm", "base", "--allow-empty")
	return root, fixtureGit(t, root, "rev-parse", "HEAD")
}

func TestOutputUsesRequestedWorktreeAndIgnoresAmbientGit(t *testing.T) {
	root, oid := gitWorktree(t)
	other, _ := gitWorktree(t)
	fixtureGit(t, other, "commit", "-qm", "not from requested worktree", "--allow-empty")
	otherOID := fixtureGit(t, other, "rev-parse", "HEAD")
	fixtureGit(t, root, "config", "mulix.fixture", "requested")

	subdir := filepath.Join(root, "nested dir")
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "mulix.fixture")
	t.Setenv("GIT_CONFIG_VALUE_0", "ambient override")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(other, ".git", "objects"))

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "HEAD from the requested repository", args: []string{"rev-parse", "HEAD"}, want: oid},
		{name: "local rather than injected config", args: []string{"config", "--get", "mulix.fixture"}, want: "requested"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := gitread.Output(t.Context(), subdir, tc.args...)
			if strings.TrimSpace(string(out)) != tc.want || err != nil {
				t.Fatalf("Output(%v) = %q, %v; want %q", tc.args, out, err, tc.want)
			}
		})
	}
	out, err := gitread.Output(t.Context(), subdir, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	gotRoot, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	wantRoot, wantErr := filepath.EvalSymlinks(root)
	if gotRoot != wantRoot || err != nil || wantErr != nil {
		t.Fatalf("Git used worktree %q (%v), want %q (%v)", gotRoot, err, wantRoot, wantErr)
	}
	if got, err := gitread.Commit(t.Context(), subdir, otherOID); got != "" || err == nil {
		t.Fatalf("Commit for ambient repository's object = %q, %v; want missing object", got, err)
	}
}

func TestOutputPreservesGitExitErrorAndCancellation(t *testing.T) {
	root, _ := gitWorktree(t)
	out, err := gitread.Output(t.Context(), root, "cat-file", "-t", strings.Repeat("f", 40))
	var exit *exec.ExitError
	if out != nil || !errors.As(err, &exit) || !strings.Contains(err.Error(), "read local Git cat-file") {
		t.Fatalf("Output for missing object = %q, %v; want no output and wrapped Git exit error", out, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := gitread.Output(ctx, root, "rev-parse", "HEAD"); out != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Output with canceled context = %q, %v; want context.Canceled", out, err)
	}
	if got, err := gitread.BranchTip(ctx, root, "refs/heads/main"); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("BranchTip with canceled context = %q, %v; want context.Canceled", got, err)
	}
}

func TestCommitPeelsAnnotatedTagAndRejectsNonCommit(t *testing.T) {
	root, tagged := gitWorktree(t)
	fixtureGit(t, root, "tag", "-a", "-m", "release", "v1", tagged)
	fixtureGit(t, root, "commit", "-qm", "after release", "--allow-empty")
	head := fixtureGit(t, root, "rev-parse", "HEAD")
	for _, tc := range []struct{ ref, oid string }{
		{"HEAD", head},
		{"refs/tags/v1", tagged},
		{tagged, tagged},
	} {
		if got, err := gitread.Commit(t.Context(), root, tc.ref); got != tc.oid || err != nil {
			t.Fatalf("Commit(%q) = %q, %v; want %s", tc.ref, got, err, tc.oid)
		}
	}
	tree := fixtureGit(t, root, "rev-parse", "HEAD^{tree}")
	for _, ref := range []string{tree, "refs/heads/absent", "--help"} {
		if got, err := gitread.Commit(t.Context(), root, ref); got != "" || err == nil {
			t.Errorf("Commit(%q) = %q, %v; want no commit", ref, got, err)
		}
	}
}

func TestBranchTipRequiresExactDirectCommitRef(t *testing.T) {
	root, oid := gitWorktree(t)
	fixtureGit(t, root, "branch", "release/child", oid)
	fixtureGit(t, root, "symbolic-ref", "refs/heads/alias", "refs/heads/main")
	fixtureGit(t, root, "update-ref", "refs/remotes/origin/main", oid)

	// Git refuses to write a branch to a tree via update-ref, but a damaged
	// loose ref can still be present on disk in a repository we are reading.
	path := filepath.Join(root, ".git", "refs", "heads", "non-commit")
	tree := fixtureGit(t, root, "rev-parse", "HEAD^{tree}")
	if err := os.WriteFile(path, []byte(tree+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := gitread.BranchTip(t.Context(), root, "refs/heads/release/child"); got != oid || err != nil {
		t.Fatalf("BranchTip on exact nested branch = %q, %v; want %s", got, err, oid)
	}
	for _, tc := range []struct{ ref, why string }{
		{"main", "exact local branch ref"},
		{"refs/remotes/origin/main", "exact local branch ref"},
		{"refs/heads/release", "was not found"},
		{"refs/heads/alias", "direct commit ref"},
		{"refs/heads/non-commit", "readable commit"},
	} {
		if got, err := gitread.BranchTip(t.Context(), root, tc.ref); got != "" || err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("BranchTip(%q) = %q, %v; want rejection about %q", tc.ref, got, err, tc.why)
		}
	}
}

func TestRepositoryReturnsCommonDirectoryForLinkedWorktrees(t *testing.T) {
	root, oid := gitWorktree(t)
	want, err := filepath.EvalSymlinks(filepath.Join(root, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked worktree")
	fixtureGit(t, root, "worktree", "add", "-q", "--detach", linked, oid)
	for _, worktree := range []string{root, linked} {
		if got, err := gitread.Repository(t.Context(), worktree); got != want || err != nil {
			t.Errorf("Repository(%q) = %q, %v; want common directory %q", worktree, got, err, want)
		}
	}
	bare := t.TempDir()
	fixtureGit(t, bare, "init", "-q", "--bare", "--template=")
	for _, path := range []string{bare, filepath.Join(root, "does not exist")} {
		if got, err := gitread.Repository(t.Context(), path); got != "" || err == nil {
			t.Errorf("Repository(%q) = %q, %v; want rejection without a Git worktree", path, got, err)
		}
	}
}

func TestIsAncestorUsesOriginalObjectsAndDistinguishesLookupErrors(t *testing.T) {
	root, parent := gitWorktree(t)
	fixtureGit(t, root, "commit", "-qm", "child", "--allow-empty")
	child := fixtureGit(t, root, "rev-parse", "HEAD")
	tree := fixtureGit(t, root, "rev-parse", "HEAD^{tree}")
	unrelated := fixtureGit(t, root, "commit-tree", tree, "-m", "unrelated root")
	fixtureGit(t, root, "replace", "--graft", child, unrelated)
	if got := fixtureGit(t, root, "show", "-s", "--format=%P", child); got != unrelated {
		t.Fatalf("fixture's replacement is inactive: parent %s, want %s", got, unrelated)
	}

	for _, tc := range []struct {
		name, ancestor, descendant string
		want                       bool
	}{
		{"actual parent", parent, child, true},
		{"replacement parent", unrelated, child, false},
		{"reverse ancestry", child, parent, false},
		{"same commit", child, child, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := gitread.IsAncestor(t.Context(), root, tc.ancestor, tc.descendant); got != tc.want || err != nil {
				t.Fatalf("IsAncestor = %v, %v; want %v, nil", got, err, tc.want)
			}
		})
	}
	for _, tc := range []struct{ ancestor, descendant string }{{"HEAD~1", child}, {parent, child[:12]}} {
		if got, err := gitread.IsAncestor(t.Context(), root, tc.ancestor, tc.descendant); got || err == nil || !strings.Contains(err.Error(), "exact commit object IDs") {
			t.Errorf("IsAncestor(%q, %q) = %v, %v; want rejection of an inexact OID", tc.ancestor, tc.descendant, got, err)
		}
	}
	var exit *exec.ExitError
	got, err := gitread.IsAncestor(t.Context(), root, strings.Repeat("f", 40), child)
	if got || !errors.As(err, &exit) || exit.ExitCode() == 1 {
		t.Fatalf("IsAncestor with absent object = %v, %v; want Git lookup error, not clean non-ancestry", got, err)
	}
}

func TestIsOIDRequiresFullNonzeroLowercaseHex(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{strings.Repeat("a", 40), true},
		{strings.Repeat("0", 63) + "1", true},
		{strings.Repeat("0", 40), false},
		{strings.Repeat("0", 64), false},
		{strings.Repeat("A", 40), false},
		{strings.Repeat("a", 39) + "g", false},
		{strings.Repeat("a", 39) + "\n", false},
		{"deadbeef", false},
	} {
		if got := gitread.IsOID(tc.value); got != tc.want {
			t.Errorf("IsOID(%q) = %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestMergeBaseIsWhereTheBranchesParted(t *testing.T) {
	root, base := gitWorktree(t)
	fixtureGit(t, root, "switch", "-qc", "change")
	fixtureGit(t, root, "commit", "-qm", "change", "--allow-empty")
	change := fixtureGit(t, root, "rev-parse", "HEAD")
	fixtureGit(t, root, "switch", "-q", "main")
	fixtureGit(t, root, "commit", "-qm", "main moved on", "--allow-empty")
	main := fixtureGit(t, root, "rev-parse", "HEAD")
	if got, err := gitread.MergeBase(t.Context(), root, change, main); got != base || err != nil {
		t.Fatalf("MergeBase = %q, %v; want %s", got, err, base)
	}
	unrelated := fixtureGit(t, root, "commit-tree", fixtureGit(t, root, "rev-parse", "HEAD^{tree}"), "-m", "unrelated root")
	if got, err := gitread.MergeBase(t.Context(), root, change, unrelated); got != "" || err == nil || !strings.Contains(err.Error(), "no common") {
		t.Fatalf("MergeBase of unrelated commits = %q, %v", got, err)
	}
	for _, pair := range [][2]string{{"main", change}, {change, "HEAD"}, {change, strings.Repeat("f", 40)}} {
		if got, err := gitread.MergeBase(t.Context(), root, pair[0], pair[1]); got != "" || err == nil {
			t.Errorf("MergeBase(%q, %q) = %q, %v; want an error", pair[0], pair[1], got, err)
		}
	}
}

func TestChangedFilesCoversEveryKindOfChange(t *testing.T) {
	root, _ := gitWorktree(t)
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"app/same.txt", "app/committed.txt", "app/edited.txt", "app/deleted.txt", "app/before.txt", "app/reverted.txt", "other/edited.txt"} {
		write(rel, rel+"\n")
	}
	write(".gitignore", "*.log\n")
	fixtureGit(t, root, "add", "-A")
	fixtureGit(t, root, "commit", "-qm", "files")
	base := fixtureGit(t, root, "rev-parse", "HEAD")
	// Settings of the user's own must not hide or rename anything.
	fixtureGit(t, root, "config", "diff.renames", "copies")
	fixtureGit(t, root, "config", "diff.relative", "false")
	fixtureGit(t, root, "config", "core.quotePath", "true")

	write("app/committed.txt", "changed\n")
	write("app/reverted.txt", "changed\n")
	fixtureGit(t, root, "mv", "app/before.txt", "app/after.txt")
	fixtureGit(t, root, "commit", "-qam", "change")
	write("app/reverted.txt", "app/reverted.txt\n")
	write("app/edited.txt", "changed\n")
	write("other/edited.txt", "changed\n")
	write("app/staged.txt", "new\n")
	fixtureGit(t, root, "add", "app/staged.txt")
	fixtureGit(t, root, "rm", "-q", "app/deleted.txt")
	write("app/未跟踪 file.txt", "new\n")
	write("app/build.log", "ignored\n")

	want := []string{"after.txt", "before.txt", "committed.txt", "deleted.txt", "edited.txt", "staged.txt", "未跟踪 file.txt"}
	got, err := gitread.ChangedFiles(t.Context(), filepath.Join(root, "app"), base)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("ChangedFiles in app = %q, %v; want %q", got, err, want)
	}
	if got, err = gitread.ChangedFiles(t.Context(), root, base); err != nil || len(got) != len(want)+1 || !slices.Contains(got, "other/edited.txt") || !slices.Contains(got, "app/未跟踪 file.txt") {
		t.Fatalf("ChangedFiles = %q, %v", got, err)
	}
	for _, commit := range []string{"HEAD", strings.Repeat("f", 40)} {
		if got, err := gitread.ChangedFiles(t.Context(), root, commit); got != nil || err == nil {
			t.Errorf("ChangedFiles(%q) = %q, %v; want an error", commit, got, err)
		}
	}
}

func TestWorktreeNamesItsTopAndThePathInIt(t *testing.T) {
	root, _ := gitWorktree(t)
	inner := filepath.Join(root, "nested dir", "app")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{root: "", inner: filepath.Join("nested dir", "app")} {
		top, prefix, err := gitread.Worktree(t.Context(), dir)
		if err != nil || prefix != want {
			t.Fatalf("Worktree(%s) = %q, %q, %v; want prefix %q", dir, top, prefix, err, want)
		}
		a, errA := os.Stat(top)
		b, errB := os.Stat(root)
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			t.Fatalf("top = %q, want %q", top, root)
		}
	}
	if _, _, err := gitread.Worktree(t.Context(), t.TempDir()); err == nil {
		t.Fatal("a directory outside any worktree was accepted")
	}
}

func TestWorktreesListsEveryCheckoutOfTheRepository(t *testing.T) {
	root, _ := gitWorktree(t)
	other, gone := filepath.Join(t.TempDir(), "other tree"), filepath.Join(t.TempDir(), "gone")
	for _, dir := range []string{other, gone} {
		fixtureGit(t, root, "worktree", "add", "-q", "--detach", dir)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, other} {
		tops, err := gitread.Worktrees(t.Context(), dir)
		if err != nil || len(tops) != 2 {
			t.Fatalf("Worktrees(%s) = %q, %v; want the two that exist", dir, tops, err)
		}
		for i, want := range []string{root, other} {
			a, errA := os.Stat(tops[i])
			b, errB := os.Stat(want)
			if errA != nil || errB != nil || !os.SameFile(a, b) {
				t.Errorf("worktree %d = %q, want %q", i, tops[i], want)
			}
		}
	}
	if _, err := gitread.Worktrees(t.Context(), t.TempDir()); err == nil {
		t.Fatal("a directory outside any repository was accepted")
	}
}

// Git lists a submodule's main checkout by its repository under the
// superproject's .git/modules; what reads it there would miss it.
func TestWorktreesNamesTheMainCheckoutOfASubmodule(t *testing.T) {
	root, _ := gitWorktree(t)
	super := filepath.Dir(root)
	fixtureGit(t, super, "init", "-q", "-b", "main")
	fixtureGit(t, super, "submodule", "--quiet", "add", "--name", "app", "https://example.invalid/app.git", "./"+filepath.Base(root))
	fixtureGit(t, super, "submodule", "--quiet", "absorbgitdirs")
	if info, err := os.Stat(filepath.Join(super, ".git", "modules", "app")); err != nil || !info.IsDir() {
		t.Fatalf("the fixture is no submodule: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other tree")
	fixtureGit(t, root, "worktree", "add", "-q", "--detach", other)
	for _, dir := range []string{root, other} {
		tops, err := gitread.Worktrees(t.Context(), dir)
		if err != nil || len(tops) != 2 {
			t.Fatalf("Worktrees(%s) = %q, %v; want both checkouts", dir, tops, err)
		}
		for i, want := range []string{root, other} {
			a, errA := os.Stat(tops[i])
			b, errB := os.Stat(want)
			if errA != nil || errB != nil || !os.SameFile(a, b) {
				t.Errorf("from %s, worktree %d = %q, want %q", dir, i, tops[i], want)
			}
		}
	}
}

// A bare repository has no main checkout; it stays listed itself.
func TestWorktreesKeepsABareRepository(t *testing.T) {
	root, _ := gitWorktree(t)
	bare, tree := filepath.Join(t.TempDir(), "bare.git"), filepath.Join(t.TempDir(), "tree")
	if err := os.Rename(filepath.Join(root, ".git"), bare); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, bare, "config", "core.bare", "true")
	fixtureGit(t, bare, "worktree", "add", "-q", "--detach", tree)
	tops, err := gitread.Worktrees(t.Context(), tree)
	if err != nil || len(tops) != 2 {
		t.Fatalf("Worktrees = %q, %v; want the repository and its worktree", tops, err)
	}
	a, errA := os.Stat(tops[0])
	b, errB := os.Stat(bare)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Errorf("first = %q, want %q", tops[0], bare)
	}
}

func TestUncommittedListsTheWholeWorktree(t *testing.T) {
	root, _ := gitWorktree(t)
	write := func(rel, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "installed/\n")
	for _, name := range []string{"deleted", "edited", "renamed", "clean"} {
		write(name, name+" content\n")
	}
	fixtureGit(t, root, "add", "-A")
	fixtureGit(t, root, "commit", "-qm", "files")
	write("installed/dependency", "ignored\n")
	inner := filepath.Join(root, "app")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := gitread.Uncommitted(t.Context(), inner); err != nil || len(got) != 0 {
		t.Fatalf("a clean worktree lists %q, %v", got, err)
	}
	write("edited", "other\n")
	write("staged file", "new\n")
	fixtureGit(t, root, "add", "staged file")
	fixtureGit(t, root, "mv", "renamed", "moved")
	write("new dir/untracked é", "new\n")
	if err := os.Remove(filepath.Join(root, "deleted")); err != nil {
		t.Fatal(err)
	}
	want := []string{"deleted", "edited", "moved", "new dir/untracked é", "renamed", "staged file"}
	if got, err := gitread.Uncommitted(t.Context(), inner); err != nil || !slices.Equal(got, want) {
		t.Fatalf("uncommitted = %q, %v; want %q", got, err, want)
	}
	if _, err := gitread.Uncommitted(t.Context(), t.TempDir()); err == nil {
		t.Fatal("a directory outside any worktree was accepted")
	}
}

func TestFirstParentAncestorFollowsTheBranchItself(t *testing.T) {
	root, base := gitWorktree(t)
	tree := fixtureGit(t, root, "rev-parse", "HEAD^{tree}")
	n := 0
	commit := func(parents ...string) string {
		n++
		args := []string{"commit-tree", tree, "-m", fmt.Sprint("fixture ", n)}
		for _, p := range parents {
			args = append(args, "-p", p)
		}
		return fixtureGit(t, root, args...)
	}
	side := commit(base)
	moved := commit(base)
	merge := commit(moved, side)
	tip := commit(merge)
	for _, tc := range []struct {
		name, commit, tip string
		want              bool
	}{
		{"the first parent", moved, merge, true},
		{"further back", base, tip, true},
		{"the merge", merge, tip, true},
		{"the merged side", side, merge, false},
		{"the tip itself", tip, tip, false},
		{"a later commit", tip, merge, false},
		{"another history", commit(), tip, false},
	} {
		if got, err := gitread.FirstParentAncestor(t.Context(), root, tc.commit, tc.tip); got != tc.want || err != nil {
			t.Errorf("%s: FirstParentAncestor = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	if _, err := gitread.FirstParentAncestor(t.Context(), root, "HEAD", tip); err == nil {
		t.Error("a symbolic commit was accepted")
	}
	if _, err := gitread.FirstParentAncestor(t.Context(), root, base, strings.Repeat("f", 40)); err == nil {
		t.Error("a missing tip was accepted")
	}
}

// A branch took a commit in with the first commit of its own line that holds
// it: the commit itself after a fast-forward, a merge otherwise.
func TestEnteredAtFindsTheMergeThatTookACommitIn(t *testing.T) {
	root, base := gitWorktree(t)
	tree := fixtureGit(t, root, "rev-parse", "HEAD^{tree}")
	commit := func(message string, parents ...string) string {
		args := []string{"commit-tree", tree, "-m", message}
		for _, p := range parents {
			args = append(args, "-p", p)
		}
		return fixtureGit(t, root, args...)
	}
	change := commit("change", base)
	main := commit("main", base)
	merge := commit("merge", main, change)
	tip := merge
	for _, n := range []string{"one", "two", "three", "four"} {
		tip = commit(n, tip)
	}
	for name, tc := range map[string]struct{ commit, tip, want string }{
		"merged, then others": {change, tip, merge},
		"the merge itself":    {change, merge, merge},
		"fast-forward":        {main, tip, main},
		"the tip":             {tip, tip, tip},
	} {
		if got, err := gitread.EnteredAt(t.Context(), root, tc.commit, tc.tip); err != nil || got != tc.want {
			t.Errorf("%s: EnteredAt = %s, %v; want %s", name, got, err, tc.want)
		}
	}
	if got, err := gitread.EnteredAt(t.Context(), root, change, main); err == nil || got != "" || !strings.Contains(err.Error(), "does not contain") {
		t.Errorf("a branch without the commit: %s, %v", got, err)
	}
}

func TestRefsAndRemoteBranches(t *testing.T) {
	root, oid := gitWorktree(t)
	ctx := t.Context()
	for _, name := range []string{"origin", "origin/fork"} {
		fixtureGit(t, root, "config", "remote."+name+".url", root)
	}
	branch := fixtureGit(t, root, "symbolic-ref", "HEAD")
	fixtureGit(t, root, "update-ref", "refs/remotes/origin/main", oid)
	fixtureGit(t, root, "update-ref", "refs/remotes/origin/tree", oid+"^{tree}")
	fixtureGit(t, root, "tag", "v1", oid)
	refs, err := gitread.Refs(ctx, root, "refs/remotes/*/main", "refs/remotes/*/tree", "refs/tags/v1")
	if want := []gitread.Ref{{"refs/remotes/origin/main", oid}, {"refs/tags/v1", oid}}; err != nil || !slices.Equal(refs, want) {
		t.Fatalf("Refs = %v, %v; want %v", refs, err, want)
	}
	for name, want := range map[string]string{"origin/main": "refs/remotes/origin/main", "HEAD": branch, "v1": "refs/tags/v1", oid: ""} {
		if got, err := gitread.FullName(ctx, root, name); err != nil || got != want {
			t.Errorf("FullName(%s) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := gitread.FullName(ctx, root, "absent"); err == nil {
		t.Error("an absent name has a full name")
	}
	for ref, want := range map[string]string{
		"refs/remotes/origin/main":         "origin main true",
		"refs/remotes/origin/feat/x":       "origin feat/x true",
		"refs/remotes/origin/fork/release": "origin/fork release true",
		"refs/remotes/gone/main":           "  false",
		"refs/heads/main":                  "  false",
	} {
		remote, branch, ok := gitread.RemoteBranch(ctx, root, ref)
		if got := fmt.Sprint(remote, " ", branch, " ", ok); got != want {
			t.Errorf("RemoteBranch(%s) = %q, want %q", ref, got, want)
		}
	}
	if on, err := gitread.Branch(ctx, root); err != nil || "refs/heads/"+on != branch {
		t.Fatalf("Branch = %q, %v", on, err)
	}
	fixtureGit(t, root, "checkout", "-q", "--detach")
	if on, err := gitread.Branch(ctx, root); err != nil || on != "" {
		t.Fatalf("Branch of a detached HEAD = %q, %v", on, err)
	}
	if _, err := gitread.Branch(ctx, t.TempDir()); err == nil {
		t.Fatal("a directory without a repository has a branch")
	}
}

func TestIgnoredNamesWholeDirectories(t *testing.T) {
	root, _ := gitWorktree(t)
	for name, text := range map[string]string{".gitignore": "/build/\n*.log\n.gitignore\n", "build/a": "a", "build/b/c": "c", "run.log": "x", "new.txt": "seen"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := gitread.Ignored(t.Context(), root)
	if want := []string{".gitignore", "build/", "run.log"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("Ignored = %q, %v; want %q", got, err, want)
	}
}

// A read that takes too long says so, and under a patient context ends all that
// goes on there; Git's own errors and a run that is stopped are neither.
func TestAReadThatTakesTooLong(t *testing.T) {
	root, oid := gitWorktree(t)
	ctx, done := gitread.Patient(t.Context(), time.Minute)
	defer done()
	if got, err := gitread.Commit(ctx, root, "HEAD"); err != nil || got != oid {
		t.Fatalf("HEAD = %s, %v", got, err)
	}
	if _, err := gitread.Commit(ctx, root, "nowhere"); err == nil || errors.Is(err, gitread.ErrTooSlow) || ctx.Err() != nil {
		t.Fatalf("a name that Git does not know: %v, the context: %v", err, ctx.Err())
	}

	late, done := gitread.Patient(t.Context(), time.Nanosecond)
	defer done()
	_, err := gitread.Commit(late, root, "HEAD")
	if !errors.Is(err, gitread.ErrTooSlow) || !strings.HasPrefix(err.Error(), "read local Git rev-parse: no answer within 1ns: ") {
		t.Fatalf("a late read: %v", err)
	}
	if late.Err() == nil || !errors.Is(context.Cause(late), gitread.ErrTooSlow) {
		t.Fatalf("the work went on: %v", context.Cause(late))
	}

	stopped, stop := context.WithCancel(t.Context())
	under, done := gitread.Patient(stopped, time.Minute)
	defer done()
	stop()
	if _, err := gitread.Commit(under, root, "HEAD"); err == nil || errors.Is(err, gitread.ErrTooSlow) || errors.Is(context.Cause(under), gitread.ErrTooSlow) {
		t.Fatalf("a run that was stopped: %v", err)
	}
}
