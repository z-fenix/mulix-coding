package quality

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func fixtureGit(t *testing.T, p Project, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", p.Root, "-c", "user.name=Mulix Fixture", "-c", "user.email=fixture@example.invalid", "-c", "maintenance.auto=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "core.autocrlf=false"}, args...)...)
	cmd.Env = append(cmd.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestCheckCommittedInputsIncludesScopedKarateHelpers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for committed-input checks")
	}
	p := karateFixture(t)
	setKarateProcessFixture(t, p)
	fixtureGit(t, p, "init", "-q")
	put(t, p.Root, ".gitignore", "/.mulix/.runtime/\n")
	fixtureGit(t, p, "add", "-A")
	fixtureGit(t, p, "add", "-f", "--", karateA, karateB, karateFinal)
	fixtureGit(t, p, "commit", "-qm", "fixture inputs without helper")
	c, err := LoadContract(p)
	if err != nil {
		t.Fatal(err)
	}
	check := func() error {
		t.Helper()
		snapshot, err := ExecutionFingerprint(t.Context(), p, c)
		if err != nil {
			t.Fatal(err)
		}
		return CheckCommittedInputs(t.Context(), p, c, RunRecord{Snapshot: snapshot})
	}
	if err := check(); err == nil {
		t.Fatal("an ignored but executed Karate helper was not required in the verified commit")
	}
	fixtureGit(t, p, "add", "-f", "--", karateHelper)
	fixtureGit(t, p, "commit", "-qm", "include authored helper")
	if err := check(); err != nil {
		t.Fatalf("committed Karate tests rejected: %v", err)
	}
	put(t, p.Root, karateHelper, "locally changed helper\n")
	if err := check(); err == nil {
		t.Fatal("changed Karate helper was treated as committed")
	}
}

func TestCheckCommittedInputsSeparatesTestedBytesFromGitHead(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for committed-input checks")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, Project)
		accept bool
	}{
		{"unchanged", func(*testing.T, Project) {}, true},
		{"local report and control file", func(t *testing.T, p Project) {
			put(t, p.Root, p.ReportPath, "local report\n")
			put(t, p.Root, ".mulix/.runtime/001-x/state.yaml", "receipt state\n")
		}, true},
		{"unstaged source", func(t *testing.T, p Project) { put(t, p.Root, "value.go", "package fixture\n// not committed\n") }, false},
		{"staged-only source", func(t *testing.T, p Project) {
			put(t, p.Root, "value.go", "package fixture\n// staged only\n")
			fixtureGit(t, p, "add", "--", "value.go")
			put(t, p.Root, "value.go", "package fixture\n")
		}, false},
		{"untracked source", func(t *testing.T, p Project) { put(t, p.Root, "extra.go", "package fixture\n") }, false},
		{"deleted source", func(t *testing.T, p Project) {
			if err := os.Remove(filepath.Join(p.Root, "value.go")); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"hidden index flag", func(t *testing.T, p Project) { fixtureGit(t, p, "update-index", "--assume-unchanged", "value.go") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			fixtureGit(t, p, "init", "-q")
			fixtureGit(t, p, "add", "--", "go.mod", "value.go", "value_test.go", PolicyPath)
			fixtureGit(t, p, "commit", "-qm", "fixture inputs")
			c, err := LoadContract(p)
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(t, p)
			snapshot, err := Fingerprint(t.Context(), p, c)
			if err != nil {
				t.Fatal(err)
			}
			err = CheckCommittedInputs(t.Context(), p, c, RunRecord{Snapshot: snapshot})
			if (err == nil) != tc.accept {
				t.Fatalf("committed-input check: accepted=%v, want %v (%v)", err == nil, tc.accept, err)
			}
		})
	}
}
