package quality

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// shardedProcess acts as a suite that names its tests. list prints what the
// test prepared in SUITE.list; shard runs the items of the file it is given,
// or the tests, each as SUITE.items says: "item: name status [seconds]" per result, where
// flaky fails the first time, or "item: exit N" and "item: sleep".
func shardedProcess(suite, mode string) int {
	dir := os.Getenv("MULIX_QUALITY_PRINT")
	add := func(name, line string) {
		if f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			_, _ = f.WriteString(line)
			_ = f.Close()
		}
	}
	file, given := os.LookupEnv(TestsFileEnv)
	shard, sharded := os.LookupEnv(ShardEnv)
	if mode == "list" {
		add(suite+".runs", fmt.Sprintf("list file=%v shard=%v run=%s\n", given, sharded, os.Getenv(RunIDEnv)))
		data, _ := os.ReadFile(filepath.Join(dir, suite+".list"))
		out, code := string(data), 0
		if rest, ok := strings.CutPrefix(out, "exit "); ok {
			line, after, _ := strings.Cut(rest, "\n")
			_, _ = fmt.Sscan(line, &code)
			out = after
			fmt.Fprintln(os.Stderr, "the list could not be made")
		}
		fmt.Print(out)
		return code
	}
	data, _ := os.ReadFile(file)
	items := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	add("order", "+"+suite+shard+" ")
	defer add("order", "-"+suite+shard+" ")
	add(suite+".runs", fmt.Sprintf("shard=%s run=%s items=%s\n", shard, os.Getenv(RunIDEnv), strings.Join(items, ",")))
	script, _ := os.ReadFile(filepath.Join(dir, suite+".items"))
	code := 0
	for line := range strings.Lines(string(script)) {
		item, result, _ := strings.Cut(strings.TrimSpace(line), ": ")
		fields := strings.Fields(result)
		if len(fields) == 0 || !slices.Contains(items, item) && !slices.Contains(items, fields[0]) {
			continue
		}
		switch fields[0] {
		case "exit":
			_, _ = fmt.Sscan(fields[1], &code)
			continue
		case "sleep":
			time.Sleep(10 * time.Second)
			continue
		case "wait":
			time.Sleep(200 * time.Millisecond)
			continue
		}
		status := fields[1]
		if status == "flaky" {
			marker := filepath.Join(dir, "flaky-"+Digest([]byte(fields[0]))[:8])
			if _, err := os.Stat(marker); err != nil {
				_ = os.WriteFile(marker, nil, 0600)
				status = "fail"
			} else {
				status = "pass"
			}
		}
		if status == "fail" {
			code = 1
		}
		seconds := ""
		if len(fields) > 2 {
			seconds = `,"seconds":` + fields[2]
		}
		fmt.Printf("{\"name\":%q,\"status\":%q%s}\n", fields[0], status, seconds)
	}
	return code
}

// sharded makes suites of the fixture name their tests and run in up to n
// shards.
func (f *baselineFixture) sharded(n int, suites ...string) {
	f.t.Helper()
	f.t.Setenv(RegressionDirEnv, f.t.TempDir())
	f.setPolicy(func(p *Policy) {
		for i := range p.Suites {
			s := &p.Suites[i]
			if !slices.Contains(suites, s.ID) {
				continue
			}
			s.Command = append(slices.Clone(s.Command[:len(s.Command)-1]), "shard")
			s.List = append(slices.Clone(s.Command[:len(s.Command)-1]), "list")
			s.Shards = n
		}
	})
}

// script prepares a sharded suite: what its list prints, and its results.
func (f *baselineFixture) script(suite, list string, items ...string) {
	f.t.Helper()
	put(f.t, f.dir, suite+".list", strings.Join(strings.Fields(list), "\n")+"\n")
	put(f.t, f.dir, suite+".items", strings.Join(items, "\n")+"\n")
}

// shardRuns returns what each start of the suite received since the last
// call: the list's own start first, then the shards by number.
func (f *baselineFixture) shardRuns(suite string) []string {
	f.t.Helper()
	path := filepath.Join(f.dir, suite+".runs")
	data, _ := os.ReadFile(path)
	_ = os.Remove(path)
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	slices.Sort(lines)
	return lines
}

func setCores(t *testing.T, cores, load float64) {
	t.Helper()
	oldCores, oldLoad := machineCores, machineLoad
	machineCores, machineLoad = func() int { return int(cores) }, func() (float64, error) { return load, nil }
	t.Cleanup(func() { machineCores, machineLoad = oldCores, oldLoad })
}

var shardLine = regexp.MustCompile(`^shard=([0-9]*) run=([0-9a-f]{32}) items=(.*)$`)

// A suite with a list and shards runs in shards wherever it runs whole, each
// with its own part of the list in a file, and gives one result (AC-001). The
// shards of one run share its fresh number (AC-005).
func TestASuiteRunsInShards(t *testing.T) {
	setCores(t, 8, 0)
	for _, variable := range []string{TestsFileEnv, ShardEnv, RunIDEnv, CommitEnv} {
		t.Setenv(variable, "stale")
	}
	f := newBaselineFixture(t)
	f.sharded(3, "legacy")
	f.script("legacy", "a.py b.py c.py d.py e.py",
		"a.py: a.py::one pass", "a.py: a.py::two skip", "b.py: b.py::one pass", "c.py: c.py::one pass", "d.py: d.py::one pass", "e.py: e.py::one pass")
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	legacy := suiteByID(t, run, "legacy")
	if legacy.Passed != 5 || legacy.Skipped != 1 || legacy.Failed != 0 || legacy.ExitCode != 0 || len(legacy.Tests) != 6 || len(legacy.Shards) != 3 || !fullSHA256.MatchString(legacy.StdoutDigest) || legacy.Seconds <= 0 {
		t.Fatalf("legacy = %+v", legacy)
	}
	lines := f.shardRuns("legacy")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "list file=false shard=false run=") {
		t.Fatalf("the suite received %q", lines)
	}
	var items []string
	id := strings.TrimPrefix(lines[0], "list file=false shard=false run=")
	for i, line := range lines[1:] {
		m := shardLine.FindStringSubmatch(line)
		if m == nil || m[1] != fmt.Sprint(i+1) || m[2] != id {
			t.Fatalf("shard %d received %q, the list run %s", i+1, line, id)
		}
		items = append(items, strings.Split(m[3], ",")...)
	}
	slices.Sort(items)
	if got := strings.Join(items, " "); got != "a.py b.py c.py d.py e.py" {
		t.Fatalf("the shards ran %q", got)
	}
	report := Summary(run)
	if !strings.Contains(report, "- Suite legacy: exit 0; passed 5, failed 0, skipped 1") || !strings.Contains(report, "  - Shards: 3 for 5 listed item(s); ") {
		t.Fatalf("report:\n%s", report)
	}
	if history := string(ReportWithRun([]byte(report), reportRun("next", true))); strings.Contains(history, "Shards") || !strings.Contains(history, "pass; 3 suite(s)\n") {
		t.Fatalf("history:\n%s", history)
	}
}

// The full backstop runs a suite whole too, so it runs in shards; a baseline
// run names its tests and starts the suite once (AC-001).
func TestEveryWholeRunUsesTheShards(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(2, "legacy")
	f.script("legacy", "value_test.go other_test.go", "value_test.go: value_test.go::old pass", "other_test.go: other_test.go::old pass")
	fixtureGit(t, f.p, "add", "-A")
	fixtureGit(t, f.p, "commit", "-qm", "shards")
	fixtureGit(t, f.p, "branch", "-f", "main", "HEAD")
	fixtureGit(t, f.p, "-C", f.checkout, "switch", "-q", "--detach", "main")
	merged := strings.TrimSpace(gitOutput(t, f.p.Root, "rev-parse", "HEAD"))
	f.print("unit", "base", results("fixture#TestValue pass"))
	f.print("gate", "base", results("gate#Coverage pass"))
	result, err := RunRegression(t.Context(), f.p, f.policy, f.checkout, merged, t.TempDir(), t.Output())
	if err != nil || !result.Passed() || result.Suite.Passed != 4 {
		t.Fatalf("result = %+v, %v", result.Suite, err)
	}
	if lines := f.shardRuns("legacy"); len(lines) != 3 {
		t.Fatalf("the full backstop started %q", lines)
	}
	r := executeSuite(t.Context(), f.p, Contract{named: []TestRef{{Suite: "legacy", Test: "value_test.go"}}}, f.policy.Suites[1], baselineStage, t.TempDir(), "named", Snapshot{})
	if r.Error != "" || r.Passed != 1 {
		t.Fatalf("baseline run = %+v", r)
	}
	if lines := f.shardRuns("legacy"); len(lines) != 1 || !strings.HasPrefix(lines[0], "shard= run=") || !strings.HasSuffix(lines[0], "items=value_test.go") {
		t.Fatalf("the baseline run started %q", lines)
	}
}

// Every listed item needs a result, every result an item, and no test may run
// in two shards; otherwise the suite did not pass, and the error says which
// (AC-002).
func TestShardsMustCoverTheList(t *testing.T) {
	setCores(t, 8, 0)
	for _, tc := range []struct {
		name, list string
		items      []string
		want       string
	}{
		{"nested names", "a.py::T a.py web pkg", []string{"a.py::T: a.py::T::one pass", "a.py: a.py::two pass", "web: web/login/form#Works pass", "pkg: pkg.mod.Class#method pass"}, ""},
		{"only skipped results", "a.py b.py", []string{"a.py: a.py::one skip", "b.py: b.py::one pass"}, ""},
		{"an item without a result", "a.py b.py c.py", []string{"a.py: a.py::one pass"}, "2 listed item(s) have no result: `b.py`, `c.py`"},
		{"a result without an item", "a.py", []string{"a.py: a.py::one pass", "a.py: b.py::one pass", "a.py: a.pyx::one pass"}, "2 result(s) belong to no listed item: `a.pyx::one`, `b.py::one`"},
		{"a test in two shards", "a.py b.py", []string{"a.py: a.py::one pass", "b.py: b.py::one pass", "b.py: a.py::one pass"}, "1 test(s) ran in more than one shard: `a.py::one`"},
		{"a shard that broke", "a.py b.py", []string{"a.py: a.py::one pass", "b.py: exit 3"}, "shard 2 of 2: exit 3 does not match 0 failed test(s)"},
		{"nothing but skips", "a.py b.py", []string{"a.py: a.py::one skip", "b.py: b.py::one skip"}, "suite legacy executed no non-skipped tests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBaselineFixture(t)
			f.sharded(4, "legacy")
			f.script("legacy", tc.list, tc.items...)
			run, err := f.final()
			legacy := suiteByID(t, run, "legacy")
			if tc.want == "" {
				if err != nil || legacy.Error != "" {
					t.Fatalf("run = %v, legacy = %+v", err, legacy)
				}
				return
			}
			requireRunError(t, run, err, tc.want)
			if !strings.Contains(legacy.Error, tc.want) || legacy.Incomplete != "" {
				t.Fatalf("error = %q, want %q", legacy.Error, tc.want)
			}
		})
	}
}

// Without a usable list nothing of the suite runs.
func TestAListMustBeUsable(t *testing.T) {
	setCores(t, 8, 0)
	for name, tc := range map[string]struct{ list, want string }{
		"failed": {"exit 3\na.py\n", "its list command exited 3: the list could not be made"},
		"empty":  {"\n\n", "its list command printed no item"},
		"twice":  {"a.py\nb.py\na.py\n", "its list names `a.py` more than once"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBaselineFixture(t)
			f.sharded(2, "legacy")
			f.script("legacy", "", "a.py: a.py::one pass")
			put(t, f.dir, "legacy.list", tc.list)
			run, err := f.final()
			requireRunError(t, run, err, tc.want)
			if lines := f.shardRuns("legacy"); len(lines) != 1 {
				t.Fatalf("the suite started %q", lines)
			}
		})
	}
}

// A shard that does not finish leaves the suite unfinished, unless a test
// failed anywhere in it (ADR 0013).
func TestAShardThatDoesNotFinish(t *testing.T) {
	setCores(t, 8, 0)
	for name, tc := range map[string]struct {
		other      string
		incomplete string
		want       string
	}{
		"alone":            {"pass", IncompleteTimeout, "shard 2 of 2: timed out after 5s"},
		"beside a failure": {"fail", "", "shard 2 of 2: timed out after 5s; 1 test(s) failed"},
		// Another shard ran it too: the failure is what counts.
		"beside a doubtful failure": {"pass\nb.py: a.py::one fail", "", "shard 2 of 2: timed out after 5s, after it reported 1 failed test(s)"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBaselineFixture(t)
			f.sharded(2, "legacy")
			f.policy.Suites[1].TimeoutSeconds = 5
			policy := f.policy
			f.setPolicy(func(p *Policy) { *p = policy })
			f.script("legacy", "a.py b.py", "a.py: a.py::one "+tc.other, "b.py: sleep")
			run, err := f.final()
			requireRunError(t, run, err, tc.want)
			if legacy := suiteByID(t, run, "legacy"); legacy.Incomplete != tc.incomplete || !strings.Contains(legacy.Error, tc.want) {
				t.Fatalf("legacy = %+v", legacy)
			}
		})
	}
}

// The directory for the output need not exist yet, whatever runs first, and a
// suite's shards and list share no file with a suite of another name.
func TestShardsKeepTheirOutputApart(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(2, "legacy")
	f.script("legacy", "a.py b.py", "a.py: a.py::one pass", "b.py: b.py::one pass")
	x := execution{p: f.p, stage: batchStage, scratch: filepath.Join(t.TempDir(), "not", "there")}
	if r := x.alone(t.Context(), f.policy.Suites[1], "run"); r.Error != "" || len(r.Shards) != 2 {
		t.Fatalf("legacy = %+v", r)
	}
	for _, id := range []string{"legacy-list", "legacy-shard1"} {
		other := f.policy.Suites[0]
		other.ID = id
		if r := x.alone(t.Context(), other, "run"); r.Error != "" {
			t.Fatalf("%s: %s", id, r.Error)
		}
	}
}

// What a record keeps of the output is that of the shards that went wrong,
// some of each.
func TestTheOutputIsThatOfTheBrokenShards(t *testing.T) {
	w := wholeRun{items: []string{"a", "b", "c"}}
	for i, r := range []SuiteResult{
		{ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "a", Status: "fail"}}, Output: "first says why\n"},
		{ExitCode: 0, Error: "invalid test JSON", Output: strings.Repeat("x", 4000) + "second says why\n"},
		{ExitCode: 0, Passed: 1, Tests: []TestResult{{Name: "c", Status: "pass"}}, Output: "all is well\n"},
	} {
		w.shards = append(w.shards, shardRun{items: w.items[i : i+1], result: r})
	}
	w.merge(execution{}, Suite{ID: "legacy"})
	if !strings.HasPrefix(w.Output, "first says why\n") || !strings.HasSuffix(w.Output, "second says why\n") || len(w.Output) > maxExcerpt || strings.Contains(w.Output, "well") {
		t.Fatalf("output = %q", w.Output)
	}
}

// Items are divided by the time they took last time, an unknown one by the
// average of the known ones (AC-003).
func TestItemsAreDividedByTime(t *testing.T) {
	for name, tc := range map[string]struct {
		items   string
		seconds map[string]float64
		n       int
		want    string
	}{
		"by time":              {"a b c d e", map[string]float64{"a": 11, "b": 1, "c": 4, "d": 3, "e": 2}, 2, "a | b c d e"},
		"unknown is average":   {"a b c d", map[string]float64{"a": 1, "b": 5}, 2, "a b | c d"},
		"nothing known":        {"a b c d e", nil, 2, "a c e | b d"},
		"no more than items":   {"a b", nil, 8, "a | b"},
		"zero known":           {"a b c", map[string]float64{"a": 0, "b": 0, "c": 0}, 3, "a | b | c"},
		"one shard keeps them": {"b a c", map[string]float64{"c": 9}, 1, "b a c"},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, shard := range splitItems(strings.Fields(tc.items), tc.seconds, tc.n) {
				got = append(got, strings.Join(shard, " "))
			}
			if strings.Join(got, " | ") != tc.want {
				t.Fatalf("got %q, want %q", strings.Join(got, " | "), tc.want)
			}
		})
	}
}

// The time comes from the results of the run before: `seconds` of a json
// suite, and what go test measures itself (AC-003).
func TestTimesComeFromTheRunBefore(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(2, "legacy")
	f.script("legacy", "a.py b.py c.py d.py",
		"a.py: a.py::one pass 40", "a.py: a.py::two pass 50", "b.py: b.py::one pass 30", "c.py: c.py::one pass 30.5", `d.py: d.py::one pass "soon"`)
	if _, err := f.final(); err != nil {
		t.Fatal(err)
	}
	if lines := f.shardRuns("legacy"); !strings.HasSuffix(lines[1], "items=a.py,c.py") || !strings.HasSuffix(lines[2], "items=b.py,d.py") {
		t.Fatalf("without times the shards were %q", lines)
	}
	// d.py told no time, so it counts as the average: 50.
	if _, err := f.final(); err != nil {
		t.Fatal(err)
	}
	if lines := f.shardRuns("legacy"); !strings.HasSuffix(lines[1], "items=a.py") && !strings.HasSuffix(lines[1], "items=a.py,b.py") {
		t.Fatalf("with times the shards were %q", lines)
	}

	// A shard that did not finish may have stopped inside a.py.
	times := filepath.Join(t.TempDir(), "times.json")
	wholeRun{items: []string{"a.py", "b.py"}, shards: []shardRun{
		{result: SuiteResult{ExitCode: -1, Incomplete: IncompleteTimeout, Error: "timed out"}, results: parsedResults{seconds: map[string]float64{"a.py::one": 3}}},
		{result: SuiteResult{Passed: 1}, results: parsedResults{seconds: map[string]float64{"b.py::one": 2}}},
	}}.saveTimes(times)
	if got := readTimes(times); len(got) != 1 || got["b.py"] != 2 {
		t.Fatalf("times = %v", got)
	}

	out, err := parseResults([]byte(`{"Action":"run","Package":"p","Test":"A"}
{"Action":"run","Package":"p","Test":"A/sub"}
{"Action":"pass","Package":"p","Test":"A/sub","Elapsed":1.5}
{"Action":"pass","Package":"p","Test":"A","Elapsed":2}
{"Action":"pass","Package":"p","Elapsed":3}
`), "go-json")
	if err != nil || len(out.tests) != 2 {
		t.Fatalf("out = %+v, %v", out, err)
	}
	// A test's own time holds that of its subtests.
	if got := itemSeconds([]string{"p"}, out); got["p"] != 2 {
		t.Fatalf("seconds = %v", got)
	}
	if got := itemSeconds([]string{"p#A/sub", "p#A"}, out); got["p#A/sub"] != 1.5 || got["p#A"] != 2 {
		t.Fatalf("seconds = %v", got)
	}
}

// A suite runs in no more shards than it declares, than the machine has idle
// cores, or than it has items, and always in one (AC-004).
func TestTheMachineLimitsTheShards(t *testing.T) {
	for _, tc := range []struct {
		cores, load  float64
		shards, want int
	}{{8, 0, 3, 3}, {8, 6.2, 3, 1}, {8, 5.5, 3, 2}, {8, 40, 3, 1}, {8, 0, 9, 4}} {
		setCores(t, tc.cores, tc.load)
		f := newBaselineFixture(t)
		f.sharded(tc.shards, "legacy")
		f.script("legacy", "a.py b.py c.py d.py", "a.py: a.py::one pass", "b.py: b.py::one pass", "c.py: c.py::one pass", "d.py: d.py::one pass")
		run, err := f.final()
		if err != nil {
			t.Fatal(err)
		}
		if got := len(suiteByID(t, run, "legacy").Shards); got != tc.want {
			t.Fatalf("%v cores, load %v, %d declared: %d shards, want %d", tc.cores, tc.load, tc.shards, got, tc.want)
		}
	}
	machineLoad = func() (float64, error) { return 0, errors.New("no load here") }
	if got := idleCores(); got != 4 {
		t.Fatalf("without a load %d cores count as idle, want half of 8", got)
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		t.Setenv("LC_ALL", "de_DE.UTF-8")
		if load, err := readLoad(); err != nil || load < 0 {
			t.Fatalf("load = %v, %v", load, err)
		}
	}
}

// The load of the run's own suites takes no shard from those after them.
func TestTheLoadIsReadBeforeTheFirstSuite(t *testing.T) {
	setCores(t, 8, 5)
	reads := 0
	machineLoad = func() (float64, error) { reads++; return float64(reads * 5), nil }
	f := newBaselineFixture(t)
	f.sharded(3, "legacy", "gate")
	for _, suite := range []string{"legacy", "gate"} {
		f.script(suite, "a b c", "a: a::one pass", "b: b::one pass", "c: c::one pass")
	}
	run, err := f.final()
	if err != nil || reads != 1 || len(suiteByID(t, run, "gate").Shards) != 3 {
		t.Fatalf("%d reads of the load, gate = %+v, %v", reads, suiteByID(t, run, "gate"), err)
	}
}

// The shards of the suites in one group share one limit (AC-004).
func TestAGroupSharesTheLimit(t *testing.T) {
	setCores(t, 4, 1)
	f := newBaselineFixture(t)
	f.sharded(3, "legacy", "gate")
	f.policy.Parallel = [][]string{{"unit", "legacy", "gate"}}
	policy := f.policy
	f.setPolicy(func(p *Policy) { *p = policy })
	for _, suite := range []string{"legacy", "gate"} {
		var items []string
		for _, item := range []string{"a", "b", "c"} {
			items = append(items, item+": wait", item+": "+item+"::one pass")
		}
		f.script(suite, "a b c", items...)
	}
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	running, most := 0, 0
	for _, mark := range strings.Fields(f.order()) {
		if mark[0] == '+' {
			running++
		} else {
			running--
		}
		most = max(most, running)
	}
	if most != 3 || len(suiteByID(t, run, "legacy").Shards) != 3 || len(suiteByID(t, run, "gate").Shards) != 3 {
		t.Fatalf("%d ran at the same time, want 3", most)
	}
}

// Every run of a suite or a preflight has a number of its own (AC-005).
func TestEveryRunHasItsOwnNumber(t *testing.T) {
	setCores(t, 8, 0)
	t.Setenv(RunIDEnv, "stale")
	f := newBaselineFixture(t)
	f.sharded(1, "legacy")
	f.script("legacy", "value_test.go", "value_test.go: "+untouched+" flaky")
	if _, err := f.final(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range f.shardRuns("legacy") {
		id := line[strings.Index(line, "run=")+4:]
		id, _, _ = strings.Cut(id, " ")
		if len(id) != 32 || strings.HasPrefix(line, "shard") && !strings.HasPrefix(line, "shard=1 ") {
			t.Fatalf("a run received %q", line)
		}
		seen[id] = true
	}
	if len(seen) != 2 {
		t.Fatalf("the first and the second attempt have %d numbers", len(seen))
	}

	env := numbered([]string{"PATH=/bin", RunIDEnv + "=stale", ShardEnv + "=9", TestsFileEnv + "=/old", CommitEnv + "=old"}, "fresh")
	if !slices.Equal(env, []string{"PATH=/bin", RunIDEnv + "=fresh"}) {
		t.Fatalf("env = %q", env)
	}
	out := filepath.Join(t.TempDir(), "ids")
	t.Setenv("MULIX_QUALITY_ENV_OUT", out)
	exe, _ := os.Executable()
	pf := &Preflight{Command: []string{exe, "-test.run=^TestQualityProcess$", "--", "run-id"}, CWD: ".", TimeoutSeconds: 20}
	for range 2 {
		if err := RunPreflight(t.Context(), f.p, Policy{Preflight: pf}, t.Output()); err != nil {
			t.Fatal(err)
		}
	}
	// So does a suite without a list, in every stage.
	plain := Suite{ID: "plain", Command: pf.Command, CWD: ".", Format: "json", TimeoutSeconds: 20}
	for _, stage := range []string{finalStage, regressionStage, owedStage, batchStage} {
		x := execution{p: f.p, stage: stage, scratch: t.TempDir()}
		x.alone(t.Context(), plain, "run")
	}
	executeSuite(t.Context(), f.p, Contract{}, plain, baselineStage, t.TempDir(), "run", Snapshot{})
	data, _ := os.ReadFile(out)
	ids := strings.Fields(string(data))
	slices.Sort(ids)
	if len(ids) != 7 || len(slices.Compact(ids)) != 7 || len(ids[0]) != 32 {
		t.Fatalf("the preflights and the suite received %q", ids)
	}
}

// Only the shard that failed runs again, whole, when its failure may be the
// suite's own; then the suite passes and is unstable (AC-006).
func TestOnlyTheFailedShardRunsAgain(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(3, "legacy")
	f.script("legacy", "a.py value_test.go c.py d.py e.py f.py",
		"a.py: a.py::one pass", "value_test.go: "+untouched+" flaky", "c.py: c.py::one pass", "d.py: d.py::one pass", "e.py: e.py::one pass", "f.py: f.py::one pass")
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	legacy := suiteByID(t, run, "legacy")
	first := legacy.FirstAttempt
	if legacy.Passed != 6 || first == nil || !slices.Equal(first.Failed, []string{untouched}) || !slices.Equal(first.Shards, []int{2}) {
		t.Fatalf("legacy = %+v, first attempt %+v", legacy, first)
	}
	var again []string
	for _, line := range f.shardRuns("legacy") {
		if strings.HasPrefix(line, "shard=2 ") {
			again = append(again, line)
		}
	}
	if len(again) != 2 || !strings.HasSuffix(again[0], "items=value_test.go,e.py") || !strings.HasSuffix(again[1], "items=value_test.go,e.py") {
		t.Fatalf("shard 2 ran %q", again)
	}
	if order := strings.Fields(f.order()); len(order) != 12 || strings.Join(order[8:10], " ") != "+legacy2 -legacy2" {
		t.Fatalf("order = %q", order)
	}
	if got, want := UnstableSuites(run), "suite `legacy`: `"+untouched+"` failed, then passed when shard 2 of the suite ran again in the same run"; len(got) != 1 || got[0] != want {
		t.Fatalf("unstable = %q", got)
	}

	// A failure that may be the change's own stands.
	f.mapped = append(f.mapped, AcceptanceEntry{Criterion: "AC-001", Suite: "legacy", Test: untouched})
	f.script("legacy", "a.py value_test.go", "a.py: a.py::one pass", "value_test.go: "+untouched+" fail")
	f.last = nil
	run, err = f.final()
	requireRunError(t, run, err, "suite legacy failed (exit 1)")
	if lines := f.shardRuns("legacy"); len(lines) != 3 || !strings.Contains(suiteByID(t, run, "legacy").Rerun, "it is mapped to AC-001") {
		t.Fatalf("the suite started %q", lines)
	}
}

// A waived failure starts no shard again.
func TestAWaivedFailureIsNoReasonToRunAShardAgain(t *testing.T) {
	w := wholeRun{shards: []shardRun{
		{result: SuiteResult{ID: "legacy", ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "old", Status: "fail"}}}},
		{result: SuiteResult{ID: "legacy", ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "new", Status: "fail"}}}},
	}}
	waivers := []BaselineWaiver{{Baseline: BaselineResult{Suite: "legacy", Test: "old", Failed: 1}}}
	if got := w.failedShards(waivers); !slices.Equal(got, []int{1}) {
		t.Fatalf("shards to run again = %v", got)
	}
}

// The second attempt has to cover what the first did.
func TestASecondShardMustNotLoseTests(t *testing.T) {
	setCores(t, 8, 0)
	f := newBaselineFixture(t)
	f.sharded(2, "legacy")
	f.script("legacy", "value_test.go b.py", "value_test.go: "+untouched+" fail", "b.py: b.py::one pass")
	run, err := f.final()
	requireRunError(t, run, err, "suite legacy failed (exit 1)")
	legacy := suiteByID(t, run, "legacy")
	if legacy.FirstAttempt != nil || legacy.Rerun != "failed again: `"+untouched+"`" || legacy.Passed != 1 || legacy.Failed != 1 {
		t.Fatalf("legacy = %+v", legacy)
	}
}

func TestPolicyDeclaresShards(t *testing.T) {
	root := t.TempDir()
	suite := "schema: mulix.quality.v1\nbase: origin/main\nsuites:\n  - {id: unit, command: [test], cwd: ., format: json%s}\n"
	load := func(fields string) (Policy, error) {
		put(t, root, PolicyPath, fmt.Sprintf(suite, fields))
		return LoadPolicy(root)
	}
	plain, err := load("")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := load(", list: [test, --list], shards: 4, every_change: true")
	if err != nil {
		t.Fatal(err)
	}
	s := listed.Suites[0]
	if !slices.Equal(s.List, []string{"test", "--list"}) || s.Shards != 4 || !s.EveryChange {
		t.Fatalf("suite = %+v", s)
	}
	// How a suite is divided changes no result; what it lists may.
	divided := s
	divided.Shards, divided.EveryChange = 0, false
	if suiteDigest(s) != suiteDigest(divided) || suiteDigest(s) == suiteDigest(plain.Suites[0]) {
		t.Fatal("the digest covers the wrong fields")
	}
	data, err := yaml.Marshal(plain)
	if err != nil || strings.Contains(string(data), "shards") || strings.Contains(string(data), "queue") {
		t.Fatalf("policy = %s, %v", data, err)
	}
	for fields, want := range map[string]string{
		", shards: 2":                             "declares shards but no list",
		", list: []":                              "list needs a command argv",
		", list: [' ']":                           "list needs a command argv",
		", list: [test], shards: 65":              "shards must be 1..64",
		", list: [test], shards: -1":              "shards must be 1..64",
		", list: [test], impact: {paths: ['**']}": "both impact and list",
	} {
		if _, err := load(fields); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", fields, err, want)
		}
	}
}
