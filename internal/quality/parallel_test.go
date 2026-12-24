package quality

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// parallelFixture is the baseline fixture with one more suite, late, and the
// given suites that may run at the same time.
func parallelFixture(t *testing.T, groups ...[]string) *baselineFixture {
	t.Helper()
	f := newBaselineFixture(t)
	f.setPolicy(func(p *Policy) {
		late := p.Suites[0]
		late.ID, late.Command = "late", slices.Clone(late.Command)
		late.Command[len(late.Command)-2] = "late"
		p.Suites = append(p.Suites, late)
		p.Parallel = groups
	})
	f.print("legacy", "change", results("old#Calendar pass"))
	f.print("late", "change", results("late#Last pass"))
	return f
}

func ids(r RunRecord) string {
	var out []string
	for _, s := range r.Suites {
		out = append(out, s.ID)
	}
	return strings.Join(out, " ")
}

// Without a declaration every suite runs alone, in the policy's order (AC-007).
func TestSuitesRunOneAfterAnother(t *testing.T) {
	f := parallelFixture(t)
	if _, err := f.final(); err != nil {
		t.Fatal(err)
	}
	if got, want := f.order(), "+unit -unit +legacy -legacy +gate -gate +late -late"; got != want {
		t.Fatalf("order = %q, want %q", got, want)
	}
}

// The suites of a group start together when the first of them is due; the
// next suite waits for all of them. The record keeps the policy's order
// (AC-008).
func TestDeclaredSuitesRunAtTheSameTime(t *testing.T) {
	f := parallelFixture(t, []string{"gate", "legacy"})
	t.Setenv("MULIX_QUALITY_MEET", "legacy gate")
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	order := strings.Fields(f.order())
	if len(order) != 8 || strings.Join(order[:2], " ") != "+unit -unit" || strings.Join(order[6:], " ") != "+late -late" {
		t.Fatalf("order = %q", order)
	}
	if got := ids(run); got != "unit legacy gate late" {
		t.Fatalf("the record holds %q", got)
	}

	// A suite declared between them runs after the group.
	f = parallelFixture(t, []string{"unit", "gate"}, []string{"legacy", "late"})
	t.Setenv("MULIX_QUALITY_MEET", "")
	if run, err = f.final(); err != nil {
		t.Fatal(err)
	}
	order = strings.Fields(f.order())
	first, second := order[:4], order[4:]
	slices.Sort(first)
	slices.Sort(second)
	if got := strings.Join(append(first, second...), " "); got != "+gate +unit -gate -unit +late +legacy -late -legacy" || ids(run) != "unit legacy gate late" {
		t.Fatalf("order = %q, record %q", got, ids(run))
	}
}

// Failed suites of a group run again one by one, once the group has ended and
// before the next suite starts (AC-009).
func TestFailedSuitesOfAGroupRunAgainAlone(t *testing.T) {
	f := parallelFixture(t, []string{"unit", "legacy", "gate"})
	t.Setenv("MULIX_QUALITY_MEET", "unit legacy gate")
	f.print("legacy", "change", results(untouched+" fail"), results(untouched+" pass"))
	f.print("gate", "change", results("value_test.go::gate fail"), results("value_test.go::gate pass"))
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	if order := strings.Fields(f.order()); strings.Join(order[6:], " ") != "+legacy -legacy +gate -gate +late -late" {
		t.Fatalf("order = %q", order)
	}
	if got := len(UnstableSuites(run)); got != 2 || ids(run) != "unit legacy gate late" {
		t.Fatalf("%d unstable suites in %q", got, ids(run))
	}
}

// Suites with a result already, reused or owed, start nothing; the others of
// their group run as ever (AC-010).
func TestAGroupRunsOnlyWhatHasToRun(t *testing.T) {
	f := parallelFixture(t, []string{"unit", "legacy", "gate"})
	f.print("gate", "change", results("gate#Coverage fail"), results("gate#Coverage pass"))
	if _, err := f.final(); err == nil {
		t.Fatal("the gate's failure passed")
	}
	f.order()
	run, err := f.final()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.order(), "+gate -gate"; got != want || !slices.Equal(ReusedSuites(run), []string{"unit", "legacy", "late"}) {
		t.Fatalf("order = %q, reused %q", got, ReusedSuites(run))
	}

	c := f.contract().ForFinal(f.mapped)
	c.owed = []OwedSuite{{Suite: "legacy", Definition: "d", Reason: "no stack here", Preflight: "exited 3"}}
	if run, err = Run(t.Context(), f.p, c, t.TempDir(), RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if order := f.order(); strings.Contains(order, "legacy") || !strings.Contains(order, "+gate") || len(run.OwedSuites()) != 1 || ids(run) != "unit legacy gate late" {
		t.Fatalf("order = %q, record %q", order, ids(run))
	}
}

// Stopping the run stops every suite of the group, and none of them failed
// (AC-010).
func TestStoppingARunStopsTheWholeGroup(t *testing.T) {
	f := parallelFixture(t, []string{"legacy", "gate"})
	// Neither ends by itself: both wait for a suite that never starts.
	t.Setenv("MULIX_QUALITY_MEET", "legacy gate nobody")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			seen, _ := os.ReadFile(filepath.Join(f.dir, "order"))
			if strings.Contains(string(seen), "+legacy") && strings.Contains(string(seen), "+gate") {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	run, err := Run(ctx, f.p, f.contract().ForFinal(f.mapped), t.TempDir(), RunOptions{})
	if err == nil || !run.Incomplete || ids(run) != "unit legacy gate" {
		t.Fatalf("run = %v, incomplete %v, holds %q", err, run.Incomplete, ids(run))
	}
	for _, id := range []string{"legacy", "gate"} {
		if s := suiteByID(t, run, id); s.Incomplete != IncompleteKilled || s.Rerun != "" {
			t.Fatalf("%s = %+v", id, s)
		}
	}
	if order := f.order(); strings.Contains(order, "-legacy") || strings.Contains(order, "-gate") || strings.Contains(order, "late") {
		t.Fatalf("order = %q", order)
	}
}

// A declaration that cannot be meant is refused, by name (AC-011), and one
// changes no suite's definition: waivers and debts outlive it.
func TestPolicyDeclaresParallelSuites(t *testing.T) {
	const suites = "suites:\n  - {id: unit, command: [go, version], cwd: ., format: json, timeout_seconds: 5}\n  - {id: web, command: [go, version], cwd: ., format: json, timeout_seconds: 5}\n  - {id: e2e, command: [go, version], cwd: ., format: json, timeout_seconds: 5}\n"
	load := func(parallel, extra string) (Policy, error) {
		root := t.TempDir()
		put(t, root, PolicyPath, "schema: mulix.quality.v1\n"+parallel+suites)
		if extra != "" {
			put(t, root, PolicyDir+"/more.yaml", extra)
		}
		return LoadPolicy(root)
	}
	plain, err := load("", "")
	if err != nil {
		t.Fatal(err)
	}
	declared, err := load("parallel: [[unit, web]]\n", "")
	if err != nil || len(declared.Parallel) != 1 {
		t.Fatalf("parallel = %v, %v", declared.Parallel, err)
	}
	for id, digest := range suiteDigests(plain) {
		if suiteDigests(declared)[id] != digest {
			t.Errorf("the declaration changed the definition of %s", id)
		}
	}
	const job = "suites:\n  - {id: job, command: [go, version], cwd: ., format: json, timeout_seconds: 5}\n"
	if _, err := load("parallel: [[unit, job], [web, e2e]]\n", job); err != nil {
		t.Errorf("a suite of %s cannot be named: %v", PolicyDir, err)
	}
	for _, tc := range []struct{ parallel, extra, want string }{
		{"parallel: [[unit, gone]]\n", "", `parallel names suite "gone", which the quality policy does not define`},
		{"parallel: [[unit, unit]]\n", "", "parallel names suite unit more than once"},
		{"parallel: [[unit, web], [e2e, web]]\n", "", "parallel names suite web more than once"},
		{"parallel: [[unit, web], [e2e]]\n", "", "parallel group 2 needs at least two suites"},
		{"parallel: [[]]\n", "", "parallel group 1 needs at least two suites"},
		{"parallel: [unit, web]\n", "", "cannot unmarshal"},
		{"", "parallel: [[unit, web]]\n" + job, PolicyDir + "/more.yaml: yaml: unmarshal errors:\n  line 1: field parallel not found"},
	} {
		if _, err := load(tc.parallel, tc.extra); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q with %q: %v, want %q", tc.parallel, tc.extra, err, tc.want)
		}
	}
}
