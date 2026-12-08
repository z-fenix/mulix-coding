package quality

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
)

// The acceptance mapping (验收映射, ADR 0009) is written in the verification
// report before `mulix verify` runs: each acceptance criterion names the
// tests that prove it, tests a task registered during build or final-only
// Karate scenarios. The final run judges each criterion by them.

// AcceptanceMapHeading opens the mapping section of a verification report.
const AcceptanceMapHeading = "## Acceptance mapping"

// AcceptanceEntry maps one acceptance criterion to one test.
type AcceptanceEntry struct {
	Criterion string `yaml:"criterion" json:"criterion"`
	Suite     string `yaml:"suite" json:"suite"`
	Test      string `yaml:"test" json:"test"`
}

var (
	mappingLine = regexp.MustCompile(`^- (AC-[0-9]{3,}): (.+)$`)
	mappingPair = regexp.MustCompile("^`([^`]+)` `([^`]+)`")
)

// ParseAcceptanceMap reads the report's `## Acceptance mapping` section:
// one `- AC-001: `suite` `identity“ line per criterion, several tests
// separated by `; `. The section ends at the next heading.
func ParseAcceptanceMap(report []byte) ([]AcceptanceEntry, error) {
	var out []AcceptanceEntry
	sections, inside, fence := 0, false, ""
	criteria := map[string]bool{}
	for line := range strings.SplitSeq(string(report), "\n") {
		line = strings.TrimSuffix(line, "\r")
		t := strings.TrimSpace(line)
		if fence != "" {
			if fenceEnd(t, fence) {
				fence = ""
			}
			continue
		}
		if marker := fenceStart(t); marker != "" {
			fence = marker
			continue
		}
		if strings.HasPrefix(line, "#") {
			inside = strings.TrimRight(line, " \t") == AcceptanceMapHeading
			if inside {
				sections++
			}
			continue
		}
		if !inside || !strings.HasPrefix(line, "- ") {
			continue
		}
		m := mappingLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("acceptance mapping line must read `- AC-NNN: `suite` `test identity``: %q", t)
		}
		if criteria[m[1]] {
			return nil, fmt.Errorf("acceptance mapping lists %s twice", m[1])
		}
		criteria[m[1]] = true
		seen := map[[2]string]bool{}
		for rest := m[2]; ; {
			pair := mappingPair.FindStringSubmatch(rest)
			if pair == nil {
				return nil, fmt.Errorf("acceptance mapping for %s must list `suite` `test identity` pairs separated by `; `", m[1])
			}
			key := [2]string{pair[1], pair[2]}
			if seen[key] {
				return nil, fmt.Errorf("acceptance mapping for %s lists %s %s twice", m[1], pair[1], pair[2])
			}
			seen[key] = true
			out = append(out, AcceptanceEntry{Criterion: m[1], Suite: pair[1], Test: pair[2]})
			rest = rest[len(pair[0]):]
			if rest == "" {
				break
			}
			var ok bool
			if rest, ok = strings.CutPrefix(rest, "; "); !ok {
				return nil, fmt.Errorf("acceptance mapping for %s must separate tests with `; `", m[1])
			}
		}
	}
	if sections != 1 {
		return nil, fmt.Errorf("the verification report needs exactly one %q section", AcceptanceMapHeading)
	}
	return out, nil
}

// CheckAcceptanceMap requires every acceptance criterion of the spec to be
// mapped, and every mapped test to be one a task registered in its closing
// receipt or a final-only Karate scenario of this change.
func CheckAcceptanceMap(p Project, c Contract, records []RunRecord, entries []AcceptanceEntry) error {
	policy, err := executionPolicy(p, c)
	if err != nil {
		return err
	}
	formats := map[string]string{}
	for _, s := range policy.Suites {
		formats[s.ID] = s.Format
	}
	known := map[string]bool{}
	for _, a := range c.Criteria {
		known[a.ID] = true
	}
	registered := map[[2]string]bool{}
	for _, task := range c.Tasks {
		if r, ok := Latest(records, task.Number, CompletionStage(records, task)); ok && r.Success {
			for _, t := range r.Tests {
				registered[[2]string{t.Suite, t.Test}] = true
			}
		}
	}
	mapped := map[string]bool{}
	for _, e := range entries {
		if !known[e.Criterion] {
			return fmt.Errorf("acceptance mapping names %s, which is not an acceptance criterion of the spec", e.Criterion)
		}
		mapped[e.Criterion] = true
		if formats[e.Suite] == "" {
			return fmt.Errorf("acceptance mapping for %s names unknown suite %s", e.Criterion, e.Suite)
		}
		if registered[[2]string{e.Suite, e.Test}] || (formats[e.Suite] == KarateFormat && finalKarateScenario(p, e.Test)) {
			continue
		}
		return fmt.Errorf("acceptance mapping for %s names %s %s, which no task registered and which is not a final Karate scenario", e.Criterion, e.Suite, e.Test)
	}
	var missing []string
	for _, a := range c.Criteria {
		if !mapped[a.ID] {
			missing = append(missing, a.ID)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("acceptance criteria without a mapped test: %s", strings.Join(missing, ", "))
	}
	return nil
}

func finalKarateScenario(p Project, test string) bool {
	i := strings.Index(test, ".feature#")
	if i < 0 {
		return false
	}
	file := test[:i+len(".feature")]
	if !karateCasePath(p, Case{File: file, Test: test}, true) {
		return false
	}
	full, err := fileutil.ControlPath(p.Root, file, false)
	if err != nil {
		return false
	}
	info, err := os.Lstat(full)
	return err == nil && info.Mode().IsRegular()
}

// WithAcceptance attaches the report's mapping to the final run, whose
// receipt keeps it for the verification guard.
func (c Contract) WithAcceptance(entries []AcceptanceEntry) Contract {
	if c.native != nil {
		c.acceptance = entries
	}
	return c
}

// acceptanceOutcome judges each criterion by its mapped tests in the final
// run: a criterion passes when at least one of them passed.
func acceptanceOutcome(c Contract, r RunRecord, results map[string]map[string]string) error {
	var failed []string
	for _, a := range c.Criteria {
		if len(passingTests(r, results, a.ID)) == 0 {
			failed = append(failed, a.ID)
		}
	}
	if len(failed) != 0 {
		return fmt.Errorf("acceptance criteria without a passing mapped test: %s", strings.Join(failed, ", "))
	}
	return nil
}

func passingTests(r RunRecord, results map[string]map[string]string, criterion string) []AcceptanceEntry {
	var out []AcceptanceEntry
	for _, e := range r.Acceptance {
		if e.Criterion == criterion && results[e.Suite][e.Test] == "pass" {
			out = append(out, e)
		}
	}
	return out
}

func suiteResults(r RunRecord) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, s := range r.Suites {
		statuses := map[string]string{}
		for _, t := range s.Tests {
			statuses[t.Name] = t.Status
		}
		out[s.ID] = statuses
	}
	return out
}

func acceptanceSummary(r RunRecord) string {
	if len(r.Acceptance) == 0 {
		return ""
	}
	results := suiteResults(r)
	var b strings.Builder
	b.WriteString("\n#### Acceptance mapping results\n\n")
	done := map[string]bool{}
	for _, e := range r.Acceptance {
		if done[e.Criterion] {
			continue
		}
		done[e.Criterion] = true
		passing := passingTests(r, results, e.Criterion)
		if len(passing) == 0 {
			fmt.Fprintf(&b, "- %s: no passing mapped test\n", e.Criterion)
			continue
		}
		var tests []string
		for _, t := range passing {
			tests = append(tests, fmt.Sprintf("`%s` `%s`", t.Suite, t.Test))
		}
		fmt.Fprintf(&b, "- %s: pass (%s)\n", e.Criterion, strings.Join(tests, "; "))
	}
	return b.String()
}
