package quality

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

const preflightSuite = "suites:\n  - id: unit\n    command: [go, test, -json, -count=1, ./...]\n    cwd: .\n    format: go-json\n"

func TestPolicyPreflightIsDeclaredOnceInQualityYAML(t *testing.T) {
	root := t.TempDir()
	put(t, root, PolicyPath, "schema: mulix.quality.v1\npreflight:\n  command: [python3, scripts/preflight.py]\n"+preflightSuite)
	policy, err := LoadPolicy(root)
	if err != nil {
		t.Fatal(err)
	}
	if pf := policy.Preflight; pf == nil || pf.CWD != "." || pf.TimeoutSeconds != DefaultPreflightTimeout || pf.Command[1] != "scripts/preflight.py" {
		t.Fatalf("preflight defaults not applied: %+v", policy.Preflight)
	}
	for _, tc := range []struct{ name, preflight, diagnostic string }{
		{"empty command", "preflight:\n  command: []\n", "needs a command"},
		{"escaping cwd", "preflight:\n  command: [true]\n  cwd: ../elsewhere\n", "invalid suite cwd"},
		{"long timeout", "preflight:\n  command: [true]\n  timeout_seconds: 3600\n", "1..1800"},
		{"unknown key", "preflight:\n  command: [true]\n  retries: 2\n", "retries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			put(t, root, PolicyPath, "schema: mulix.quality.v1\n"+tc.preflight+preflightSuite)
			if _, err := LoadPolicy(root); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatalf("wanted %q, got %v", tc.diagnostic, err)
			}
		})
	}
	put(t, root, PolicyPath, "schema: mulix.quality.v1\n"+preflightSuite)
	put(t, root, PolicyDir+"/more.yaml", "preflight:\n  command: [true]\nsuites:\n  - id: more\n    command: [true]\n    cwd: .\n    format: json\n")
	if _, err := LoadPolicy(root); err == nil || !strings.Contains(err.Error(), "preflight") {
		t.Fatalf("a quality.d file declared a preflight: %v", err)
	}
}

func TestRunPreflightReportsAnEnvironmentFailure(t *testing.T) {
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	t.Setenv(TestsEnv, "stale")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := Project{Root: t.TempDir()}
	var out bytes.Buffer
	if err := RunPreflight(t.Context(), p, Policy{}, &out); err != nil {
		t.Fatalf("a policy without a preflight failed: %v", err)
	}
	pass := Policy{Preflight: &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "pass"}, CWD: ".", TimeoutSeconds: 10}}
	if err := RunPreflight(t.Context(), p, pass, &out); err != nil || !strings.Contains(out.String(), "fixture#TestValue") {
		t.Fatalf("a passing preflight failed or hid its output: %v\n%s", err, out.String())
	}
	fail := Policy{Preflight: &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "fail"}, CWD: ".", TimeoutSeconds: 10}}
	err = RunPreflight(t.Context(), p, fail, &out)
	var pe *PreflightError
	if !errors.As(err, &pe) || !strings.Contains(err.Error(), "exited 1") || !strings.Contains(err.Error(), "not a test result") {
		t.Fatalf("a failing preflight was not an environment failure: %v", err)
	}
}

func TestRunPreflightTimesOut(t *testing.T) {
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	slow := Policy{Preflight: &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "sleep"}, CWD: ".", TimeoutSeconds: 1}}
	err = RunPreflight(t.Context(), Project{Root: t.TempDir()}, slow, &out)
	var pe *PreflightError
	if !errors.As(err, &pe) || !strings.Contains(err.Error(), "timed out after 1s") || errors.Unwrap(err) == nil {
		t.Fatalf("a slow preflight did not time out: %v", err)
	}
	escaping := Policy{Preflight: &Preflight{Command: []string{exe}, CWD: "../outside"}}
	if err := RunPreflight(t.Context(), Project{Root: t.TempDir()}, escaping, &out); !errors.As(err, &pe) {
		t.Fatalf("an escaping preflight cwd ran: %v", err)
	}
	missing := Policy{Preflight: &Preflight{Command: []string{"mulix-no-such-preflight-command"}, CWD: "."}}
	if err := RunPreflight(t.Context(), Project{Root: t.TempDir()}, missing, &out); !errors.As(err, &pe) {
		t.Fatalf("a missing preflight command was not an environment failure: %v", err)
	}
}
