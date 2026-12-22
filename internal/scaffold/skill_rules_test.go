package scaffold

import (
	"io/fs"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

const sharedRules = "skills/mulix-using/references/shared-rules.md"

// mulixSkillTexts reads every embedded mulix-* skill file, whitespace
// collapsed so a rule is found however its lines wrap.
func mulixSkillTexts(t *testing.T) map[string]string {
	t.Helper()
	texts := map[string]string{}
	err := fs.WalkDir(assets.Skills, "skills", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		data, err := fs.ReadFile(assets.Skills, p)
		texts[p] = strings.Join(strings.Fields(string(data)), " ")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return texts
}

// Rules that hold in every phase are written once, in mulix-using's shared
// rules, and every phase skill links there (ADR 0010, AC-012).
func TestCrossPhaseRulesAreWrittenOnce(t *testing.T) {
	texts := mulixSkillTexts(t)
	for rule, phrase := range map[string]string{
		"guards run inside transitions":        "runs that event's guards itself",
		"push, PR and merge need the human":    "Each push, PR and merge needs its own authorization",
		"autonomous exemption":                 "autonomous: true",
		"an expired token means preview again": "show the fresh preview and ask again",
		"drift is never forced":                "drift is never fixed with `--force`",
		"forcing records recovery only":        "`--force`",
		"scratch rules":                        "Temporary material goes under",
		"seam confirmation":                    "needs the human's confirmation before a test relies on it",
		"an empty constitution is not asked":   "placeholders adds no rule; don't ask about it",
		"old logs are not evidence":            "Old logs, handwritten results and passing claims are not evidence",
		"evidence before claims":               "No completion, fixed, or passing claim without fresh verification evidence",
	} {
		var found []string
		for p, text := range texts {
			if strings.Contains(text, phrase) {
				found = append(found, p)
			}
		}
		if len(found) != 1 || found[0] != sharedRules {
			t.Errorf("%s (%q) should be written only in %s, found in %v", rule, phrase, sharedRules, found)
		}
	}
	for _, name := range []string{"mulix-specify", "mulix-design", "mulix-tasks", "mulix-build", "mulix-verify", "mulix-archive"} {
		if !strings.Contains(texts["skills/"+name+"/SKILL.md"], "](../mulix-using/references/shared-rules.md)") {
			t.Errorf("%s should link the shared rules", name)
		}
	}
	if !strings.Contains(texts["skills/mulix-using/SKILL.md"], "](references/shared-rules.md)") {
		t.Error("mulix-using should link its shared rules")
	}
}

// Walking a change, the skills call neither a separate guard check, the
// retired task runs and progress files nor the executor setting, and name none of the
// superpowers skills mulix no longer ships (ADR 0010, AC-012). Only the
// human's opt-in to the parallel executor records a method.
func TestSkillsCallNoRetiredCommandOrSkill(t *testing.T) {
	retired := append([]string{"mulix guard", "mulix test", "--stage", "ledger", "receipt", "state set execution_method", "sdd-workspace", "progress-init", "task-done", "task-brief"},
		slices.Concat(retiredSuperpowersSkills, retiredExecutorSkills, retiredRemainingSuperpowersSkills)...)
	for p, text := range mulixSkillTexts(t) {
		for _, name := range retired {
			if strings.Contains(text, name) && !(name == "state set execution_method" && p == "skills/mulix-build/references/parallel.md") {
				t.Errorf("%s still names %q", p, name)
			}
		}
	}
}

// Build runs Matt Pocock's thin loop (ADR 0010): a fresh context per task,
// `tdd` with the project's test commands, a commit and its record; `/clear` is
// only advice when a context grows too large.
func TestBuildRunsTheThinLoop(t *testing.T) {
	texts := mulixSkillTexts(t)
	build := texts["skills/mulix-build/SKILL.md"]
	for _, want := range []string{"one fresh subagent per task", "`tdd`", "the project's own test command", "`mulix task done N`", "`Ruling:", "Commit the task's changes", "one two-axis review in verify", "references/review-fix.md", "blocked review"} {
		if !strings.Contains(build, want) {
			t.Errorf("mulix-build should say %q", want)
		}
	}
	if strings.Contains(build, "/clear") {
		t.Error("build no longer requires /clear before it starts")
	}
	if using := texts["skills/mulix-using/SKILL.md"]; !strings.Contains(using, "If the context grows too large, suggest the human run `/clear`") {
		t.Error("mulix-using should advise /clear only for a large context")
	}
}
