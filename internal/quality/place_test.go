package quality

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// enterProcess acts as the command that enters a place: it notes what it was
// given and runs it, after saying the commit as MULIX_QUALITY_SAYS asks.
func enterProcess(argv []string) int {
	if f, err := os.OpenFile(filepath.Join(os.Getenv("MULIX_QUALITY_PRINT"), "entered"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
		fmt.Fprintf(f, "%s commit=%s run=%d\n", strings.Join(argv[max(0, len(argv)-2):], " "), os.Getenv(CommitEnv), len(os.Getenv(RunIDEnv)))
		_ = f.Close()
	}
	// Two commands may run at a place at once: each holds a mark of its own.
	mark := filepath.Join(os.Getenv("MULIX_QUALITY_PRINT"), fmt.Sprintf("running-%d", os.Getpid()))
	_ = os.WriteFile(mark, nil, 0600)
	defer func() { _ = os.Remove(mark) }()
	if beside, _ := filepath.Glob(filepath.Join(filepath.Dir(mark), "running-*")); len(beside) > 1 {
		_ = os.WriteFile(filepath.Join(filepath.Dir(mark), "together"), nil, 0600)
	}
	says := os.Getenv("MULIX_QUALITY_SAYS")
	if commit, ok := strings.CutPrefix(says, "shard 2 "); ok {
		if says = ""; os.Getenv(ShardEnv) == "2" {
			says = commit
		}
	}
	switch says {
	case "":
		fmt.Printf("{\"commit\":%q}\n", os.Getenv(CommitEnv))
	case "stderr first":
		fmt.Fprint(os.Stderr, "syncing 50%")
		fmt.Printf("{\"commit\":%q}\n", os.Getenv(CommitEnv))
	case "lost", "missing":
		fmt.Printf("{\"commit\":%q}\n", os.Getenv(CommitEnv))
		if says == "missing" {
			return 127
		}
		return 255
	case "nothing":
	case "unreachable":
		fmt.Fprintln(os.Stderr, "no route to the server")
		return 255
	default:
		fmt.Printf("{\"commit\":%q}\n", says)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	} else if err != nil {
		return 126
	}
	return 0
}

// place is a place that enterProcess stands for.
func place(t *testing.T, shards int) Place {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Place{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "enter"}, Shards: shards}
}

func (f *baselineFixture) entered() []string {
	f.t.Helper()
	path := filepath.Join(f.dir, "entered")
	data, _ := os.ReadFile(path)
	_ = os.Remove(path)
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	slices.Sort(lines)
	return lines
}

const batchCommit = "0123456789abcdef0123456789abcdef01234567"

// At another place mulix puts the command that enters it before a suite's
// command, its list and prepare, and hands each the commit (AC-007, AC-008).
// The place's own number limits the shards, not this machine's cores (AC-004).
func TestCommandsRunBehindThePlacesCommand(t *testing.T) {
	setCores(t, 1, 9)
	f := newBaselineFixture(t)
	f.sharded(4, "legacy")
	f.script("legacy", "a.py b.py c.py", "a.py: a.py::one pass", "b.py: b.py::one pass", "c.py: c.py::one pass")
	exe, _ := os.Executable()
	f.policy.Places = map[string]Place{"server": place(t, 2)}
	f.policy.Prepare = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "prepare", "pass"}, CWD: ".", TimeoutSeconds: 20}
	at, err := openPlace(t.Context(), f.p.Root, f.policy, "server", batchCommit, t.Output())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.policy.prepare(t.Context(), f.p.Root, at, t.Output()); err != nil {
		t.Fatal(err)
	}
	x := execution{p: f.p, stage: batchStage, scratch: t.TempDir(), at: at}
	legacy := x.alone(t.Context(), f.policy.Suites[1], "legacy")
	if legacy.Error != "" || legacy.Passed != 3 || len(legacy.Shards) != 2 || !slices.Equal(legacy.Command, f.policy.Suites[1].Command) {
		t.Fatalf("legacy = %+v", legacy.SuiteResult)
	}
	f.print("gate", "change", results("gate#Coverage pass"))
	if gate := x.alone(t.Context(), f.policy.Suites[2], "gate"); gate.Error != "" {
		t.Fatalf("gate = %+v", gate.SuiteResult)
	}
	tail := " commit=" + batchCommit + " run=32"
	if got, want := f.entered(), []string{"gate trees" + tail, "legacy list" + tail, "legacy shard" + tail, "legacy shard" + tail, "prepare pass" + tail}; !slices.Equal(got, want) {
		t.Fatalf("the place ran %q, want %q", got, want)
	}
	if err := at.misled(); err != nil {
		t.Fatal(err)
	}

	// Without a place everything runs here, and no command learns a commit.
	t.Setenv(CommitEnv, "stale")
	setCores(t, 8, 0)
	here, err := openPlace(t.Context(), f.p.Root, f.policy, "", batchCommit, t.Output())
	if err != nil || here != nil {
		t.Fatalf("this machine is %v, %v", here, err)
	}
	x.at, x.scratch = here, t.TempDir()
	if legacy = x.alone(t.Context(), f.policy.Suites[1], "legacy"); legacy.Error != "" || len(legacy.Shards) != 3 || len(f.entered()) != 1 {
		t.Fatalf("legacy = %+v", legacy.SuiteResult)
	}
}

// A command that does not say it used the batch's commit counts for nothing,
// however it came out, and that is nobody's failure (AC-008).
func TestAPlaceHasToProveItsCommit(t *testing.T) {
	setCores(t, 8, 0)
	other := strings.Repeat("f", 40)
	for says, want := range map[string]string{
		"nothing":     `did not say which commit it ran on at place server: it has to print {"commit":"…"} with the one it used, here ` + batchCommit,
		"unreachable": "How it ended: exited 255: no route to the server",
		other:         "ran on " + other + " at place server, not on " + batchCommit,
	} {
		t.Run(says, func(t *testing.T) {
			t.Setenv("MULIX_QUALITY_SAYS", says)
			f := newBaselineFixture(t)
			f.sharded(2, "legacy")
			f.script("legacy", "a.py b.py", "a.py: a.py::one pass", "b.py: b.py::one pass")
			f.policy.Places = map[string]Place{"server": place(t, 4)}
			open := func() *elsewhere {
				at, err := openPlace(t.Context(), f.p.Root, f.policy, "server", batchCommit, t.Output())
				if err != nil {
					t.Fatal(err)
				}
				return at
			}
			at := open()
			x := execution{p: f.p, stage: batchStage, scratch: t.TempDir(), at: at}
			legacy := x.alone(t.Context(), f.policy.Suites[1], "legacy")
			if err := at.misled(); err == nil || !strings.HasPrefix(err.Error(), "the list command of suite legacy ") || !strings.Contains(err.Error(), want) || legacy.passed() || len(legacy.Tests) != 0 {
				t.Fatalf("misled = %v, legacy = %+v", err, legacy.SuiteResult)
			}
			x.at = open()
			f.print("gate", "change", results("gate#Coverage pass"))
			if gate := x.alone(t.Context(), f.policy.Suites[2], "gate"); gate.passed() || len(gate.Tests) != 0 || !strings.HasPrefix(fmt.Sprint(x.at.misled()), "suite gate ") {
				t.Fatalf("misled = %v, gate = %+v", x.at.misled(), gate.SuiteResult)
			}
			exe, _ := os.Executable()
			f.policy.Prepare = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "pass"}, CWD: "."}
			if err := f.policy.prepare(t.Context(), f.p.Root, open(), t.Output()); err == nil || !strings.HasPrefix(err.Error(), "the prepare command ") || !strings.Contains(err.Error(), "place server") {
				t.Fatalf("prepare = %v", err)
			}
		})
	}
	at := &elsewhere{name: "server", commit: batchCommit}
	if err := at.prove(t.Context(), "shard 1", []byte("{\"commit\":\""+batchCommit+"\"}\n{\"commit\":\""+other+"\"}\n"), "exited 0"); err == nil || !strings.Contains(err.Error(), "ran on "+batchCommit+" and "+other) {
		t.Fatalf("two commits: %v", err)
	}
	for range 64 {
		_ = at.prove(t.Context(), "a shard", nil, "exited 0")
	}
	if err := at.misled(); err == nil || !strings.HasSuffix(err.Error(), "; and 62 more command(s) likewise") {
		t.Fatalf("misled = %v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	at = &elsewhere{name: "server", commit: batchCommit}
	if err := at.prove(stopped, "shard 1", nil, "was stopped"); !errors.Is(err, context.Canceled) || at.misled() != nil {
		t.Fatalf("a run that was stopped: %v, %v", err, at.misled())
	}
}

// Each shard proves its commit for itself (AC-008).
func TestEveryShardProvesItsCommit(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(2, "legacy")
	f.script("legacy", "a.py b.py", "a.py: a.py::one pass", "b.py: b.py::one pass")
	f.policy.Places = map[string]Place{"server": place(t, 4)}
	other := strings.Repeat("f", 40)
	t.Setenv("MULIX_QUALITY_SAYS", "shard 2 "+other)
	at, err := openPlace(t.Context(), f.p.Root, f.policy, "server", batchCommit, t.Output())
	if err != nil {
		t.Fatal(err)
	}
	x := execution{p: f.p, stage: batchStage, scratch: t.TempDir(), at: at}
	legacy := x.alone(t.Context(), f.policy.Suites[1], "legacy")
	if err := at.misled(); err == nil || !strings.Contains(err.Error(), "suite legacy, shard 2, ran on "+other) || legacy.passed() || len(legacy.Tests) != 1 {
		t.Fatalf("misled = %v, legacy = %+v", err, legacy.SuiteResult)
	}
}

// A connection that breaks, or a command that is not there, is the place's
// trouble: the suite did not finish, whatever it had said about its commit.
func TestALostPlaceIsNoFailure(t *testing.T) {
	setCores(t, 8, 0)
	for says, want := range map[string]string{
		"lost":    "ended with exit 255, as ssh does when it loses its connection",
		"missing": "a command could not be started at place server (exit 127)",
	} {
		t.Setenv("MULIX_QUALITY_SAYS", says)
		f := newBaselineFixture(t)
		f.sharded(2, "legacy")
		f.script("legacy", "a.py b.py", "a.py: a.py::one pass", "b.py: b.py::one pass")
		x := execution{p: f.p, stage: batchStage, scratch: t.TempDir(), at: &elsewhere{name: "server", command: place(t, 1).Command, commit: batchCommit, shards: 2}}
		for i, id := range []string{"legacy", "gate"} {
			got := x.alone(t.Context(), f.policy.Suites[i+1], id)
			if got.Incomplete != IncompleteKilled || !strings.Contains(got.Error, want) || x.at.misled() != nil {
				t.Errorf("%s: suite %s = %+v, misled = %v", says, id, got.SuiteResult, x.at.misled())
			}
		}
		x.at = nil
		f.print("gate", "change", results("gate#Coverage pass"))
		if got := x.alone(t.Context(), f.policy.Suites[2], "gate"); got.Incomplete != "" {
			t.Errorf("here: %+v", got.SuiteResult)
		}
	}
}

// Suites that may run beside each other share the place's number (AC-007).
func TestAPlaceRunsNoMoreThanItsNumber(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	for i := range f.policy.Suites {
		f.print(f.policy.Suites[i].ID, "change", results("one pass"))
	}
	c := Contract{version: &contractVersion{policy: f.policy}}
	record := RunRecord{ID: "run"}
	run := suiteRuns{p: f.p, c: c, scratch: t.TempDir(), record: &record, idle: 8, stage: batchStage,
		at: &elsewhere{name: "server", command: place(t, 1).Command, commit: batchCommit, shards: 1}}
	for _, r := range run.runGroup(t.Context(), f.policy.Suites) {
		if r.Error != "" {
			t.Errorf("suite %s: %s", r.ID, r.Error)
		}
	}
	if len(f.entered()) != len(f.policy.Suites) {
		t.Fatal("not every suite ran at the place")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "together")); err == nil {
		t.Fatal("two commands ran at the place at once")
	}
}

// What the entry command writes on stderr does not spoil prepare's proof, and
// its program is found from the project's root wherever a command runs. The
// preflights run behind it too (AC-008, AC-009).
func TestTheEntryCommandWorksFromEveryDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not start a shell script by its name")
	}
	root := t.TempDir()
	put(t, root, "scripts/enter.sh", "#!/bin/sh\nprintf 'syncing 50%%' >&2\necho \"{\\\"commit\\\":\\\"$MULIX_COMMIT\\\"}\"\necho \"$@\" >> \"$ENTERED\"\nexec \"$@\"\n")
	put(t, root, "web/keep", "")
	if err := os.Chmod(filepath.Join(root, "scripts/enter.sh"), 0755); err != nil {
		t.Fatal(err)
	}
	entered := filepath.Join(t.TempDir(), "entered")
	t.Setenv("ENTERED", entered)
	policy := Policy{Places: map[string]Place{"server": {Command: []string{"scripts/enter.sh"}, Shards: 1}},
		Prepare: &Preflight{Command: []string{"echo", "prepare"}, CWD: "web"}, Preflight: &Preflight{Command: []string{"echo", "environment"}, CWD: "."},
		Suites: []Suite{{ID: "web", Preflight: &Preflight{Command: []string{"echo", "database"}, CWD: "web"}}}}
	at, err := openPlace(t.Context(), root, policy, "server", batchCommit, t.Output())
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := policy.prepare(t.Context(), root, at, &log); err != nil {
		t.Fatal(err)
	}
	if err := policy.preflightAt(t.Context(), root, at, &log); err != nil {
		t.Fatal(err)
	}
	if missing, err := policy.suitePreflightsAt(t.Context(), root, nil, at, &log); err != nil || len(missing) != 0 {
		t.Fatalf("missing %v, %v", missing, err)
	}
	if got, _ := os.ReadFile(entered); string(got) != "echo prepare\necho environment\necho database\n" || !strings.Contains(log.String(), "syncing 50%") {
		t.Fatalf("entered with %q:\n%s", got, &log)
	}
}

// A place whose preflight fails is not used, and mulix picks no other by
// itself (AC-009).
func TestAPlaceThatIsNotReadyRunsNothing(t *testing.T) {
	f := newBaselineFixture(t)
	exe, _ := os.Executable()
	server := place(t, 4)
	server.Preflight = &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "fail"}, CWD: ".", TimeoutSeconds: 20}
	f.policy.Places = map[string]Place{"server": server, "other": place(t, 1)}
	var log bytes.Buffer
	at, err := openPlace(t.Context(), f.p.Root, f.policy, "server", batchCommit, &log)
	if at != nil || err == nil || !strings.HasPrefix(err.Error(), "place server is not ready: ") || !strings.Contains(err.Error(), "exited 1") || !strings.Contains(err.Error(), "no suite ran and nothing was recorded") || !strings.Contains(log.String(), "fixture#TestValue") {
		t.Fatalf("place = %v, %v\n%s", at, err, &log)
	}
	if got := f.entered(); len(got) != 1 || got[0] != "" {
		t.Fatalf("something ran there: %q", got)
	}
	if _, err := openPlace(t.Context(), f.p.Root, f.policy, "sever", batchCommit, &log); err == nil || !strings.Contains(err.Error(), `has no place "sever"; it names other, server`) {
		t.Fatalf("an unknown place: %v", err)
	}
	if _, err := openPlace(t.Context(), f.p.Root, Policy{}, "server", batchCommit, &log); err == nil || !strings.Contains(err.Error(), "it names none") {
		t.Fatalf("a policy without places: %v", err)
	}
}

func TestPrepareFails(t *testing.T) {
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	exe, _ := os.Executable()
	policy := Policy{Prepare: &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "fail"}, CWD: ".", TimeoutSeconds: 20}}
	if err := policy.prepare(t.Context(), t.TempDir(), nil, t.Output()); err == nil || !strings.HasPrefix(err.Error(), "the prepare command failed: ") {
		t.Fatalf("prepare = %v", err)
	}
	if err := (Policy{}).prepare(t.Context(), t.TempDir(), nil, t.Output()); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyDeclaresPlaces(t *testing.T) {
	root := t.TempDir()
	put(t, root, "scripts/on_server.sh", "")
	load := func(fields string) (Policy, error) {
		put(t, root, PolicyPath, "schema: mulix.quality.v1\nbase: origin/main\n"+fields+preflightSuite)
		return LoadPolicy(root)
	}
	p, err := load("prepare: {command: [scripts/quality.py, prepare]}\nsensitive: [migrations/**, src/contract.py]\nplaces:\n  server:\n    command: [scripts/on_server.sh]\n    preflight: {command: [scripts/on_server.sh, ready]}\n    shards: 6\n")
	if err != nil {
		t.Fatal(err)
	}
	server := p.Places["server"]
	if server.Shards != 6 || server.Preflight.TimeoutSeconds != DefaultPreflightTimeout || server.Preflight.CWD != "." || p.Prepare.TimeoutSeconds != DefaultPrepareTimeout || len(p.Sensitive) != 2 {
		t.Fatalf("policy = %+v", p)
	}
	if got := fromRoot(root, server.Command); got[0] != filepath.Join(root, "scripts", "on_server.sh") {
		t.Fatalf("the command is %q", got)
	}
	if got := fromRoot(root, []string{"ssh", "server"}); !slices.Equal(got, []string{"ssh", "server"}) {
		t.Fatalf("the command is %q", got)
	}
	for fields, want := range map[string]string{
		"places: {server: {shards: 2}}\n":                                                  "place server needs a command argv",
		"places: {server: {command: [ssh]}}\n":                                             "place server needs shards, 1..64",
		"places: {server: {command: [ssh], shards: 99}}\n":                                 "place server needs shards, 1..64",
		"places: {'a b': {command: [ssh], shards: 1}}\n":                                   `place name "a b" must be`,
		"places: {server: {command: [ssh], shards: 1, preflight: {command: []}}}\n":        "place server preflight needs a command argv",
		"prepare: {command: []}\n":                                                         "quality policy prepare needs a command argv",
		"prepare: {command: [make], timeout_seconds: 9000}\n":                              "prepare timeout must be 1..7200",
		"sensitive: [/migrations]\n":                                                       `sensitive path pattern "/migrations"`,
		"places: {server: {command: [ssh], shards: 1, preflight: {command: [a], x: 1}}}\n": "field x not found",
	} {
		if _, err := load(fields); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", fields, err, want)
		}
	}
}
