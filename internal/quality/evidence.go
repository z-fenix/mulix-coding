package quality

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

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
func validReceipt(c Contract, r RunRecord) error {
	return validateReceiptInputs(c, r, false)
}

func validateReceiptInputs(c Contract, r RunRecord, retained bool) error {
	if !r.Success || r.Error != "" {
		return fmt.Errorf("run %s is not successful: %s", r.ID, r.Error)
	}
	if err := validateStage(c, r.Task, r.Stage); err != nil {
		return err
	}
	if c.native != nil && !retained && !slices.Equal(r.ArtifactInputs, c.native.inputs) {
		return fmt.Errorf("run %s does not match the current native contract inputs", r.ID)
	}
	return outcome(c, r)
}
func ValidateTaskEvidence(p Project, c Contract, records []RunRecord) error {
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
	current, err := ExecutionFingerprint(p, c, task.Number)
	if err != nil {
		return RunRecord{}, err
	}
	return taskEvidenceForSnapshot(p, c, records, task, current, requireCurrent)
}

// ErrTaskInputsIncomplete distinguishes unreadable inputs from a missing receipt.
var ErrTaskInputsIncomplete = errors.New("task inputs could not be fingerprinted")

// InspectTaskEvidence reports provenance and whether that same receipt could
// close the task now. It does not run a test or change a gate decision.
func InspectTaskEvidence(p Project, c Contract, records []RunRecord, task Task) (RunRecord, bool, error) {
	current, err := ExecutionFingerprint(p, c, task.Number)
	if err != nil {
		return RunRecord{}, false, fmt.Errorf("%w: %w", ErrTaskInputsIncomplete, err)
	}
	r, err := taskEvidenceForSnapshot(p, c, records, task, current, false)
	return r, err == nil && r.Snapshot.Source == current.Source && r.Snapshot.Tests == current.Tests, err
}

func taskEvidenceForSnapshot(p Project, c Contract, records []RunRecord, task Task, current Snapshot, requireCurrent bool) (RunRecord, error) {
	stage := "check"
	if task.Kind == "code" {
		stage = "green"
	}
	green, ok := Latest(records, task.Number, stage)
	if !ok {
		return green, fmt.Errorf("task %d lacks runner-generated %s evidence; use mulix test run", task.Number, stage)
	}
	retained := equivalentNativeTaskInputs(p, c, green, current)
	if err := validateReceiptInputs(c, green, retained); err != nil {
		return green, err
	}
	if green.Snapshot.Project != current.Project || green.Snapshot.Change != p.Change || (!retained && green.Snapshot.Contract != current.Contract) || green.Snapshot.Karate != current.Karate {
		return green, fmt.Errorf("task %d evidence belongs to another project/change, contract or test runtime", task.Number)
	}
	if p.AmendedContract != "" && slices.Contains(p.RetainedTasks, task.Number) && green.Snapshot.Tests != current.Tests {
		return green, fmt.Errorf("retained Task %d test inputs changed; run it against the agreed baseline again", task.Number)
	}
	if requireCurrent && (green.Snapshot.Source != current.Source || green.Snapshot.Tests != current.Tests) {
		return green, fmt.Errorf("task %d receipt is stale; run the current task check before closing it", task.Number)
	}
	if task.Kind == "code" {
		red, ok := Latest(records, task.Number, "red")
		if !ok {
			return green, fmt.Errorf("task %d has no actual RED run", task.Number)
		}
		if err := validateReceiptInputs(c, red, retained && equivalentNativeTaskInputs(p, c, red, current)); err != nil {
			return green, err
		}
		if red.ID == green.ID || red.Finished.After(green.Started) || red.Snapshot.Project != green.Snapshot.Project || red.Snapshot.Change != green.Snapshot.Change || red.Snapshot.Contract != green.Snapshot.Contract || red.Snapshot.Tests != green.Snapshot.Tests || red.Snapshot.Karate != green.Snapshot.Karate {
			return green, fmt.Errorf("task %d needs RED before GREEN for the same project, contract, tests and runtime", task.Number)
		}
		if red.Snapshot.Source == green.Snapshot.Source {
			return green, fmt.Errorf("task %d has no implementation change between RED and GREEN", task.Number)
		}
	}
	return green, nil
}
func ValidateReview(root, report string, twoAxis bool) error {
	_, err := ReadReviewedReport(root, report, twoAxis)
	return err
}

// ReadReviewedReport returns the exact bytes that contain the review record.
// The reviewer reference is a local claim, not identity authentication.
func ReadReviewedReport(root, report string, twoAxis bool) ([]byte, error) {
	data, err := ReadProjectFile(root, report)
	if err != nil {
		return nil, err
	}
	if err := validateReview(data, twoAxis); err != nil {
		return nil, err
	}
	return data, nil
}

func validateReview(data []byte, twoAxis bool) error {
	_, err := reviewReference(data, twoAxis)
	return err
}

// reviewAxes are the two independent verdicts of a two-axis review: the
// repository's standards and the change's spec.
type reviewAxes struct {
	Standards string `yaml:"standards"`
	Spec      string `yaml:"spec"`
}

// Review results. Only a two-axis review may be blocked (ADR 0006).
const (
	ReviewApproved = "approved"
	ReviewBlocked  = "blocked"
)

// DeferredFinding is a finding a two-axis review records without letting it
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
	// BlockedAxes names the two-axis review's blocked axes, in the order
	// standards, spec.
	BlockedAxes []string
	Blocking    []string
	Deferred    []DeferredFinding
}

var (
	errReviewNotApproved = errors.New("review requires an identified reviewer, approved result and no blocking findings")
	errReviewAxes        = errors.New("review requires approved standards and spec axes")
)

func parseReviewVerdict(data []byte, twoAxis bool) (ReviewVerdict, error) {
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
	if !twoAxis {
		// The v1 record is unchanged: approved only, axes optional but,
		// once written, approved.
		if review.Deferred != nil {
			return v, fmt.Errorf("deferred findings need a two-axis review")
		}
		if review.Result != ReviewApproved || len(review.Blocking) != 0 {
			return v, errReviewNotApproved
		}
		if review.Axes != nil && (review.Axes.Standards != ReviewApproved || review.Axes.Spec != ReviewApproved) {
			return v, errReviewAxes
		}
		return v, nil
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
func reviewReference(data []byte, twoAxis bool) (string, error) {
	v, err := parseReviewVerdict(data, twoAxis)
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
	if err := validReceipt(c, r); err != nil {
		return err
	}
	current, err := ExecutionFingerprint(p, c, 0)
	if err != nil {
		return err
	}
	if r.Snapshot != current {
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
	return validateReview(data, p.TwoAxisReview)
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
	for _, s := range r.Suites {
		fmt.Fprintf(&b, "- Suite %s: exit %d; passed %d, failed %d, skipped %d\n", s.ID, s.ExitCode, s.Passed, s.Failed, s.Skipped)
		if s.Format == KarateFormat {
			fmt.Fprintf(&b, "  - Karate features: %q\n  - events SHA-256: %s\n", s.FeatureFiles, s.EventDigest)
		} else {
			fmt.Fprintf(&b, "  - Command: %q (cwd %s)\n", s.Command, s.CWD)
		}
		fmt.Fprintf(&b, "  - stdout SHA-256: %s\n  - stderr SHA-256: %s\n", s.StdoutDigest, s.StderrDigest)
		if s.Error != "" {
			fmt.Fprintf(&b, "  - Error: %s\n", s.Error)
		}
	}
	if r.Error != "" {
		fmt.Fprintf(&b, "- Failure: %s\n", r.Error)
	}
	return b.String()
}
