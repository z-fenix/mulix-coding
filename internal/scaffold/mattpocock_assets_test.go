package scaffold

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// The pinned Matt Pocock leaf skills, by installed name. code-review is
// installed as two-axis-review because hosts ship their own /code-review.
var mattPocockLeafSkills = []string{
	"codebase-design", "diagnosing-bugs", "domain-modeling", "grilling",
	"pr", "prototype", "research", "retro", "tdd", "two-axis-review",
	"writing-for-agents",
}

// Superpowers skills that workflow v2 replaces; v1 changes still name them.
var v1OnlySuperpowersSkills = []string{
	"brainstorming", "requesting-code-review", "systematic-debugging",
	"test-driven-development", "writing-plans",
}

const v1OnlyDescription = "description: Use only when a mulix phase skill for a workflow v1 change names this skill."

func TestInit_InstallsPinnedMattPocockLeafSkillsVerbatim(t *testing.T) {
	// Install tests dominate this package's time on slow hosts; these two
	// touch only their own temporary roots.
	t.Parallel()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude, HostCodex}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	for _, dir := range []string{".claude/skills", ".agents/skills"} {
		for _, name := range mattPocockLeafSkills {
			body := readProjectFile(t, root, dir+"/"+name+"/SKILL.md")
			if !regexp.MustCompile(`(?m)^name: ` + regexp.QuoteMeta(name) + `$`).MatchString(body) {
				t.Errorf("%s/%s/SKILL.md should declare name %q", dir, name, name)
			}
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), "code-review")); !os.IsNotExist(err) {
			t.Errorf("%s/code-review must not be installed (it collides with the host's /code-review): %v", dir, err)
		}
		tdd := readProjectFile(t, root, dir+"/tdd/SKILL.md")
		if strings.Contains(tdd, "`code-review` skill") || !strings.Contains(tdd, "`two-axis-review` skill") {
			t.Errorf("%s/tdd should point at the renamed two-axis-review skill", dir)
		}
	}
	// Every bundled file installs byte-for-byte for each host.
	count := 0
	err := fs.WalkDir(assets.MattPocock, "mattpocock/skills", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, err := fs.ReadFile(assets.MattPocock, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "mattpocock/skills/")
		for _, dir := range []string{".claude/skills", ".agents/skills"} {
			if got := readProjectFile(t, root, path.Join(dir, rel)); got != string(want) {
				t.Errorf("%s/%s differs from the bundled copy", dir, rel)
			}
		}
		count++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < len(mattPocockLeafSkills) {
		t.Fatalf("expected at least %d bundled files, found %d", len(mattPocockLeafSkills), count)
	}
	if license := readProjectFile(t, root, ".mulix/mattpocock/LICENSE"); !strings.HasPrefix(license, "MIT License") {
		t.Errorf("expected the MIT license, got %q", license)
	}
	if version := readProjectFile(t, root, ".mulix/mattpocock/VERSION"); version != "1.3.2+58af1d77d729\n" {
		t.Errorf("expected pinned version 1.3.2+58af1d77d729, got %q", version)
	}

	files, err := managedFiles([]Host{HostClaude, HostCodex})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.Rel] {
			t.Errorf("two bundled sources install %s", f.Rel)
		}
		seen[f.Rel] = true
	}
}

// Superpowers skills install verbatim, so the bundled copies are what hosts
// see; reading them avoids another full install on slow hosts.
func TestReplacedSuperpowersSkillsAreV1Only(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		body, err := fs.ReadFile(assets.Superpowers, "superpowers/skills/"+name+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	for _, name := range v1OnlySuperpowersSkills {
		if !strings.Contains(read(name), "\n"+v1OnlyDescription+"\n") {
			t.Errorf("%s should be limited to workflow v1 changes", name)
		}
	}
	if strings.Contains(read("verification-before-completion"), "workflow v1") {
		t.Error("retained superpowers skills keep their upstream trigger")
	}
}

// A project installed before the Matt Pocock skills were bundled gains them
// on update, keeps the replaced superpowers skills, and keeps its own edits
// to them while their description changes.
func TestUpdate_FromPreMattPocockInstallAddsLeafSkills(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	for _, p := range []string{".mulix/mattpocock", ".mulix/.installed/.mulix/mattpocock"} {
		if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range mattPocockLeafSkills {
		for _, p := range []string{".claude/skills/" + name, ".mulix/.installed/.claude/skills/" + name} {
			if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(p))); err != nil {
				t.Fatal(err)
			}
		}
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	for rel := range st.Files {
		if strings.HasPrefix(rel, ".mulix/mattpocock/") {
			delete(st.Files, rel)
		}
		for _, name := range mattPocockLeafSkills {
			if strings.HasPrefix(rel, ".claude/skills/"+name+"/") {
				delete(st.Files, rel)
			}
		}
	}
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}
	const rel = ".claude/skills/brainstorming/SKILL.md"
	current := readProjectFile(t, root, rel)
	old := strings.Replace(current, v1OnlyDescription, `description: "You MUST use this before any creative work"`, 1)
	if old == current {
		t.Fatal("test cannot reconstruct the pre-update description")
	}
	writeProjectFile(t, root, ".mulix/.installed/"+rel, old)
	recordVendorForTest(t, root, rel, old)
	writeProjectFile(t, root, rel, old+"\nLocal team note.\n")

	res, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	for _, name := range mattPocockLeafSkills {
		if _, err := os.Stat(filepath.Join(root, ".claude", "skills", name, "SKILL.md")); err != nil {
			t.Errorf("update should install %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix", "mattpocock", "VERSION")); err != nil {
		t.Errorf("update should install the Matt Pocock version stamp: %v", err)
	}
	for _, name := range v1OnlySuperpowersSkills {
		if _, err := os.Stat(filepath.Join(root, ".claude", "skills", name, "SKILL.md")); err != nil {
			t.Errorf("update must keep %s for v1 changes: %v", name, err)
		}
	}
	if len(res.Removed) != 0 {
		t.Errorf("update removed files: %v", res.Removed)
	}
	merged := readProjectFile(t, root, rel)
	if !strings.Contains(merged, v1OnlyDescription) || !strings.Contains(merged, "Local team note.") {
		t.Errorf("expected the v1-only description merged with the local note, got:\n%s", merged)
	}
}
