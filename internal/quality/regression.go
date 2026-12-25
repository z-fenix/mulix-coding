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
	batchStage           = "batch"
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

// RegressionResult is one run of the regression command, of every suite in a
// project without one, or of a single suite (ADR 0017), on the target branch on
// this machine. It keeps only the failing tests.
type RegressionResult struct {
	Repository string      `yaml:"repository"`
	Commit     string      `yaml:"commit"`
	Definition string      `yaml:"definition_sha256"`
	Change     string      `yaml:"change"`
	Started    time.Time   `yaml:"started_at"`
	Finished   time.Time   `yaml:"finished_at"`
	Output     string      `yaml:"output"`
	Suite      SuiteResult `yaml:"suite"`
	// Suites are the results of every suite; Suite then holds only their sum.
	Suites []SuiteResult `yaml:"suites,omitempty"`
}

// Passed reports whether every test ran and passed.
func (r RegressionResult) Passed() bool { return r.PassedWith(nil) }

// PassedWith reports whether waived tests are all that failed.
func (r RegressionResult) PassedWith(waivers []BaselineWaiver) bool {
	return !slices.ContainsFunc(r.parts(), func(s SuiteResult) bool { return !s.passedWith(r.waiversOf(s, waivers)) })
}

// Failures lists the failing tests the waivers do not cover.
func (r RegressionResult) Failures(waivers []BaselineWaiver) []string {
	var out []string
	for _, s := range r.parts() {
		for _, test := range s.unwaived(r.waiversOf(s, waivers)) {
			out = append(out, r.name(s, test))
		}
	}
	return out
}

// Broken names why the result may not hold every failure, or returns "".
func (r RegressionResult) Broken() string {
	for _, s := range r.parts() {
		why := s.broken()
		if s.Failed == 0 && s.ExitCode == 0 {
			why = s.Error
		}
		if why != "" {
			return r.about(s, why)
		}
	}
	return ""
}

func (r RegressionResult) String() string {
	s := r.Suite
	name := "suite " + s.ID
	exit := fmt.Sprintf("exit %d; ", s.ExitCode)
	if len(r.Suites) > 0 {
		name, exit = "every suite", ""
	} else if s.ID == RegressionSuiteID {
		name = "regression command"
	}
	line := fmt.Sprintf("%s on %s, finished %s: %spassed %d, failed %d, skipped %d", name, r.Commit, r.Finished.Format(time.RFC3339), exit, s.Passed, s.Failed, s.Skipped)
	if why := r.Unfinished(); why != "" {
		line += "; did not finish: " + why
	} else if why := r.Broken(); why != "" {
		line += "; broke: " + why
	} else if names := r.Failures(nil); len(names) > 0 {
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

// loadRegression reads this machine's result of the command definition names
// on commit.
func loadRegression(repository, commit, definition string) (RegressionResult, bool) {
	var r RegressionResult
	dir, err := RegressionDir()
	if err != nil {
		return r, false
	}
	data, err := os.ReadFile(regressionPath(dir, repository, commit, definition))
	ok := err == nil && decodeStrict(data, &r) == nil && r.Repository == repository && r.Commit == commit && r.Definition == definition
	return r, ok
}

// LocalRegressions lists this machine's full backstops that cover merged, the
// change's merge result: those on a commit that contains it. The newest comes
// first.
func LocalRegressions(ctx context.Context, p Project, policy Policy, merged string) ([]RegressionResult, error) {
	definitions := []string{everySuite(""), everySuite(p.Change)}
	if reg := policy.Regression; reg != nil {
		if len(reg.Command) == 0 {
			return nil, nil
		}
		definitions = []string{reg.definition()}
	}
	var out []RegressionResult
	for _, definition := range definitions {
		results, err := localResults(ctx, p.Root, definition, merged)
		if err != nil {
			return nil, err
		}
		out = append(out, results...)
	}
	slices.SortFunc(out, newestFirst)
	return out, nil
}

func newestFirst(a, b RegressionResult) int { return b.Finished.Compare(a.Finished) }

// localResults lists this machine's results of the command definition names
// on commits that contain merged, the newest first.
func localResults(ctx context.Context, root, definition, merged string) ([]RegressionResult, error) {
	repository, err := gitread.Repository(ctx, root)
	if err != nil {
		return nil, err
	}
	dir, err := RegressionDir()
	if err != nil {
		return nil, err
	}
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
	slices.SortFunc(out, newestFirst)
	return out, nil
}

// RunRegression runs the full backstop in checkout, a clean worktree of the
// repository at merged or a later commit of the target branch, and keeps the
// result on this machine for every change merged into that commit: the policy's
// regression command (ADR 0015) or, when the policy declares none, every suite
// (ADR 0018). The caller prepares the checkout and holds the verification lock.
func RunRegression(ctx context.Context, p Project, policy Policy, checkout, merged, scratch string, log io.Writer) (RegressionResult, error) {
	var result RegressionResult
	reg := policy.Regression
	if reg != nil && len(reg.Command) == 0 {
		return result, fmt.Errorf("%s declares no regression command, so this machine cannot run the full backstop; wait for the regression workflow instead", PolicyPath)
	}
	target, err := openTarget(ctx, p, policy, checkout, merged)
	if err != nil {
		return result, err
	}
	if reg == nil {
		return target.runEverySuite(ctx, scratch, log)
	}
	// The change's own preflight: a database that is down would fail every
	// test (ADR 0013).
	if err := RunPreflight(ctx, p, policy, log); err != nil {
		return result, err
	}
	fmt.Fprintf(log, "full backstop: running the regression command on %s\n", target.commit)
	return target.run(ctx, reg.suite(), regressionStage, scratch)
}

// regressionCommit requires head to contain merged and to be a commit of the
// target branch, as this clone knows it: mulix never fetches.
func regressionCommit(ctx context.Context, root, base, merged, head string) error {
	tip, err := gitread.Commit(ctx, root, base)
	if err != nil {
		return fmt.Errorf("target branch %q is not a commit in this repository; fetch it: %w", base, err)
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

// backstopSuites are the suites of the local full backstop whose failures a
// human may waive: the regression command or, without one, every suite but
// Karate, whose scenarios are the change's own.
func backstopSuites(policy Policy) []Suite {
	if reg := policy.Regression; reg != nil {
		if len(reg.Command) == 0 {
			return nil
		}
		return []Suite{reg.suite()}
	}
	return slices.DeleteFunc(slices.Clone(policy.Suites), func(s Suite) bool { return s.Format == KarateFormat })
}

// backstopSuite finds the one named id.
func backstopSuite(policy Policy, id string) (Suite, bool) {
	suites := backstopSuites(policy)
	i := slices.IndexFunc(suites, func(s Suite) bool { return s.ID == id })
	if i < 0 {
		return Suite{}, false
	}
	return suites[i], true
}

// regressionUnwaivable names why a failing test of the full backstop can
// never be waived, or returns "". The regression command names tests its own
// way, so a test of the change's with the same identity in any suite counts.
func regressionUnwaivable(mapping []AcceptanceEntry, suite, test string) string {
	for _, e := range mapping {
		if e.Test == test && (suite == RegressionSuiteID || e.Suite == suite) {
			return fmt.Sprintf("the change maps `%s` `%s` to %s", e.Suite, e.Test, e.Criterion)
		}
	}
	return ""
}

// RegressionWaiversInForce are the waivers of the full backstop's failures
// that still hold: made under the suite's current definition, for tests that
// are not the change's own.
func RegressionWaiversInForce(policy Policy, mapping []AcceptanceEntry, waivers []BaselineWaiver) []BaselineWaiver {
	return slices.DeleteFunc(slices.Clone(waivers), func(w BaselineWaiver) bool {
		s, ok := backstopSuite(policy, w.Baseline.Suite)
		return !ok || w.Baseline.Definition != suiteDigest(s) || regressionUnwaivable(mapping, w.Baseline.Suite, w.Baseline.Test) != ""
	})
}

// RegressionWaiverRefusal names why a human cannot waive the full backstop's
// failure a baseline run observed, or returns "" when that is theirs to decide.
func RegressionWaiverRefusal(mapping []AcceptanceEntry, b BaselineResult) string {
	if why := regressionUnwaivable(mapping, b.Suite, b.Test); why != "" {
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
func NewRegressionWaiver(policy Policy, mapping []AcceptanceEntry, results []BaselineResult, test, issue, reason string, base func(commit string) error) (BaselineWaiver, error) {
	suite, name, ok := strings.Cut(test, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return BaselineWaiver{}, fmt.Errorf("test %q must read suite:identity, as mulix baseline run prints it", test)
	}
	suites := backstopSuites(policy)
	if len(suites) == 0 {
		return BaselineWaiver{}, fmt.Errorf("%s declares no regression command, so no local full backstop has failures to waive", PolicyPath)
	}
	definition, ok := backstopSuite(policy, suite)
	if !ok {
		return BaselineWaiver{}, fmt.Errorf("in archive only the full backstop's failures can be waived, as %s:identity; a final run's failure goes back through verify-fail", suites[0].ID)
	}
	if reason = oneLine(reason); !concrete(reason) {
		return BaselineWaiver{}, fmt.Errorf("a waiver needs --reason: why this failure is not the change's")
	}
	if why := regressionUnwaivable(mapping, suite, name); why != "" {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` cannot be waived: %s", suite, name, why)
	}
	i := slices.IndexFunc(results, func(b BaselineResult) bool { return b.Suite == suite && b.Test == name })
	if i < 0 {
		return BaselineWaiver{}, fmt.Errorf("`%s` `%s` has no baseline record; run mulix baseline run --checkout DIR first", suite, name)
	}
	baseline := results[i]
	if baseline.Definition != suiteDigest(definition) {
		return BaselineWaiver{}, fmt.Errorf("the suite's definition changed since the baseline record of `%s`; run mulix regression run and mulix baseline run again", name)
	}
	if err := base(baseline.Commit); err != nil {
		return BaselineWaiver{}, fmt.Errorf("the baseline record of `%s` `%s` no longer fits: %w", suite, name, err)
	}
	if why := RegressionWaiverRefusal(mapping, baseline); why != "" {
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
	if why := result.Unfinished(); why != "" {
		return run, fmt.Errorf("the full backstop on %s did not finish: %s; run mulix regression run again", result.Commit, why)
	}
	failing := map[string][]TestRef{}
	for _, part := range result.parts() {
		names := part.unwaived(nil)
		if len(names) == 0 && part.passed() {
			continue
		}
		definition := result.Definition
		if len(result.Suites) > 0 {
			definition = part.Definition
		}
		s, ok := backstopSuite(policy, part.ID)
		if !ok {
			why := "the change's quality policy has no such suite"
			if known, _ := policy.suite(part.ID); known.Format == KarateFormat {
				why = "Karate scenarios belong to the change"
			}
			run.Skipped = append(run.Skipped, fmt.Sprintf("suite %s: %s", part.ID, why))
			continue
		}
		if why := part.broken(); why != "" {
			run.Skipped = append(run.Skipped, result.about(part, why))
			continue
		}
		if suiteDigest(s) != definition {
			return run, fmt.Errorf("the definition of suite %s changed since the full backstop on %s; run mulix regression run again", part.ID, result.Commit)
		}
		for _, name := range names {
			failing[part.ID] = append(failing[part.ID], TestRef{Suite: part.ID, Test: name})
		}
	}
	if len(failing) == 0 {
		err := fmt.Errorf("the full backstop on %s has no failing test that could be waived", result.Commit)
		if len(run.Skipped) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.Join(run.Skipped, "; "))
		}
		return run, err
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
	for _, suite := range backstopSuites(policy) {
		tests := failing[suite.ID]
		if len(tests) == 0 {
			continue
		}
		results, unusable, err := repeatTests(ctx, Project{Root: dir, Change: p.Change}, suite, tests, head, repeat, scratch, id, log)
		if err != nil {
			return run, err
		}
		if unusable != "" {
			run.Unusable = append(run.Unusable, unusable)
		}
		run.Results = append(run.Results, results...)
	}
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
	// RegressionSuites is every suite of the policy, in a project that
	// declares no regression, and RegressionFinalRun the final run itself,
	// which saw exactly what merged (ADR 0018).
	RegressionSuites   = "suites"
	RegressionFinalRun = "final-run"
	// RegressionBatch is the merge queue's run of every suite on a commit
	// that holds the change (ADR 0020).
	RegressionBatch = "batch"
)

// RegressionEvidence is the full backstop archive accepted for a change,
// copied into its state.
type RegressionEvidence struct {
	Source string `yaml:"source"`
	Commit string `yaml:"commit"`
	// Workflow, Run and URL name a workflow run; Run alone a final run.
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
	// Suites are the suites that passed there without a waiver, which pays
	// for them if the change owes them.
	Suites []string `yaml:"suites,omitempty"`
	// Place is where a batch ran, when not on this machine.
	Place string `yaml:"place,omitempty"`
	// At is when the run finished, or when archive saw the workflow's.
	At time.Time `yaml:"at"`
}

// LocalEvidence is what archive keeps of a local full backstop that passed
// on waivers.
func LocalEvidence(r RegressionResult, waivers []BaselineWaiver) RegressionEvidence {
	e := RegressionEvidence{Source: RegressionCommand, Commit: r.Commit, Definition: r.Definition, Passed: r.Suite.Passed, Failed: r.Suite.Failed, Skipped: r.Suite.Skipped, At: r.Finished}
	for _, s := range r.parts() {
		if len(r.Suites) > 0 {
			e.Source = RegressionSuites
			if s.passed() {
				e.Suites = append(e.Suites, s.ID)
			}
		}
		failing := s.unwaived(nil)
		for _, w := range r.waiversOf(s, waivers) {
			if slices.Contains(failing, w.Baseline.Test) {
				w.IssueOpenAt = time.Time{}
				e.Waivers = append(e.Waivers, w)
			}
		}
	}
	return e
}

// FinalRunEvidence is what archive keeps when the final run stands for the
// full backstop: FinalRunGap found none on merged.
func FinalRunEvidence(run RunRecord, merged string) RegressionEvidence {
	return RegressionEvidence{Source: RegressionFinalRun, Commit: merged, Run: run.ID, At: run.Finished}
}

func (e RegressionEvidence) String() string {
	if e.Source == RegressionWorkflow {
		return fmt.Sprintf("workflow %s run %s passed on %s (%s)", e.Workflow, e.Run, e.Commit, e.URL)
	}
	if e.Source == RegressionFinalRun {
		return fmt.Sprintf("not needed: final run %s ran every suite whole on exactly what merged as %s", e.Run, e.Commit)
	}
	name := "regression command"
	if e.Source == RegressionSuites {
		name = "every suite"
	} else if e.Source == RegressionBatch {
		name = "the merge queue's batch"
	}
	line := fmt.Sprintf("%s on %s: passed %d, failed %d, skipped %d", name, e.Commit, e.Passed, e.Failed, e.Skipped)
	if e.Place != "" {
		line += "; at place " + e.Place
	}
	if len(e.Waivers) > 0 {
		line += fmt.Sprintf("; %d failure(s) waived, not every test passed", len(e.Waivers))
	}
	return line
}
