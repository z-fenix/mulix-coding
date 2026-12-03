package scaffold

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

func TestInit_WritesExpectedFiles(t *testing.T) {
	root := t.TempDir()

	res, err := Init(InitOptions{Root: root})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("expected nothing skipped on a fresh init, got %v", res.Skipped)
	}

	mustExist := []string{
		".mulix/memory/constitution.md",
		".mulix/templates/spec-template.md",
		".claude/skills/mulix-build/SKILL.md",
		".claude/skills/mulix-using/SKILL.md",
		".claude/skills/brainstorming/SKILL.md",
		".claude/skills/brainstorming/scripts/start-server.sh",
		".claude/skills/test-driven-development/SKILL.md",
		".claude/skills/subagent-driven-development/scripts/sdd-workspace",
		".mulix/superpowers/LICENSE",
		".mulix/.runtime/.gitignore",
		".claude/settings.json",
	}
	for _, rel := range mustExist {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s to exist: %v", rel, err)
		}
	}
}

func TestInit_HookIsRegisteredInSettingsJSON(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if err != nil {
		t.Fatalf("reading settings.json: %v", err)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("parsing settings.json: %v", err)
	}
	var hooks map[string][]hookMatcherGroup
	if err := json.Unmarshal(parsed["hooks"], &hooks); err != nil {
		t.Fatalf("parsing hooks: %v", err)
	}
	preToolUse, ok := hooks["PreToolUse"]
	if !ok || len(preToolUse) == 0 {
		t.Fatalf("expected a PreToolUse hook group, got %+v", hooks)
	}
	found := false
	for _, h := range preToolUse[0].Hooks {
		if h.Command == "mulix hook" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a hook entry with command 'mulix hook', got %+v", preToolUse)
	}
}

func TestInit_PreservesExistingUnrelatedSettings(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	existing := `{"someOtherSetting": "keep-me", "hooks": {"SessionStart": [{"matcher": "startup", "hooks": [{"type": "command", "command": "echo hi"}]}]}}`
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(existing), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(claudeDir, "settings.json"))
	if err != nil {
		t.Fatalf("reading settings.json: %v", err)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("parsing settings.json: %v", err)
	}

	var someOther string
	if err := json.Unmarshal(parsed["someOtherSetting"], &someOther); err != nil || someOther != "keep-me" {
		t.Fatalf("expected someOtherSetting to be preserved, got %q (err=%v)", someOther, err)
	}

	var hooks map[string][]hookMatcherGroup
	if err := json.Unmarshal(parsed["hooks"], &hooks); err != nil {
		t.Fatalf("parsing hooks: %v", err)
	}
	if len(hooks["SessionStart"]) == 0 {
		t.Fatal("expected pre-existing SessionStart hook to be preserved")
	}
	if len(hooks["PreToolUse"]) == 0 {
		t.Fatal("expected PreToolUse hook to be added alongside existing hooks")
	}
}

func TestInit_WithoutForceSkipsExistingFiles(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, ".claude", "skills", "mulix-build")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	customContent := []byte("# my custom override\n")
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), customContent, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	res, err := Init(InitOptions{Root: root})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}

	foundSkipped := false
	for _, s := range res.Skipped {
		if s == ".claude/skills/mulix-build/SKILL.md" {
			foundSkipped = true
		}
	}
	if !foundSkipped {
		t.Fatalf("expected mulix-build SKILL.md to be reported skipped, got %v", res.Skipped)
	}

	data, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
	if err != nil {
		t.Fatalf("reading SKILL.md: %v", err)
	}
	if string(data) != string(customContent) {
		t.Fatal("expected custom SKILL.md content to be left untouched without --force")
	}
}

func TestInit_ForceOverwritesExistingFiles(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, ".claude", "skills", "mulix-build")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("stale"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := Init(InitOptions{Root: root, Force: true}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
	if err != nil {
		t.Fatalf("reading SKILL.md: %v", err)
	}
	if string(data) == "stale" {
		t.Fatal("expected --force to overwrite stale SKILL.md content")
	}
}

func TestInit_IsIdempotent(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatalf("first Init: %v", err)
	}
	res, err := Init(InitOptions{Root: root})
	if err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if len(res.Written) != 0 {
		t.Fatalf("expected second init to write nothing new, got written=%v", res.Written)
	}
}

func TestInit_DefaultHostsAreClaudeOnly(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "settings.json")); err != nil {
		t.Errorf("expected the Claude hook settings to exist: %v", err)
	}
	for _, rel := range []string{".dsh/skills/mulix-using/SKILL.md", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("expected %s to not exist on a claude-only init", rel)
		}
	}
}

func TestInit_HostDSHInstallsDSHTreeAndBootstrap(t *testing.T) {
	root := t.TempDir()
	res, err := Init(InitOptions{Root: root, Hosts: []Host{HostDSH}})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}

	for _, rel := range []string{
		".dsh/skills/mulix-build/SKILL.md",
		".dsh/skills/mulix-using/SKILL.md",
		".dsh/skills/brainstorming/SKILL.md",
		".dsh/skills/test-driven-development/SKILL.md",
		".dsh/skills/subagent-driven-development/scripts/sdd-workspace",
		".mulix/superpowers/LICENSE",
		"AGENTS.md",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("expected %s to exist: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Error("expected a dsh-only init to not touch .claude/settings.json")
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "skills")); !os.IsNotExist(err) {
		t.Error("expected a dsh-only init to not write .claude/skills")
	}

	// mulix's own skills are host-aware: the placeholder must be replaced
	// with the DSH skills directory, and the vendored superpowers skills
	// must be verbatim.
	usingMulix := readProjectFile(t, root, ".dsh/skills/mulix-using/SKILL.md")
	if !strings.Contains(usingMulix, "`.dsh/skills/`") {
		t.Error("expected mulix-using to name the DSH skills directory")
	}
	if strings.Contains(usingMulix, SkillsDirPlaceholder) {
		t.Error("expected no placeholder to survive substitution")
	}
	bundled, err := fs.ReadFile(assets.Superpowers, "superpowers/skills/brainstorming/SKILL.md")
	if err != nil {
		t.Fatalf("reading bundled skill: %v", err)
	}
	if got := readProjectFile(t, root, ".dsh/skills/brainstorming/SKILL.md"); got != string(bundled) {
		t.Error("expected the embedded superpowers skill to be copied verbatim")
	}

	// The bootstrap section names the skills dir and the guard discipline.
	agents := readProjectFile(t, root, "AGENTS.md")
	if !strings.Contains(agents, agentsBootstrapBegin) || !strings.Contains(agents, agentsBootstrapEnd) {
		t.Error("expected AGENTS.md to carry the sentinel markers")
	}
	if !strings.Contains(agents, "`.dsh/skills/`") {
		t.Error("expected AGENTS.md to name the DSH skills directory")
	}

	// Baselines are recorded for the DSH tree so update can manage it.
	if _, err := os.Stat(filepath.Join(root, ".mulix", ".installed", ".dsh", "skills", "mulix-using", "SKILL.md")); err != nil {
		t.Errorf("expected a baseline for the DSH tree: %v", err)
	}

	wroteAgents := false
	for _, w := range res.Written {
		if w == "AGENTS.md (mulix section)" {
			wroteAgents = true
		}
	}
	if !wroteAgents {
		t.Errorf("expected the AGENTS.md section to be reported written, got %v", res.Written)
	}
}

func TestInit_HostCodexInstallsCodexTreeAndBootstrap(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostCodex}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	claude := t.TempDir()
	if _, err := Init(InitOptions{Root: claude, Hosts: []Host{HostClaude}}); err != nil {
		t.Fatalf("claude Init: %v", err)
	}
	if got, want := skillTree(t, root, ".agents/skills"), skillTree(t, claude, ".claude/skills"); !reflect.DeepEqual(got, want) {
		t.Fatalf("codex skill tree differs from claude's:\n got %v\nwant %v", got, want)
	}
	for _, rel := range []string{".claude", ".dsh"} {
		if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("codex-only init created %s", rel)
		}
	}
	usingMulix := readProjectFile(t, root, ".agents/skills/mulix-using/SKILL.md")
	if !strings.Contains(usingMulix, "`.agents/skills/`") || strings.Contains(usingMulix, SkillsDirPlaceholder) {
		t.Error("expected mulix-using to name the Codex skills directory with no placeholder left")
	}
	agents := readProjectFile(t, root, "AGENTS.md")
	if strings.Count(agents, agentsBootstrapBegin) != 1 || !strings.Contains(agents, "`.agents/skills/`") {
		t.Errorf("expected one bootstrap section naming .agents/skills, got:\n%s", agents)
	}
	for _, want := range []string{"`apply_patch`", "`/hooks`", "Bash"} {
		if !strings.Contains(agents, want) {
			t.Errorf("expected the Codex bootstrap to explain the hook boundary (%s), got:\n%s", want, agents)
		}
	}
	if strings.Contains(agents, "has no PreToolUse hook") {
		t.Errorf("the Codex bootstrap must not claim there is no hook:\n%s", agents)
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix", ".installed", ".agents", "skills", "mulix-using", "SKILL.md")); err != nil {
		t.Errorf("expected a baseline for the Codex tree: %v", err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Hosts, []Host{HostCodex}) {
		t.Fatalf("hosts = %v, want [codex]", st.Hosts)
	}
}

func TestInit_HostCodexMergesApplyPatchHookAndKeepsUserHooks(t *testing.T) {
	root := t.TempDir()
	user := `{"description":"team hooks","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"team-guard","timeout":5,"statusMessage":"team"}]}],"Stop":[{"hooks":[{"type":"command","command":"notify"}]}]},"x-team":{"keep":true}}`
	writeProjectFile(t, root, ".codex/hooks.json", user)
	for i := 0; i < 2; i++ {
		if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostCodex}}); err != nil {
			t.Fatalf("Init %d: %v", i+1, err)
		}
	}
	var got struct {
		Description string                        `json:"description"`
		Team        map[string]bool               `json:"x-team"`
		Hooks       map[string][]hookMatcherGroup `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readProjectFile(t, root, ".codex/hooks.json")), &got); err != nil {
		t.Fatal(err)
	}
	if got.Description != "team hooks" || !got.Team["keep"] || len(got.Hooks["Stop"]) != 1 {
		t.Fatalf("user hook content lost: %+v", got)
	}
	var mulix, team int
	for _, g := range got.Hooks["PreToolUse"] {
		for _, h := range g.Hooks {
			switch {
			case g.Matcher == "apply_patch" && h.Type == "command" && h.Command == "mulix hook" && h.Timeout == 15:
				mulix++
			case g.Matcher == "Bash" && h.Command == "team-guard" && h.Extra["statusMessage"] != nil:
				team++
			}
		}
	}
	if mulix != 1 || team != 1 {
		t.Fatalf("expected one mulix apply_patch hook and the team hook, got mulix=%d team=%d: %+v", mulix, team, got.Hooks["PreToolUse"])
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); !os.IsNotExist(err) {
		t.Error("codex setup created .claude")
	}
}

// skillTree lists the files under a project skills directory, relative to it.
func skillTree(t *testing.T, root, dir string) []string {
	t.Helper()
	var out []string
	base := filepath.Join(root, filepath.FromSlash(dir))
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(base, p)
		out = append(out, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatalf("walking %s: %v", dir, err)
	}
	return out
}

func TestInit_HostDSHIsIdempotentIncludingBootstrap(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostDSH}}); err != nil {
		t.Fatalf("first Init: %v", err)
	}
	res, err := Init(InitOptions{Root: root, Hosts: []Host{HostDSH}})
	if err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if len(res.Written) != 0 {
		t.Fatalf("expected second init to write nothing new, got written=%v", res.Written)
	}
	agents := readProjectFile(t, root, "AGENTS.md")
	if got := strings.Count(agents, agentsBootstrapBegin); got != 1 {
		t.Fatalf("expected exactly one mulix section, got %d", got)
	}
}

func TestInit_BothHostsInstallBothTrees(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude, HostDSH}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	for _, rel := range []string{
		".claude/skills/mulix-using/SKILL.md",
		".dsh/skills/mulix-using/SKILL.md",
		".claude/settings.json",
		"AGENTS.md",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Errorf("expected %s to exist: %v", rel, err)
		}
	}
	claude := readProjectFile(t, root, ".claude/skills/mulix-using/SKILL.md")
	if !strings.Contains(claude, "`.claude/skills/`") {
		t.Error("expected the claude copy to name the claude skills dir")
	}
	dsh := readProjectFile(t, root, ".dsh/skills/mulix-using/SKILL.md")
	if !strings.Contains(dsh, "`.dsh/skills/`") {
		t.Error("expected the dsh copy to name the dsh skills dir")
	}
	if claude == dsh {
		t.Error("expected the two installed copies to differ in their skills dir")
	}
}

func TestInit_ClaudeAndCodexTreesEachNameTheirOwnDir(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude, HostCodex}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	claude := readProjectFile(t, root, ".claude/skills/mulix-using/SKILL.md")
	codex := readProjectFile(t, root, ".agents/skills/mulix-using/SKILL.md")
	if !strings.Contains(claude, "`.claude/skills/`") || strings.Contains(claude, "`.agents/skills/`") {
		t.Error("expected the Claude copy to name only .claude/skills")
	}
	if !strings.Contains(codex, "`.agents/skills/`") || strings.Contains(codex, "`.claude/skills/`") {
		t.Error("expected the Codex copy to name only .agents/skills")
	}
	if _, err := os.Stat(filepath.Join(root, ".claude", "settings.json")); err != nil {
		t.Errorf("expected the Claude hook settings: %v", err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Hosts, []Host{HostClaude, HostCodex}) {
		t.Fatalf("hosts = %v", st.Hosts)
	}
}

func TestInit_ForceStopsWhenBackupCannotBeCreated(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	rel := ".mulix/templates/spec-template.md"
	writeProjectFile(t, root, rel, "KEEP LOCAL\n")
	writeProjectFile(t, root, ".mulix/.backups", "not a directory\n")
	if _, err := Init(InitOptions{Root: root, Force: true}); err == nil {
		t.Fatal("force succeeded despite backup failure")
	}
	if got := readProjectFile(t, root, rel); got != "KEEP LOCAL\n" {
		t.Fatalf("local overwritten: %q", got)
	}
}

func TestInit_SkippedCustomFileIsNotTrusted(t *testing.T) {
	root := t.TempDir()
	rel := ".mulix/templates/spec-template.md"
	writeProjectFile(t, root, rel, "CUSTOM\n")
	writeProjectFile(t, root, ".mulix/.installed/"+rel, "CUSTOM\n")
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Files[rel]; ok {
		t.Fatal("skipped custom file was trusted")
	}
	if got := readProjectFile(t, root, ".mulix/.installed/"+rel); got != "CUSTOM\n" {
		t.Fatal("unknown baseline was changed")
	}
}

func TestInit_RegistersPureVendorTrust(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	rel := ".mulix/templates/spec-template.md"
	vendor := readProjectFile(t, root, rel)
	if st.Files[rel].SHA256 != contentDigest([]byte(vendor)) {
		t.Fatal("installed vendor not registered")
	}
	for _, seed := range []string{".mulix/memory/constitution.md", ".mulix/.runtime/.gitignore"} {
		if _, ok := st.Files[seed]; ok {
			t.Fatalf("seed became an updater file: %s", seed)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix", ".backups")); !os.IsNotExist(err) {
		t.Fatalf("fresh init made backup: %v", err)
	}
}

func TestInit_AddingHostsPreservesUnion(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostDSH}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{HostClaude}}); err != nil {
		t.Fatal(err)
	}
	st, err := loadInstallState(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Hosts) != 2 || st.Hosts[0] != HostClaude || st.Hosts[1] != HostDSH {
		t.Fatalf("hosts = %v", st.Hosts)
	}
}

func TestInit_UnknownHostRejected(t *testing.T) {
	if _, err := Init(InitOptions{Root: t.TempDir(), Hosts: []Host{"cursor"}}); err == nil {
		t.Fatal("expected an error for an unknown host")
	}
}
