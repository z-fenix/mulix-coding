package scaffold

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// installRetiredDSHForTest reproduces what a release that still supported
// DeepSeek Harness left behind: the .dsh/skills tree with pure baselines and
// vendor records, dsh in the host record and the AGENTS.md bootstrap section.
// Shared resources (.mulix/templates, vendor licenses) are written only when
// the project does not have them yet.
func installRetiredDSHForTest(t *testing.T, root, agentsPrefix string) {
	t.Helper()
	files, err := managedFiles([]Host{HostDSH})
	if err != nil {
		t.Fatal(err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(f.Rel))); err == nil && !strings.HasPrefix(f.Rel, ".dsh/") {
			continue
		}
		writeProjectFile(t, root, f.Rel, string(f.Data))
		writeProjectFile(t, root, ".mulix/.installed/"+f.Rel, string(f.Data))
		st.Files[f.Rel] = vendorRecord{SHA256: contentDigest(f.Data)}
	}
	st.Hosts = append(st.Hosts, HostDSH)
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}
	agents, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if !strings.Contains(string(agents), agentsBootstrapBegin) {
		section := agentsBootstrapBegin + "\n\n# mulix — spec-driven workflow controls\n\nInvoke `mulix-using` from `.dsh/skills/`.\n" + agentsBootstrapEnd + "\n"
		writeProjectFile(t, root, "AGENTS.md", agentsPrefix+section)
	}
}

// projectSnapshot maps every file under root to its content.
func projectSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func reported(list []string, rel string) bool {
	for _, item := range list {
		if strings.HasPrefix(item, rel) {
			return true
		}
	}
	return false
}

func TestUpdate_RetiresDSHBesideClaude(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "# Team notes\n\n")
	edited := ".dsh/skills/mulix-build/SKILL.md"
	writeProjectFile(t, root, edited, readProjectFile(t, root, edited)+"\nLOCAL DSH RULE\n")
	mine := ".dsh/skills/mine/SKILL.md"
	writeProjectFile(t, root, mine, "user skill\n")
	pristine := ".dsh/skills/mulix-specify/SKILL.md"

	res, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if res.NeedsAttention() {
		t.Fatalf("retirement must complete without attention, got %+v", res)
	}
	for _, rel := range []string{pristine, ".mulix/.installed/" + pristine, ".mulix/.installed/" + edited} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed: %v", rel, err)
		}
	}
	if !reported(res.Removed, pristine) {
		t.Errorf("expected %s in removed, got %v", pristine, res.Removed)
	}
	if got := readProjectFile(t, root, edited); !strings.Contains(got, "LOCAL DSH RULE") {
		t.Error("the locally edited dsh file was not kept")
	}
	if !reported(res.Retained, edited) {
		t.Errorf("expected the kept edited file to be reported, got retained=%v", res.Retained)
	}
	if got := readProjectFile(t, root, mine); got != "user skill\n" {
		t.Error("an unmanaged user skill under .dsh/skills was touched")
	}
	if _, err := os.Stat(filepath.Join(root, ".agents")); !os.IsNotExist(err) {
		t.Error("retirement installed Codex, which nobody selected")
	}
	if got := readProjectFile(t, root, "AGENTS.md"); got != "# Team notes\n" {
		t.Errorf("expected only the user's AGENTS.md content to remain, got %q", got)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Hosts, []Host{HostClaude}) {
		t.Errorf("hosts = %v, want [claude]", st.Hosts)
	}
	for rel := range st.Files {
		if strings.HasPrefix(rel, ".dsh/") {
			t.Errorf("vendor record survived retirement: %s", rel)
		}
	}

	before := projectSnapshot(t, root)
	again, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if after := projectSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Error("a second update changed the project after retirement")
	}
	if reported(again.Removed, ".dsh/") || reported(again.Retained, ".dsh/") {
		t.Errorf("a second update retired dsh again: %+v", again)
	}
}

func TestUpdate_RetiresDSHBesideCodexKeepsCodexBootstrap(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostCodex}}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "")
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".dsh", "skills", "mulix-using", "SKILL.md")); !os.IsNotExist(err) {
		t.Error("expected the pristine dsh entry to be removed")
	}
	agents := readProjectFile(t, root, "AGENTS.md")
	if strings.Count(agents, agentsBootstrapBegin) != 1 || !strings.Contains(agents, "`.agents/skills/`") || strings.Contains(agents, ".dsh/") {
		t.Errorf("expected the Codex bootstrap section to remain, got:\n%s", agents)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Hosts, []Host{HostCodex}) {
		t.Errorf("hosts = %v, want [codex]", st.Hosts)
	}
}

func TestUpdate_DSHOnlyRefusesWithoutWriting(t *testing.T) {
	root := t.TempDir()
	installRetiredDSHForTest(t, root, "")
	before := projectSnapshot(t, root)
	_, err := Update(UpdateOptions{Root: root})
	if err == nil {
		t.Fatal("a dsh-only project updated without choosing a supported host")
	}
	for _, want := range []string{"DeepSeek Harness", "codex", "claude"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected the refusal to mention %s, got %v", want, err)
		}
	}
	if after := projectSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Error("the refused update changed the project")
	}
}

func TestUpdate_RetirementClearsDSHConflictButKeepsItsMaterial(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "")
	rel := ".dsh/skills/mulix-build/SKILL.md"
	local := readProjectFile(t, root, rel) + "\nLOCAL\n"
	writeProjectFile(t, root, rel, local)
	candidate := ".mulix/.update-conflicts/dsh/SKILL.md"
	writeProjectFile(t, root, candidate, "<<<<<<< incoming (mulix)\n")
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	st.Pending[rel] = pendingUpdate{Stage: "conflict", IncomingSHA256: contentDigest([]byte("incoming")), LocalSHA256: contentDigest([]byte(local)), Candidate: candidate}
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}

	res, err := Update(UpdateOptions{Root: root})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	st, err = loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Pending) != 0 {
		t.Errorf("the retired host's conflict record survived: %v", st.Pending)
	}
	if readProjectFile(t, root, rel) != local || readProjectFile(t, root, candidate) != "<<<<<<< incoming (mulix)\n" {
		t.Error("the local file or the conflict material was not kept")
	}
	if !reported(res.Retained, rel) {
		t.Errorf("expected the kept conflict to be reported, got %v", res.Retained)
	}
}

func TestUpdate_RetirementClearsDSHMigrationCheckpoint(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "")
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	target := entryRel(HostDSH, entrySkillName)
	st.Pending[target] = pendingUpdate{Stage: "accepted-cleanup", IncomingSHA256: contentDigest([]byte("in")), LocalSHA256: contentDigest([]byte("local")),
		AcceptedSHA256: contentDigest([]byte("accepted")), BackupDir: ".mulix/.backups/update-1",
		Sources: []pendingSource{{Rel: entryRel(HostDSH, "using-mulix"), LocalSHA256: contentDigest([]byte("old"))}}}
	if err := saveInstallState(root, st); err != nil {
		t.Fatalf("a retired host's migration checkpoint must stay loadable: %v", err)
	}
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	st, err = loadInstallState(root)
	if err != nil || len(st.Pending) != 0 {
		t.Fatalf("checkpoint survived retirement: %v %v", err, st.Pending)
	}
}

func TestRemoveAgentsBootstrap(t *testing.T) {
	section := agentsBootstrapBegin + "\nold dsh section\n" + agentsBootstrapEnd
	for _, tc := range []struct {
		name, before string
		want         string // "" means the file must not exist
		changed      bool
	}{
		{"user content on both sides", "# Before\n\n" + section + "\n\n# After\n", "# Before\n\n# After\n", true},
		{"only the section", section + "\n", "", true},
		{"no mulix section", "# Team rules\n", "# Team rules\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeProjectFile(t, root, "AGENTS.md", tc.before)
			changed, err := removeAgentsBootstrap(root)
			if err != nil || changed != tc.changed {
				t.Fatalf("changed=%v err=%v, want changed=%v", changed, err, tc.changed)
			}
			got, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
			if tc.want == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("expected AGENTS.md to be removed, got %q", got)
				}
				return
			}
			if string(got) != tc.want {
				t.Fatalf("AGENTS.md = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if changed, err := removeAgentsBootstrap(t.TempDir()); changed || err != nil {
			t.Fatalf("changed=%v err=%v", changed, err)
		}
	})
	t.Run("begin marker without end is refused untouched", func(t *testing.T) {
		root := t.TempDir()
		broken := "# Mine\n" + agentsBootstrapBegin + "\nno end\n"
		writeProjectFile(t, root, "AGENTS.md", broken)
		if _, err := removeAgentsBootstrap(root); err == nil {
			t.Fatal("expected an unmatched marker to be refused")
		}
		if got := readProjectFile(t, root, "AGENTS.md"); got != broken {
			t.Fatal("refused removal changed AGENTS.md")
		}
	})
}

// Releases before host metadata recorded only baselines; those alone must
// identify the retired host.
func TestUpdate_RetiresDSHFoundOnlyByBaselines(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "")
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	st.Hosts = []Host{HostClaude}
	if err := saveInstallState(root, st); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".dsh")); !os.IsNotExist(err) {
		t.Fatalf("expected the baseline-only dsh install to be retired: %v", err)
	}
}

func TestUpdate_RetirementRefusesSymlinkedDSHBaseline(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	installRetiredDSHForTest(t, root, "")
	outside := filepath.Join(t.TempDir(), "outside.md")
	writeProjectFile(t, filepath.Dir(outside), "outside.md", "not mulix\n")
	link := baselinePath(root, ".dsh/skills/mulix-build/linked.md")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	pristine := ".dsh/skills/mulix-specify/SKILL.md"
	if _, err := Update(UpdateOptions{Root: root}); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected the symlinked baseline to be refused, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(pristine))); err != nil {
		t.Fatalf("a refused retirement removed files: %v", err)
	}
	if got := readProjectFile(t, filepath.Dir(outside), "outside.md"); got != "not mulix\n" {
		t.Fatal("the symlink target was touched")
	}
}
