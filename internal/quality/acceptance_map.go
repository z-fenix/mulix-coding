package quality

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The acceptance mapping (验收映射, ADR 0009) is written in the verification
// report before `mulix verify` runs: each acceptance criterion names the
// tests that prove it, any the policy's suites execute (ADR 0015). The final
// run judges each criterion by them.

// AcceptanceMapHeading opens the mapping section of a verification report.
const AcceptanceMapHeading = "## Acceptance mapping"

// AcceptanceEntry maps one acceptance criterion to one test.
type AcceptanceEntry struct {
	Criterion string `yaml:"criterion" json:"criterion"`
	Suite     string `yaml:"suite" json:"suite"`
	Test      string `yaml:"test" json:"test"`
	// Unregistered marks a test no task's closing receipt registered. It
	// proves its criterion like any other; the report marks it so the Spec
	// axis weighs whether it asserts the criterion (ADR 0015).
	Unregistered bool `yaml:"unregistered,omitempty" json:"unregistered,omitempty"`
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
// mapped, and every mapped test to name a suite of the policy. Whether a
// mapped test exists is the run's to show: it must execute and pass, whoever
// wrote it (ADR 0015).
func CheckAcceptanceMap(p Project, c Contract, entries []AcceptanceEntry) error {
	policy, err := executionPolicy(p, c)
	if err != nil {
		return err
	}
	suites := map[string]bool{}
	for _, s := range policy.Suites {
		suites[s.ID] = true
	}
	known := map[string]bool{}
	for _, a := range c.Criteria {
		known[a.ID] = true
	}
	mapped := map[string]bool{}
	for _, e := range entries {
		if !known[e.Criterion] {
			return fmt.Errorf("acceptance mapping names %s, which is not an acceptance criterion of the spec", e.Criterion)
		}
		mapped[e.Criterion] = true
		if !suites[e.Suite] {
			return fmt.Errorf("acceptance mapping for %s names unknown suite %s", e.Criterion, e.Suite)
		}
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

// MarkUnregistered returns the mapping with every test marked that no task's
// closing receipt registered. A light change has no receipts (ADR 0016), so a
// mark on each of its tests would say nothing.
func (c Contract) MarkUnregistered(records []RunRecord, entries []AcceptanceEntry) []AcceptanceEntry {
	if c.light {
		return entries
	}
	registered := map[[2]string]bool{}
	for _, t := range registeredTests(c, records) {
		registered[[2]string{t.Suite, t.Test}] = true
	}
	out := slices.Clone(entries)
	for i, e := range out {
		out[i].Unregistered = !registered[[2]string{e.Suite, e.Test}]
	}
	return out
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

// resultStatus names how a test came out of a run, whether or not it ran.
func resultStatus(results map[string]map[string]string, suite, test string) string {
	switch status := results[suite][test]; status {
	case "":
		return "absent"
	case "skip":
		return "skipped"
	default:
		return status
	}
}

// unexecutedTests lists the asked tests that did not run, each with the
// criteria it was to prove and, when absent, the names closest to it in its
// suite, or "" when all ran. A suite that broke or is owed is left out: its own
// line explains its missing results.
func unexecutedTests(r RunRecord, asked []TestRef) string {
	broken := map[string]bool{}
	ran := map[string][]TestResult{}
	for _, s := range r.Suites {
		broken[s.ID] = s.Error != "" && s.Error != noTestsError(s.ID) || s.Owed != nil
		ran[s.ID] = s.Tests
	}
	criteria := map[[2]string][]string{}
	for _, e := range r.Acceptance {
		key := [2]string{e.Suite, e.Test}
		criteria[key] = append(criteria[key], e.Criterion)
	}
	results := suiteResults(r)
	var missing []string
	for _, t := range asked {
		status := resultStatus(results, t.Suite, t.Test)
		if broken[t.Suite] || (status != "absent" && status != "skipped") {
			continue
		}
		name := fmt.Sprintf("`%s` `%s` (%s)", t.Suite, t.Test, status)
		if proves := criteria[[2]string{t.Suite, t.Test}]; len(proves) != 0 {
			name = strings.Join(proves, ", ") + " " + name
		}
		if status == "absent" {
			if near := closestTests(t.Test, ran[t.Suite]); len(near) > 0 {
				name += ", closest: `" + strings.Join(near, "`, `") + "`"
			}
		}
		missing = append(missing, name)
	}
	if len(missing) == 0 {
		return ""
	}
	return "named tests that did not run: " + strings.Join(missing, "; ")
}

func acceptanceSummary(r RunRecord) string {
	if len(r.Acceptance) == 0 {
		return ""
	}
	results := suiteResults(r)
	owed := map[string]bool{}
	for _, o := range r.OwedSuites() {
		owed[o.Suite] = true
	}
	list := func(entries []AcceptanceEntry, statuses bool) string {
		var tests []string
		for _, e := range entries {
			test := fmt.Sprintf("`%s` `%s`", e.Suite, e.Test)
			if statuses && owed[e.Suite] {
				test += " not run, its suite is owed"
			} else if statuses {
				test += " " + resultStatus(results, e.Suite, e.Test)
			}
			if e.Unregistered {
				test += ", not registered by a task"
			}
			tests = append(tests, test)
		}
		return strings.Join(tests, "; ")
	}
	var b strings.Builder
	b.WriteString("\n#### Acceptance mapping results\n\n")
	done := map[string]bool{}
	for _, e := range r.Acceptance {
		if done[e.Criterion] {
			continue
		}
		done[e.Criterion] = true
		mapped := slices.DeleteFunc(slices.Clone(r.Acceptance), func(o AcceptanceEntry) bool { return o.Criterion != e.Criterion })
		if passing := passingTests(r, results, e.Criterion); len(passing) != 0 {
			line := list(passing, false)
			if unrun := slices.DeleteFunc(mapped, func(o AcceptanceEntry) bool { return !owed[o.Suite] }); len(unrun) != 0 {
				line += "; " + list(unrun, true)
			}
			fmt.Fprintf(&b, "- %s: pass (%s)\n", e.Criterion, line)
			continue
		}
		fmt.Fprintf(&b, "- %s: no passing mapped test (%s)\n", e.Criterion, list(mapped, true))
	}
	return b.String()
}
