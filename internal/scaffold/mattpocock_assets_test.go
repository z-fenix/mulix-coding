package scaffold

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// The pinned Matt Pocock leaf skills.
var mattPocockLeafSkills = []string{
	"codebase-design", "diagnosing-bugs", "domain-modeling", "grilling",
	"pr", "prototype", "research", "retro", "tdd", "writing-for-agents",
}

// generatedSkills are the phase skills whose text comes from upstream's outer
// skills, by the upstream skills they join (ADR 0018).
var generatedSkills = map[string][]string{
	"mulix-specify": {"grill-with-docs", "to-spec"},
	"mulix-tasks":   {"to-tickets"},
	"mulix-build":   {"implement-spec", "implement"},
	"mulix-verify":  {"code-review"},
}

// Superpowers skills that served only the retired workflow v1.
// The Matt Pocock leaf skills replace them.
var retiredSuperpowersSkills = []string{
	"brainstorming", "requesting-code-review", "systematic-debugging",
	"test-driven-development", "writing-plans",
}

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
		for name, sources := range generatedSkills {
			for _, source := range append(sources, "two-axis-review") {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), source)); !os.IsNotExist(err) {
					t.Errorf("%s/%s must not be installed beside %s: %v", dir, source, name, err)
				}
			}
		}
		tdd := readProjectFile(t, root, dir+"/tdd/SKILL.md")
		if strings.Contains(tdd, "`code-review` skill") || !strings.Contains(tdd, "`mulix-verify` skill") {
			t.Errorf("%s/tdd should point at the review stage's mulix-verify", dir)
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
	if version := readProjectFile(t, root, ".mulix/mattpocock/VERSION"); version != "1.3.2+6634aff3416b\n" {
		t.Errorf("expected pinned version 1.3.2+6634aff3416b, got %q", version)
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

func TestRetiredSuperpowersSkillsAreNotBundled(t *testing.T) {
	files, err := managedFiles([]Host{HostClaude, HostCodex})
	if err != nil {
		t.Fatal(err)
	}
	allRetired := slices.Concat(retiredSuperpowersSkills, retiredExecutorSkills, retiredRemainingSuperpowersSkills)
	for _, f := range files {
		if strings.HasPrefix(f.Rel, SuperpowersDir+"/") {
			t.Errorf("retired superpowers metadata should no longer be bundled: %s", f.Rel)
		}
		for _, name := range allRetired {
			if strings.Contains(f.Rel, "/"+name+"/") {
				t.Errorf("%s should no longer be bundled: %s", name, f.Rel)
			}
		}
	}
}

// A project installed before the Matt Pocock skills were bundled gains them
// on update.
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
	if len(res.Removed) != 0 {
		t.Errorf("update removed files: %v", res.Removed)
	}
}

// A project installed with the design phase, the light track and the separate
// review skill loses their files on update (AC-004). One its team edited stays and is reported.
func TestUpdate_RemovesTheRetiredFlowsFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude, HostCodex}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	const edited = ".agents/skills/mulix-design/SKILL.md"
	shipped := []string{edited, ".claude/skills/mulix-design/SKILL.md", ".claude/skills/two-axis-review/SKILL.md", ".claude/skills/mulix-using/references/light.md", ".agents/skills/mulix-using/references/light.md", ".mulix/templates/light-spec-template.md"}
	for _, rel := range shipped {
		writeProjectFile(t, root, rel, "old\n")
		writeProjectFile(t, root, ".mulix/.installed/"+rel, "old\n")
		recordVendorForTest(t, root, rel, "old\n")
	}
	writeProjectFile(t, root, edited, "old\nLocal team note.\n")
	res, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range shipped {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); (err == nil) != (rel == edited) {
			t.Errorf("%s: %v", rel, err)
		}
	}
	if got := readProjectFile(t, root, edited); got != "old\nLocal team note.\n" {
		t.Errorf("update changed the edited file: %q", got)
	}
	if reported := fmt.Sprintf("%+v", res); len(res.Removed) != len(shipped)-1 || !strings.Contains(reported, edited) {
		t.Errorf("update should report the edited file: %s", reported)
	}
}

// A project installed with the superpowers executors loses them on update.
// A file its team edited stays as the team's own, no longer managed, and
// update still succeeds.
func TestUpdate_RetiresExecutorSkills(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude, HostCodex}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	var shipped []string
	for _, skills := range []string{".claude/skills/", ".agents/skills/"} {
		for _, rel := range []string{"executing-plans/SKILL.md", "executing-plans/scripts/task-done", "subagent-driven-development/SKILL.md", "subagent-driven-development/scripts/task-brief", "finishing-a-development-branch/SKILL.md"} {
			rel = skills + rel
			writeProjectFile(t, root, rel, "old\n")
			writeProjectFile(t, root, ".mulix/.installed/"+rel, "old\n")
			recordVendorForTest(t, root, rel, "old\n")
			shipped = append(shipped, rel)
		}
	}
	const edited = ".claude/skills/executing-plans/SKILL.md"
	writeProjectFile(t, root, edited, "old\nLocal team note.\n")
	const unverified = ".agents/skills/finishing-a-development-branch/SKILL.md"
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	delete(st.Files, unverified)
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}

	res, err := Update(UpdateOptions{Root: root})
	if err != nil || res.NeedsAttention() {
		t.Fatalf("Update: %+v %v", res, err)
	}
	for _, rel := range shipped {
		_, local := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		_, base := os.Stat(filepath.Join(root, ".mulix", ".installed", filepath.FromSlash(rel)))
		kept := rel == edited || rel == unverified
		if kept != (local == nil) || !os.IsNotExist(base) {
			t.Errorf("%s: local kept=%v (want %v), baseline %v", rel, local == nil, kept, base)
		}
	}
	if got := readProjectFile(t, root, edited); got != "old\nLocal team note.\n" {
		t.Errorf("update changed the edited file: %q", got)
	}
	for _, rel := range []string{edited, unverified} {
		if !slices.ContainsFunc(res.Retained, func(r string) bool { return strings.HasPrefix(r, rel+" (retired skill") }) {
			t.Errorf("%s should be reported as kept and no longer managed: %v", rel, res.Retained)
		}
	}
	if len(res.Removed) != len(shipped)-2 {
		t.Errorf("removed %v", res.Removed)
	}
	again, err := Update(UpdateOptions{Root: root})
	if err != nil || again.NeedsAttention() || len(again.Retained)+len(again.Removed) != 0 {
		t.Fatalf("a released file should no longer be managed: %+v %v", again, err)
	}
}

// A project installed before ADR 0014 loses the remaining superpowers skills
// and .mulix/superpowers/ on update; locally edited or unverified files stay
// as the team's own, no longer managed, without failing the update.
func TestUpdate_RetiresRemainingSuperpowersBundle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude, HostCodex}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	var shipped []string
	for _, rel := range []string{".mulix/superpowers/LICENSE", ".mulix/superpowers/VERSION"} {
		writeProjectFile(t, root, rel, "old\n")
		writeProjectFile(t, root, ".mulix/.installed/"+rel, "old\n")
		recordVendorForTest(t, root, rel, "old\n")
		shipped = append(shipped, rel)
	}
	for _, skills := range []string{".claude/skills/", ".agents/skills/"} {
		for _, name := range retiredRemainingSuperpowersSkills {
			rel := skills + name + "/SKILL.md"
			writeProjectFile(t, root, rel, "old\n")
			writeProjectFile(t, root, ".mulix/.installed/"+rel, "old\n")
			recordVendorForTest(t, root, rel, "old\n")
			shipped = append(shipped, rel)
		}
	}
	const edited = ".claude/skills/verification-before-completion/SKILL.md"
	writeProjectFile(t, root, edited, "old\nLocal team note.\n")
	const unverified = ".agents/skills/using-git-worktrees/SKILL.md"
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	delete(st.Files, unverified)
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}

	res, err := Update(UpdateOptions{Root: root})
	if err != nil || res.NeedsAttention() {
		t.Fatalf("Update: %+v %v", res, err)
	}
	for _, rel := range shipped {
		_, local := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		_, base := os.Stat(filepath.Join(root, ".mulix", ".installed", filepath.FromSlash(rel)))
		kept := rel == edited || rel == unverified
		if kept != (local == nil) || !os.IsNotExist(base) {
			t.Errorf("%s: local kept=%v (want %v), baseline %v", rel, local == nil, kept, base)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix", "superpowers")); !os.IsNotExist(err) {
		t.Errorf("empty .mulix/superpowers directory should be removed: %v", err)
	}
	if got := readProjectFile(t, root, edited); got != "old\nLocal team note.\n" {
		t.Errorf("update changed the edited file: %q", got)
	}
	for _, rel := range []string{edited, unverified} {
		if !slices.ContainsFunc(res.Retained, func(r string) bool { return strings.HasPrefix(r, rel+" (retired skill") }) {
			t.Errorf("%s should be reported as kept and no longer managed: %v", rel, res.Retained)
		}
	}
	if len(res.Removed) != len(shipped)-2 {
		t.Errorf("removed %d, want %d: %v", len(res.Removed), len(shipped)-2, res.Removed)
	}
	again, err := Update(UpdateOptions{Root: root})
	if err != nil || again.NeedsAttention() || len(again.Retained)+len(again.Removed) != 0 {
		t.Fatalf("a released file should no longer be managed: %+v %v", again, err)
	}
}

// A project installed while workflow v1 was supported loses the retired
// superpowers skills on update, except the files its team edited.
func TestUpdate_RemovesRetiredSuperpowersSkills(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	for _, name := range retiredSuperpowersSkills {
		rel := ".claude/skills/" + name + "/SKILL.md"
		writeProjectFile(t, root, rel, "old\n")
		writeProjectFile(t, root, ".mulix/.installed/"+rel, "old\n")
		recordVendorForTest(t, root, rel, "old\n")
	}
	const edited = ".claude/skills/systematic-debugging/SKILL.md"
	writeProjectFile(t, root, edited, "old\nLocal team note.\n")

	res, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	for _, name := range retiredSuperpowersSkills {
		dir := filepath.Join(root, ".claude", "skills", name)
		if ".claude/skills/"+name+"/SKILL.md" == edited {
			if got := readProjectFile(t, root, edited); got != "old\nLocal team note.\n" {
				t.Errorf("update must keep the locally edited %s, got %q", edited, got)
			}
			continue
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("update should remove the retired %s skill: %v", name, err)
		}
	}
	if len(res.Removed) != len(retiredSuperpowersSkills)-1 {
		t.Errorf("removed %v", res.Removed)
	}
	if !slices.ContainsFunc(res.Blocked, func(b string) bool { return strings.HasPrefix(b, edited+" ") }) {
		t.Errorf("update should report the edited retired file as retained: %v", res.Blocked)
	}
}
