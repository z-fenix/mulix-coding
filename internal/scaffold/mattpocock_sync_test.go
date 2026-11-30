package scaffold

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The bundled Matt Pocock skills are reproducible from the pinned upstream
// commit, a failed sync leaves the live bundle alone, and unbundled skill
// references are reported rather than rewritten.
func TestMattPocockSync_RegeneratesPinnedBundle(t *testing.T) {
	source := os.Getenv("MULIX_MATTPOCOCK_SOURCE")
	if source == "" {
		t.Skip("set MULIX_MATTPOCOCK_SOURCE to the pinned mattpocock/skills checkout for regeneration proof")
	}
	repo := t.TempDir()
	checkout := filepath.Join(repo, "upstream checkout")
	if out, err := exec.Command("git", "clone", "--quiet", "--no-hardlinks", source, checkout).CombinedOutput(); err != nil {
		t.Fatalf("clone pinned source: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".git", "info", "exclude"), []byte("/skills/engineering/tdd/local-note.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, checkout, "skills/engineering/tdd/local-note.md", "local ignored note\n")

	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "sync-mattpocock.sh"))
	if err != nil {
		t.Fatal(err)
	}
	copyScript := filepath.Join(repo, "scripts", "sync-mattpocock.sh")
	writeProjectFile(t, repo, "scripts/sync-mattpocock.sh", string(script))
	live := filepath.Join(repo, "assets", "mattpocock")
	writeProjectFile(t, repo, "assets/mattpocock/VERSION", "previous bundle\n")
	sync := func() (string, error) {
		out, err := exec.Command("bash", filepath.ToSlash(copyScript), filepath.ToSlash(checkout)).CombinedOutput()
		return string(out), err
	}

	drifted := strings.Replace(string(script), "see the `code-review` skill", "see the `drifted` skill", 1)
	if drifted == string(script) {
		t.Fatal("test cannot inject patch drift")
	}
	writeProjectFile(t, repo, "scripts/sync-mattpocock.sh", drifted)
	if out, err := sync(); err == nil || !strings.Contains(out, "patch matched 0 times") {
		t.Fatalf("expected a rejected exact patch: %v %s", err, out)
	}
	if got := readProjectFile(t, repo, "assets/mattpocock/VERSION"); got != "previous bundle\n" {
		t.Fatalf("failed sync changed the live bundle: %q", got)
	}

	writeProjectFile(t, repo, "scripts/sync-mattpocock.sh", string(script))
	out, err := sync()
	if err != nil {
		t.Fatalf("regeneration: %v %s", err, out)
	}
	if !strings.Contains(out, "two-axis-review/SKILL.md:13 references unbundled skill setup-matt-pocock-skills") {
		t.Errorf("expected the unbundled reference to be reported, got:\n%s", out)
	}
	if _, err := os.Lstat(filepath.Join(live, "skills", "tdd", "local-note.md")); !os.IsNotExist(err) {
		t.Fatalf("ignored checkout file was published: %v", err)
	}
	first := treeDigest(t, live)
	if out, err := sync(); err != nil || !slices.Equal(first, treeDigest(t, live)) {
		t.Fatalf("same pinned input did not regenerate byte-for-byte: %v %s", err, out)
	}
	if committed := treeDigest(t, filepath.Join("..", "..", "assets", "mattpocock")); !slices.Equal(first, committed) {
		t.Fatalf("committed bundle differs from the pinned regeneration:\nregenerated %v\ncommitted   %v", first, committed)
	}
}

func treeDigest(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		entries = append(entries, fmt.Sprintf("%s:%x", filepath.ToSlash(rel), sha256.Sum256(b)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
