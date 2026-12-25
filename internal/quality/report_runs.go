package quality

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The verification report keeps the runs of `mulix verify` in one section
// the runner owns (ADR 0013): the latest run in full, each earlier run on
// one line.

// QualityRunsHeading opens the runner-owned section of a verification report.
const QualityRunsHeading = "## Quality runs"

const qualityRunsIntro = "Written by `mulix verify`: the latest run in full, each earlier run on one line."

var (
	runHeading   = regexp.MustCompile(`^### Quality run (\S+)\s*$`)
	runSuccess   = regexp.MustCompile(`^- Success: (true|false)\s*$`)
	runStarted   = regexp.MustCompile(`^- Started: (\S+)\s*$`)
	runSuite     = regexp.MustCompile(`^- Suite (\S+): exit (-?[0-9]+); passed ([0-9]+), failed ([0-9]+), skipped ([0-9]+)(; failures waived)?(?:; took [0-9.]+s)?( \(reused from run \S+.*\))?\s*$`)
	runNone      = regexp.MustCompile(`^- Suite (\S+): not applicable: .*?( \(reused from run \S+, started \S+\))?\s*$`)
	runUnended   = regexp.MustCompile(`^- Suite (\S+): did not finish: `)
	runQueued    = regexp.MustCompile(`^- Suite (\S+): left to the merge queue: `)
	runNamed     = regexp.MustCompile(`^  - Scope: named: `)
	runOwed      = regexp.MustCompile(`^- Suite (\S+): owed, not run: `)
	runWaived    = regexp.MustCompile(`^- Waived failures: ([0-9]+);`)
	runFailure   = regexp.MustCompile(`^- (?:Failure|(Did not finish), and no test failed): (.*)$`)
	historyLine  = regexp.MustCompile("^- `[^`]+` ")
	unstableLine = regexp.MustCompile(`^  - Unstable: (failed in run \S+ on the same content and passed since)?`)
)

// ReportWithRun returns report with its quality runs section rewritten for
// r: r's Summary in full, preceded by one line per earlier run. mulix-review
// fences and any other text inside the replaced lines are kept, just above
// the section, so a recorded review survives the rewrite.
func ReportWithRun(report []byte, r RunRecord) []byte {
	lines := strings.Split(string(report), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var kept, moved, history []string
	// at is where in kept an existing section stood; a report without one
	// gets it at the end, after the run blocks it held so far.
	at := -1
	var block []string
	flush := func() {
		if len(block) > 0 {
			history = append(history, runLine(block))
			block = nil
		}
	}
	fence := ""
	fenceMoved := false
	inSection := false
	inBlock := false
	for _, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		t := strings.TrimSpace(line)
		if fence != "" {
			if fenceEnd(t, fence) {
				fence = ""
			}
			if fenceMoved {
				moved = append(moved, raw)
			} else {
				kept = append(kept, raw)
			}
			continue
		}
		if marker := fenceStart(t); marker != "" {
			fence = marker
			fenceMoved = inSection || inBlock
			if fenceMoved {
				flush()
				inBlock = false
				moved = append(moved, raw)
			} else {
				kept = append(kept, raw)
			}
			continue
		}
		heading := strings.HasPrefix(line, "#")
		level2 := heading && (strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## "))
		switch {
		case strings.TrimRight(line, " \t") == QualityRunsHeading:
			flush()
			inBlock = false
			if !inSection {
				inSection = true
				if at < 0 {
					at = len(kept)
				}
			}
			continue
		case level2 && inSection:
			flush()
			inSection, inBlock = false, false
		case runHeading.MatchString(line):
			flush()
			inBlock = true
			block = []string{line}
			continue
		}
		if inBlock {
			if t == "" || summaryLine(line) {
				block = append(block, line)
				continue
			}
			flush()
			inBlock = false
		}
		if inSection {
			switch {
			case t == "" || t == qualityRunsIntro:
			case historyLine.MatchString(line):
				history = append(history, line)
			default:
				moved = append(moved, raw)
			}
			continue
		}
		kept = append(kept, raw)
	}
	flush()
	if at < 0 {
		at = len(kept)
	}
	// Trailing blank lines before the section collapse into one.
	head := kept[:at]
	for len(head) > 0 && strings.TrimSpace(head[len(head)-1]) == "" {
		head = head[:len(head)-1]
	}
	var b strings.Builder
	for _, line := range head {
		b.WriteString(line + "\n")
	}
	if len(moved) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		for _, line := range moved {
			b.WriteString(line + "\n")
		}
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	b.WriteString(QualityRunsHeading + "\n\n" + qualityRunsIntro + "\n")
	if len(history) > 0 {
		b.WriteString("\n")
		for _, line := range history {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString(Summary(r))
	tail := kept[at:]
	for len(tail) > 0 && strings.TrimSpace(tail[0]) == "" {
		tail = tail[1:]
	}
	if len(tail) > 0 {
		b.WriteString("\n")
		for _, line := range tail {
			b.WriteString(line + "\n")
		}
	}
	return []byte(b.String())
}

// runLine condenses one run's Summary block into a history line: its ID,
// start and result, how many suites it holds, how many of them were
// not applicable, reused, owed or left to the queue, how many failures were waived, which suites
// failed, did not finish or proved unstable. A suite that proved so in an
// earlier run is marked, for verify_stats.py to count it once.
func runLine(block []string) string {
	id := runHeading.FindStringSubmatch(block[0])[1]
	success, started, failure, waived := "?", "?", "", ""
	var failed, unended, unstable []string
	incomplete := false
	suites, none, reused, named := 0, 0, 0, 0
	var owed, queued []string
	current, reusedNow := "", false
	for _, line := range block[1:] {
		if m := runSuccess.FindStringSubmatch(line); m != nil {
			success = m[1]
		} else if m := runStarted.FindStringSubmatch(line); m != nil {
			started = m[1]
		} else if m := runSuite.FindStringSubmatch(line); m != nil {
			suites++
			current, reusedNow = m[1], m[7] != ""
			exit, _ := strconv.Atoi(m[2])
			if reusedNow {
				reused++
			}
			if n, _ := strconv.Atoi(m[4]); (exit != 0 || n > 0) && m[6] == "" {
				failed = append(failed, m[1])
			}
		} else if m := runNone.FindStringSubmatch(line); m != nil {
			suites++
			none++
			current, reusedNow = m[1], m[2] != ""
			if reusedNow {
				reused++
			}
		} else if m := runUnended.FindStringSubmatch(line); m != nil {
			suites++
			current, reusedNow = m[1], false
			unended = append(unended, m[1])
		} else if m := runOwed.FindStringSubmatch(line); m != nil {
			suites++
			current = m[1]
			owed = append(owed, m[1])
		} else if m := runQueued.FindStringSubmatch(line); m != nil {
			suites++
			current = m[1]
			queued = append(queued, m[1])
		} else if runNamed.MatchString(line) {
			named++
		} else if strings.HasPrefix(line, "  - Error: ") && current != "" {
			if len(failed) == 0 || failed[len(failed)-1] != current {
				failed = append(failed, current)
			}
		} else if m := unstableLine.FindStringSubmatch(line); m != nil && current != "" {
			name := current
			if reusedNow || m[1] != "" {
				name += " (earlier)"
			}
			unstable = append(unstable, name)
		} else if m := runWaived.FindStringSubmatch(line); m != nil {
			waived = m[1]
		} else if m := runFailure.FindStringSubmatch(line); m != nil {
			incomplete, failure = m[1] != "", m[2]
		}
	}
	result := "fail"
	if success == "true" {
		result = "pass"
	} else if incomplete {
		result = "incomplete"
	} else if success == "?" {
		result = "?"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- `%s` %s: %s; %d suite(s)", id, started, result, suites)
	if none > 0 {
		fmt.Fprintf(&b, ", %d not applicable", none)
	}
	if reused > 0 {
		fmt.Fprintf(&b, ", %d reused", reused)
	}
	if len(owed) > 0 {
		fmt.Fprintf(&b, ", %d owed and not run (%s)", len(owed), strings.Join(owed, ", "))
	}
	if named > 0 {
		fmt.Fprintf(&b, ", %d with named tests only", named)
	}
	if len(queued) > 0 {
		fmt.Fprintf(&b, ", %d left to the merge queue (%s)", len(queued), strings.Join(queued, ", "))
	}
	if waived != "" {
		fmt.Fprintf(&b, ", %s failure(s) waived", waived)
	}
	if len(failed) > 0 {
		fmt.Fprintf(&b, "; failed: %s", strings.Join(failed, ", "))
	}
	if len(unended) > 0 {
		fmt.Fprintf(&b, "; did not finish: %s", strings.Join(unended, ", "))
	}
	if len(unstable) > 0 {
		fmt.Fprintf(&b, "; unstable: %s", strings.Join(unstable, ", "))
	}
	if result != "pass" && len(failed) == 0 && len(unended) == 0 && failure != "" {
		if r := []rune(failure); len(r) > 160 {
			failure = string(r[:160]) + "…"
		}
		fmt.Fprintf(&b, "; %s", failure)
	}
	return b.String()
}

// summaryPrefixes start the lines Summary writes under a run's heading.
var summaryPrefixes = []string{
	"- Success: ", "- Started: ", "- Finished: ", "- Source: ", "- Contract: ", "- Revision: ",
	"- Test inputs: ", "- Base: ", "- Input ", "- Named tests: ", "- Suite ", "- Not tested yet: ",
	"- Waived failures: ", "- Unused waivers: ", "- Failure: ", "- Did not finish, ", "- AC-", "  - ", "#### Acceptance mapping results",
}

// summaryLine reports whether line is one Summary writes, so folding a run
// block never swallows text someone wrote after it.
func summaryLine(line string) bool {
	for _, prefix := range summaryPrefixes {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}
