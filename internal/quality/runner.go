package quality

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/layout"
)

type TestResult struct {
	Name      string `yaml:"name" json:"name"`
	Status    string `yaml:"status" json:"status"`
	Assertion bool   `yaml:"assertion,omitempty" json:"assertion,omitempty"`
}
type SuiteResult struct {
	ID             string       `yaml:"id" json:"id"`
	Command        []string     `yaml:"command" json:"command"`
	CWD            string       `yaml:"cwd" json:"cwd"`
	Format         string       `yaml:"format" json:"format"`
	ExitCode       int          `yaml:"exit_code" json:"exit_code"`
	Passed         int          `yaml:"passed" json:"passed"`
	Failed         int          `yaml:"failed" json:"failed"`
	Skipped        int          `yaml:"skipped" json:"skipped"`
	Tests          []TestResult `yaml:"tests" json:"tests"`
	StdoutDigest   string       `yaml:"stdout_sha256" json:"stdout_sha256"`
	StderrDigest   string       `yaml:"stderr_sha256" json:"stderr_sha256"`
	Output         string       `yaml:"output,omitempty" json:"output,omitempty"`
	Error          string       `yaml:"error,omitempty" json:"error,omitempty"`
	FeatureFiles   []string     `yaml:"feature_files,omitempty" json:"feature_files,omitempty"`
	KarateIdentity string       `yaml:"karate_identity,omitempty" json:"karate_identity,omitempty"`
	KarateSources  string       `yaml:"karate_sources,omitempty" json:"karate_sources,omitempty"`
	EventDigest    string       `yaml:"events_sha256,omitempty" json:"events_sha256,omitempty"`
	// Definition is the digest of the suite definition this result ran
	// under (ADR 0012's suiteDigest); a final run reuses only a result whose
	// definition is still current (ADR 0013).
	Definition string `yaml:"definition_sha256,omitempty" json:"definition_sha256,omitempty"`
	// ReusedFrom names the earlier final run whose passing result on the same
	// inputs this one carries instead of running the suite again (ADR 0013);
	// ReusedStarted is when that run started.
	ReusedFrom    string    `yaml:"reused_from,omitempty" json:"reused_from,omitempty"`
	ReusedStarted time.Time `yaml:"reused_started,omitempty" json:"reused_started,omitempty"`
	// FailedBefore names the earlier final run in which this suite failed on
	// the same inputs it now passes on: a sign of an unstable suite.
	FailedBefore string `yaml:"failed_before,omitempty" json:"failed_before,omitempty"`
	// WaiversChanged qualifies FailedBefore: other tests were waived in that
	// run, which alone can turn a gate that depends on them green (ADR 0015).
	WaiversChanged bool `yaml:"waivers_changed,omitempty" json:"waivers_changed,omitempty"`
	// StoppedEarly marks a Go package that panicked or exited before it ran
	// every test, so failures may be missing from Tests.
	StoppedEarly bool `yaml:"stopped_early,omitempty" json:"stopped_early,omitempty"`
	// Scope and ScopeReason are what a suite that selects by impact said it
	// covered in the final run (ADR 0015); empty for a suite that runs whole.
	Scope       string `yaml:"scope,omitempty" json:"scope,omitempty"`
	ScopeReason string `yaml:"scope_reason,omitempty" json:"scope_reason,omitempty"`
	// Owed marks a suite the final run left out because its environment is
	// missing and a human let the change owe it (ADR 0017). It has no result.
	Owed *OwedSuite `yaml:"owed,omitempty" json:"owed,omitempty"`
	// Seconds is how long the suite took, to a tenth and at least that (ADR
	// 0017); a reused result keeps the time of the run it came from. Zero
	// when it is not known: an owed suite, or a receipt from before.
	Seconds float64 `yaml:"seconds,omitempty" json:"seconds,omitempty"`
}

// tookSeconds is a suite's duration as its result keeps it.
func tookSeconds(d time.Duration) float64 {
	return max(0.1, math.Round(d.Seconds()*10)/10)
}

// passed reports whether nothing in the suite's result fails the run: every
// test it ran passed, or it had none to run and said why.
func (s SuiteResult) passed() bool {
	return s.Error == "" && s.ExitCode == 0 && s.Failed == 0 && (s.Passed > 0 || s.Scope == ScopeNone)
}

// RunOptions carries what a run may take from earlier runs.
type RunOptions struct {
	// Previous is the latest earlier final run. A final run on the same
	// inputs reuses the suites it ran and passed, and marks the suites it
	// failed that now pass (ADR 0013). Nil runs every suite.
	Previous *RunRecord
}

// RunRecordSchema marks the rules a receipt was recorded under. A v3 RED or
// GREEN of a native task is judged by its slice (ADR 0011): every test a RED
// names fails, and a GREEN names at least its RED's tests. Receipts recorded
// under v2 or earlier keep the rules they were recorded under.
const RunRecordSchema = "mulix.run.v3"

// slicedReceipt reports whether r is judged by the slice rules.
func slicedReceipt(c Contract, r RunRecord) bool {
	return c.native != nil && r.Task != 0 && r.Schema == RunRecordSchema
}

type RunRecord struct {
	Schema            string          `yaml:"schema,omitempty" json:"schema,omitempty"`
	ID                string          `yaml:"id" json:"id"`
	Task              int             `yaml:"task" json:"task"`
	Stage             string          `yaml:"stage" json:"stage"`
	Snapshot          Snapshot        `yaml:"snapshot" json:"snapshot"`
	Started           time.Time       `yaml:"started" json:"started"`
	Finished          time.Time       `yaml:"finished" json:"finished"`
	Executor          string          `yaml:"executor" json:"executor"`
	EnvironmentDigest string          `yaml:"environment_sha256" json:"environment_sha256"`
	Suites            []SuiteResult   `yaml:"suites" json:"suites"`
	Success           bool            `yaml:"success" json:"success"`
	Error             string          `yaml:"error,omitempty" json:"error,omitempty"`
	ReportDigest      string          `yaml:"report_sha256,omitempty" json:"report_sha256,omitempty"`
	ReportDigestRule  string          `yaml:"report_digest_rule,omitempty" json:"report_digest_rule,omitempty"`
	ArtifactInputs    []ArtifactInput `yaml:"artifact_inputs,omitempty" json:"artifact_inputs,omitempty"`
	// SuiteInputs binds a native task run to each suite it ran (ADR 0012).
	SuiteInputs []SuiteInput `yaml:"suite_inputs,omitempty" json:"suite_inputs,omitempty"`
	// Base is the commit a final run compared the change with, when a suite
	// selects by impact (ADR 0015).
	Base string `yaml:"base,omitempty" json:"base,omitempty"`
	// Waivers are the human's waivers in force for a final run, whether or
	// not their tests failed in it (ADR 0015).
	Waivers []BaselineWaiver `yaml:"waivers,omitempty" json:"waivers,omitempty"`
	// Native runs record what they were asked to prove: the tests a task
	// run registered, a CHECK's reason, the final run's acceptance mapping
	// and the tests its selected suites had to include.
	Tests      []TestRef         `yaml:"tests,omitempty" json:"tests,omitempty"`
	Reason     string            `yaml:"reason,omitempty" json:"reason,omitempty"`
	Acceptance []AcceptanceEntry `yaml:"acceptance,omitempty" json:"acceptance,omitempty"`
}

const outputLimit = 16 << 20

var regexpSuiteID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type boundedFile struct {
	file *os.File
	left int
	err  error
}

func (w *boundedFile) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if len(p) > w.left {
		w.err = fmt.Errorf("test output exceeds %d bytes", outputLimit)
		return 0, w.err
	}
	n, err := w.file.Write(p)
	w.left -= n
	w.err = err
	return n, err
}

// parseResults reads a suite's output: its test results, and the scope line a
// JSON suite that selects by impact prints among them.
func parseResults(data []byte, format string) ([]TestResult, *suiteScope, error) {
	var scope *suiteScope
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), 4<<20)
	results := map[string]string{}
	started := map[string]bool{}
	failedPackages := map[string]bool{}
	failedTestPackages := map[string]bool{}
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var name, status string
		if format == "go-json" {
			var e struct{ Action, Package, Test, Output string }
			if err := json.Unmarshal(line, &e); err != nil {
				return nil, nil, fmt.Errorf("invalid go test JSON: %w", err)
			}
			if e.Action == "" || e.Package == "" {
				return nil, nil, fmt.Errorf("incomplete go test event")
			}
			if e.Test == "" {
				if strings.Contains(e.Output, "\t(cached)") {
					return nil, nil, fmt.Errorf("cached test results are not fresh execution; configure go test -count=1")
				}
				if e.Action == "fail" {
					failedPackages[e.Package] = true
				}
				continue
			}
			name = e.Package + "#" + e.Test
			switch e.Action {
			case "run":
				if started[name] {
					return nil, nil, fmt.Errorf("duplicate test start %s (disable repeated runs)", name)
				}
				started[name] = true
				continue
			case "pass", "fail", "skip":
				status = e.Action
				if status == "fail" {
					failedTestPackages[e.Package] = true
				}
				if !started[name] {
					return nil, nil, fmt.Errorf("test %s finished without a run event", name)
				}
			default:
				continue
			}
		} else {
			var e struct {
				TestResult
				Scope json.RawMessage `json:"scope"`
			}
			if err := json.Unmarshal(line, &e); err != nil {
				return nil, nil, fmt.Errorf("invalid test JSON: %w", err)
			}
			if e.Name == "" && e.Status == "" && e.Scope != nil {
				if scope != nil {
					return nil, nil, fmt.Errorf("the suite reports its scope more than once")
				}
				var err error
				if scope, err = parseScope(line); err != nil {
					return nil, nil, err
				}
				continue
			}
			name = e.Name
			status = e.Status
		}
		if name == "" || (status != "pass" && status != "fail" && status != "skip") {
			return nil, nil, fmt.Errorf("invalid test result identity/status")
		}
		if _, ok := results[name]; ok {
			return nil, nil, fmt.Errorf("duplicate test result %s (disable cached/repeated runs)", name)
		}
		if len(results) >= 20000 {
			return nil, nil, fmt.Errorf("too many test results in one suite")
		}
		results[name] = status
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}
	var out []TestResult
	for name, status := range results {
		out = append(out, TestResult{Name: name, Status: status})
	}
	for pkg := range failedPackages {
		if !failedTestPackages[pkg] {
			return nil, nil, fmt.Errorf("package/build failure without an executed failing test: %s", pkg)
		}
	}
	for name := range started {
		if _, ok := results[name]; !ok {
			return nil, nil, fmt.Errorf("test %s did not finish", name)
		}
	}
	slices.SortFunc(out, func(a, b TestResult) int { return strings.Compare(a.Name, b.Name) })
	return out, scope, nil
}

// stoppedEarly reports whether a Go package failed without reaching the FAIL
// line its test binary prints once every test has run: a panic or os.Exit
// ended it, and the tests after that left no event at all.
func stoppedEarly(data []byte) bool {
	failed, finished := map[string]bool{}, map[string]bool{}
	for line := range bytes.Lines(data) {
		var e struct{ Action, Package, Test, Output string }
		if json.Unmarshal(line, &e) != nil || e.Test != "" {
			continue
		}
		if e.Action == "fail" {
			failed[e.Package] = true
		} else if e.Action == "output" && e.Output == "FAIL\n" {
			finished[e.Package] = true
		}
	}
	for pkg := range failed {
		if !finished[pkg] {
			return true
		}
	}
	return false
}

func executeSuite(ctx context.Context, p Project, c Contract, s Suite, task int, stage, scratch, runID string, snapshot Snapshot) (r SuiteResult) {
	started := time.Now()
	defer func() { r.Seconds = tookSeconds(time.Since(started)) }()
	r = SuiteResult{ID: s.ID, Command: append([]string(nil), s.Command...), CWD: s.CWD, Format: s.Format, ExitCode: -1}
	fail := func(err error) SuiteResult { r.Error = err.Error(); return r }
	if err := os.MkdirAll(scratch, 0700); err != nil {
		return fail(err)
	}
	var inv karateInvocation
	var cwd string
	var env []string
	var err error
	argv := s.Command
	if s.Format == KarateFormat {
		inv, err = prepareKarate(p, c, s, task, scratch, runID)
		if err != nil {
			return fail(err)
		}
		if inv.Identity != snapshot.Karate || inv.KarateSources != snapshot.KarateSources {
			return fail(fmt.Errorf("staged Karate engine or source inputs differ from the pre-run snapshot"))
		}
		argv, cwd = inv.Argv, inv.Dir
		r.FeatureFiles, r.KarateIdentity, r.KarateSources = inv.Features, inv.Identity, inv.KarateSources
	} else {
		cwd, err = SafeDir(p.Root, s.CWD)
		if err != nil {
			return fail(err)
		}
		// Start from the environment exec gives a command run in cwd, which
		// on POSIX points PWD there; setting Env would otherwise drop that.
		if env, err = suiteEnv((&exec.Cmd{Dir: cwd}).Environ(), c, s, task, stage); err != nil {
			return fail(err)
		}
	}
	stdout, err := os.OpenFile(filepath.Join(scratch, runID+"-"+s.ID+"-stdout.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fail(err)
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(scratch, runID+"-"+s.ID+"-stderr.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fail(err)
	}
	defer stderr.Close()
	seconds := s.TimeoutSeconds
	if seconds == 0 {
		seconds = 300
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	if s.Format == KarateFormat {
		cmd.Env = inv.Env
	} else {
		cmd.Env = env
	}
	cmd.WaitDelay = 2 * time.Second
	stdoutCapture := &boundedFile{file: stdout, left: outputLimit}
	stderrCapture := &boundedFile{file: stderr, left: outputLimit}
	cmd.Stdout = stdoutCapture
	cmd.Stderr = stderrCapture
	runErr := cmd.Run()
	if cmd.ProcessState != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
	}
	// Wait may prefer an ExitError over an I/O-copy error. Capture failures
	// remain fatal even when a failing test also exited nonzero.
	if stdoutCapture.err != nil {
		return fail(fmt.Errorf("stdout capture: %w", stdoutCapture.err))
	}
	if stderrCapture.err != nil {
		return fail(fmt.Errorf("stderr capture: %w", stderrCapture.err))
	}
	if runCtx.Err() != nil {
		return fail(fmt.Errorf("suite %s cancelled or timed out: %w", s.ID, runCtx.Err()))
	}
	if runErr != nil {
		if _, ok := runErr.(*exec.ExitError); !ok {
			return fail(runErr)
		}
	}
	if err := stdout.Close(); err != nil {
		return fail(err)
	}
	if err := stderr.Close(); err != nil {
		return fail(err)
	}
	out, err := os.ReadFile(stdout.Name())
	if err != nil {
		return fail(err)
	}
	errOut, err := os.ReadFile(stderr.Name())
	if err != nil {
		return fail(err)
	}
	r.StdoutDigest = Digest(out)
	r.StderrDigest = Digest(errOut)
	var scope *suiteScope
	if s.Format == KarateFormat {
		// Keep raw output in private scratch; HTTP traces can contain input data.
		r.Tests, r.EventDigest, err = readKarateEvents(p, inv)
	} else {
		// Legacy suites preserve a bounded excerpt alongside stream digests.
		excerpt := append(append([]byte(nil), out...), errOut...)
		if len(excerpt) > 4096 {
			excerpt = excerpt[len(excerpt)-4096:]
		}
		r.Output = string(excerpt)
		r.Tests, scope, err = parseResults(out, s.Format)
		r.StoppedEarly = s.Format == "go-json" && stoppedEarly(out)
	}
	if err != nil {
		return fail(err)
	}
	for _, test := range r.Tests {
		switch test.Status {
		case "pass":
			r.Passed++
		case "fail":
			r.Failed++
		case "skip":
			r.Skipped++
		}
	}
	if s.regression {
		// The full backstop runs whole; a baseline run of its failures may
		// say it selected them.
		if scope != nil && stage == regressionStage && scope.Scope != ScopeWhole {
			return fail(fmt.Errorf("the regression command reported scope %s; it must run every test", scope.Scope))
		}
	} else if err := r.takeScope(s, scope, finalRun(task, stage)); err != nil {
		return fail(err)
	}
	if r.Scope != ScopeNone && r.Passed+r.Failed == 0 {
		return fail(errors.New(noTestsError(s.ID)))
	}
	return r
}

// TestsEnv is the variable through which a task run hands each suite the
// identities of the tests it names there, one per line, exactly as the suite
// reports them. A suite command may read it to run only those tests. The final
// run never sets it: a suite runs whole there, or selects by impact and reads
// IncludeTestsEnv.
const TestsEnv = "MULIX_TESTS"

// finalRun reports whether a run is final verification, not a task's.
func finalRun(task int, stage string) bool { return task == 0 && stage == "verify" }

// withoutTestLists drops the variables mulix hands suites from an inherited
// environment.
func withoutTestLists(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc([]string{TestsEnv, IncludeTestsEnv, WaivedTestsEnv}, func(own string) bool {
			return name == own || runtime.GOOS == "windows" && strings.EqualFold(name, own)
		})
	})
}

// testsVariable sets a variable to test identities, one per line.
func testsVariable(variable string, tests []string) (string, error) {
	for _, test := range tests {
		if strings.ContainsAny(test, "\r\n") {
			return "", fmt.Errorf("test identity %q spans lines; %s carries one identity per line", test, variable)
		}
	}
	return variable + "=" + strings.Join(tests, "\n"), nil
}

// suiteEnv is the environment a non-Karate suite runs with: the caller's
// without any inherited test list, plus, in a task or baseline run, the tests
// the run names in this suite, and in the final run the waived tests of
// every suite and those a suite that selects by impact must include.
func suiteEnv(environ []string, c Contract, s Suite, task int, stage string) ([]string, error) {
	env := withoutTestLists(environ)
	variable := TestsEnv
	var tests []TestRef
	switch {
	case finalRun(task, stage):
		if len(c.waivers) > 0 {
			waived, err := testsVariable(WaivedTestsEnv, waivedTests(c.waivers))
			if err != nil {
				return nil, err
			}
			env = append(env, waived)
		}
		if s.Impact == nil {
			return env, nil
		}
		variable, tests = IncludeTestsEnv, c.includedTests(s.ID)
	case stage == regressionStage || stage == owedStage:
		return env, nil
	case task != 0:
		for _, tc := range c.SelectedCases(task) {
			tests = append(tests, TestRef{Suite: tc.Suite, Test: tc.Test})
		}
	default:
		tests = c.named
	}
	var names []string
	for _, tc := range tests {
		if tc.Suite == s.ID {
			names = append(names, tc.Test)
		}
	}
	list, err := testsVariable(variable, names)
	if err != nil {
		return nil, err
	}
	return append(env, list), nil
}

// SuiteBreadth is a suite that ran tests a task run did not name.
type SuiteBreadth struct {
	Suite        string
	Named, Extra int
}

// ReusedSuites lists the suites a final run carried over from the previous
// run instead of running them again (ADR 0013), marking those that tested
// nothing.
func ReusedSuites(r RunRecord) []string {
	var out []string
	for _, s := range r.Suites {
		switch {
		case s.ReusedFrom == "":
		case s.notApplicable():
			out = append(out, s.ID+" (not applicable)")
		default:
			out = append(out, s.ID)
		}
	}
	return out
}

// SuitesBeyondNamed lists the non-Karate suites of a native task run that
// executed tests the run did not name: their command ignores TestsEnv and
// still runs whole. The receipt is judged the same either way.
func SuitesBeyondNamed(r RunRecord) []SuiteBreadth {
	if r.Task == 0 || len(r.Tests) == 0 {
		return nil
	}
	named := map[string]map[string]bool{}
	for _, t := range r.Tests {
		if named[t.Suite] == nil {
			named[t.Suite] = map[string]bool{}
		}
		named[t.Suite][t.Test] = true
	}
	var out []SuiteBreadth
	for _, s := range r.Suites {
		if s.Format == KarateFormat {
			continue
		}
		extra := 0
		for _, t := range s.Tests {
			if !named[s.ID][t.Name] {
				extra++
			}
		}
		if extra > 0 {
			out = append(out, SuiteBreadth{Suite: s.ID, Named: len(named[s.ID]), Extra: extra})
		}
	}
	return out
}

func validateStage(c Contract, task int, stage string) error {
	if task == 0 {
		if stage != "verify" {
			return fmt.Errorf("task 0 is only valid for verification")
		}
		return nil
	}
	t, ok := c.Task(task)
	if !ok {
		return fmt.Errorf("unknown task %d", task)
	}
	if t.Kind == "" && c.native != nil {
		// A native task's kind is chosen when it runs (ADR 0009).
		if stage != "red" && stage != "green" && stage != "check" {
			return fmt.Errorf("task runs use the red, green or check stage")
		}
		return nil
	}
	if t.Kind == "code" {
		if stage != "red" && stage != "green" {
			return fmt.Errorf("code tasks require red/green stages")
		}
	} else if stage != "check" {
		return fmt.Errorf("non-code tasks require check, not invented RED/GREEN")
	}
	return nil
}
func ValidateMapping(c Contract, p Policy) error {
	return validateMapping(c, p, c.native != nil)
}

func validateMapping(c Contract, p Policy, native bool) error {
	known := map[string]string{}
	karate := false
	for _, s := range p.Suites {
		if !validSuite(s) || known[s.ID] != "" || (s.Format == KarateFormat && karate) {
			return fmt.Errorf("invalid suite %q", s.ID)
		}
		known[s.ID] = s.Format
		karate = karate || s.Format == KarateFormat
	}
	for _, tc := range c.SelectedCases(0) {
		format := known[tc.Suite]
		if format == "" {
			return fmt.Errorf("case %s references unknown suite %s", tc.ID, tc.Suite)
		}
		runtimeInput := strings.HasPrefix(strings.ToLower(tc.File), layout.RuntimeDir+"/")
		if (format == KarateFormat) != runtimeInput || (tc.Task == 0 && format != KarateFormat) {
			return fmt.Errorf("case %s: change-owned runtime test files are only valid in a Karate suite", tc.ID)
		}
		if native && format == "go-json" {
			pkg, test, ok := strings.Cut(tc.Test, "#")
			if !ok || pkg == "" || strings.ContainsAny(pkg, " \t\r\n") || strings.TrimSpace(test) == "" || strings.TrimSpace(test) != test {
				return fmt.Errorf("case %s must use the exact Package#Test identity emitted by go test", tc.ID)
			}
		}
	}
	return nil
}

// noTestsError is the error of a suite whose command worked but executed
// nothing.
func noTestsError(suite string) string {
	return fmt.Sprintf("suite %s executed no non-skipped tests", suite)
}

// outcome judges a receipt. A final run also lists the tests it asked for
// that did not run, whatever else went wrong: a suite that executed nothing
// may only have been given a mistyped name (ADR 0015).
func outcome(c Contract, r RunRecord) error { return outcomeOf(c, r, r.Tests) }

// freshOutcome judges the run just taken. In a final run every mapped test
// must have run, not only one per criterion: a name nothing executed proves
// nothing (ADR 0017). Receipts of earlier binaries are not judged by it again.
func freshOutcome(c Contract, r RunRecord) error {
	asked := slices.Clone(r.Tests)
	for _, e := range r.Acceptance {
		if ref := (TestRef{Suite: e.Suite, Test: e.Test}); !slices.ContainsFunc(asked, func(t TestRef) bool { return t.Suite == ref.Suite && t.Test == ref.Test }) {
			asked = append(asked, ref)
		}
	}
	return outcomeOf(c, r, asked)
}

func outcomeOf(c Contract, r RunRecord, asked []TestRef) error {
	err := judge(c, r)
	if r.Task != 0 {
		return err
	}
	missing := unexecutedTests(r, asked)
	switch {
	case missing == "":
		return err
	case err == nil:
		return errors.New(missing)
	}
	return fmt.Errorf("%w; %s", err, missing)
}

func judge(c Contract, r RunRecord) error {
	if r.ID == "" || r.Started.IsZero() || r.Finished.Before(r.Started) || len(r.Suites) == 0 {
		return fmt.Errorf("incomplete execution receipt")
	}
	if c.native != nil && r.Task != 0 {
		if len(r.Tests) == 0 {
			return fmt.Errorf("run %s registered no tests", r.ID)
		}
		if (r.Stage == "check") != concrete(r.Reason) {
			return fmt.Errorf("run %s: a CHECK, and only a CHECK, records its reason", r.ID)
		}
	}
	results := map[string]map[string]string{}
	mappedFailure := false
	for _, suite := range r.Suites {
		if suite.Owed != nil {
			if err := checkOwedResult(r, suite); err != nil {
				return err
			}
			if _, ok := results[suite.ID]; ok {
				return fmt.Errorf("duplicate suite receipt %s", suite.ID)
			}
			results[suite.ID] = map[string]string{}
			continue
		}
		if suite.Error != "" {
			return fmt.Errorf("%s: %s", suite.ID, suite.Error)
		}
		if suite.Format == KarateFormat && (suite.KarateIdentity == "" || suite.KarateIdentity != r.Snapshot.Karate ||
			!fullSHA256.MatchString(suite.KarateSources) || suite.KarateSources != r.Snapshot.KarateSources ||
			len(suite.FeatureFiles) == 0 || !fullSHA256.MatchString(suite.EventDigest)) {
			return fmt.Errorf("suite %s lacks source-bound Karate execution evidence", suite.ID)
		}
		if _, ok := results[suite.ID]; ok {
			return fmt.Errorf("duplicate suite receipt %s", suite.ID)
		}
		statuses := map[string]string{}
		passed, failed, skipped := 0, 0, 0
		for _, test := range suite.Tests {
			if _, ok := statuses[test.Name]; ok {
				return fmt.Errorf("duplicate test receipt")
			}
			statuses[test.Name] = test.Status
			switch test.Status {
			case "pass":
				passed++
			case "fail":
				if r.Stage == "red" && suite.Format == KarateFormat && !test.Assertion {
					return fmt.Errorf("Karate scenario %s failed without a linked assertion; not a behavioral RED", test.Name)
				}
				failed++
			case "skip":
				skipped++
			default:
				return fmt.Errorf("invalid test status")
			}
		}
		switch suite.Scope {
		case ScopeNone:
			if !concrete(suite.ScopeReason) || len(suite.Tests) != 0 {
				return fmt.Errorf("suite %s is not applicable only with a reason and without test results", suite.ID)
			}
		case "", ScopeWhole, ScopeSelected:
			if passed+failed == 0 {
				return fmt.Errorf("suite %s has no executed tests", suite.ID)
			}
		default:
			return fmt.Errorf("suite %s has an unknown scope %q", suite.ID, suite.Scope)
		}
		if suite.Scope != "" && !finalRun(r.Task, r.Stage) {
			return fmt.Errorf("suite %s has a scope outside a final run", suite.ID)
		}
		if passed != suite.Passed || failed != suite.Failed || skipped != suite.Skipped {
			return fmt.Errorf("suite %s has inconsistent counts", suite.ID)
		}
		if r.Stage == "red" {
			if (suite.ExitCode == 0 && failed > 0) || (suite.ExitCode != 0 && failed == 0) || suite.ExitCode < 0 {
				return fmt.Errorf("suite %s has an infrastructure/exit mismatch, not a test RED", suite.ID)
			}
		} else if (suite.ExitCode != 0 || failed > 0) && !suite.failuresWaived(r.Waivers) {
			err := fmt.Errorf("suite %s failed (exit %d)", suite.ID, suite.ExitCode)
			if rest := suite.unwaived(r.Waivers); len(rest) == len(suite.unwaived(nil)) {
				return err
			} else if why := suite.broken(); why != "" {
				err = fmt.Errorf("%w; waivers do not cover it, because %s", err, why)
			} else {
				err = fmt.Errorf("%w; failures without a waiver: %s", err, listFiles(rest))
			}
			return err
		}
		results[suite.ID] = statuses
	}
	var passedOnRed []string
	for _, tc := range receiptCases(c, r) {
		status := results[tc.Suite][tc.Test]
		if status == "" || status == "skip" {
			return fmt.Errorf("mandatory case %s (%s) was absent or skipped", tc.ID, tc.Test)
		}
		if status == "pass" && r.Stage == "red" {
			passedOnRed = append(passedOnRed, tc.Test)
		}
		if status == "fail" {
			mappedFailure = true
			if r.Stage != "red" {
				return fmt.Errorf("case %s failed", tc.ID)
			}
		}
	}
	if len(passedOnRed) > 0 && slicedReceipt(c, r) {
		return fmt.Errorf("RED requires every named test to fail, but %s passed: a test that passes before the implementation tests existing behavior", strings.Join(passedOnRed, ", "))
	}
	if r.Stage == "red" && !mappedFailure {
		return fmt.Errorf("RED requires an actually failing mapped test")
	}
	if c.native != nil && r.Task == 0 {
		return acceptanceOutcome(c, r, results)
	}
	return nil
}
func Run(ctx context.Context, p Project, c Contract, policy Policy, task int, stage, scratch string) (record RunRecord, err error) {
	return RunWith(ctx, p, c, policy, task, stage, scratch, RunOptions{})
}

func newRunID() (string, error) {
	var id [16]byte
	if _, err := io.ReadFull(rand.Reader, id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// RunWith is Run with what the run may take from earlier runs.
func RunWith(ctx context.Context, p Project, c Contract, policy Policy, task int, stage, scratch string, opts RunOptions) (record RunRecord, err error) {
	record.Schema = RunRecordSchema
	record.Task = task
	record.Stage = stage
	record.Started = time.Now().UTC()
	record.Executor = runtime.Version() + " " + runtime.GOOS + "/" + runtime.GOARCH
	env := os.Environ()
	slices.Sort(env)
	record.EnvironmentDigest = Digest([]byte(strings.Join(env, "\x00")))
	defer func() {
		record.Finished = time.Now().UTC()
		if err != nil {
			record.Error = err.Error()
			record.Success = false
		}
	}()
	if record.ID, err = newRunID(); err != nil {
		return record, err
	}
	if err = validateStage(c, task, stage); err != nil {
		return record, err
	}
	actualPolicy, e := executionPolicy(p, c)
	if e != nil {
		return record, e
	}
	if !reflect.DeepEqual(actualPolicy, policy) {
		if p.TasksDir != "" {
			return record, fmt.Errorf("execution policy does not match the accepted native contract policy")
		}
		return record, fmt.Errorf("execution policy does not match .mulix/quality.yaml")
	}
	policy = actualPolicy
	if c.native != nil && task != 0 && len(c.runTests(task)) == 0 {
		return record, fmt.Errorf("a native task run names its tests; use Contract.ForRun")
	}
	if err = ValidateMapping(c, policy); err != nil {
		return record, err
	}
	record.Snapshot, err = ExecutionFingerprint(p, c, task)
	if err != nil {
		return record, err
	}
	if c.native != nil {
		record.ArtifactInputs = slices.Clone(c.native.inputs)
		record.Tests, record.Reason = c.runTests(task), c.runReason
		if task == 0 {
			record.Acceptance = slices.Clone(c.acceptance)
		}
		if finalRun(task, stage) {
			record.Tests = slices.Clone(c.included)
		}
	}
	// What the change touched since it left the target branch is read before
	// any suite runs; the snapshot comparison below covers the rest of the run.
	var changed []string
	if finalRun(task, stage) {
		record.Waivers = slices.Clone(c.waivers)
		if record.Base, err = ChangeBase(ctx, p.Root, policy); err != nil {
			return record, err
		}
		if record.Base != "" {
			if changed, err = changedFiles(ctx, p, record.Base); err != nil {
				return record, err
			}
		}
	}
	selected := map[string]bool{}
	for _, tc := range c.SelectedCases(task) {
		selected[tc.Suite] = true
	}
	var previous map[string]SuiteResult
	waiversChanged := false
	// Only a retry reuses: after a previous final run that did not pass, or
	// that passed on a waiver replaced since. A rerun after any other green
	// one runs everything again, and so does one whose suites were told to
	// leave out a test that is no longer waived.
	if prev := opts.Previous; finalRun(task, stage) && prev != nil && prev.Task == 0 && prev.Stage == "verify" &&
		(!prev.Success || prev.checkWaivers(record.Waivers) != nil) && coversWaived(record.Waivers, prev.Waivers) &&
		!strings.HasPrefix(prev.ID, "pending-") && prev.Executor == record.Executor && currentSnapshot(p, prev.Snapshot, record.Snapshot) {
		previous = map[string]SuiteResult{}
		waiversChanged = !coversWaived(prev.Waivers, record.Waivers)
		for _, s := range prev.Suites {
			previous[s.ID] = s
		}
	}
	for _, suite := range policy.Suites {
		if task != 0 && !selected[suite.ID] {
			continue
		}
		if c.native != nil && task != 0 {
			record.SuiteInputs = append(record.SuiteInputs, SuiteInput{ID: suite.ID, SHA256: suiteDigest(suite)})
		}
		definition := suiteDigest(suite)
		before, known := previous[suite.ID]
		known = known && before.Definition == definition && suite.Format != KarateFormat && before.Owed == nil
		var touched []string
		if suite.Impact != nil {
			touched = suite.Impact.touched(changed)
		}
		// A selection is reused only if it still covers the change and the
		// tests named since: the mapping and the base can move on their own.
		covered := suite.Impact == nil || before.ranAll(c.includedTests(suite.ID)) && (before.Scope != ScopeNone || len(touched) == 0)
		if known && before.passedWith(record.Waivers) && before.ReusedFrom == "" && covered {
			reused := before
			reused.ReusedFrom, reused.ReusedStarted = opts.Previous.ID, opts.Previous.Started
			reused.FailedBefore, reused.WaiversChanged = "", false
			record.Suites = append(record.Suites, reused)
			continue
		}
		if owed := c.owes(suite.ID); owed != nil && finalRun(task, stage) {
			record.Suites = append(record.Suites, owedResult(suite, *owed))
			continue
		}
		result := executeSuite(ctx, p, c, suite, task, stage, scratch, record.ID, record.Snapshot)
		result.Definition = definition
		if result.Error == "" && result.Scope == ScopeNone && len(touched) != 0 {
			result.Error = fmt.Sprintf("suite %s reports that it is not applicable, but the change touches its impact paths: %s", suite.ID, listFiles(touched))
		}
		if known && !before.passedWith(record.Waivers) && result.passedWith(record.Waivers) {
			result.FailedBefore, result.WaiversChanged = opts.Previous.ID, waiversChanged
		}
		record.Suites = append(record.Suites, result)
		if err = ctx.Err(); err != nil {
			return record, err
		}
	}
	after, e := ExecutionFingerprint(p, c, task)
	if e != nil {
		return record, e
	}
	if after != record.Snapshot {
		return record, fmt.Errorf("inputs changed during test execution; no successful evidence recorded")
	}
	record.Finished = time.Now().UTC()
	if err = freshOutcome(c, record); err != nil {
		return record, err
	}
	if err = ctx.Err(); err != nil {
		return record, err
	}
	record.Success = true
	return record, nil
}
