package cliutil

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
	"gopkg.in/yaml.v3"
)

// A copy of the test executable acts as a portable fake remote CLI.
func init() {
	if os.Getenv("MULIX_SETUP_TEST_HELPER") != "1" {
		return
	}
	if os.Getenv("MULIX_SETUP_TEST_FAIL") == "1" {
		os.Exit(1)
	}
	if len(os.Args) > 2 && os.Args[2] == "graphql" {
		var request struct {
			Query     string
			Variables map[string]string
		}
		if json.NewDecoder(os.Stdin).Decode(&request) != nil {
			os.Exit(2)
		}
		if log := os.Getenv("MULIX_SETUP_TEST_LOG"); log != "" {
			f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				os.Exit(2)
			}
			fmt.Fprintln(f, request.Query)
			f.Close()
		}
		switch {
		case strings.Contains(request.Query, "createLabel("):
			fmt.Printf(`{"data":{"createLabel":{"label":{"id":"LA_new","name":%q}}}}`, request.Variables["name"])
		case strings.Contains(request.Query, "label(name:") && os.Getenv("MULIX_SETUP_TEST_LABEL") == "1":
			fmt.Printf(`{"data":{"node":{"label":{"id":"LA_found","name":%q}}}}`, request.Variables["name"])
		case strings.Contains(request.Query, "label(name:"):
			fmt.Print(`{"data":{"node":{"label":null}}}`)
		default:
			os.Exit(2)
		}
		os.Exit(0)
	}
	fmt.Printf(`{"id":%s,"node_id":"R_setup","full_name":"Team/Repo"}`, os.Getenv("MULIX_SETUP_TEST_ID"))
	os.Exit(0)
}

func setupFakeGH(t *testing.T) {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	dir := t.TempDir()
	name := "gh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MULIX_SETUP_TEST_HELPER", "1")
	t.Setenv("MULIX_SETUP_TEST_ID", "42")
}

func TestSetupRetainsVerifiedIdentityOfflineAndRejectsReplacement(t *testing.T) {
	root := t.TempDir()
	setupFakeGH(t)
	args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "github", "--hostname", "GitHub.example.test:8443", "--project", "Team/Repo"}
	if out, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("initial setup: %v %s", err, out)
	}
	t.Setenv("MULIX_SETUP_TEST_FAIL", "1")
	out, err := runPresetCLI(t, append(args, "--allow-pending")...)
	if err != nil {
		t.Fatalf("offline setup: %v %s", err, out)
	}
	config, _, err := tracker.LoadConfig(root)
	if err != nil || config.ProjectID != "42" {
		t.Fatalf("offline setup lost verified identity: %+v %v", config, err)
	}
	if !strings.Contains(strings.ToLower(out), "recheck") {
		t.Fatalf("offline recheck failure not reported: %s", out)
	}
	t.Setenv("MULIX_SETUP_TEST_FAIL", "")
	t.Setenv("MULIX_SETUP_TEST_ID", "77")
	if _, err := runPresetCLI(t, args...); err == nil {
		t.Fatal("replacement accepted after offline recheck")
	}
}

func TestSetupCreatesTheLabelsOnlyWhenAuthorized(t *testing.T) {
	root := t.TempDir()
	setupFakeGH(t)
	log := filepath.Join(t.TempDir(), "graphql")
	t.Setenv("MULIX_SETUP_TEST_LOG", log)
	args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "github", "--hostname", "github.example.test", "--project", "Team/Repo"}
	out, err := runPresetCLI(t, args...)
	if err != nil || !strings.Contains(out, `Label "ready-for-agent": missing`) || !strings.Contains(out, `Label "needs-triage": missing`) || !strings.Contains(out, "--create-label") {
		t.Fatalf("setup did not report the missing label: %v\n%s", err, out)
	}
	if calls := trackerRead(t, log); strings.Contains(calls, "createLabel(") {
		t.Fatalf("setup created a label without --create-label:\n%s", calls)
	}
	out, err = runPresetCLI(t, append(args, "--create-label")...)
	if err != nil || !strings.Contains(out, `Label "ready-for-agent": created`) || !strings.Contains(out, `Label "needs-triage": created`) || strings.Count(trackerRead(t, log), "createLabel(") != 2 {
		t.Fatalf("authorized setup did not create the label: %v\n%s", err, out)
	}
	t.Setenv("MULIX_SETUP_TEST_LABEL", "1")
	out, err = runPresetCLI(t, append(args, "--create-label")...)
	if err != nil || !strings.Contains(out, `Label "ready-for-agent": present`) || !strings.Contains(out, `Label "needs-triage": present`) || strings.Count(trackerRead(t, log), "createLabel(") != 2 {
		t.Fatalf("setup recreated an existing label: %v\n%s", err, out)
	}
	t.Setenv("MULIX_SETUP_TEST_FAIL", "1")
	out, err = runPresetCLI(t, append(args, "--create-label", "--allow-pending")...)
	if err != nil || strings.Contains(out, "Label ") || strings.Count(trackerRead(t, log), "createLabel(") != 2 {
		t.Fatalf("an offline setup touched labels: %v\n%s", err, out)
	}
	if _, err := runPresetCLI(t, "_setup", "--dir", t.TempDir(), "--host", "claude", "--tracker", "markdown", "--create-label"); err == nil {
		t.Fatal("--create-label was accepted for a Markdown tracker")
	}
}

func TestSetupCaseOnlySpellingRetainsPin(t *testing.T) {
	root := t.TempDir()
	setupFakeGH(t)
	args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "github", "--hostname", "GitHub.example.test:8443", "--project", "Team/Repo"}
	if _, err := runPresetCLI(t, args...); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MULIX_SETUP_TEST_ID", "77")
	args[len(args)-3] = "github.EXAMPLE.test:8443"
	args[len(args)-1] = "team/repo"
	if _, err := runPresetCLI(t, args...); err == nil {
		t.Fatal("case-only spelling accepted replacement project")
	}
	config, _, err := tracker.LoadConfig(root)
	if err != nil || config.ProjectID != "42" {
		t.Fatalf("original target changed: %+v %v", config, err)
	}
	args[len(args)-3] = "github.example.test:8444"
	if _, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("distinct port should allow explicitly selected new target: %v", err)
	}
	config, _, err = tracker.LoadConfig(root)
	if err != nil || config.ProjectID != "77" || config.Host != "github.example.test:8444" {
		t.Fatalf("distinct port identity wrong: %+v %v", config, err)
	}
}

func TestSetupRejectsStaleLayoutResources(t *testing.T) {
	for _, rel := range []string{".claude/skills/mulix-specify/SKILL.md", ".claude/skills/subagent-driven-development/scripts/task-brief", ".agents/skills/executing-plans/scripts/task-start"} {
		t.Run(rel, func(t *testing.T) {
			root := t.TempDir()
			args := []string{"_setup", "--dir", root, "--host", "claude,codex", "--tracker", "markdown"}
			if out, err := runPresetCLI(t, args...); err != nil {
				t.Fatalf("fresh setup: %v %s", err, out)
			}
			if err := os.Remove(filepath.Join(root, ".mulix/tracker.json")); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(root, rel)
			stale := []byte("stale pre-native workflow\n")
			if err := os.WriteFile(file, stale, 0644); err != nil {
				t.Fatal(err)
			}
			out, err := runPresetCLI(t, args...)
			if err == nil || !strings.Contains(fmt.Sprint(err)+out, "mulix update") {
				t.Fatalf("stale resource accepted: %v %s", err, out)
			}
			if _, err := os.Stat(filepath.Join(root, ".mulix/tracker.json")); !os.IsNotExist(err) {
				t.Fatalf("tracker config created: %v", err)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != string(stale) {
				t.Fatalf("stale file overwritten: %q %v", got, err)
			}
		})
	}
}

func TestSetupRejectsStaleRetainedHost(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%v", force), func(t *testing.T) {
			root := t.TempDir()
			if out, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude,codex", "--tracker", "markdown"); err != nil {
				t.Fatalf("initial dual-host setup: %v %s", err, out)
			}
			config := filepath.Join(root, ".mulix/tracker.json")
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			const rel = ".agents/skills/mulix-specify/SKILL.md"
			const stale = "stale Codex phase skill\n"
			file := filepath.Join(root, filepath.FromSlash(rel))
			if err := os.WriteFile(file, []byte(stale), 0644); err != nil {
				t.Fatal(err)
			}
			args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"}
			if force {
				args = append(args, "--force")
			}
			if _, err := runPresetCLI(t, args...); err == nil || !strings.Contains(err.Error(), rel) {
				t.Errorf("setup should reject retained stale host: %v", err)
			}
			if _, err := os.Stat(config); !os.IsNotExist(err) {
				t.Errorf("setup activated the project layout: %v", err)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != stale {
				t.Errorf("setup changed unselected host skill: %q %v", got, err)
			}
		})
	}
}

func TestSetupProducesProjectGuidance(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs", "adr"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "GLOSSARY.md"), []byte("glossary"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "codex", "--tracker", "markdown"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "docs/agents/triage-labels.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"needs-triage", "needs-info", "ready-for-agent", "ready-for-human", "wontfix"} {
		if !strings.Contains(string(data), role) {
			t.Errorf("missing triage role %s", role)
		}
	}
	data, err = os.ReadFile(filepath.Join(root, "docs/agents/domain.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"../GLOSSARY.md", "../adr/"} {
		if !strings.Contains(string(data), link) {
			t.Errorf("missing domain pointer %s", link)
		}
	}
	remote := t.TempDir()
	setupFakeGH(t)
	if _, err := runPresetCLI(t, "_setup", "--dir", remote, "--host", "claude", "--tracker", "github", "--hostname", "github.example.test", "--project", "Team/Repo"); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(remote, "docs/agents/triage-labels.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Remote label", "needs-triage", "needs-info", "ready-for-agent", "ready-for-human", "wontfix"} {
		if !strings.Contains(string(data), s) {
			t.Errorf("remote mapping missing %q", s)
		}
	}
	data, err = os.ReadFile(filepath.Join(remote, "docs/agents/domain.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "../../GLOSSARY.md") || !strings.Contains(string(data), "../adr/") {
		t.Errorf("missing default domain links: %s", data)
	}
}

func TestSetupPreservesCRLFManagedGuidance(t *testing.T) {
	root := t.TempDir()
	args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"}
	if out, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("initial setup: %v %s", err, out)
	}
	for _, rel := range []string{"docs/agents/issue-tracker.md", "docs/agents/triage-labels.md", "docs/agents/domain.md", "CLAUDE.md"} {
		file := filepath.Join(root, rel)
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		converted := strings.ReplaceAll(string(data), "\n", "\r\n") + "User note.\r\n"
		if err := os.WriteFile(file, []byte(converted), 0644); err != nil {
			t.Fatal(err)
		}
	}
	domain := filepath.Join(root, "docs/agents/domain.md")
	before, err := os.ReadFile(domain)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("CRLF rerun: %v %s", err, out)
	}
	after, err := os.ReadFile(domain)
	if err != nil || string(after) != string(before) {
		t.Fatalf("no-op changed bytes: %q %v", after, err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs/GLOSSARY.md"), []byte("glossary"), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("CRLF update: %v %s", err, out)
	}
	after, err = os.ReadFile(domain)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(string(before), "../../GLOSSARY.md", "../GLOSSARY.md", 1)
	if string(after) != want {
		t.Fatalf("replacement changed outside bytes or line endings: %q", after)
	}
	edited := strings.Replace(want, "before using domain terms", "after user changes", 1)
	if err := os.WriteFile(domain, []byte(edited), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, args...); err == nil {
		t.Fatal("edited CRLF guidance accepted")
	}
	after, err = os.ReadFile(domain)
	if err != nil || string(after) != edited {
		t.Fatalf("edited guidance changed: %q %v", after, err)
	}
}

func TestSetupRefreshesDomainGlossaryPointer(t *testing.T) {
	root := t.TempDir()
	args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"}
	if err := os.WriteFile(filepath.Join(root, "GLOSSARY.md"), []byte("root glossary"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, args...); err != nil {
		t.Fatal(err)
	}
	domain := filepath.Join(root, "docs/agents/domain.md")
	initial, err := os.ReadFile(domain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(initial), "../../GLOSSARY.md") {
		t.Fatalf("root pointer missing: %s", initial)
	}
	customized := append(initial, []byte("\nKeep this user note.\n")...)
	if err := os.WriteFile(domain, customized, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs/GLOSSARY.md"), []byte("docs glossary"), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("repeated setup with new glossary: %v (%s)", err, out)
	}
	refreshed, err := os.ReadFile(domain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(refreshed), "](../GLOSSARY.md)") || !strings.Contains(string(refreshed), "Keep this user note.") {
		t.Fatalf("pointer or user text lost: %s", refreshed)
	}
	if err := os.Remove(filepath.Join(root, "docs/GLOSSARY.md")); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, args...); err != nil {
		t.Fatalf("repeated setup after removing glossary: %v (%s)", err, out)
	}
	refreshed, err = os.ReadFile(domain)
	if err != nil || !strings.Contains(string(refreshed), "](../../GLOSSARY.md)") || !strings.Contains(string(refreshed), "Keep this user note.") {
		t.Fatalf("root pointer or user text lost: %s %v", refreshed, err)
	}
	edited := strings.Replace(string(refreshed), "before using domain terms", "after changing user rules", 1)
	if edited == string(refreshed) {
		t.Fatal("fixture did not edit managed block")
	}
	if err := os.WriteFile(domain, []byte(edited), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, args...); err == nil {
		t.Fatal("edited managed block accepted")
	}
	after, err := os.ReadFile(domain)
	if err != nil || string(after) != edited {
		t.Fatalf("edited guidance changed: %s %v", after, err)
	}
}

func TestSetupUnownedGuidanceBlocksBeforeWrites(t *testing.T) {
	root := t.TempDir()
	docs := filepath.Join(root, "docs", "agents")
	if err := os.MkdirAll(docs, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(docs, "issue-tracker.md")
	before := []byte("Use the existing tracker.\n")
	if err := os.WriteFile(path, before, 0644); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(root, "CLAUDE.md")
	if err := os.WriteFile(user, []byte("keep me\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude,codex", "--tracker", "markdown"); err == nil {
		t.Fatal("unowned guidance accepted")
	}
	for _, rel := range []string{".mulix", ".claude", ".agents", ".codex", "AGENTS.md", "docs/agents/domain.md", "docs/agents/triage-labels.md"} {
		if _, err := os.Lstat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("preflight changed %s: %v", rel, err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(before) {
		t.Fatalf("tracker guidance changed: %s %v", got, err)
	}
	if got, err := os.ReadFile(user); err != nil || string(got) != "keep me\n" {
		t.Fatalf("user guidance changed: %s %v", got, err)
	}
}

func TestSetupStandalone(t *testing.T) {
	// The setup skill is distributed separately and can be copied before any installation.
	skill, err := os.ReadFile(filepath.Join("..", "..", "assets", "skills", "setup-mulix", "SKILL.md"))
	if err != nil {
		t.Fatalf("standalone setup skill unavailable: %v", err)
	}
	lf := strings.ReplaceAll(string(skill), "\r\n", "\n")
	t.Run("LF", func(t *testing.T) { testSetupStandalone(t, []byte(lf)) })
	t.Run("CRLF", func(t *testing.T) { testSetupStandalone(t, []byte(strings.ReplaceAll(lf, "\n", "\r\n"))) })
}

func testSetupStandalone(t *testing.T, skill []byte) {
	t.Helper()
	root := t.TempDir()
	standalone := filepath.Join(root, ".claude", "skills", "setup-mulix", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(standalone), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(standalone, skill, 0644); err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(standalone)
	if err != nil {
		t.Fatal(err)
	}
	front := strings.SplitN(strings.ReplaceAll(string(installed), "\r\n", "\n"), "---", 3)
	if len(front) != 3 {
		t.Fatal("skill frontmatter missing")
	}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(front[1]), &meta); err != nil || meta.Name != filepath.Base(filepath.Dir(standalone)) || strings.TrimSpace(meta.Description) == "" {
		t.Fatalf("skill is not discoverable: %+v, %v", meta, err)
	}
	var args []string
	for _, block := range strings.Split(front[2], "```") {
		if strings.HasPrefix(block, "sh\n") {
			args = strings.Fields(strings.TrimPrefix(block, "sh\n"))
			break
		}
	}
	if len(args) < 2 || args[0] != "mulix" {
		t.Fatalf("skill lacks an executable setup example: %v", args)
	}
	args = args[1:]
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--dir":
			args[i+1] = root
		case "--hostname":
			args[i+1] = "git.example.test"
		case "--project":
			args[i+1] = "group/project"
		}
	}
	t.Setenv("PATH", t.TempDir())
	args = append(args, "--allow-pending")
	out, err := runPresetCLI(t, args...)
	if err != nil {
		t.Fatalf("standalone setup bridge failed: %v; output: %s", err, out)
	}
	for _, rel := range []string{".claude/skills/mulix-using/SKILL.md", ".agents/skills/mulix-using/SKILL.md", ".mulix/tracker.json"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("setup did not install %s: %v", rel, err)
		}
	}
	for _, rel := range []string{".agents/skills/setup-mulix", ".mulix/.installed/.claude/skills/setup-mulix"} {
		if _, err := os.Lstat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("setup skill must not be installed or registered by the bridge: %s: %v", rel, err)
		}
	}
	if got, err := os.ReadFile(standalone); err != nil || string(got) != string(skill) {
		t.Fatalf("setup changed the manually installed skill: %v", err)
	}
	if _, err := runPresetCLI(t, "init", "--dir", t.TempDir()); err == nil {
		t.Error("legacy init must not be registered")
	}
	version, err := runPresetCLI(t, "version")
	if err != nil || !strings.HasPrefix(version, "mulix ") {
		t.Fatalf("skill cannot check binary version: %q %v", version, err)
	}
	help, err := runPresetCLI(t, "--help")
	if err != nil || strings.Contains(help, "_setup") {
		t.Errorf("setup bridge must be hidden from help: %s (%v)", help, err)
	}
}

func TestSetupPreservesUserDocs(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("# User instructions\nKeep my rules.\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil || !strings.Contains(string(got), "Keep my rules.") {
		t.Fatalf("user instructions lost: %s (%v)", got, err)
	}
}

func TestSetupPendingRequiresExplicitChoice(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	userFile := filepath.Join(root, "CLAUDE.md")
	if err := os.WriteFile(userFile, []byte("keep user instructions\n"), 0644); err != nil {
		t.Fatal(err)
	}
	args := []string{"_setup", "--dir", root, "--host", "codex", "--tracker", "gitlab", "--hostname", "git.example.test", "--project", "team/project"}
	if _, err := runPresetCLI(t, args...); err == nil {
		t.Fatal("unreachable tracker accepted without explicit permission")
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix/tracker.json")); !os.IsNotExist(err) {
		t.Fatalf("failed probe saved configuration: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "CLAUDE.md" {
		t.Fatalf("refused probe changed project: %v", entries)
	}
	if b, err := os.ReadFile(userFile); err != nil || string(b) != "keep user instructions\n" {
		t.Fatalf("refused probe changed user file: %q %v", b, err)
	}
	if _, err := runPresetCLI(t, append(args, "--allow-pending")...); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".mulix/tracker.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "git.example.test") || strings.Contains(string(data), "token") {
		t.Fatalf("unexpected pending config %s", data)
	}
	config, found, err := tracker.LoadConfig(root)
	if err != nil || !found || config.ProjectID != "" || config.Project != "team/project" {
		t.Fatalf("pending target is incorrect: %+v, %v, %v", config, found, err)
	}
}

func TestSetupRejectsLinkedInstructionDirectory(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "docs")); err != nil {
		t.Skip(err)
	}
	if _, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"); err == nil {
		t.Fatal("setup followed a symlink outside the project")
	}
	if _, err := os.Stat(filepath.Join(outside, "agents")); !os.IsNotExist(err) {
		t.Fatalf("setup wrote outside the project: %v", err)
	}
}

func TestSetupRepeatAndConflictProtection(t *testing.T) {
	root := t.TempDir()
	args := []string{"_setup", "--dir", root, "--host", "codex", "--tracker", "markdown"}
	if _, err := runPresetCLI(t, args...); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".agents/skills/verification-before-completion/SKILL.md")
	if err := os.WriteFile(path, []byte("custom user skill\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, args...); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "custom user skill\n" {
		t.Fatalf("custom content lost: %s, %v", data, err)
	}
	docs := filepath.Join(root, "docs/agents/issue-tracker.md")
	if err := os.WriteFile(docs, []byte("manually modified guidance\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runPresetCLI(t, args...); err == nil {
		t.Fatal("changed guidance accepted without reconciliation")
	}
}

func TestInitCmd_RetiredDSHIsRefusedBeforeWriting(t *testing.T) {
	dir := chdirTemp(t)

	out, err := runPresetCLI(t, "_setup", "--tracker", "markdown", "--dir", ".", "--host", "dsh")
	if err == nil {
		t.Fatalf("_setup --host dsh succeeded: %s", out)
	}
	if !strings.Contains(err.Error()+out, "codex") {
		t.Errorf("expected the refusal to point at codex, got err=%v out=%s", err, out)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("refused setup wrote %d entries", len(entries))
	}
}

func TestInitCmd_HostCodexInstallsCodexTreeAndBothAgentsSections(t *testing.T) {
	_ = chdirTemp(t)
	user := "# Team rules\n\nKeep this paragraph exactly.\n"
	if err := os.WriteFile("AGENTS.md", []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := runPresetCLI(t, "_setup", "--tracker", "markdown", "--dir", ".", "--host", "codex")
	if err != nil {
		t.Fatalf("_setup --host codex: %v (output: %s)", err, out)
	}
	if _, err := os.Stat(filepath.Join(".agents", "skills", "mulix-using", "SKILL.md")); err != nil {
		t.Errorf("expected the Codex skills tree: %v", err)
	}
	for _, rel := range []string{".claude", ".dsh", "CLAUDE.md"} {
		if _, err := os.Stat(rel); !os.IsNotExist(err) {
			t.Errorf("codex-only setup created %s", rel)
		}
	}
	data, err := os.ReadFile("AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	agents := string(data)
	if !strings.HasPrefix(agents, user) {
		t.Errorf("expected the user's AGENTS.md content to be kept verbatim, got:\n%s", agents)
	}
	if !strings.Contains(agents, setupBegin) || !strings.Contains(agents, "docs/agents/issue-tracker.md") {
		t.Errorf("expected the Mulix project guidance section, got:\n%s", agents)
	}
	if !strings.Contains(agents, "`.agents/skills/`") {
		t.Errorf("expected the bootstrap section to name .agents/skills, got:\n%s", agents)
	}
	if !strings.Contains(out, "Codex:") || !strings.Contains(out, "/hooks") || !strings.Contains(out, "trust") {
		t.Errorf("expected a Codex note on trusting the project and approving the hook, got: %s", out)
	}
	if _, err := os.Stat(filepath.Join(".codex", "hooks.json")); err != nil {
		t.Errorf("expected .codex/hooks.json: %v", err)
	}
	if strings.Contains(out, "Claude Code:") {
		t.Errorf("expected only the Codex note, got: %s", out)
	}

	again, err := runPresetCLI(t, "_setup", "--tracker", "markdown", "--dir", ".", "--host", "codex")
	if err != nil {
		t.Fatalf("repeat _setup --host codex: %v (output: %s)", err, again)
	}
	if repeat, _ := os.ReadFile("AGENTS.md"); string(repeat) != agents {
		t.Errorf("repeat setup changed AGENTS.md:\n%s", repeat)
	}
}

func TestInitCmd_HostClaudeKeepsClaudeNote(t *testing.T) {
	_ = chdirTemp(t)

	out, err := runPresetCLI(t, "_setup", "--tracker", "markdown", "--dir", ".", "--host", "claude")
	if err != nil {
		t.Fatalf("init --host claude: %v (output: %s)", err, out)
	}
	if !strings.Contains(out, "Claude Code") {
		t.Errorf("expected the Claude Code note in the output, got: %s", out)
	}
	if strings.Contains(out, "Codex:") {
		t.Errorf("did not expect the Codex note for a claude-only init, got: %s", out)
	}
	if _, err := os.Stat(filepath.Join(".claude", "settings.json")); err != nil {
		t.Errorf("expected the Claude hook settings to exist: %v", err)
	}
}

func TestInitCmd_BothHosts(t *testing.T) {
	_ = chdirTemp(t)

	out, err := runPresetCLI(t, "_setup", "--tracker", "markdown", "--dir", ".", "--host", "claude,codex")
	if err != nil {
		t.Fatalf("init --host claude,codex: %v (output: %s)", err, out)
	}
	for _, rel := range []string{
		filepath.Join(".claude", "skills", "mulix-using", "SKILL.md"),
		filepath.Join(".agents", "skills", "mulix-using", "SKILL.md"),
		filepath.Join(".claude", "settings.json"),
		filepath.Join("AGENTS.md"),
	} {
		if _, err := os.Stat(rel); err != nil {
			t.Errorf("expected %s to exist: %v", rel, err)
		}
	}
	if !strings.Contains(out, "Claude Code:") || !strings.Contains(out, "Codex:") {
		t.Errorf("expected both host notes in the output, got: %s", out)
	}
}

func TestInitCmd_UnknownHostFails(t *testing.T) {
	_ = chdirTemp(t)

	out, err := runPresetCLI(t, "_setup", "--tracker", "markdown", "--dir", ".", "--host", "cursor")
	if err == nil {
		t.Fatalf("expected an error for an unknown host, output: %s", out)
	}
	if !strings.Contains(err.Error()+out, "unknown host") {
		t.Errorf("expected the error to name the unknown host, got err=%v out=%s", err, out)
	}
}

// Setup turns autonomy on for GitHub and GitLab, keeps an explicit choice on
// rerun, and never turns it on for Markdown (ADR 0005).
func TestSetupAutonomyDefaultsOnForRemoteTrackers(t *testing.T) {
	root := t.TempDir()
	setupFakeGH(t)
	args := []string{"_setup", "--dir", root, "--host", "claude", "--tracker", "github", "--hostname", "github.example.test", "--project", "Team/Repo"}
	autonomous := func() *bool {
		t.Helper()
		c, _, err := tracker.LoadProjectConfig(root)
		if err != nil {
			t.Fatal(err)
		}
		return c.Autonomous
	}
	for _, step := range []struct {
		extra []string
		want  bool
		line  string
	}{
		{nil, true, "Autonomy: on"},
		{[]string{"--autonomy", "off"}, false, "Autonomy: off"},
		{nil, false, "Autonomy: off"},
		{[]string{"--autonomy", "on"}, true, "Autonomy: on"},
	} {
		out, err := runPresetCLI(t, append(append([]string{}, args...), step.extra...)...)
		if err != nil {
			t.Fatalf("setup %v: %v %s", step.extra, err, out)
		}
		if got := autonomous(); got == nil || *got != step.want || !strings.Contains(out, step.line) {
			t.Fatalf("setup %v: autonomous %v, output %s", step.extra, got, out)
		}
	}
	if out, err := runPresetCLI(t, append(append([]string{}, args...), "--autonomy", "maybe")...); err == nil {
		t.Fatalf("accepted an invalid autonomy value: %s", out)
	}
	// A project set up before the setting existed gets the remote default.
	c, _, err := tracker.LoadProjectConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := tracker.SaveConfig(root, c.Target); err != nil {
		t.Fatal(err)
	}
	if out, err := runPresetCLI(t, args...); err != nil || !strings.Contains(out, "Autonomy: on") {
		t.Fatalf("rerun over an unset setting: %v %s", err, out)
	}

	local := t.TempDir()
	markdown := []string{"_setup", "--dir", local, "--host", "claude", "--tracker", "markdown"}
	if out, err := runPresetCLI(t, append(append([]string{}, markdown...), "--autonomy", "on")...); err == nil {
		t.Fatalf("Markdown accepted autonomy: %s", out)
	}
	out, err := runPresetCLI(t, markdown...)
	if err != nil || strings.Contains(out, "Autonomy:") {
		t.Fatalf("Markdown setup: %v %s", err, out)
	}
	if c, _, err := tracker.LoadProjectConfig(local); err != nil || c.IsAutonomous() {
		t.Fatalf("Markdown setup is autonomous: %+v %v", c, err)
	}
}
