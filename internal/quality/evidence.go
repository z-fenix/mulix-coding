package quality

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/layout"
)

// Latest deliberately returns a later failed attempt instead of falling back
// to an older pass. Retrying a broken suite must invalidate its old green.
func Latest(records []RunRecord, task int, stage string) (RunRecord, bool) {
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Task == task && records[i].Stage == stage {
			return records[i], true
		}
	}
	return RunRecord{}, false
}
func validReceipt(p Project, c Contract, r RunRecord) error {
	return validateReceiptInputs(p, c, r, false, true)
}

// validateReceiptInputs checks a receipt against the current contract. The
// final run binds the whole contract. A native task receipt binds the spec
// and task documents, and, when suitesCurrent, the suites it ran (ADR 0012).
// A retained receipt attests to its approved inputs instead of the documents.
func validateReceiptInputs(p Project, c Contract, r RunRecord, retained, suitesCurrent bool) error {
	if !r.Success || r.Error != "" {
		return fmt.Errorf("run %s is not successful: %s", r.ID, r.Error)
	}
	if err := validateStage(c, r.Task, r.Stage); err != nil {
		return err
	}
	if c.native != nil && !retained {
		if r.Task == 0 && !slices.Equal(r.ArtifactInputs, c.native.inputs) || r.Task != 0 && !slices.Equal(planInputs(r.ArtifactInputs), planInputs(c.native.inputs)) {
			return fmt.Errorf("run %s does not match the current native contract inputs", r.ID)
		}
	}
	if c.native != nil && r.Task != 0 && suitesCurrent {
		if err := receiptSuitesCurrent(p, c, r); err != nil {
			return err
		}
	}
	return outcome(c, r)
}

// ValidateTaskEvidence requires every task's closing receipt. A light change
// takes none (ADR 0016): its final run and review are its evidence.
func ValidateTaskEvidence(p Project, c Contract, records []RunRecord) error {
	if p.Light {
		return nil
	}
	for _, task := range c.Tasks {
		if _, err := taskEvidence(p, c, records, task, false); err != nil {
			return err
		}
	}
	return nil
}

// ValidateTaskReceipt is the read-only task-close check. Historical task
// evidence remains usable by final verification after later tasks advance the
// source, but a receipt cannot close a task against changed current inputs.
func ValidateTaskReceipt(p Project, c Contract, records []RunRecord, n int) (RunRecord, error) {
	task, ok := c.Task(n)
	if !ok {
		return RunRecord{}, fmt.Errorf("unknown task %d", n)
	}
	return taskEvidence(p, c, records, task, true)
}

func taskEvidence(p Project, c Contract, records []RunRecord, task Task, requireCurrent bool) (RunRecord, error) {
	c = receiptContract(c, records, task)
	current, err := ExecutionFingerprint(p, c, task.Number)
	if err != nil {
		return RunRecord{}, err
	}
	return taskEvidenceForSnapshot(p, c, records, task, current, requireCurrent)
}

// receiptContract is the contract a native task's closing receipt ran
// against: its current test inputs are the files of the tests it registered.
func receiptContract(c Contract, records []RunRecord, task Task) Contract {
	if r, ok := Latest(records, task.Number, CompletionStage(records, task)); ok {
		return c.forReceipt(r)
	}
	return c
}

// ErrTaskInputsIncomplete distinguishes unreadable inputs from a missing receipt.
var ErrTaskInputsIncomplete = errors.New("task inputs could not be fingerprinted")

// InspectTaskEvidence reports provenance and whether that same receipt could
// close the task now. It does not run a test or change a gate decision.
func InspectTaskEvidence(p Project, c Contract, records []RunRecord, task Task) (RunRecord, bool, error) {
	c = receiptContract(c, records, task)
	current, err := ExecutionFingerprint(p, c, task.Number)
	if err != nil {
		return RunRecord{}, false, fmt.Errorf("%w: %w", ErrTaskInputsIncomplete, err)
	}
	r, err := taskEvidenceForSnapshot(p, c, records, task, current, false)
	return r, err == nil && r.Snapshot.Source == current.Source && r.Snapshot.Tests == current.Tests, err
}

func taskEvidenceForSnapshot(p Project, c Contract, records []RunRecord, task Task, current Snapshot, requireCurrent bool) (RunRecord, error) {
	stage := CompletionStage(records, task)
	green, ok := Latest(records, task.Number, stage)
	if !ok {
		want := stage
		if task.Kind == "" && c.native != nil {
			want = "green or check"
		}
		return green, fmt.Errorf("task %d lacks runner-generated %s evidence; use mulix test run", task.Number, want)
	}
	retained := equivalentNativeTaskInputs(p, c, green, current)
	if err := validateReceiptInputs(p, c, green, retained, true); err != nil {
		return green, err
	}
	// A native receipt's inputs were checked above, suite by suite.
	if green.Snapshot.Project != current.Project || green.Snapshot.Change != p.Change || (!retained && c.native == nil && green.Snapshot.Contract != current.Contract) || green.Snapshot.Karate != current.Karate {
		return green, fmt.Errorf("task %d evidence belongs to another project/change, contract or test runtime", task.Number)
	}
	if p.AmendedContract != "" && slices.Contains(p.RetainedTasks, task.Number) && green.Snapshot.Tests != current.Tests {
		return green, fmt.Errorf("retained Task %d test inputs changed; run it against the agreed baseline again", task.Number)
	}
	if requireCurrent && (green.Snapshot.Source != current.Source || green.Snapshot.Tests != current.Tests) {
		return green, fmt.Errorf("task %d receipt is stale; run the current task check before closing it", task.Number)
	}
	if stage == "green" {
		red, ok := Latest(records, task.Number, "red")
		if !ok {
			return green, fmt.Errorf("task %d has no actual RED run", task.Number)
		}
		// The RED's suites may have changed since: what it proved, that its
		// tests failed before the implementation, still holds (ADR 0012).
		if err := validateReceiptInputs(p, c, red, retained && equivalentNativeTaskInputs(p, c, red, current), false); err != nil {
			return green, err
		}
		// A sliced GREEN may name more tests than its RED, so its test
		// inputs differ; its RED's own test files are checked instead.
		sliced := slicedReceipt(c, red) && slicedReceipt(c, green)
		if red.ID == green.ID || red.Finished.After(green.Started) || red.Snapshot.Project != green.Snapshot.Project || red.Snapshot.Change != green.Snapshot.Change || !samePlan(c, red, green) || (!sliced && red.Snapshot.Tests != green.Snapshot.Tests) || red.Snapshot.Karate != green.Snapshot.Karate {
			return green, fmt.Errorf("task %d needs RED before GREEN for the same project, contract, tests and runtime", task.Number)
		}
		if red.Snapshot.Source == green.Snapshot.Source {
			return green, fmt.Errorf("task %d has no implementation change between RED and GREEN", task.Number)
		}
		if !sliced {
			if !slices.Equal(red.Tests, green.Tests) {
				return green, fmt.Errorf("task %d ran different tests for RED and GREEN", task.Number)
			}
		} else if missing := missingTests(green.Tests, red.Tests); len(missing) > 0 {
			return green, fmt.Errorf("task %d's GREEN %s does not name every test its RED %s named: %s", task.Number, green.ID, red.ID, testList(missing))
		} else if requireCurrent {
			if err := redTestsUnchanged(p, c, red); err != nil {
				return green, err
			}
		}
	}
	return green, nil
}
func ValidateReview(root, report string) error {
	_, err := ReadReviewedReport(root, report)
	return err
}

// ReadReviewedReport returns the exact bytes that contain the review record.
// The reviewer reference is a local claim, not identity authentication.
func ReadReviewedReport(root, report string) ([]byte, error) {
	data, err := ReadProjectFile(root, report)
	if err != nil {
		return nil, err
	}
	if err := validateReview(data); err != nil {
		return nil, err
	}
	return data, nil
}

func validateReview(data []byte) error {
	_, err := reviewReference(data)
	return err
}

// reviewAxes are the two independent verdicts of a two-axis review: the
// repository's standards and the change's spec.
type reviewAxes struct {
	Standards string `yaml:"standards"`
	Spec      string `yaml:"spec"`
}

// Review results. A blocked review returns the change to build (ADR 0006).
const (
	ReviewApproved = "approved"
	ReviewBlocked  = "blocked"
)

// DeferredFinding is a finding the review records without letting it
// block approval: a judgement call, or a blocking finding the human waived.
type DeferredFinding struct {
	Axis    string `yaml:"axis" json:"axis"`
	Finding string `yaml:"finding" json:"finding"`
	Waiver  string `yaml:"waiver,omitempty" json:"waiver,omitempty"`
}

// ReviewVerdict is the review record written in the verification report.
// The reviewer reference is a local claim, not identity authentication.
type ReviewVerdict struct {
	Reviewer string
	Result   string
	// BlockedAxes names the review's blocked axes, in the order
	// standards, spec.
	BlockedAxes []string
	Blocking    []string
	Deferred    []DeferredFinding
}

var (
	errReviewNotApproved = errors.New("review requires an identified reviewer, approved result and no blocking findings")
	errReviewAxes        = errors.New("review requires approved standards and spec axes")
)

// parseReviewVerdict reads the two-axis review record (ADR 0003): each axis
// approved or blocked, and an approval only with both axes approved.
func parseReviewVerdict(data []byte) (ReviewVerdict, error) {
	var review struct {
		Reviewer string            `yaml:"reviewer"`
		Result   string            `yaml:"result"`
		Axes     *reviewAxes       `yaml:"axes,omitempty"`
		Blocking []string          `yaml:"blocking"`
		Deferred []DeferredFinding `yaml:"deferred,omitempty"`
	}
	if err := Block(data, "mulix-review", &review); err != nil {
		return ReviewVerdict{}, err
	}
	v := ReviewVerdict{Reviewer: strings.TrimSpace(review.Reviewer), Result: review.Result, Blocking: review.Blocking, Deferred: review.Deferred}
	if !concrete(review.Reviewer) {
		return v, errReviewNotApproved
	}
	axis := func(s string) bool { return s == ReviewApproved || s == ReviewBlocked }
	if review.Axes == nil || !axis(review.Axes.Standards) || !axis(review.Axes.Spec) {
		return v, fmt.Errorf("review requires standards and spec axes, each approved or blocked")
	}
	if review.Axes.Standards == ReviewBlocked {
		v.BlockedAxes = append(v.BlockedAxes, "standards")
	}
	if review.Axes.Spec == ReviewBlocked {
		v.BlockedAxes = append(v.BlockedAxes, "spec")
	}
	for _, d := range review.Deferred {
		if (d.Axis != "standards" && d.Axis != "spec") || !concrete(d.Finding) || (d.Waiver != "" && !concrete(d.Waiver)) {
			return v, fmt.Errorf("each deferred finding needs axis standards or spec and a cited finding, and a waiver needs its reason")
		}
	}
	switch review.Result {
	case ReviewApproved:
		if len(review.Blocking) != 0 {
			return v, errReviewNotApproved
		}
		if review.Axes.Standards != ReviewApproved || review.Axes.Spec != ReviewApproved {
			return v, errReviewAxes
		}
	case ReviewBlocked:
		cited := len(review.Blocking) != 0 && !slices.ContainsFunc(review.Blocking, func(f string) bool { return !concrete(f) })
		if !cited || (review.Axes.Standards != ReviewBlocked && review.Axes.Spec != ReviewBlocked) {
			return v, fmt.Errorf("a blocked review needs at least one blocked axis and its cited blocking findings")
		}
	default:
		return v, fmt.Errorf("review result must be approved or blocked, got %q", review.Result)
	}
	return v, nil
}

// reviewReference returns the reviewer of an approved review record.
func reviewReference(data []byte) (string, error) {
	v, err := parseReviewVerdict(data)
	if err != nil {
		return "", err
	}
	if v.Result != ReviewApproved {
		return "", errReviewNotApproved
	}
	return v.Reviewer, nil
}

// VerificationReportPath selects the one report a final run can attest to.
// Legacy changes retain their historical report destination.
func VerificationReportPath(p Project) (string, error) {
	if p.TasksDir == "" {
		return path.Join("docs/changes", p.Change, "report.md"), nil
	}
	want := layout.ChangeRuntimePath(p.Change, layout.RuntimeReportFile)
	if p.ReportPath != want {
		return "", fmt.Errorf("verification report must be %s", want)
	}
	return p.ReportPath, nil
}

func ValidateVerification(p Project, c Contract, records []RunRecord, report string) error {
	expected, err := VerificationReportPath(p)
	if err != nil {
		return err
	}
	if report != expected {
		return fmt.Errorf("verification report must be %s", expected)
	}
	r, ok := Latest(records, 0, "verify")
	if !ok {
		return fmt.Errorf("no runner-generated verification; run mulix verify")
	}
	if err := validReceipt(p, c, r); err != nil {
		return err
	}
	current, err := ExecutionFingerprint(p, c, 0)
	if err != nil {
		return err
	}
	if !currentSnapshot(p, r.Snapshot, current) {
		return fmt.Errorf("verification is stale or belongs to another change/project; run mulix verify again")
	}
	policy, err := executionPolicy(p, c)
	if err != nil {
		return err
	}
	if len(r.Suites) != len(policy.Suites) {
		return fmt.Errorf("verification did not execute every mandatory suite")
	}
	for i, suite := range policy.Suites {
		actual := r.Suites[i]
		if actual.ID != suite.ID || actual.CWD != suite.CWD || actual.Format != suite.Format || !slices.Equal(actual.Command, suite.Command) {
			return fmt.Errorf("verification suite does not match current policy: %s", suite.ID)
		}
		if actual.Owed != nil {
			if !slices.ContainsFunc(OwedInForce(policy, p.Owed), actual.Owed.same) {
				return fmt.Errorf("verification left out suite %s on a decision that no longer holds; run mulix verify again", suite.ID)
			}
			continue
		}
		if err := checkScopeRecorded(suite, actual); err != nil {
			return err
		}
		if suite.Format == KarateFormat {
			scope, err := karateInputs(p, c, suite, 0)
			if err != nil {
				return err
			}
			if !slices.Equal(actual.FeatureFiles, scope.Features) {
				return fmt.Errorf("verification did not execute the complete Karate feature scope")
			}
		}
	}
	if err := r.checkWaivers(waiversInForce(c, policy, records, r.Acceptance, p.Waivers)); err != nil {
		return err
	}
	data, err := ReadProjectFile(p.Root, report)
	if err != nil {
		return err
	}
	digest, err := ReportDigest(r.ReportDigestRule, data)
	if err != nil {
		return err
	}
	if r.ReportDigest == "" || r.ReportDigest != digest {
		return fmt.Errorf("verification report changed after execution")
	}
	if c.native != nil {
		if err := CheckAcceptanceMap(p, c, r.Acceptance); err != nil {
			return err
		}
	}
	return validateReview(data)
}

// ReportDigestExcludesReview names the receipt rule that leaves mulix-review
// fences and blank lines out of the report digest, so a two-axis review
// recorded after the final run keeps that run's receipt current (ADR 0006).
// The review stays bound to the delivery content by its own subject.
const ReportDigestExcludesReview = "excludes-review"

// ReportDigest hashes a verification report under a receipt's digest rule.
// The empty rule, used by receipts that predate rules, hashes every byte.
func ReportDigest(rule string, data []byte) (string, error) {
	switch rule {
	case "":
		return Digest(data), nil
	case ReportDigestExcludesReview:
		return Digest(withoutReviewFences(data)), nil
	}
	return "", fmt.Errorf("unknown report digest rule %q; this receipt needs a newer mulix", rule)
}

// withoutReviewFences drops every mulix-review fence and every blank line
// outside fences: inserting a review anywhere, with the blank lines around
// it, leaves the result unchanged; any other edit changes it.
func withoutReviewFences(data []byte) []byte {
	var out []string
	var fence string
	var review bool
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		switch {
		case fence == "" && fenceStart(t) != "":
			fence = fenceStart(t)
			review = strings.TrimSpace(t[len(fence):]) == "mulix-review"
		case fence != "" && fenceEnd(t, fence):
			fence = ""
			if review {
				review = false
				continue
			}
		case fence == "" && t == "":
			continue
		}
		if !review {
			out = append(out, line)
		}
	}
	return []byte(strings.Join(out, "\n"))
}

// Summary is retained in existing reports; full streams stay in private
// context scratch. Stream digests and per-case identities remain in state.
func Summary(r RunRecord) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n### Quality run %s\n\n- Stage: %s; task: %d; success: %v\n- Started: %s\n- Finished: %s\n- Source: %s\n- Contract: %s\n", r.ID, r.Stage, r.Task, r.Success, r.Started.Format("2006-01-02T15:04:05.999999999Z07:00"), r.Finished.Format("2006-01-02T15:04:05.999999999Z07:00"), r.Snapshot.Source, r.Snapshot.Contract)
	if len(r.ArtifactInputs) > 0 {
		if r.Snapshot.Revision != "" {
			fmt.Fprintf(&b, "- Revision: %s\n", r.Snapshot.Revision)
		}
		fmt.Fprintf(&b, "- Test inputs: %s\n", r.Snapshot.Tests)
		for _, input := range r.ArtifactInputs {
			fmt.Fprintf(&b, "- Input %q: SHA-256 %s\n", input.Path, input.SHA256)
		}
	}
	if r.Base != "" {
		fmt.Fprintf(&b, "- Base: %s\n", r.Base)
	}
	for _, t := range r.Tests {
		if r.Task == 0 {
			suites := map[string]bool{}
			for _, t := range r.Tests {
				suites[t.Suite] = true
			}
			fmt.Fprintf(&b, "- Named tests: %d in %d suite(s), included through %s\n", len(r.Tests), len(suites), IncludeTestsEnv)
			break
		}
		fmt.Fprintf(&b, "- Test `%s` `%s` (%s)\n", t.Suite, t.Test, t.File)
	}
	if r.Reason != "" {
		fmt.Fprintf(&b, "- Reason: %s\n", r.Reason)
	}
	for _, s := range r.Suites {
		if s.Owed != nil {
			fmt.Fprintf(&b, "- Suite %s: owed, not run: %s\n  - Command: %q (cwd %s)\n  - Preflight: %s\n", s.ID, s.Owed.Reason, s.Command, s.CWD, oneLine(s.Owed.Preflight))
			continue
		}
		if s.notApplicable() {
			fmt.Fprintf(&b, "- Suite %s: not applicable: %s", s.ID, s.ScopeReason)
		} else {
			fmt.Fprintf(&b, "- Suite %s: exit %d; passed %d, failed %d, skipped %d", s.ID, s.ExitCode, s.Passed, s.Failed, s.Skipped)
		}
		if s.failuresWaived(r.Waivers) {
			b.WriteString("; failures waived")
		}
		if s.Seconds > 0 {
			fmt.Fprintf(&b, "; took %.1fs", s.Seconds)
		}
		if s.ReusedFrom != "" {
			fmt.Fprintf(&b, " (reused from run %s, started %s)", s.ReusedFrom, s.ReusedStarted.Format(time.RFC3339))
		}
		b.WriteString("\n")
		if s.Scope != "" && !s.notApplicable() {
			fmt.Fprintf(&b, "  - Scope: %s", s.Scope)
			if s.ScopeReason != "" {
				fmt.Fprintf(&b, ": %s", s.ScopeReason)
			}
			b.WriteString("\n")
		}
		if s.ReusedFrom != "" {
			continue
		}
		if s.FailedBefore != "" && s.WaiversChanged {
			fmt.Fprintf(&b, "  - Failed before: in run %s on the same inputs, with other waivers; unstable unless a waiver explains it\n", s.FailedBefore)
		} else if s.FailedBefore != "" {
			fmt.Fprintf(&b, "  - Unstable: failed in run %s on the same inputs\n", s.FailedBefore)
		}
		if s.Format == KarateFormat {
			fmt.Fprintf(&b, "  - Karate features: %q\n  - events SHA-256: %s\n", s.FeatureFiles, s.EventDigest)
		} else {
			fmt.Fprintf(&b, "  - Command: %q (cwd %s)\n", s.Command, s.CWD)
		}
		fmt.Fprintf(&b, "  - stdout SHA-256: %s\n  - stderr SHA-256: %s\n", s.StdoutDigest, s.StderrDigest)
		if s.Error != "" {
			fmt.Fprintf(&b, "  - Error: %s\n", oneLine(s.Error))
		}
	}
	b.WriteString(waiverSummary(r))
	if r.Error != "" {
		fmt.Fprintf(&b, "- Failure: %s\n", oneLine(r.Error))
	}
	b.WriteString(acceptanceSummary(r))
	return b.String()
}

// oneLine keeps a message on its Summary line, so the line-based report
// section can fold the run later (ADR 0013).
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\r", "")), " ")
}
