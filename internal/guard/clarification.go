package guard

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

var errUnresolvedClarification = errors.New("unresolved clarification")

func clarificationResult(name string, err error) Result {
	result := qualityResult(name, err)
	result.BlocksRecovery = errors.Is(err, errUnresolvedClarification)
	return result
}

func checkClarifyRecorded(root string, s flow.State) Result {
	const name = "clarify-recorded"
	answered, err := clarificationRecord(root, s)
	if err == nil && !answered {
		err = fmt.Errorf("record an actual decision in ## Clarifications, or use the explicitly acknowledged skip when none is needed")
	}
	return clarificationResult(name, err)
}

func checkClarifySkipAcknowledged(root string, s flow.State) Result {
	const name = "clarify-skip-acknowledged"
	_, err := clarificationRecord(root, s)
	if errors.Is(err, errUnresolvedClarification) {
		return clarificationResult(name, err)
	}
	if !s.ClarifySkipped {
		return Result{Name: name, Next: "Record clarify_skipped=true only after explicit agreement that no material clarification is needed."}
	}
	return clarificationResult(name, err)
}

func clarificationRecord(root string, s flow.State) (bool, error) {
	rel := s.SpecPath
	if rel == "" {
		return false, fmt.Errorf("no specification recorded for clarification")
	}
	if filepath.IsAbs(rel) {
		var err error
		rel, err = filepath.Rel(root, rel)
		if err != nil {
			return false, fmt.Errorf("clarify specification is not project-relative: %w", err)
		}
	}
	data, err := quality.ReadProjectFile(root, filepath.ToSlash(rel))
	if err != nil {
		return false, fmt.Errorf("read specification for clarification: %w", err)
	}
	section, answered := false, false
	for line := range strings.SplitSeq(quality.VisibleMarkdown(string(data)), "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(strings.ToUpper(line), "NEEDS CLARIFICATION:") {
			return false, fmt.Errorf("%w: resolve the NEEDS CLARIFICATION marker before design", errUnresolvedClarification)
		}
		if strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ") {
			section = strings.TrimSpace(strings.TrimRight(line, "#")) == "## Clarifications"
			continue
		}
		if !section || strings.HasPrefix(line, "#") {
			continue
		}
		item := strings.TrimSpace(strings.TrimLeft(line, "-*+>"))
		if strings.HasPrefix(item, "Q:") {
			_, answer, found := strings.Cut(item, " A:")
			if !found || !substantiveAnswer(answer) {
				return false, fmt.Errorf("%w: the specification has a recorded question without an answer", errUnresolvedClarification)
			}
			answered = true
		} else if substantiveAnswer(item) {
			answered = true
		}
	}
	return answered, nil
}

func substantiveAnswer(s string) bool {
	s = strings.TrimSpace(strings.Trim(s, "*_`"))
	if s == "" || (strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")) || (strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">")) {
		return false
	}
	switch strings.ToLower(s) {
	case "todo", "tbd", "n/a", "none", "placeholder":
		return false
	}
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}
