package quality

import (
	"fmt"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
)

// Native task documents declare no test cases (ADR 0009): `mulix test run`
// names the tests at run time and the receipt keeps them, so closure, RED
// before GREEN and final verification check exactly what ran.

// TestRef identifies one test a native run registered: the policy suite that
// emits it, its exact identity in that suite's results, and its source file.
type TestRef struct {
	Suite string `yaml:"suite" json:"suite"`
	Test  string `yaml:"test" json:"test"`
	File  string `yaml:"file" json:"file"`
}

// ParseTestRef reads a `suite:file:identity` argument. The identity comes
// last because it may itself contain colons; suite IDs and project-relative
// paths cannot.
func ParseTestRef(arg string) (TestRef, error) {
	suite, rest, ok := strings.Cut(arg, ":")
	file, test, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 || suite == "" || file == "" || strings.TrimSpace(test) == "" || strings.TrimSpace(test) != test {
		return TestRef{}, fmt.Errorf("test %q must read suite:file:identity, e.g. unit:value_test.go:example.com/m#TestValue", arg)
	}
	if strings.ContainsAny(test, "\r\n") {
		return TestRef{}, fmt.Errorf("test identity in %q spans lines; %s carries one identity per line", arg, TestsEnv)
	}
	return TestRef{Suite: suite, Test: test, File: file}, nil
}

func (t TestRef) asCase(task, n int) Case {
	return Case{ID: fmt.Sprintf("TC-%03d", n), Task: task, Suite: t.Suite, Test: t.Test, File: t.File}
}

// ForRun returns the native contract for one task run: the registered tests
// become the task's cases, checked like the declared cases they replace. A
// CHECK needs its reason; RED and GREEN take none.
func (c Contract) ForRun(p Project, task int, stage string, tests []TestRef, reason string) (Contract, error) {
	if c.native == nil {
		if len(tests) != 0 || reason != "" {
			return c, fmt.Errorf("this change declares its tests in the plan; --test and --reason apply to native changes")
		}
		return c, nil
	}
	if _, ok := c.Task(task); !ok {
		return c, fmt.Errorf("unknown task %d", task)
	}
	if len(tests) == 0 {
		return c, fmt.Errorf("name the tests this run proves with --test suite:file:identity")
	}
	if stage == "check" && !concrete(reason) {
		return c, fmt.Errorf("a CHECK needs --reason saying why the task has no RED")
	}
	if stage != "check" && reason != "" {
		return c, fmt.Errorf("--reason applies only to a CHECK")
	}
	run := c.declared()
	seen := map[TestRef]bool{}
	for i, t := range tests {
		key := TestRef{Suite: t.Suite, Test: t.Test}
		if seen[key] {
			return c, fmt.Errorf("test %s %s is named twice", t.Suite, t.Test)
		}
		seen[key] = true
		tc := t.asCase(task, i+1)
		if (excluded(p, tc.File) || runtimeTestGroup(p, tc.File) != "") && !karateCasePath(p, tc, false) {
			return c, fmt.Errorf("test %s must name an ordinary project test file or this task's own Karate feature as path#scenario", t.Test)
		}
		if _, err := fileutil.ControlPath(p.Root, tc.File, false); err != nil {
			return c, err
		}
		run.Cases = append(run.Cases, tc)
	}
	run.runReason = reason
	return run, nil
}

// forReceipt rebuilds the contract a native task receipt ran against, so its
// test inputs are fingerprinted again from the tests it registered.
func (c Contract) forReceipt(r RunRecord) Contract {
	if c.native == nil || r.Task == 0 {
		return c
	}
	run := c.declared()
	for i, t := range r.Tests {
		run.Cases = append(run.Cases, t.asCase(r.Task, i+1))
	}
	run.runReason = r.Reason
	return run
}

// declared drops what a run added, leaving the contract as parsed.
func (c Contract) declared() Contract {
	if c.native != nil {
		c.Cases, c.VerifyCases, c.runReason, c.acceptance, c.named, c.included, c.waivers = nil, nil, "", nil, nil, nil, nil
	}
	return c
}

// RegistersTests reports whether the change's task runs name their tests
// (a native change, ADR 0009) rather than its plan declaring them.
func (c Contract) RegistersTests() bool { return c.native != nil }

// ForNamed returns the contract of a named pre-review run (ADR 0013): every
// test a task's closing receipt registered, and every test the acceptance
// mapping names, each once. The mapping is attached as for the final run, so
// the named run judges each acceptance criterion the same way.
func (c Contract) ForNamed(records []RunRecord, mapping []AcceptanceEntry) (Contract, error) {
	if c.native == nil {
		return c, fmt.Errorf("a named run needs a change whose task runs register their tests")
	}
	run := c.WithAcceptance(mapping)
	run.named = changeTests(c, records, mapping)
	if len(run.named) == 0 {
		return c, fmt.Errorf("the change names no tests yet: close its tasks and write the acceptance mapping first")
	}
	return run, nil
}

// changeTests are the tests the change names, each once: those its tasks
// registered, then those only the mapping adds.
func changeTests(c Contract, records []RunRecord, mapping []AcceptanceEntry) []TestRef {
	var out []TestRef
	seen := map[[2]string]bool{}
	add := func(t TestRef) {
		key := [2]string{t.Suite, t.Test}
		if !seen[key] {
			seen[key] = true
			out = append(out, t)
		}
	}
	for _, t := range registeredTests(c, records) {
		add(t)
	}
	for _, e := range mapping {
		add(TestRef{Suite: e.Suite, Test: e.Test})
	}
	return out
}

// registeredTests are the tests the tasks' successful closing receipts
// registered.
func registeredTests(c Contract, records []RunRecord) []TestRef {
	var out []TestRef
	for _, task := range c.Tasks {
		if r, ok := Latest(records, task.Number, CompletionStage(records, task)); ok && r.Success {
			out = append(out, r.Tests...)
		}
	}
	return out
}

func (c Contract) runTests(task int) []TestRef {
	if c.native == nil || task == 0 {
		return nil
	}
	var out []TestRef
	for _, tc := range c.SelectedCases(task) {
		out = append(out, TestRef{Suite: tc.Suite, Test: tc.Test, File: tc.File})
	}
	return out
}

// receiptCases are the cases a receipt must show as executed: the declared
// cases of a legacy contract, or the tests a native task run registered.
func receiptCases(c Contract, r RunRecord) []Case {
	if c.native == nil || r.Task == 0 {
		return c.SelectedCases(r.Task)
	}
	return c.forReceipt(r).SelectedCases(r.Task)
}

// CompletionStage names the stage whose receipt closes a task: GREEN for a
// code task and CHECK for a declared non-code task. A native task's kind is
// chosen when it runs, so its latest GREEN or CHECK attempt decides.
func CompletionStage(records []RunRecord, task Task) string {
	switch task.Kind {
	case "code":
		return "green"
	case "verification", "documentation":
		return "check"
	}
	for _, r := range slices.Backward(records) {
		if r.Task == task.Number && (r.Stage == "green" || r.Stage == "check") {
			return r.Stage
		}
	}
	return "green"
}
