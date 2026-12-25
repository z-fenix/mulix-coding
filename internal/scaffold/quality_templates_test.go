package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledVerifiableAcceptanceContract(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	for rel, required := range map[string][]string{
		".mulix/templates/spec-template.md": {"# Spec: ", "## Acceptance criteria", "- **AC-001** (US 1) "},
		".mulix/templates/quality-template.md": {"mulix.quality.v1", "go-json", "timeout_seconds", ".mulix/quality.yaml", "mandatory", "base: origin/main", "impact:", `{"scope":"whole|selected|none","reason":"..."}`, "MULIX_INCLUDE_TESTS", "mulix owed accept --suite stack", "mulix owed run --checkout DIR", "Karate suites cannot declare a preflight",
			"tests/test_save.py::test_empty", "org.example.SaveTest#savesAnEmptyForm", "rules a second attempt out", "parallel: [[lint, unit]]", "Group suites only when the machine has the memory", "Leave a suite that reads another's output", `java -jar "$MULIX_KARATE_JAR" run`},
		".claude/skills/mulix-build/SKILL.md":   {"mulix task done N", "--commit REV", "mulix handoff"},
		".claude/skills/mulix-verify/SKILL.md":  {"mulix verify", "mulix-review", "blocking: []"},
		".claude/skills/mulix-archive/SKILL.md": {"mulix verify", "--reason", "current"},
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Error(err)
			continue
		}
		// Installed files follow the checkout's line endings (CRLF on Windows),
		// and a command may wrap anywhere.
		text := strings.Join(strings.Fields(string(data)), " ")
		for _, needle := range required {
			if !strings.Contains(text, needle) {
				t.Errorf("%s is missing %q", rel, needle)
			}
		}
	}
	// The runner policy belongs to the project, never to init/update's vendor
	// defaults. Resource refresh must not silently change what is mandatory.
	policy := filepath.Join(root, ".mulix/quality.yaml")
	custom := "project-owned quality policy\n"
	if err := os.WriteFile(policy, []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(UpdateOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(policy)
	if err != nil || string(data) != custom {
		t.Fatal("project policy overwritten", err)
	}
}

// The policy template says what quality.yaml is for, how tests are layered by
// what they need, how a suite names and divides them, how the parts stay apart,
// how a throwaway database in memory is used, and how places, prepare and
// sensitive paths are written (AC-044). The constitution template holds what
// people and agents decide.
func TestTemplatesExplainTheQueue(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(InitOptions{Root: root}); err != nil {
		t.Fatal(err)
	}
	for rel, required := range map[string][]string{
		".mulix/templates/quality-template.md": {
			"tells mulix **what the project's tests are and how to run them**", "What people and agents should do belongs in the constitution, not here.",
			"### Suites by what they need", "Sort the tests by the environment they need", "| `logic` | tests of pure code | none |", "Have `checks` fail when a test belongs to none or to two.",
			"### Suites that run in shards", "`list` prints one item per line on stdout, each once", "Be ready for **both kinds of name**", "Every item needs a result, or the suite does not pass",
			"**Keep the shards apart.**", "Name by the two whatever only one may use: the database, port,", `os.environ.get("MULIX_RUN_ID", uuid.uuid4().hex) + "_" + os.environ.get("MULIX_SHARD", "0")`,
			"remove at the start only what is older than the suite's timeout", "Leave out what holds no test",
			"**Give the tests a throwaway database in memory.**", `--name "pg_${MULIX_RUN_ID}_${MULIX_SHARD:-0}"`, "-p 127.0.0.1::5432", "--tmpfs /var/lib/postgresql/data", "wait until the server answers there", "-c fsync=off", "CREATE DATABASE x TEMPLATE base", "Never use these settings where data matters.",
			"### A merge queue", "**`every_change: true`** marks a suite that `mulix verify` runs whole for each change", "**`prepare`** makes the queue's own checkout ready", "**`sensitive`** lists what a human approves one by one", "**Not with a queue:** `impact` and `regression`",
			"### Places", "**Each command proves what it tested**", `{"commit":"<sha>"}`, "the place cannot fetch it from GitHub", "mulix never goes to another place by itself.", "Addresses, keys and passwords belong in neither file.",
		},
		".mulix/memory/constitution.md": {
			"## Working on several changes", "**At the same time**", "**Where the queue runs**", "mulix reads the section with exactly this heading, 长期合入授权 or Standing merge approval, from the target branch",
		},
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(data)), " ")
		for _, needle := range required {
			if !strings.Contains(text, needle) {
				t.Errorf("%s is missing %q", rel, needle)
			}
		}
	}
}
