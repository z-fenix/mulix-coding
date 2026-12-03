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

func reviewReference(data []byte, twoAxis bool) (string, error) {
	var review struct {
		Reviewer string      `yaml:"reviewer"`
		Result   string      `yaml:"result"`
		Axes     *reviewAxes `yaml:"axes,omitempty"`
		Blocking []string    `yaml:"blocking"`
	}
	if err := Block(data, "mulix-review", &review); err != nil {
		return "", err
	}
	if !concrete(review.Reviewer) || review.Result != "approved" || len(review.Blocking) != 0 {
		return "", fmt.Errorf("review requires an identified reviewer, approved result and no blocking findings")
	}
	// Axes are optional for v1 records but, once written, must agree with
	// the approved result.
	if (twoAxis || review.Axes != nil) && (review.Axes == nil || review.Axes.Standards != "approved" || review.Axes.Spec != "approved") {
		return "", fmt.Errorf("review requires approved standards and spec axes")
	}
	return strings.TrimSpace(review.Reviewer), nil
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
	if r.ReportDigest == "" || r.ReportDigest != Digest(data) {
		return fmt.Errorf("verification report changed after execution")
	}
	return validateReview(data, p.TwoAxisReview)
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
