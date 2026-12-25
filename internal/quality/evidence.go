package quality

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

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

// ResolvedFinding says what became of a blocking finding of the round before.
type ResolvedFinding struct {
	Finding string `yaml:"finding" json:"finding"`
	Result  string `yaml:"result" json:"result"`
}

// ReviewVerdict is the review record written in the verification report.
// The reviewer reference is a local claim, not identity authentication.
type ReviewVerdict struct {
	Reviewer string
	Result   string
	// Axes names the axes the review judged and BlockedAxes those that
	// blocked, in the order standards, spec.
	Axes        []string
	BlockedAxes []string
	Blocking    []string
	Resolved    []ResolvedFinding
	Deferred    []DeferredFinding
}

var (
	errReviewNotApproved = errors.New("review requires an identified reviewer, approved result and no blocking findings")
	errReviewAxes        = errors.New("review requires approved standards and spec axes")
	errReviewAxesMissing = errors.New("review requires standards and spec axes, each approved or blocked; only a re-review may leave standards out")
)

// parseReviewVerdict reads the review record (ADR 0018): each axis approved or
// blocked, and an approval only with every axis approved. A re-review judges
// the spec axis alone; RequireAxes checks which one it may be.
func parseReviewVerdict(data []byte) (ReviewVerdict, error) {
	var review struct {
		Reviewer string            `yaml:"reviewer"`
		Result   string            `yaml:"result"`
		Axes     *reviewAxes       `yaml:"axes,omitempty"`
		Blocking []string          `yaml:"blocking"`
		Resolved []ResolvedFinding `yaml:"resolved,omitempty"`
		Deferred []DeferredFinding `yaml:"deferred,omitempty"`
	}
	if err := Block(data, "mulix-review", &review); err != nil {
		return ReviewVerdict{}, err
	}
	v := ReviewVerdict{Reviewer: strings.TrimSpace(review.Reviewer), Result: review.Result, Blocking: review.Blocking, Resolved: review.Resolved, Deferred: review.Deferred}
	if !concrete(review.Reviewer) {
		return v, errReviewNotApproved
	}
	axis := func(s string) bool { return s == ReviewApproved || s == ReviewBlocked }
	if review.Axes == nil || (review.Axes.Standards != "" && !axis(review.Axes.Standards)) || !axis(review.Axes.Spec) {
		return v, errReviewAxesMissing
	}
	for _, a := range []struct{ name, result string }{{"standards", review.Axes.Standards}, {"spec", review.Axes.Spec}} {
		if a.result != "" {
			v.Axes = append(v.Axes, a.name)
		}
		if a.result == ReviewBlocked {
			v.BlockedAxes = append(v.BlockedAxes, a.name)
		}
	}
	for _, r := range review.Resolved {
		if !concrete(r.Finding) || !concrete(r.Result) {
			return v, fmt.Errorf("each resolved entry needs the earlier blocking finding and its result")
		}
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
		if len(v.BlockedAxes) != 0 {
			return v, errReviewAxes
		}
	case ReviewBlocked:
		cited := len(review.Blocking) != 0 && !slices.ContainsFunc(review.Blocking, func(f string) bool { return !concrete(f) })
		if !cited || len(v.BlockedAxes) == 0 {
			return v, fmt.Errorf("a blocked review needs at least one blocked axis and its cited blocking findings")
		}
	default:
		return v, fmt.Errorf("review result must be approved or blocked, got %q", review.Result)
	}
	return v, nil
}

// validateReview checks that the report holds one approved review. Its
// reviewer is a local claim, not identity authentication.
func validateReview(data []byte) error {
	v, err := parseReviewVerdict(data)
	if err != nil {
		return err
	}
	if v.Result != ReviewApproved {
		return errReviewNotApproved
	}
	return nil
}

// ValidateVerification checks that final, the change's latest final run, still
// proves the current content. A later failed attempt replaces an earlier pass,
// so retrying a broken suite leaves no old green behind.
func ValidateVerification(ctx context.Context, p Project, c Contract, final *RunRecord) error {
	if final == nil {
		return fmt.Errorf("no final run; run mulix verify")
	}
	r := *final
	if !r.Success || r.Error != "" {
		return fmt.Errorf("run %s is not successful: %s", r.ID, r.Error)
	}
	live := c.Policy()
	current, staleErr := ExecutionFingerprint(ctx, p, c)
	if staleErr == nil && !currentSnapshot(ctx, p, r.Snapshot, current) {
		then, err := runCarried(ctx, p, c, r)
		if err != nil {
			staleErr = fmt.Errorf("verification is stale or belongs to another change/project; run mulix verify again (%w)", err)
		}
		c = then
	}
	if err := outcome(c, r); err != nil {
		return err
	}
	if staleErr != nil {
		return staleErr
	}
	policy := c.Policy()
	if !live.Queue {
		// It counted on the queue, which the project had then.
		for _, s := range r.Suites {
			if s.Scope == ScopeQueued || s.Scope == ScopeNamed {
				return fmt.Errorf("the final run left suite %s to the merge queue, and the project has none any more; run mulix verify again", s.ID)
			}
		}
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
		if err := checkScopeRecorded(policy, suite, actual); err != nil {
			return err
		}
		if suite.Format == KarateFormat {
			scope, err := karateInputs(p, suite)
			if err != nil {
				return err
			}
			if !slices.Equal(actual.FeatureFiles, scope.Features) {
				return fmt.Errorf("verification did not execute the complete Karate feature scope")
			}
		}
	}
	if err := r.checkWaivers(waiversInForce(policy, r.Acceptance, p.Waivers)); err != nil {
		return err
	}
	data, err := ReadProjectFile(p.Root, p.ReportPath)
	if err != nil {
		return err
	}
	if r.ReportDigest == "" || r.ReportDigest != ReportDigest(data) {
		return fmt.Errorf("verification report changed after execution")
	}
	if err := CheckAcceptanceMap(c, r.Acceptance); err != nil {
		return err
	}
	return validateReview(data)
}

// ReportDigest hashes a verification report without its mulix-review fences
// and blank lines, so a two-axis review recorded after the final run keeps
// that run current (ADR 0006). The review stays bound to the delivery content
// by its own subject.
func ReportDigest(data []byte) string { return Digest(withoutReviewFences(data)) }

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

// Summary is what the report keeps of a run; full streams stay in private
// context scratch. Stream digests and per-case identities remain in state.
func Summary(r RunRecord) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n### Quality run %s\n\n- Success: %v\n- Started: %s\n- Finished: %s\n- Source: %s\n- Contract: %s\n", r.ID, r.Success, r.Started.Format("2006-01-02T15:04:05.999999999Z07:00"), r.Finished.Format("2006-01-02T15:04:05.999999999Z07:00"), r.Snapshot.Source, r.Snapshot.Contract)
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
	if len(r.Tests) > 0 {
		suites := map[string]bool{}
		for _, t := range r.Tests {
			suites[t.Suite] = true
		}
		through := IncludeTestsEnv
		if slices.ContainsFunc(r.Suites, func(s SuiteResult) bool { return s.Scope == ScopeNamed || s.queued() }) {
			through = TestsFileEnv
		}
		fmt.Fprintf(&b, "- Named tests: %d in %d suite(s), included through %s\n", len(r.Tests), len(suites), through)
	}
	for _, s := range r.Suites {
		if s.Owed != nil {
			fmt.Fprintf(&b, "- Suite %s: owed, not run: %s\n  - Command: %q (cwd %s)\n  - Preflight: %s\n", s.ID, s.Owed.Reason, s.Command, s.CWD, oneLine(s.Owed.Preflight))
			continue
		}
		if s.queued() {
			b.WriteString(queuedSummary(s))
			continue
		}
		if s.notApplicable() {
			fmt.Fprintf(&b, "- Suite %s: not applicable: %s", s.ID, s.ScopeReason)
		} else if s.Incomplete != "" {
			fmt.Fprintf(&b, "- Suite %s: did not finish: %s; passed %d, skipped %d by then", s.ID, oneLine(s.Error), s.Passed, s.Skipped)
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
		if len(s.Shards) > 0 && s.ReusedFrom == "" {
			fmt.Fprintf(&b, "  - Shards: %s\n", shardSummary(s))
		}
		if how := s.unstable(); how != "" {
			fmt.Fprintf(&b, "  - Unstable: %s\n", how)
		}
		if s.ReusedFrom != "" {
			continue
		}
		if s.Format == KarateFormat {
			fmt.Fprintf(&b, "  - Karate features: %q\n  - events SHA-256: %s\n", s.FeatureFiles, s.EventDigest)
		} else {
			fmt.Fprintf(&b, "  - Command: %q (cwd %s)\n", s.Command, s.CWD)
		}
		fmt.Fprintf(&b, "  - stdout SHA-256: %s\n  - stderr SHA-256: %s\n", s.StdoutDigest, s.StderrDigest)
		if s.StderrDropped > 0 {
			fmt.Fprintf(&b, "  - stderr cut off: %d byte(s) beyond the first %d were dropped\n", s.StderrDropped, outputLimit)
		}
		if s.Error != "" && s.Incomplete == "" {
			fmt.Fprintf(&b, "  - Error: %s\n", oneLine(s.Error))
		}
		if s.Rerun != "" {
			fmt.Fprintf(&b, "  - Rerun: %s\n", oneLine(s.Rerun))
		}
	}
	if untested := r.Untested(); len(untested) > 0 {
		fmt.Fprintf(&b, "- Not tested yet: %s: the merge queue runs the tests that prove them\n", strings.Join(untested, ", "))
	}
	b.WriteString(waiverSummary(r))
	if r.Incomplete {
		fmt.Fprintf(&b, "- Did not finish, and no test failed: %s\n", oneLine(r.Error))
	} else if r.Error != "" {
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
