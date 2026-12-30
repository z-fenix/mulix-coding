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
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type TestResult struct {
	Name   string `yaml:"name" json:"name"`
	Status string `yaml:"status" json:"status"`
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
	// under; a final run reuses only a result whose definition is still
	// current (ADR 0013).
	Definition string `yaml:"definition_sha256,omitempty" json:"definition_sha256,omitempty"`
	// ReusedFrom names the earlier final run whose passing result on the same
	// inputs this one carries instead of running the suite again (ADR 0013);
	// ReusedStarted is when that run started.
	ReusedFrom    string    `yaml:"reused_from,omitempty" json:"reused_from,omitempty"`
	ReusedStarted time.Time `yaml:"reused_started,omitempty" json:"reused_started,omitempty"`
	// FailedBefore names the earlier final run in which this suite failed on
	// the same content it now passes on: a sign of an unstable suite.
	// PassedSince says that it had passed on it before this run too.
	FailedBefore string `yaml:"failed_before,omitempty" json:"failed_before,omitempty"`
	PassedSince  bool   `yaml:"passed_since,omitempty" json:"passed_since,omitempty"`
	// WaiversChanged qualifies FailedBefore: other tests were waived in that
	// run, which alone can turn a gate that depends on them green (ADR 0015).
	WaiversChanged bool `yaml:"waivers_changed,omitempty" json:"waivers_changed,omitempty"`
	// FirstAttempt is the failure of the suite's first attempt in this very
	// run, when the result is that of the second (ADR 0019): the suite passed,
	// but it is unstable. Rerun says, of a failure that stands, why there was
	// no second attempt or how it went.
	FirstAttempt *FirstAttempt `yaml:"first_attempt,omitempty" json:"first_attempt,omitempty"`
	Rerun        string        `yaml:"rerun,omitempty" json:"rerun,omitempty"`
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
	// Shards are the parts the suite ran in when it has a list (ADR 0020).
	Shards []ShardResult `yaml:"shards,omitempty" json:"shards,omitempty"`
	// items is what its list named.
	items []string
	// Seconds is how long the suite took, to a tenth and at least that (ADR
	// 0017); a reused result keeps the time of the run it came from. Zero
	// when it is not known: an owed suite, or a run from before.
	Seconds float64 `yaml:"seconds,omitempty" json:"seconds,omitempty"`
	// Incomplete is the kind of interruption that kept the suite from
	// finishing before it reported any failed test (ADR 0013): it neither
	// passed nor failed, and Error says what happened.
	Incomplete string `yaml:"incomplete,omitempty" json:"incomplete,omitempty"`
	// cut says that such an interruption came after a failed test.
	cut bool
	// StderrDropped is how many bytes of the suite's standard error, which is
	// only a log, were beyond the limit.
	StderrDropped int64 `yaml:"stderr_dropped,omitempty" json:"stderr_dropped,omitempty"`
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

// stopped reports whether something kept the suite from finishing, failed tests
// or not.
func (s SuiteResult) stopped() bool { return s.Incomplete != "" || s.cut }

// RunOptions carries what a run may take from earlier runs.
type RunOptions struct {
	// Previous is the latest earlier final run. A final run on the same
	// inputs reuses the suites it ran and passed (ADR 0013), unless Fresh runs
	// every suite again.
	Previous *RunRecord
	Fresh    bool
	// Failures are the suites that failed in the runs before Previous. One that
	// failed on the same content, in any of them or in Previous, is unstable
	// when it passes now.
	Failures []SuiteFailure
}

// RunRecord is one final run: what it ran, on which content, and how it came
// out.
type RunRecord struct {
	ID                string          `yaml:"id" json:"id"`
	Snapshot          Snapshot        `yaml:"snapshot" json:"snapshot"`
	Started           time.Time       `yaml:"started" json:"started"`
	Finished          time.Time       `yaml:"finished" json:"finished"`
	Executor          string          `yaml:"executor" json:"executor"`
	EnvironmentDigest string          `yaml:"environment_sha256" json:"environment_sha256"`
	Suites            []SuiteResult   `yaml:"suites" json:"suites"`
	Success           bool            `yaml:"success" json:"success"`
	Error             string          `yaml:"error,omitempty" json:"error,omitempty"`
	ReportDigest      string          `yaml:"report_sha256,omitempty" json:"report_sha256,omitempty"`
	ArtifactInputs    []ArtifactInput `yaml:"artifact_inputs,omitempty" json:"artifact_inputs,omitempty"`
	// Base is the commit the run compared the change with, when a suite
	// selects by impact (ADR 0015).
	Base string `yaml:"base,omitempty" json:"base,omitempty"`
	// Waivers are the human's waivers in force for the run, whether or not
	// their tests failed in it (ADR 0015).
	Waivers []BaselineWaiver `yaml:"waivers,omitempty" json:"waivers,omitempty"`
	// Acceptance is the acceptance mapping the run judged, and Tests are the
	// mapped tests its selected suites had to include.
	Acceptance []AcceptanceEntry `yaml:"acceptance,omitempty" json:"acceptance,omitempty"`
	Tests      []TestRef         `yaml:"tests,omitempty" json:"tests,omitempty"`
	// Committed marks a run on exactly the content of Snapshot.Revision: only
	// that can be told from what a later merge brings in (ADR 0018).
	Committed bool `yaml:"committed,omitempty" json:"committed,omitempty"`
	// Incomplete marks a run that no failure kept from passing, only suites
	// that did not finish, or its own interruption (ADR 0013).
	Incomplete bool `yaml:"incomplete,omitempty" json:"incomplete,omitempty"`
}

const outputLimit = 16 << 20

// maxSuiteResults bounds the results one suite may report: high enough for a
// large real suite, low enough to stop a command that never ends reporting.
const maxSuiteResults = 100000

var regexpSuiteID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// parsedResults is what a suite's output says: its test results, the scope
// line a JSON suite that selects by impact prints among them, the commit the
// command says it ran on, and how long tests took, as far as it tells.
type parsedResults struct {
	tests   []TestResult
	scope   *suiteScope
	commit  string
	seconds map[string]float64
}

func parseResults(data []byte, format string) (parsedResults, error) {
	parsed := parsedResults{seconds: map[string]float64{}}
	fail := func(err error) (parsedResults, error) { return parsedResults{}, err }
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
		if commit, ok := commitLine(line); ok {
			if parsed.commit != "" && parsed.commit != commit {
				return fail(fmt.Errorf("the suite reports two commits, %s and %s", parsed.commit, commit))
			}
			parsed.commit = commit
			continue
		}
		var name, status string
		var seconds json.RawMessage
		if format == "go-json" {
			var e struct {
				Action, Package, Test, Output string
				Elapsed                       json.RawMessage
			}
			if err := json.Unmarshal(line, &e); err != nil {
				return fail(fmt.Errorf("invalid go test JSON: %w", err))
			}
			if e.Action == "" || e.Package == "" {
				return fail(fmt.Errorf("incomplete go test event"))
			}
			if e.Test == "" {
				if strings.Contains(e.Output, "\t(cached)") {
					return fail(fmt.Errorf("cached test results are not fresh execution; configure go test -count=1"))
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
					return fail(fmt.Errorf("duplicate test start %s (disable repeated runs)", name))
				}
				started[name] = true
				continue
			case "pass", "fail", "skip":
				status, seconds = e.Action, e.Elapsed
				if status == "fail" {
					failedTestPackages[e.Package] = true
				}
				if !started[name] {
					return fail(fmt.Errorf("test %s finished without a run event", name))
				}
			default:
				continue
			}
		} else {
			var e struct {
				TestResult
				Scope   json.RawMessage `json:"scope"`
				Seconds json.RawMessage `json:"seconds"`
			}
			if err := json.Unmarshal(line, &e); err != nil {
				return fail(fmt.Errorf("invalid test JSON: %w", err))
			}
			if e.Name == "" && e.Status == "" && e.Scope != nil {
				if parsed.scope != nil {
					return fail(fmt.Errorf("the suite reports its scope more than once"))
				}
				var err error
				if parsed.scope, err = parseScope(line); err != nil {
					return fail(err)
				}
				continue
			}
			name, status, seconds = e.Name, e.Status, e.Seconds
		}
		if name == "" || (status != "pass" && status != "fail" && status != "skip") {
			return fail(fmt.Errorf("invalid test result identity/status"))
		}
		if _, ok := results[name]; ok {
			return fail(fmt.Errorf("duplicate test result %s (disable cached/repeated runs)", name))
		}
		if len(results) >= maxSuiteResults {
			return fail(fmt.Errorf("too many test results in one suite"))
		}
		results[name] = status
		// Projects may have written anything here before mulix read it: what is
		// no time is not a failure.
		var took float64
		if string(seconds) != "null" && json.Unmarshal(seconds, &took) == nil && took >= 0 {
			parsed.seconds[name] = took
		}
	}
	if err := scanner.Err(); err != nil {
		return fail(err)
	}
	var out []TestResult
	for name, status := range results {
		out = append(out, TestResult{Name: name, Status: status})
	}
	for pkg := range failedPackages {
		if !failedTestPackages[pkg] {
			return fail(fmt.Errorf("package/build failure without an executed failing test: %s", pkg))
		}
	}
	for name := range started {
		if _, ok := results[name]; !ok {
			return fail(fmt.Errorf("test %s did not finish", name))
		}
	}
	slices.SortFunc(out, func(a, b TestResult) int { return strings.Compare(a.Name, b.Name) })
	parsed.tests = out
	return parsed, nil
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

// execution is what the suites of one run share: the content and the contract
// they run for, where their output goes and how much may run at the same time.
type execution struct {
	p        Project
	c        Contract
	stage    string
	scratch  string
	snapshot Snapshot
	slots    *slots
	at       *elsewhere
	// idle are this machine's idle cores before the run's first suite: the
	// load it reads later is, for the most part, the run's own.
	idle int
}

// limit is how many commands may run at the same time.
func (x execution) limit() int {
	if x.at != nil {
		return x.at.shards
	}
	if x.idle == 0 {
		return idleCores()
	}
	return x.idle
}

// suitePart is one start of a suite's command. run is its RunIDEnv, shard its
// number or 0, and tests what it is to run, or nil for all it has.
type suitePart struct {
	run   string
	shard int
	tests []string
}

func (p suitePart) of(s Suite) string {
	if p.shard == 0 {
		return "suite " + s.ID
	}
	return fmt.Sprintf("suite %s, shard %d,", s.ID, p.shard)
}

// executeSuite starts the suite's command once, for all it has or, in a
// baseline run, for the tests the contract names.
func executeSuite(ctx context.Context, p Project, c Contract, s Suite, stage, scratch, id string, snapshot Snapshot) SuiteResult {
	run, err := newRunID()
	if err != nil {
		return SuiteResult{ID: s.ID, ExitCode: -1, Error: err.Error()}
	}
	part := suitePart{run: run}
	if len(s.List) > 0 && stage == baselineStage {
		for _, t := range c.named {
			if t.Suite == s.ID {
				part.tests = append(part.tests, t.Test)
			}
		}
	}
	r, _ := execution{p: p, c: c, stage: stage, scratch: scratch, snapshot: snapshot}.part(ctx, s, id, part)
	return r
}

// part starts the suite's command once. id names its output.
func (x execution) part(ctx context.Context, s Suite, id string, part suitePart) (r SuiteResult, results parsedResults) {
	started := time.Now()
	defer func() { r.Seconds = tookSeconds(time.Since(started)) }()
	r = SuiteResult{ID: s.ID, Command: append([]string(nil), s.Command...), CWD: s.CWD, Format: s.Format, ExitCode: -1}
	fail := func(err error) (SuiteResult, parsedResults) {
		if r.Error = err.Error(); r.Incomplete == "" {
			r.Incomplete = x.machines(err)
		}
		return r, results
	}
	if err := os.MkdirAll(x.scratch, 0700); err != nil {
		return fail(err)
	}
	output := filepath.Join(x.scratch, id+"-"+s.ID)
	if part.shard > 0 {
		output += fmt.Sprintf(".shard%d", part.shard)
	}
	var inv karateInvocation
	var cwd string
	var env []string
	var err error
	argv := s.Command
	if s.Format == KarateFormat {
		inv, err = prepareKarate(x.p, s, x.scratch, id)
		if err != nil {
			return fail(err)
		}
		if inv.Identity != x.snapshot.Karate || inv.KarateSources != x.snapshot.KarateSources {
			return fail(fmt.Errorf("staged Karate engine or source inputs differ from the pre-run snapshot"))
		}
		argv, cwd, env = inv.Argv, inv.Dir, append(inv.Env, RunIDEnv+"="+part.run)
		r.FeatureFiles, r.KarateIdentity, r.KarateSources = inv.Features, inv.Identity, inv.KarateSources
	} else {
		cwd, err = SafeDir(x.p.Root, s.CWD)
		if err != nil {
			return fail(err)
		}
		// Start from the environment exec gives a command run in cwd, which
		// on POSIX points PWD there; setting Env would otherwise drop that.
		if env, err = suiteEnv((&exec.Cmd{Dir: cwd}).Environ(), x.c, s, x.stage); err != nil {
			return fail(err)
		}
		env = append(env, RunIDEnv+"="+part.run)
		if part.shard > 0 {
			env = append(env, fmt.Sprintf("%s=%d", ShardEnv, part.shard))
		}
		if part.tests != nil {
			file, err := filepath.Abs(output + "-tests.txt")
			if err == nil {
				err = writeTests(file, part.tests)
			}
			if err != nil {
				return fail(err)
			}
			env = append(env, TestsFileEnv+"="+file)
		}
	}
	got, err := x.captured(ctx, x.at.argv(argv), cwd, x.at.env(env), output, s.timeout())
	r.ExitCode, r.StderrDropped = got.exit, got.stderrDropped
	if lost := x.at.prove(ctx, part.of(s), got.stdout, got.how(err)); lost != nil && ctx.Err() == nil {
		return fail(lost)
	}
	if err != nil {
		return fail(err)
	}
	out, incomplete, why := got.stdout, got.incomplete, got.why
	if lost := x.at.lost(got.exit); incomplete == "" && lost != "" {
		incomplete, why = IncompleteKilled, lost
	}
	r.StdoutDigest = Digest(out)
	r.StderrDigest = Digest(got.stderr)
	if s.Format == KarateFormat {
		// Keep raw output in private scratch; HTTP traces can contain input data.
		var reported []TestResult
		r.Tests, reported, r.EventDigest, err = readKarateEvents(x.p, inv)
		if incomplete == "" && errors.Is(err, errOutputLimit) {
			incomplete, why = IncompleteOutput, "its "+errOutputLimit.Error()
		}
		if incomplete != "" {
			r.Tests = reported
		}
	} else {
		// Other suites keep a bounded excerpt alongside stream digests.
		r.Output = excerpt(append(append([]byte(nil), out...), got.stderr...))
		results, err = parseResults(out, s.Format)
		r.Tests = results.tests
		r.StoppedEarly = s.Format == "go-json" && stoppedEarly(out)
		if incomplete == "" && err != nil && s.Format == "go-json" && killedTestBinary(out) {
			incomplete, why = IncompleteKilled, "killed (go test names the signal)"
		}
		if incomplete != "" {
			r.Tests = reportedResults(out, s.Format)
		}
	}
	if incomplete != "" {
		r.count()
		if failed := x.failures(r); failed > 0 {
			r.cut = true
			return fail(fmt.Errorf("%s, after it reported %d failed test(s)", why, failed))
		}
		r.Incomplete = incomplete
		return fail(errors.New(why))
	}
	if err != nil {
		return fail(err)
	}
	r.count()
	if s.regression {
		// The full backstop runs whole; a baseline run of its failures may
		// say it selected them.
		if results.scope != nil && x.stage == regressionStage && results.scope.Scope != ScopeWhole {
			return fail(fmt.Errorf("the regression command reported scope %s; it must run every test", results.scope.Scope))
		}
	} else if err := r.takeScope(s, results.scope, x.stage == finalStage); err != nil {
		return fail(err)
	}
	// Whether a suite in shards ran a test shows only once all have ended.
	if part.shard == 0 && r.Scope != ScopeNone && r.Passed+r.Failed == 0 {
		return fail(errors.New(noTestsError(s.ID)))
	}
	return r, results
}

func (s Suite) timeout() int {
	if s.TimeoutSeconds == 0 {
		return 300
	}
	return s.TimeoutSeconds
}

// maxExcerpt is how many bytes of an output a record keeps.
const maxExcerpt = 4096

// excerpt is the end of an output, as much as a record keeps.
func excerpt(output []byte) string {
	return string(output[max(0, len(output)-maxExcerpt):])
}

// captured is how a command ended and what it printed. incomplete says that
// something kept it from ending on its own, and why.
type captured struct {
	exit            int
	stdout, stderr  []byte
	stderrDropped   int64
	incomplete, why string
	// cut says that the results had not come to their end when mulix stopped
	// reading them.
	cut bool
}

// runCaptured runs a command for at most seconds, plus wait until its output
// ends, and keeps that in files that start with output, in a directory made if
// need be. The error is mulix's own trouble with the command, not an exit code.
func runCaptured(ctx context.Context, argv []string, cwd string, env []string, output string, seconds int, wait time.Duration) (captured, error) {
	got := captured{exit: -1}
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		return got, err
	}
	stdout, err := os.OpenFile(output+"-stdout.log", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return got, err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(output+"-stderr.log", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return got, err
	}
	defer stderr.Close()
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = cwd, env
	cmd.WaitDelay = wait
	// The time may also run out once the command has ended, before its output has.
	expired, kill := false, cmd.Cancel
	cmd.Cancel = func() error {
		err := kill()
		expired = !errors.Is(err, os.ErrProcessDone)
		return err
	}
	stdoutCapture := &boundedFile{file: stdout, left: outputLimit}
	stderrCapture := &boundedFile{file: stderr, left: outputLimit, log: true}
	cmd.Stdout = stdoutCapture
	cmd.Stderr = stderrCapture
	runErr := cmd.Run()
	if cmd.ProcessState != nil {
		got.exit = cmd.ProcessState.ExitCode()
	}
	// Wait may prefer an ExitError over an I/O-copy error. A stream that
	// could not be kept is fatal even when a failing test also exited nonzero.
	if err := stdoutCapture.err; err != nil && !errors.Is(err, errOutputLimit) {
		return got, fmt.Errorf("stdout capture: %w", err)
	}
	if stderrCapture.err != nil {
		return got, fmt.Errorf("stderr capture: %w", stderrCapture.err)
	}
	got.stderrDropped, got.cut = stderrCapture.dropped, !stdoutCapture.ended.Load()
	got.incomplete, got.why = interrupted(ctx, expired, runErr, stdoutCapture.err, got.exit, seconds)
	if _, ok := runErr.(*exec.ExitError); ok || got.incomplete != "" {
		runErr = nil
	} else if runErr != nil && !errors.Is(runErr, exec.ErrWaitDelay) {
		return got, runErr
	}
	if err := stdout.Close(); err != nil {
		return got, err
	}
	if err := stderr.Close(); err != nil {
		return got, err
	}
	if got.stdout, err = os.ReadFile(stdout.Name()); err != nil {
		return got, err
	}
	if got.stderr, err = os.ReadFile(stderr.Name()); err != nil {
		return got, err
	}
	return got, runErr
}

// TestsEnv is the variable through which a baseline run hands each suite the
// identities of the tests it repeats there, one per line, exactly as the suite
// reports them. A suite command may read it to run only those tests. The final
// run never sets it: a suite runs whole there, or selects by impact and reads
// IncludeTestsEnv.
const TestsEnv = "MULIX_TESTS"

// finalStage is final verification, among the stages a suite runs for.
const finalStage = "verify"

// withoutVariables drops the variables mulix hands the project's commands from
// an inherited environment.
func withoutVariables(environ []string) []string {
	own := []string{TestsEnv, IncludeTestsEnv, WaivedTestsEnv, TestsFileEnv, ShardEnv, RunIDEnv, CommitEnv}
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(own, func(own string) bool {
			return name == own || runtime.GOOS == "windows" && strings.EqualFold(name, own)
		})
	})
}

// numbered is the environment of a command that is no suite: the caller's
// without mulix's own variables, plus the number of this run.
func numbered(environ []string, run string) []string {
	return append(withoutVariables(environ), RunIDEnv+"="+run)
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
// without mulix's own variables, plus, in a baseline run, the tests it
// repeats in this suite, and in the final run the waived tests of every suite
// and those a suite that selects by impact must include.
func suiteEnv(environ []string, c Contract, s Suite, stage string) ([]string, error) {
	env := withoutVariables(environ)
	variable, tests := TestsEnv, c.named
	if (stage == finalStage || stage == batchStage) && len(c.waivers) > 0 {
		waived, err := testsVariable(WaivedTestsEnv, waivedTests(c.waivers))
		if err != nil {
			return nil, err
		}
		env = append(env, waived)
	}
	switch stage {
	case finalStage:
		if s.Impact == nil {
			return env, nil
		}
		variable, tests = IncludeTestsEnv, c.included
	case regressionStage, owedStage, batchStage:
		return env, nil
	}
	var names []string
	for _, t := range tests {
		if t.Suite == s.ID {
			names = append(names, t.Test)
		}
	}
	list, err := testsVariable(variable, names)
	if err != nil {
		return nil, err
	}
	return append(env, list), nil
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

// noTestsError is the error of a suite whose command worked but executed
// nothing.
func noTestsError(suite string) string {
	return fmt.Sprintf("suite %s executed no non-skipped tests", suite)
}

// outcome judges a run's record, and lists the tests a selecting suite was
// asked for that did not run, whatever else went wrong: a suite that executed
// nothing may only have been given a mistyped name (ADR 0015).
func outcome(c Contract, r RunRecord) error { return outcomeOf(c, r, r.Tests) }

// freshOutcome judges the run just taken: every mapped test must have run,
// not only one per criterion, since a name nothing executed proves nothing
// (ADR 0017).
func freshOutcome(c Contract, r RunRecord) error { return outcomeOf(c, r, r.askedTests()) }

// askedTests are the tests a fresh run had to execute.
func (r RunRecord) askedTests() []TestRef {
	asked := slices.Clone(r.Tests)
	for _, e := range r.Acceptance {
		if ref := (TestRef{Suite: e.Suite, Test: e.Test}); !slices.Contains(asked, ref) {
			asked = append(asked, ref)
		}
	}
	return asked
}

func outcomeOf(c Contract, r RunRecord, asked []TestRef) error {
	err := judge(c, r)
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
		return fmt.Errorf("incomplete execution record")
	}
	results := map[string]map[string]string{}
	unfinished := false
	for _, suite := range r.Suites {
		if _, ok := results[suite.ID]; ok {
			return fmt.Errorf("duplicate result of suite %s", suite.ID)
		}
		statuses := map[string]string{}
		results[suite.ID] = statuses
		if suite.Owed != nil {
			if err := checkOwedResult(suite); err != nil {
				return err
			}
			continue
		}
		if suite.queued() {
			if err := checkQueuedResult(suite); err != nil {
				return err
			}
			continue
		}
		if suite.Incomplete != "" {
			unfinished = true // a failure elsewhere says more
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
		passed, failed, skipped := 0, 0, 0
		for _, test := range suite.Tests {
			if _, ok := statuses[test.Name]; ok {
				return fmt.Errorf("duplicate result of test %s", test.Name)
			}
			statuses[test.Name] = test.Status
			switch test.Status {
			case "pass":
				passed++
			case "fail":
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
		case "", ScopeWhole, ScopeSelected, ScopeNamed:
			if passed+failed == 0 {
				return fmt.Errorf("suite %s has no executed tests", suite.ID)
			}
		default:
			return fmt.Errorf("suite %s has an unknown scope %q", suite.ID, suite.Scope)
		}
		if passed != suite.Passed || failed != suite.Failed || skipped != suite.Skipped {
			return fmt.Errorf("suite %s has inconsistent counts", suite.ID)
		}
		if (suite.ExitCode != 0 || failed > 0) && !suite.failuresWaived(r.Waivers) {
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
	}
	if unfinished {
		return errors.New(strings.Join(r.unfinishedSuites(), "; "))
	}
	return acceptanceOutcome(c, r, results)
}

func newRunID() (string, error) {
	var id [16]byte
	if _, err := io.ReadFull(rand.Reader, id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// suiteRuns takes the suites of one final run.
type suiteRuns struct {
	p       Project
	c       Contract
	scratch string
	record  *RunRecord
	// previous is the run whose results on the same inputs may count here,
	// or nil.
	previous *RunRecord
	failures []SuiteFailure
	files    changeFiles
	idle     int
	// stage is what the suites run for, and at where.
	stage string
	at    *elsewhere
}

// on is what the suites of the run share.
func (r suiteRuns) on() execution {
	return execution{p: r.p, c: r.c, stage: r.stage, scratch: r.scratch, snapshot: r.record.Snapshot, idle: r.idle, at: r.at}
}

// before is the suite's result in the previous run, when it is one of the same
// definition.
func (r suiteRuns) before(s Suite) (SuiteResult, bool) {
	if r.previous == nil || s.Format == KarateFormat {
		return SuiteResult{}, false
	}
	i := slices.IndexFunc(r.previous.Suites, func(b SuiteResult) bool { return b.ID == s.ID })
	if i < 0 || r.previous.Suites[i].Definition != suiteDigest(s) || r.previous.Suites[i].unrun() {
		return SuiteResult{}, false
	}
	return r.previous.Suites[i], true
}

// touched lists the files of the suite's impact paths that the change touched.
func (r suiteRuns) touched(s Suite) []string {
	if s.Impact == nil {
		return nil
	}
	return s.Impact.touched(r.files.changed)
}

// withoutRunning is the result of a suite that the previous run passed, or
// that the change owes; any other suite has to run.
func (r suiteRuns) withoutRunning(s Suite) (SuiteResult, bool) {
	scope, _, why := r.c.ownScope(s)
	absent := r.c.absent(s.ID) != ""
	if absent {
		// A pass on this content counts, wherever the environment went since.
		scope, _, _ = r.c.wantedScope(s)
	} else if scope == ScopeQueued {
		return leftToQueue(s, why), true
	}
	before, known := r.before(s)
	// A selection is reused only if it still covers the change and the
	// tests named since: the mapping and the base can move on their own.
	covered := s.Impact == nil || before.ranAll(r.c.includedTests(s.ID)) && (before.Scope != ScopeNone || len(r.touched(s)) == 0)
	if r.c.Policy().Queue {
		covered = before.Scope == scope && before.ranAll(r.c.includedTests(s.ID))
	}
	// Only what the previous run executed is reused, except that a run
	// which merely did not finish hands on what it had reused itself.
	if known && before.passedWith(r.record.Waivers) && (before.ReusedFrom == "" || r.previous.Incomplete) && covered {
		if before.ReusedFrom == "" {
			before.ReusedFrom, before.ReusedStarted = r.previous.ID, r.previous.Started
		}
		return before, true
	}
	if absent {
		return leftToQueue(s, why), true
	}
	if owed := r.c.owes(s.ID); owed != nil {
		return owedResult(s, *owed), true
	}
	return SuiteResult{}, false
}

// runGroup takes suites that run at the same time, most often a single one.
// Those that fail get their second attempt alone, once all have ended: that
// they ran together may be why they failed.
func (r suiteRuns) runGroup(ctx context.Context, group []Suite) []SuiteResult {
	results := make([]SuiteResult, len(group))
	runs := make([]*wholeRun, len(group))
	x := r.on()
	x.slots = newSlots(x.limit())
	ready := make([]bool, len(group))
	for i, s := range group {
		// At a place the number of commands is a promise: there suites wait too.
		if results[i], ready[i] = r.withoutRunning(s); !ready[i] && x.at == nil {
			x.slots.take()
		}
	}
	var running sync.WaitGroup
	for i, s := range group {
		if !ready[i] {
			running.Go(func() {
				if x.at != nil {
					// When stopped, the suite says so itself.
					_ = x.slots.wait(ctx)
				}
				run := r.judged(s, x.own(ctx, s, r.record.ID))
				runs[i] = &run
			})
		}
	}
	running.Wait()
	for i, s := range group {
		if runs[i] != nil {
			results[i] = r.settle(ctx, x, s, *runs[i])
		}
	}
	return results
}

// judged completes what the suite's run came to.
func (r suiteRuns) judged(s Suite, result wholeRun) wholeRun {
	result.Definition = suiteDigest(s)
	if touched := r.touched(s); result.Error == "" && result.Scope == ScopeNone && len(touched) != 0 {
		result.Error = fmt.Sprintf("suite %s reports that it is not applicable, but the change touches its impact paths: %s", s.ID, listFiles(touched))
	}
	return result
}

// settle is what the suite's result in the run is, given its first attempt: a
// failure gets a second one unless it may be the change's own, and keeps the
// first result unless the second makes up for it (ADR 0019).
func (r suiteRuns) settle(ctx context.Context, x execution, s Suite, first wholeRun) SuiteResult {
	waivers := r.record.Waivers
	result := first.SuiteResult
	if result.Incomplete == "" && !result.passedWith(waivers) {
		if why := r.files.standing(r.c, s, result); why != "" {
			result.Rerun = "none: " + why
		} else if err := ctx.Err(); err != nil {
			result.Rerun = "none: the run was stopped: " + err.Error()
		} else {
			failed := result.unwaived(waivers)
			second := r.judged(s, x.again(ctx, s, first, r.record.ID+".rerun", waivers))
			if result.Rerun = second.failedAgain(failed, waivers); result.Rerun == "" {
				attempt := &FirstAttempt{Failed: failed, Seconds: result.Seconds, StdoutDigest: result.StdoutDigest, StderrDigest: result.StderrDigest}
				for _, i := range first.failedShards(waivers) {
					attempt.Shards = append(attempt.Shards, i+1)
				}
				result = second.SuiteResult
				result.FirstAttempt = attempt
			}
		}
	}
	// The source digest leaves out what Karate runs, so its failures may have
	// been on other content.
	if s.Format != KarateFormat && result.passedWith(waivers) {
		if i := slices.IndexFunc(r.failures, func(f SuiteFailure) bool {
			if result.Scope == ScopeNamed && !result.ranAny(f.Failed) {
				return false // other tests were named then, or none that exist
			}
			return f.Suite == s.ID && f.Source == r.record.Snapshot.Source && (f.Definition == result.Definition || f.Definition == "") && !f.waived(waivers)
		}); i >= 0 {
			failed := r.failures[i]
			result.FailedBefore, result.PassedSince = failed.Run, failed.Passed
			result.WaiversChanged = failed.Definition != "" && failed.Waived != waivedDigest(waivers)
		}
	}
	return result
}

// Run runs every suite of the policy and judges the acceptance mapping by the
// results: the final run of a change.
func Run(ctx context.Context, p Project, c Contract, scratch string, opts RunOptions) (record RunRecord, err error) {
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
	record.Snapshot, err = ExecutionFingerprint(ctx, p, c)
	if err != nil {
		record.Incomplete = ctx.Err() != nil
		return record, err
	}
	policy := c.Policy()
	record.ArtifactInputs = slices.Clone(c.version.inputs)
	record.Acceptance, record.Tests = slices.Clone(c.acceptance), slices.Clone(c.included)
	record.Waivers = slices.Clone(c.waivers)
	// What the change touched since it left the target branch is read before
	// any suite runs; the snapshot comparison below covers the rest of the run.
	// Without it no failed suite gets a second attempt; only a suite that
	// selects by impact cannot run.
	run := suiteRuns{p: p, c: c, scratch: scratch, record: &record, failures: opts.Failures, files: readChangeFiles(ctx, p, policy), idle: idleCores(), stage: finalStage}
	if policy.selects() {
		if err = run.files.err; err != nil {
			return record, err
		}
		record.Base = run.files.base
	}
	if prev := opts.Previous; prev != nil {
		run.failures = AddSuiteFailures(run.failures, *prev)
		// Only a retry reuses: after a previous run that did not pass, or that
		// passed on a waiver replaced since. A rerun after any other green one
		// runs everything again, and so does one whose suites were told to
		// leave out a test that is no longer waived.
		if !opts.Fresh && (!prev.Success || prev.checkWaivers(record.Waivers) != nil) && coversWaived(record.Waivers, prev.Waivers) &&
			!strings.HasPrefix(prev.ID, "pending-") && prev.Executor == record.Executor && currentSnapshot(ctx, p, prev.Snapshot, record.Snapshot) {
			run.previous = prev
		}
	}
	place := func(id string) int {
		return slices.IndexFunc(policy.Suites, func(s Suite) bool { return s.ID == id })
	}
	for _, suite := range policy.Suites {
		if slices.ContainsFunc(record.Suites, func(s SuiteResult) bool { return s.ID == suite.ID }) {
			continue // it ran with an earlier suite
		}
		record.Suites = append(record.Suites, run.runGroup(ctx, policy.groupOf(suite.ID))...)
		slices.SortFunc(record.Suites, func(a, b SuiteResult) int { return place(a.ID) - place(b.ID) })
		if err = ctx.Err(); err != nil {
			record.Incomplete = record.noFailure()
			return record, err
		}
	}
	after, err := ExecutionFingerprint(ctx, p, c)
	if err != nil {
		record.Incomplete = ctx.Err() != nil && record.noFailure()
		return record, err
	}
	if after != record.Snapshot {
		return record, fmt.Errorf("inputs changed during test execution; no successful evidence recorded")
	}
	_, record.Committed = CommittedRevision(ctx, p, c)
	record.Finished = time.Now().UTC()
	if err = freshOutcome(c, record); err != nil {
		record.Incomplete = len(record.unfinishedSuites()) > 0 && record.noFailure() && unexecutedTests(record, record.askedTests()) == ""
		return record, err
	}
	if err = ctx.Err(); err != nil {
		record.Incomplete = true
		return record, err
	}
	record.Success = true
	return record, nil
}
