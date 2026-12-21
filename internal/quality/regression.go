package quality

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// The full backstop (全量兜底, ADR 0015): a project whose final run need not
// run every test must show, before a change archives, that every test passed
// on the change's merge result or a later commit of the target branch. A
// GitHub workflow or a local command shows it; either one is enough.

// RegressionSuiteID names the regression command's results, as a suite's ID
// names a suite's.
const RegressionSuiteID = "regression"

// RegressionDirEnv overrides where this machine keeps local full backstops.
// Otherwise the user cache directory holds them.
const RegressionDirEnv = "MULIX_REGRESSION_DIR"

// DefaultRegressionTimeout bounds a regression command that declares no
// timeout.
const DefaultRegressionTimeout = 3600

const (
	maxRegressionTimeout = 14400
	regressionStage      = "regression"
)

// Regression declares the project's full backstop: a GitHub Actions workflow
// whose runs on the target branch run every test, a local command that does,
// or both.
type Regression struct {
	// Workflow is the workflow's file name in .github/workflows, e.g. ci.yml.
	Workflow string `yaml:"workflow,omitempty" json:"workflow,omitempty"`
	// Command runs every test and prints JSON test results, like a json
	// suite, in a worktree of the target branch.
	Command        []string `yaml:"command,omitempty" json:"command,omitempty"`
	CWD            string   `yaml:"cwd,omitempty" json:"cwd,omitempty"`
	TimeoutSeconds int      `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
}

var workflowFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.ya?ml$`)

func (r *Regression) validate(root, base string) error {
	if r.Workflow == "" && len(r.Command) == 0 {
		return fmt.Errorf("quality policy regression needs workflow, command or both")
	}
	if r.Workflow != "" && !workflowFile.MatchString(r.Workflow) {
		return fmt.Errorf("quality policy regression workflow %q must be a file name in .github/workflows, e.g. ci.yml", r.Workflow)
	}
	if len(r.Command) == 0 {
		if r.CWD != "" || r.TimeoutSeconds != 0 {
			return fmt.Errorf("quality policy regression declares cwd or timeout_seconds without a command")
		}
		return nil
	}
	if strings.TrimSpace(r.Command[0]) == "" {
		return fmt.Errorf("quality policy regression command needs an argv")
	}
	if base == "" {
		return fmt.Errorf("quality policy regression command needs base: the target branch its checkout must be on, e.g. origin/main")
	}
	if r.CWD == "" {
		r.CWD = "."
	}
	if _, err := SafeDir(root, r.CWD); err != nil {
		return fmt.Errorf("quality policy regression: %w", err)
	}
	if r.TimeoutSeconds < 0 || r.TimeoutSeconds > maxRegressionTimeout {
		return fmt.Errorf("quality policy regression timeout must be 1..%d seconds (0 uses %d)", maxRegressionTimeout, DefaultRegressionTimeout)
	}
	if r.TimeoutSeconds == 0 {
		r.TimeoutSeconds = DefaultRegressionTimeout
	}
	return nil
}

// suite is the command as the runner runs it.
func (r Regression) suite() Suite {
	return Suite{ID: RegressionSuiteID, Command: slices.Clone(r.Command), CWD: r.CWD, Format: "json", TimeoutSeconds: r.TimeoutSeconds, regression: true}
}

// definition is the command's digest: a result of another command is not
// this project's full backstop.
func (r Regression) definition() string { return suiteDigest(r.suite()) }

// RegressionResult is one run of the regression command on this machine. It
// keeps only the failing tests.
type RegressionResult struct {
	Repository string      `yaml:"repository"`
	Commit     string      `yaml:"commit"`
	Definition string      `yaml:"definition_sha256"`
	Change     string      `yaml:"change"`
	Started    time.Time   `yaml:"started_at"`
	Finished   time.Time   `yaml:"finished_at"`
	Output     string      `yaml:"output"`
	Suite      SuiteResult `yaml:"suite"`
}

// Passed reports whether every test ran and passed.
func (r RegressionResult) Passed() bool { return r.Suite.passed() }

// PassedWith reports whether waived tests are all that failed.
func (r RegressionResult) PassedWith(waivers []BaselineWaiver) bool {
	return r.Suite.passedWith(waivers)
}

// Failures lists the failing tests the waivers do not cover.
func (r RegressionResult) Failures(waivers []BaselineWaiver) []string {
	return r.Suite.unwaived(waivers)
}

// Broken names why the result may not hold every failure, or returns "".
func (r RegressionResult) Broken() string {
	if r.Suite.Failed == 0 && r.Suite.ExitCode == 0 {
		return r.Suite.Error
	}
	return r.Suite.broken()
}

func (r RegressionResult) String() string {
	s := r.Suite
	line := fmt.Sprintf("regression command on %s, finished %s: exit %d; passed %d, failed %d, skipped %d", r.Commit, r.Finished.Format(time.RFC3339), s.ExitCode, s.Passed, s.Failed, s.Skipped)
	if why := r.Broken(); why != "" {
		line += "; broke: " + oneLine(why)
	} else if names := s.unwaived(nil); len(names) > 0 {
		line += "; failed: " + listFiles(names)
	}
	return line
}

// RegressionDir is the directory of this machine's local full backstops.
func RegressionDir() (string, error) {
	if dir := os.Getenv(RegressionDirEnv); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("%s must be an absolute path, got %q", RegressionDirEnv, dir)
		}
		return dir, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no user cache directory for full backstops (set %s): %w", RegressionDirEnv, err)
	}
	return filepath.Join(cache, "mulix", "regression"), nil
}

// regressionPath keeps one result per repository, commit and command.
func regressionPath(dir, repository, commit, definition string) string {
	return filepath.Join(dir, Digest([]byte(repository))[:16], commit+"-"+definition[:16]+".yaml")
}

func saveRegression(r RegressionResult) error {
	dir, err := RegressionDir()
	if err != nil {
		return err
	}
	path := regressionPath(dir, r.Repository, r.Commit, r.Definition)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := yaml.Marshal(r)
	if err != nil {
		return err
	}
	return fileutil.WriteFile(path, data, 0600)
}

// LocalRegressions lists the results of the policy's regression command on
// this machine that cover merged, the change's merge result: those on a
// commit that contains it. The newest comes first.
func LocalRegressions(ctx context.Context, root string, policy Policy, merged string) ([]RegressionResult, error) {
	reg := policy.Regression
	if reg == nil || len(reg.Command) == 0 {
		return nil, nil
	}
	repository, err := gitread.Repository(ctx, root)
	if err != nil {
		return nil, err
	}
	dir, err := RegressionDir()
	if err != nil {
		return nil, err
	}
	definition := reg.definition()
	folder := filepath.Dir(regressionPath(dir, repository, merged, definition))
	entries, err := os.ReadDir(folder)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []RegressionResult
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), "-"+definition[:16]+".yaml") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		var r RegressionResult
		// Another mulix may write a result this one cannot read: it is not
		// evidence for this one.
		if err != nil || decodeStrict(data, &r) != nil || r.Repository != repository || r.Definition != definition || !gitread.IsOID(r.Commit) {
			continue
		}
		if covers, err := gitread.IsAncestor(ctx, root, merged, r.Commit); err == nil && covers {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b RegressionResult) int { return b.Finished.Compare(a.Finished) })
	return out, nil
}

// RunRegression runs the policy's regression command in checkout, a clean
// worktree of the repository at merged or a later commit of the policy's
// base, and keeps the result on this machine for every change merged into
// that commit (ADR 0015). The caller prepares the checkout and holds the
// verification lock.
func RunRegression(ctx context.Context, p Project, policy Policy, checkout, merged, scratch string, log io.Writer) (RegressionResult, error) {
	var result RegressionResult
	reg := policy.Regression
	if reg == nil || len(reg.Command) == 0 {
		return result, fmt.Errorf("%s declares no regression command, so this machine cannot run the full backstop; wait for the regression workflow instead", PolicyPath)
	}
	repository, err := gitread.Repository(ctx, p.Root)
	if err != nil {
		return result, err
	}
	onTarget := func(head string) error { return regressionCommit(ctx, p.Root, policy.Base, merged, head) }
	hint := fmt.Sprintf("git worktree add --detach DIR %s", policy.Base)
	dir, head, err := worktreeAt(ctx, p.Root, checkout, hint, onTarget)
	if err != nil {
		return result, err
	}
	// The change's own preflight: a database that is down would fail every
	// test (ADR 0013).
	if err := RunPreflight(ctx, p, policy, log); err != nil {
		return result, err
	}
	id, err := newRunID()
	if err != nil {
		return result, err
	}
	result = RegressionResult{Repository: repository, Commit: head, Definition: reg.definition(), Change: p.Change, Started: time.Now().UTC(), Output: filepath.Join(scratch, id)}
	fmt.Fprintf(log, "full backstop: running the regression command on %s\n", head)
	result.Suite = executeSuite(ctx, Project{Root: dir, Change: p.Change}, Contract{}, reg.suite(), 0, regressionStage, scratch, id, Snapshot{})
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result.Finished = time.Now().UTC()
	if _, after, err := worktreeAt(ctx, p.Root, checkout, hint, onTarget); err != nil || after != head {
		if err == nil {
			err = fmt.Errorf("its HEAD moved to %s", after)
		}
		return result, fmt.Errorf("check the checkout after the full backstop: %w; nothing was recorded", err)
	}
	result.Suite.Tests = slices.DeleteFunc(result.Suite.Tests, func(t TestResult) bool { return t.Status != "fail" })
	return result, saveRegression(result)
}

// regressionCommit requires head to contain merged and to be a commit of the
// target branch, as this clone knows it: mulix never fetches.
func regressionCommit(ctx context.Context, root, base, merged, head string) error {
	tip, err := gitread.Commit(ctx, root, base)
	if err != nil {
		return fmt.Errorf("quality policy base %q is not a commit in this repository; fetch it: %w", base, err)
	}
	if covers, err := gitread.IsAncestor(ctx, root, merged, head); err != nil || !covers {
		return fmt.Errorf("its HEAD %s does not contain the change's merge result %s; check out %s after the merge: git -C DIR switch --detach %s", head, merged, base, tip)
	}
	if on, err := gitread.IsAncestor(ctx, root, head, tip); err != nil || !on {
		return fmt.Errorf("its HEAD %s is not a commit of %s (%s); fetch it and check out one: git -C DIR switch --detach %s", head, base, tip, tip)
	}
	return nil
}

// CheckRegressionBase requires commit to be one the target branch had before
// the change merged: on the first-parent history of merged and before it,
// without the change's candidate, and no later than before, the target's
// commit before the merge, when known. Only the human can tell which commit
// of a rebase merge came first.
func CheckRegressionBase(ctx context.Context, root, commit, merged, candidate, before string) error {
	on, err := gitread.FirstParentAncestor(ctx, root, commit, merged)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("%s is not a commit the target branch had before merge result %s; use its first parent, or the commit before the change's first one", commit, merged)
	}
	if has, err := gitread.IsAncestor(ctx, root, candidate, commit); err != nil || has {
		return fmt.Errorf("%s contains the change's candidate %s; use the target branch's commit before the merge", commit, candidate)
	}
	if before != "" {
		if earlier, err := gitread.IsAncestor(ctx, root, commit, before); err != nil || !earlier {
			return fmt.Errorf("%s comes after %s, the target branch's commit before the merge; use that one", commit, before)
		}
	}
	return nil
}

// RegressionBaseHint is the commit a baseline run of the full backstop's
// failures usually takes: the target's commit before the merge.
func RegressionBaseHint(ctx context.Context, root, merged, before string) string {
	if before != "" {
		return before
	}
	parent, err := gitread.Commit(ctx, root, merged+"^1")
	if err != nil {
		return merged + "^1"
	}
	return parent
}

// regressionUnwaivable names why a failing test of the full backstop can
// never be waived, or returns "". The command names tests its own way, so a
// test of the change's with the same identity in any suite counts.
func regressionUnwaivable(c Contract, records []RunRecord, mapping []AcceptanceEntry, test string) string {
	for _, e := range mapping {
		if e.Test == test {
			return fmt.Sprintf("the change maps `%s` `%s` to %s", e.Suite, e.Test, e.Criterion)
		}
	}
	if c.native == nil {
		for _, tc := range c.SelectedCases(0) {
			if tc.Test == test {
				return "the plan maps it to " + tc.Criterion
			}
		}
	}
	for _, r := range records {
		if i := slices.IndexFunc(r.Tests, func(t TestRef) bool { return t.Test == test }); r.Task != 0 && i >= 0 {
			return fmt.Sprintf("Task %d registered `%s` `%s`", r.Task, r.Tests[i].Suite, test)
		}
	}
	return ""
}

// RegressionWaiversInForce are the waivers of the full backstop's failures
// that still hold: made under the current regression command, for tests that
// are not the change's own.
func RegressionWaiversInForce(c Contract, policy Policy, records []RunRecord, mapping []AcceptanceEntry, waivers []BaselineWaiver) []BaselineWaiver {
	reg := policy.Regression
	if reg == nil || len(reg.Command) == 0 {
		return nil
	}
	definition := reg.definition()
	return slices.DeleteFunc(slices.Clone(waivers), func(w BaselineWaiver) bool {
		return w.Baseline.Definition != definition || regressionUnwaivable(c, records, mapping, w.Baseline.Test) != ""
	})
}

// RegressionWaiverRefusal names why a human cannot waive the full backstop's
// failure a baseline run observed, or returns "" when that is theirs to decide.
func RegressionWaiverRefusal(c Contract, records []RunRecord, mapping []AcceptanceEntry, b BaselineResult) string {
	if why := regressionUnwaivable(c, records, mapping, b.Test); why != "" {
		return why
	}
	if b.Failed == 0 {
		return "it " + b.String()
	}
	return ""
}

// NewRegressionWaiver checks a human's decision to let one test fail in the
// full backstop: a run on a commit the target branch had before the change
// merged, which base checks, must show the failure, and the change must not
// own the test.
func NewRegressionWaiver(c Contract, policy Policy, records []RunRecord, mapping []AcceptanceEntry, results []BaselineResult, test, issue, reason string, base func(commit string) error) (BaselineWaiver, error) {
	suite, name, ok := strings.Cut(test, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return BaselineWaiver{}, fmt.Errorf("test %q must read %s:identity, as mulix baseline run prints it", test, RegressionSuiteID)
	}
	if suite != RegressionSuiteID {
		return BaselineWaiver{}, fmt.Errorf("in archive only the full backstop's failures can be waived, as %s:identity; a final run's failure goes back through verify-fail", RegressionSuiteID)
	}
	reg := policy.Regression
	if reg == nil || len(reg.Command) == 0 {
		return BaselineWaiver{}, fmt.Errorf("%s declares no regression command, so no local full backstop has failures to waive", PolicyPath)
	}
	if reason = oneLine(reason); !concrete(reason) {
		return BaselineWaiver{}, fmt.Errorf("a waiver needs --reason: why this failure is not the change's")
	}
	if why := regressionUnwaivable(c, records, mapping, name); why != "" {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` cannot be waived: %s", suite, name, why)
	}
	i := slices.IndexFunc(results, func(b BaselineResult) bool { return b.Suite == suite && b.Test == name })
	if i < 0 {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` has no baseline record; run mulix baseline run --checkout DIR first", suite, name)
	}
	baseline := results[i]
	if baseline.Definition != reg.definition() {
		return BaselineWaiver{}, fmt.Errorf("the regression command changed since the baseline record of `%s`; run mulix regression run and mulix baseline run again", name)
	}
	if err := base(baseline.Commit); err != nil {
		return BaselineWaiver{}, fmt.Errorf("the baseline record of `%s` `%s` no longer fits: %w", suite, name, err)
	}
	if why := RegressionWaiverRefusal(c, records, mapping, baseline); why != "" {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` cannot be waived: %s", suite, name, why)
	}
	return BaselineWaiver{Baseline: baseline, Issue: issue, Reason: reason, At: time.Now().UTC()}, nil
}

// RunRegressionBaseline repeats the failing tests of result, a local full
// backstop, on a commit the target branch had before the change merged, which
// base checks. The caller prepares checkout and holds the verification lock.
func RunRegressionBaseline(ctx context.Context, p Project, policy Policy, result RegressionResult, checkout string, repeat int, scratch string, log io.Writer, base func(commit string) error) (BaselineRun, error) {
	var run BaselineRun
	if repeat < 1 || repeat > MaxBaselineRepeat {
		return run, fmt.Errorf("--repeat must be 1..%d", MaxBaselineRepeat)
	}
	reg := policy.Regression
	if reg == nil || len(reg.Command) == 0 || result.Definition != reg.definition() {
		return run, fmt.Errorf("the regression command changed since the full backstop on %s; run mulix regression run again", result.Commit)
	}
	if why := result.Broken(); why != "" {
		return run, fmt.Errorf("the full backstop on %s broke, so no waiver covers it: %s", result.Commit, oneLine(why))
	}
	var tests []TestRef
	for _, name := range result.Failures(nil) {
		tests = append(tests, TestRef{Suite: RegressionSuiteID, Test: name})
	}
	if len(tests) == 0 {
		return run, fmt.Errorf("the full backstop on %s has no failing test", result.Commit)
	}
	hint := "git worktree add --detach DIR <the target branch's commit before the merge>"
	dir, head, err := worktreeAt(ctx, p.Root, checkout, hint, base)
	if err != nil {
		return run, err
	}
	run.Commit = head
	if err := RunPreflight(ctx, p, policy, log); err != nil {
		return run, err
	}
	id, err := newRunID()
	if err != nil {
		return run, err
	}
	run.Output = filepath.Join(scratch, id)
	results, unusable, err := repeatTests(ctx, Project{Root: dir, Change: p.Change}, Contract{}, reg.suite(), tests, head, repeat, scratch, id, log)
	if err != nil {
		return run, err
	}
	if unusable != "" {
		run.Unusable = append(run.Unusable, unusable)
	}
	run.Results = results
	if _, after, err := worktreeAt(ctx, p.Root, checkout, hint, base); err != nil || after != head {
		if err == nil {
			err = fmt.Errorf("its HEAD moved to %s", after)
		}
		return run, fmt.Errorf("check the checkout after the baseline run: %w; nothing was recorded", err)
	}
	return run, nil
}

// Regression sources.
const (
	RegressionWorkflow = "workflow"
	RegressionCommand  = "command"
)

// RegressionEvidence is the full backstop archive accepted for a change,
// copied into its state.
type RegressionEvidence struct {
	Source string `yaml:"source"`
	Commit string `yaml:"commit"`
	// Workflow, Run and URL name a workflow run.
	Workflow string `yaml:"workflow,omitempty"`
	Run      string `yaml:"run,omitempty"`
	URL      string `yaml:"url,omitempty"`
	// A local result keeps its command's digest, counts and the waivers it
	// passed on.
	Definition string           `yaml:"definition_sha256,omitempty"`
	Passed     int              `yaml:"passed,omitempty"`
	Failed     int              `yaml:"failed,omitempty"`
	Skipped    int              `yaml:"skipped,omitempty"`
	Waivers    []BaselineWaiver `yaml:"waivers,omitempty"`
	// At is when the run finished, or when archive saw the workflow's.
	At time.Time `yaml:"at"`
}

// LocalEvidence is what archive keeps of a local full backstop that passed
// on waivers.
func LocalEvidence(r RegressionResult, waivers []BaselineWaiver) RegressionEvidence {
	e := RegressionEvidence{Source: RegressionCommand, Commit: r.Commit, Definition: r.Definition, Passed: r.Suite.Passed, Failed: r.Suite.Failed, Skipped: r.Suite.Skipped, At: r.Finished}
	failing := r.Suite.unwaived(nil)
	for _, w := range waivers {
		if slices.Contains(failing, w.Baseline.Test) {
			w.IssueOpenAt = time.Time{}
			e.Waivers = append(e.Waivers, w)
		}
	}
	return e
}

func (e RegressionEvidence) String() string {
	if e.Source == RegressionWorkflow {
		return fmt.Sprintf("workflow %s run %s passed on %s (%s)", e.Workflow, e.Run, e.Commit, e.URL)
	}
	line := fmt.Sprintf("regression command on %s: passed %d, failed %d, skipped %d", e.Commit, e.Passed, e.Failed, e.Skipped)
	if len(e.Waivers) > 0 {
		line += fmt.Sprintf("; %d failure(s) waived, not every test passed", len(e.Waivers))
	}
	return line
}
