package scaffold

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// .mulix/.installed is ignored by Git while install-state.json is committed.
// These tests build what Git hands to another checkout: a fresh clone without
// stored baselines, or a checkout whose baselines predate a merged update.

const (
	cloneShipped  = ".claude/skills/mulix-build/SKILL.md"
	cloneTemplate = ".mulix/templates/spec-template.md"
	cloneRetired  = ".claude/skills/mulix-design/SKILL.md"
)

// freshClone installs a project, gives it the vendor files in recorded, and
// drops the baselines that Git does not carry.
func freshClone(t *testing.T, recorded map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	for rel, vendor := range recorded {
		writeProjectFile(t, root, rel, vendor)
		recordVendorForTest(t, root, rel, vendor)
	}
	if err := os.RemoveAll(filepath.Join(root, ".mulix", ".installed")); err != nil {
		t.Fatal(err)
	}
	return root
}

func fileExists(t *testing.T, root, rel string) bool {
	t.Helper()
	_, exists, err := readInstalledFile(root, rel)
	if err != nil {
		t.Fatal(err)
	}
	return exists
}

func vendorRecorded(t *testing.T, root, rel string) bool {
	t.Helper()
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := st.Files[rel]
	return ok
}

// updateAndSettle updates root and checks that a second run changes nothing.
func updateAndSettle(t *testing.T, root string) UpdateResult {
	t.Helper()
	res, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	before := projectSnapshot(t, root)
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, projectSnapshot(t, root)) {
		t.Error("a second update changed the project")
	}
	return res
}

func TestUpdate_FreshCloneUpdatesUnmodifiedFile(t *testing.T) {
	root := freshClone(t, map[string]string{cloneShipped: "previous release\n"})
	res := updateAndSettle(t, root)
	if res.NeedsAttention() || !slices.Contains(res.Updated, cloneShipped) {
		t.Fatalf("an unmodified file was not updated: %+v", res)
	}
	if got := readProjectFile(t, root, cloneShipped); got == "previous release\n" {
		t.Fatal("the previous release's file is still installed")
	}
	if len(res.Backups) != 1 || readProjectFile(t, res.Backups[0], "local/"+cloneShipped) != "previous release\n" {
		t.Fatalf("the replaced file was not backed up: %v", res.Backups)
	}
}

func TestUpdate_FreshCloneKeepsEditsToAnOlderRelease(t *testing.T) {
	root := freshClone(t, map[string]string{cloneShipped: "previous release\n"})
	writeProjectFile(t, root, cloneShipped, "previous release\nproject rule\n")
	res := updateAndSettle(t, root)
	if !reported(res.Blocked, cloneShipped+" ") {
		t.Fatalf("edits that cannot be merged were not reported: %+v", res)
	}
	if got := readProjectFile(t, root, cloneShipped); got != "previous release\nproject rule\n" {
		t.Fatalf("local edits lost: %q", got)
	}
}

func TestUpdate_FreshCloneKeepsEditsToTheCurrentRelease(t *testing.T) {
	root := freshClone(t, nil)
	vendor := readProjectFile(t, root, cloneTemplate)
	writeProjectFile(t, root, cloneTemplate, vendor+"\nproject prompt\n")
	res := updateAndSettle(t, root)
	if res.NeedsAttention() {
		t.Fatalf("edits to the current release need no action: %+v", res)
	}
	if got := readProjectFile(t, root, cloneTemplate); got != vendor+"\nproject prompt\n" {
		t.Fatalf("local edits lost: %q", got)
	}
	if got := readProjectFile(t, root, ".mulix/.installed/"+cloneTemplate); got != vendor {
		t.Fatal("the baseline for later merges was not restored")
	}
}

func TestUpdate_FreshCloneRemovesRetiredFile(t *testing.T) {
	root := freshClone(t, map[string]string{cloneRetired: "retired skill\n"})
	mine := ".claude/skills/mine/SKILL.md"
	writeProjectFile(t, root, mine, "user skill\n")
	res := updateAndSettle(t, root)
	if res.NeedsAttention() || !slices.Contains(res.Removed, cloneRetired) {
		t.Fatalf("the retired file was not removed: %+v", res)
	}
	if fileExists(t, root, cloneRetired) || vendorRecorded(t, root, cloneRetired) {
		t.Fatal("the retired file or its record is still there")
	}
	if len(res.Backups) != 1 || readProjectFile(t, res.Backups[0], "local/"+cloneRetired) != "retired skill\n" {
		t.Fatalf("the removed file was not backed up: %v", res.Backups)
	}
	if got := readProjectFile(t, root, mine); got != "user skill\n" {
		t.Fatal("an unmanaged skill was touched")
	}
}

func TestUpdate_FreshCloneKeepsModifiedRetiredFile(t *testing.T) {
	root := freshClone(t, map[string]string{cloneRetired: "retired skill\n"})
	writeProjectFile(t, root, cloneRetired, "retired skill\nproject rule\n")
	res := updateAndSettle(t, root)
	if !reported(res.Blocked, cloneRetired+" (obsolete, locally modified") {
		t.Fatalf("the modified retired file was not reported: %+v", res)
	}
	if got := readProjectFile(t, root, cloneRetired); got != "retired skill\nproject rule\n" {
		t.Fatalf("local edits lost: %q", got)
	}

	res, err := Update(UpdateOptions{Root: root, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.NeedsAttention() || fileExists(t, root, cloneRetired) || vendorRecorded(t, root, cloneRetired) {
		t.Fatalf("force did not retire the file: %+v", res)
	}
	if len(res.Backups) != 1 || readProjectFile(t, res.Backups[0], "local/"+cloneRetired) != "retired skill\nproject rule\n" {
		t.Fatalf("force lost the local edits: %v", res.Backups)
	}
}

func TestUpdate_FreshCloneReleasesModifiedSuperpowersSkill(t *testing.T) {
	pristine := ".claude/skills/writing-skills/SKILL.md"
	edited := ".claude/skills/using-superpowers/SKILL.md"
	root := freshClone(t, map[string]string{pristine: "vendor\n", edited: "vendor\n"})
	writeProjectFile(t, root, edited, "vendor\nproject rule\n")
	res := updateAndSettle(t, root)
	if res.NeedsAttention() || !slices.Contains(res.Removed, pristine) || !reported(res.Retained, edited+" ") {
		t.Fatalf("retired superpowers skills: %+v", res)
	}
	if got := readProjectFile(t, root, edited); got != "vendor\nproject rule\n" || vendorRecorded(t, root, edited) {
		t.Fatalf("the edited skill was not released as the project's own: %q", got)
	}
}

func TestUpdate_FreshCloneRemovesRetiredExporterAndEntryAlias(t *testing.T) {
	exporter := entryRel(HostClaude, retiredExporterSkill)
	alias := entryRel(HostClaude, entryAliases[0])
	entry := "---\nname: " + entryAliases[0] + "\n---\nlater vendor text\n"
	root := freshClone(t, map[string]string{exporter: "older release\n", alias: entry})
	res := updateAndSettle(t, root)
	if res.NeedsAttention() {
		t.Fatalf("unmodified retired entry points need no action: %+v", res)
	}
	for _, rel := range []string{exporter, alias} {
		if fileExists(t, root, rel) || vendorRecorded(t, root, rel) {
			t.Errorf("%s or its record is still there: %+v", rel, res)
		}
	}
}

func TestUpdate_FreshCloneRetiresHost(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "")
	pristine, edited := ".dsh/skills/mulix-specify/SKILL.md", ".dsh/skills/mulix-build/SKILL.md"
	writeProjectFile(t, root, edited, "LOCAL DSH RULE\n")
	if err := os.RemoveAll(filepath.Join(root, ".mulix", ".installed")); err != nil {
		t.Fatal(err)
	}
	res := updateAndSettle(t, root)
	if res.NeedsAttention() || fileExists(t, root, pristine) || !reported(res.Removed, pristine) {
		t.Fatalf("the retired host's files were left behind: %+v", res)
	}
	if got := readProjectFile(t, root, edited); got != "LOCAL DSH RULE\n" || !reported(res.Retained, edited) {
		t.Fatalf("the edited host file was not kept and reported: %+v", res)
	}
}

// A clone may already lack the retired file: someone deleted it by hand, but
// its record is still committed.
func TestUpdate_ClearsRecordOfAbsentRetiredFile(t *testing.T) {
	root := freshClone(t, map[string]string{cloneRetired: "retired skill\n"})
	if err := os.RemoveAll(filepath.Join(root, ".claude", "skills", "mulix-design")); err != nil {
		t.Fatal(err)
	}
	res := updateAndSettle(t, root)
	if res.NeedsAttention() || vendorRecorded(t, root, cloneRetired) {
		t.Fatalf("the stale record is still there: %+v", res)
	}
}

// An update done in another checkout arrives through Git: the managed files
// and their records are new, while this checkout's baselines are old.
func TestUpdate_AcceptsUpdateMergedThroughGit(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	vendor := readProjectFile(t, root, cloneTemplate)
	writeProjectFile(t, root, cloneTemplate, vendor+"\nproject prompt\n")
	for rel, old := range map[string]string{cloneShipped: "previous release\n", cloneTemplate: "previous template\n", cloneRetired: "retired skill\n"} {
		writeProjectFile(t, root, ".mulix/.installed/"+rel, old)
	}
	res := updateAndSettle(t, root)
	if res.NeedsAttention() {
		t.Fatalf("a merged update needs no action: %+v", res)
	}
	if got := readProjectFile(t, root, cloneTemplate); got != vendor+"\nproject prompt\n" {
		t.Fatalf("local edits lost: %q", got)
	}
	if got := readProjectFile(t, root, ".mulix/.installed/"+cloneTemplate); got != vendor {
		t.Error("the old template baseline was not replaced")
	}
	if fileExists(t, root, ".mulix/.installed/"+cloneRetired) {
		t.Error("the retired file's baseline is still there")
	}
	if len(res.Backups) != 1 || readProjectFile(t, res.Backups[0], "baseline/"+cloneRetired) != "retired skill\n" {
		t.Errorf("the old baseline was not backed up: %v", res.Backups)
	}
}

// Switching to a branch from before the update brings back the old files and
// records under baselines that are already new.
func TestUpdate_ReplacesOldFileUnderNewerBaseline(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, root, cloneShipped, "previous release\n")
	recordVendorForTest(t, root, cloneShipped, "previous release\n")
	res := updateAndSettle(t, root)
	if res.NeedsAttention() || !slices.Contains(res.Updated, cloneShipped) {
		t.Fatalf("an unmodified old file was taken for a local edit: %+v", res)
	}
}
