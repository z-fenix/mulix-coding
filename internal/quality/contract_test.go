package quality

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const policyFixture = "schema: mulix.quality.v1\nsuites:\n  - id: unit\n    command: [go, test, -json, -count=1, ./...]\n    cwd: .\n    format: go-json\n    timeout_seconds: 30\n"

func put(t *testing.T, root, rel, data string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}
func TestContractHoldsCriteriaTasksAndPolicy(t *testing.T) {
	p := fixture(t)
	putNativeValueCheck(t, p, 2, "zero-value", "TestZero")
	c := mustLoadQualityContract(t, p)
	want := []Criterion{{ID: "AC-001", Requirement: "US 1", Expected: "The requested value is returned unchanged."}}
	if !slices.Equal(c.Criteria, want) || !slices.Equal(c.Tasks, []int{1, 2}) || len(c.Policy().Suites) != 1 || c.Policy().Suites[0].ID != "unit" {
		t.Fatalf("contract = %+v, policy %+v", c, c.Policy())
	}
	if none := (Contract{}); none.PlanVersion() != "" || len(none.Policy().Suites) != 0 {
		t.Fatal("a contract nobody loaded has a plan or a policy")
	}
}

// Only one complete fence of the tag counts, whatever its marker; the same
// text quoted in another fence is an example.
func TestBlockReadsExactlyOneTaggedFence(t *testing.T) {
	const fence = "```data\nname: a\n```\n"
	read := func(md string) (string, error) {
		var v struct {
			Name string `yaml:"name"`
		}
		err := Block([]byte(md), "data", &v)
		return v.Name, err
	}
	for name, md := range map[string]string{
		"plain":           "# Title\n\n" + fence,
		"long marker":     "````data\nname: a\n````\n",
		"beside a quoted": "````markdown\n" + fence + "````\n" + fence,
	} {
		if got, err := read(md); err != nil || got != "a" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	for name, md := range map[string]string{
		"missing":        "# Title\n",
		"twice":          fence + fence,
		"only quoted":    "~~~markdown\n" + fence + "~~~\n",
		"not closed":     "```data\nname: a\n",
		"unknown field":  strings.Replace(fence, "name: a", "name: a\nother: b", 1),
		"two documents":  strings.Replace(fence, "name: a", "name: a\n---\nname: b", 1),
		"another marker": "```data\nname: a\n~~~\n",
	} {
		if got, err := read(md); err == nil {
			t.Errorf("%s: accepted %q", name, got)
		}
	}
}
func TestPolicyRejectsInvalidExecutionDefinitions(t *testing.T) {
	for name, policy := range map[string]string{
		"empty suites":    "schema: mulix.quality.v1\nsuites: []\n",
		"empty argv":      strings.Replace(policyFixture, "[go, test, -json, -count=1, ./...]", "[]", 1),
		"unknown parser":  strings.Replace(policyFixture, "go-json", "exit-only", 1),
		"outside cwd":     strings.Replace(policyFixture, "cwd: .", "cwd: ../", 1),
		"unknown field":   policyFixture + "allow_skips: true\n",
		"invalid timeout": strings.Replace(policyFixture, "timeout_seconds: 30", "timeout_seconds: -1", 1),
	} {
		t.Run(name, func(t *testing.T) {
			p := fixture(t)
			put(t, p.Root, ".mulix/quality.yaml", policy)
			if _, err := LoadPolicy(p.Root); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
}
func TestFingerprintBindsEveryInput(t *testing.T) {
	p := fixture(t)
	take := func() Snapshot {
		t.Helper()
		s, err := Fingerprint(t.Context(), p, mustLoadQualityContract(t, p))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := take()
	same := func(change func(*Snapshot)) Snapshot { s := before; change(&s); return s }
	for _, tt := range []struct {
		name, rel, add string
		// what stays as it was once the changed field is set aside
		rest func(now Snapshot) Snapshot
	}{
		{"source", "value.go", "\n// changed\n", func(now Snapshot) Snapshot { return same(func(s *Snapshot) { s.Source = now.Source }) }},
		{"test", "value_test.go", "\n// changed assertion\n", func(now Snapshot) Snapshot { return same(func(s *Snapshot) { s.Source = now.Source }) }},
		{"policy", PolicyPath, "# reviewed policy change\n", func(now Snapshot) Snapshot { return same(func(s *Snapshot) { s.Contract = now.Contract }) }},
		{"spec", p.SpecPath, "\nAdditional business constraint.\n", func(now Snapshot) Snapshot { return same(func(s *Snapshot) { s.Contract = now.Contract }) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			editQualityInput(t, p, tt.rel, func(text string) string { return text + tt.add })
			if now := take(); now == before || now != tt.rest(now) {
				t.Fatalf("changing the %s moved the snapshot from %+v to %+v", tt.name, before, now)
			}
		})
	}
	if take() != before {
		t.Fatal("restoring the inputs did not restore the snapshot")
	}
}
func TestFingerprintExcludesOnlyWorkflowOutputAndBindsProject(t *testing.T) {
	p := fixture(t)
	c, _ := LoadContract(p)
	before, err := Fingerprint(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{p.ReportPath, ".mulix/.runtime/001-x/state.yaml", ".mulix/.locks/change.lock", ".mulix/sessions/x.json", ".mulix/.installed/template.md"} {
		put(t, p.Root, rel, "runtime output")
	}
	after, err := Fingerprint(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("workflow output changed source identity")
	}
	other := fixture(t)
	otherContract, _ := LoadContract(other)
	different, err := Fingerprint(t.Context(), other, otherContract)
	if err != nil {
		t.Fatal(err)
	}
	if before.Project == different.Project {
		t.Fatal("a run can be reused in another project")
	}
}
func TestFingerprintGitIncludesDirtyUntrackedAndDeletedFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	p := fixture(t)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = p.Root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	c, _ := LoadContract(p)
	before, err := Fingerprint(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	put(t, p.Root, "new.go", "package fixture\n")
	untracked, err := Fingerprint(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	if before.Source == untracked.Source {
		t.Fatal("untracked source ignored")
	}
	if err := os.Remove(filepath.Join(p.Root, "new.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(p.Root, "value.go")); err != nil {
		t.Fatal(err)
	}
	deleted, err := Fingerprint(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	if before.Source == deleted.Source {
		t.Fatal("tracked deletion ignored")
	}
}
func TestFingerprintStampsLinksAndMissingFiles(t *testing.T) {
	p := fixture(t)
	c := mustLoadQualityContract(t, p)
	before, err := Fingerprint(t.Context(), p, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(p.Root, "value_test.go")); err != nil {
		t.Fatal(err)
	}
	missing, err := Fingerprint(t.Context(), p, c)
	if err != nil || missing.Source == before.Source {
		t.Fatalf("a removed test file kept the source: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "test.go")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(p.Root, "value_test.go")); err != nil {
		t.Skip("symlink unavailable")
	}
	linked, err := Fingerprint(t.Context(), p, c)
	if err == nil && (linked.Source == before.Source || linked.Source == missing.Source) {
		t.Fatal("a linked test file reads as the original or as no file")
	}
}

// Mutate the fixture's on-disk policy at the Git boundary, after the
// fingerprint has validated its live inputs but before sourcing test data.
func policySnapshotGitProbe(args []string, replacement string) int {
	if len(args) != 4 || args[0] != "-C" || args[2] != "rev-parse" || args[3] != "--is-inside-work-tree" {
		return 2
	}
	data, err := os.ReadFile(replacement)
	if err != nil {
		return 2
	}
	if err := os.WriteFile(filepath.Join(args[1], PolicyPath), data, 0600); err != nil {
		return 2
	}
	if _, err := os.Stdout.WriteString("false\n"); err != nil {
		return 2
	}
	return 0
}

func TestRunsUseThePolicyReadWithTheContract(t *testing.T) {
	probe := t.TempDir()
	git := filepath.Join(probe, "git")
	if runtime.GOOS == "windows" {
		git += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(git, binary, 0700); err != nil {
		t.Fatal(err)
	}
	p := fixture(t)
	accepted, err := LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	before, err := Fingerprint(t.Context(), p, accepted)
	if err != nil {
		t.Fatal(err)
	}
	const alternate = policyFixture + "  - id: extra\n    format: karate-jsonl\n    karate:\n      version: 2.1.5.RC1\n      sha256: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"
	for _, tc := range []struct {
		name string
		read func(context.Context, Project, Contract) (Snapshot, error)
	}{
		{"Karate sources", Fingerprint},
		{"Karate runtime", ExecutionFingerprint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put(t, p.Root, PolicyPath, policyFixture)
			if tc.name == "Karate runtime" {
				// With valid feature scope, only an unexpected runtime lookup
				// can fail; no JAR belongs to the accepted policy.
				put(t, p.Root, karateFinal, "Feature: Probe\n")
				t.Setenv("MULIX_KARATE_JAR", "")
			}
			// Switch at the subprocess boundary, with no racing file loop or
			// timing guesses. The replacement stays outside the project.
			replacement := filepath.Join(t.TempDir(), "replacement.yaml")
			if err := os.WriteFile(replacement, []byte(alternate), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("MULIX_POLICY_PROBE", replacement)
			t.Setenv("PATH", probe+string(os.PathListSeparator)+os.Getenv("PATH"))
			got, err := tc.read(t.Context(), p, accepted)
			if written, readErr := ReadProjectFile(p.Root, PolicyPath); readErr != nil || string(written) != alternate {
				t.Fatalf("fixture did not replace policy at the Git boundary: %v", readErr)
			}
			if err != nil || got.Contract != before.Contract || got.Karate != "" || got.KarateSources != "" {
				t.Fatalf("uncaptured policy affected %s: %+v %v", tc.name, got, err)
			}
		})
	}
	put(t, p.Root, PolicyPath, alternate)
	r, err := Run(t.Context(), p, accepted, t.TempDir(), RunOptions{})
	if err == nil || !strings.Contains(err.Error(), "changed after it was read") || len(r.Suites) != 0 {
		t.Fatalf("a run started on a policy it had not read: %+v %v", r, err)
	}
}
