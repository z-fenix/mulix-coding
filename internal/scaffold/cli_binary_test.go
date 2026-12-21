package scaffold

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// sessionTestBin is the mulix CLI built once for tests that drive a project
// the way an agent does: through the commands its skills name.
var sessionTestBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mulix-script-binary-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	name := "mulix"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	sessionTestBin = filepath.Join(dir, name)
	// Keep the machine-wide verification lock (ADR 0013) inside the run;
	// the binaries the tests start inherit it.
	os.Setenv("MULIX_LOCK_DIR", filepath.Join(dir, "locks"))
	args := []string{"build"}
	if scriptRaceEnabled {
		args = append(args, "-race")
	}
	args = append(args, "-o", sessionTestBin, "./cmd/mulix")
	cmd := exec.Command("go", args...)
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "script CLI build: %v\n%s", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(2)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// scriptEnv puts the test CLI first on PATH and sets or clears the session
// identity.
func scriptEnv(id string) []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if strings.EqualFold(key, "PATH") || strings.EqualFold(key, "MULIX_SESSION_ID") {
			continue
		}
		env = append(env, item)
	}
	env = append(env, "PATH="+filepath.Dir(sessionTestBin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if id != "" {
		env = append(env, "MULIX_SESSION_ID="+id)
	}
	return env
}

// cliProject installs the managed resources for host into a fresh Git
// repository whose path has a space in it.
func cliProject(t *testing.T, host Host) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "ledger project")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(InitOptions{Root: root, Hosts: []Host{host}}); err != nil {
		t.Fatal(err)
	}
	cliRun(t, root, "git", "init", "-q")
	cliRun(t, root, "git", "-c", "user.name=ledger", "-c", "user.email=ledger@example.com", "-c", "maintenance.auto=false", "commit", "-q", "--allow-empty", "-m", "init")
	return root
}

// cliRun runs a command in dir and fails the test unless it succeeds.
func cliRun(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	out, err := cliOutput(dir, name, args...)
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(out)
}

// cliFail runs a command in dir and fails the test unless it fails.
func cliFail(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	out, err := cliOutput(dir, name, args...)
	if err == nil {
		t.Fatalf("unexpected success: %s %v\n%s", name, args, out)
	}
	return out
}

func cliOutput(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, scriptEnv("")
	out, err := cmd.CombinedOutput()
	return string(out), err
}
