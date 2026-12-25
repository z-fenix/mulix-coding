package gitread_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// The files a comparison names are those under the root, a moved one under both
// its names, and the commits of a branch name also what a later one put back
// and what a merge's author changed in it.
func TestDiffNamesAndTouchedNames(t *testing.T) {
	root, _ := gitWorktree(t)
	git := func(args ...string) string { return fixtureGit(t, root, args...) }
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("kept.txt", "kept\n")
	write("old name.txt", "it moves\n")
	git("add", "-A")
	git("commit", "-qm", "base")
	base := git("rev-parse", "HEAD")
	git("switch", "-qc", "change")
	git("mv", "old name.txt", "new name.txt")
	write("back.txt", "for a while\n")
	git("add", "-A")
	git("commit", "-qm", "move, and try something")
	git("rm", "-q", "back.txt")
	git("commit", "-qm", "put it back")
	git("switch", "-q", "main")
	write("others.txt", "theirs\n")
	git("add", "-A")
	git("commit", "-qm", "others' work")
	target := git("rev-parse", "HEAD")
	git("switch", "-q", "change")
	git("merge", "-q", "--no-commit", "--no-ff", "main")
	write("kept.txt", "changed in the merge\n")
	git("add", "-A")
	git("commit", "-qm", "merge main")
	head := git("rev-parse", "HEAD")

	diff, err := gitread.DiffNames(t.Context(), root, target, head)
	if want := []string{"kept.txt", "new name.txt", "old name.txt"}; err != nil || !slices.Equal(diff, want) {
		t.Errorf("DiffNames = %q, %v; want %q", diff, err, want)
	}
	touched, err := gitread.TouchedNames(t.Context(), root, target, head)
	if want := []string{"back.txt", "kept.txt", "new name.txt", "old name.txt"}; err != nil || !slices.Equal(touched, want) {
		t.Errorf("TouchedNames = %q, %v; want %q", touched, err, want)
	}
	if bases, err := gitread.MergeBases(t.Context(), root, base, head); err != nil || !slices.Equal(bases, []string{base}) {
		t.Errorf("MergeBases = %q, %v", bases, err)
	}
	for _, names := range []func() ([]string, error){
		func() ([]string, error) { return gitread.DiffNames(t.Context(), root, "main", head) },
		func() ([]string, error) { return gitread.TouchedNames(t.Context(), root, target, "HEAD") },
	} {
		if got, err := names(); err == nil {
			t.Errorf("a name that is no object ID gave %q", got)
		}
	}
}
