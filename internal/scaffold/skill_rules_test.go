package scaffold

import (
	"io/fs"
	"path"
	"regexp"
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
// rules, and every phase skill links there.
func TestCrossPhaseRulesAreWrittenOnce(t *testing.T) {
	texts := mulixSkillTexts(t)
	for rule, phrase := range map[string]string{
		"guards run inside transitions":        "runs that event's guards itself",
		"what the one confirmation covers":     "It covers the change's own Issue writes, commits, worktrees, pushes of its branch and its PR",
		"what it never covers":                 "No confirmation covers it, a baseline waiver, an owed suite or how a review that keeps blocking goes on",
		"an expired token means preview again": "read the fresh preview before using its token",
		"what a provisional ruling is":         "that the spec leaves open and that is easy to undo",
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
	for _, name := range []string{"mulix-specify", "mulix-tasks", "mulix-build", "mulix-verify", "mulix-archive"} {
		if !strings.Contains(texts["skills/"+name+"/SKILL.md"], "](../mulix-using/references/shared-rules.md)") {
			t.Errorf("%s should link the shared rules", name)
		}
	}
	if !strings.Contains(texts["skills/mulix-using/SKILL.md"], "](references/shared-rules.md)") {
		t.Error("mulix-using should link its shared rules")
	}
}

// A change stops for the human at the delivery confirmation and the merge (ADR
// 0018): no skill asks for another authorization or sets a retired field.
func TestSkillsAskForOneConfirmation(t *testing.T) {
	texts := mulixSkillTexts(t)
	retired := regexp.MustCompile(`(?i)autonom\w+|spec_approved|commit_authorized|tracker publish (spec|tasks)|tracker close (all|spec)|integration target[^` + "`" + `]*--(dry-run|expect)`)
	for p, text := range texts {
		if m := retired.FindString(text); m != "" {
			t.Errorf("%s still names %q", p, m)
		}
	}
	const specify, tasks, archive = "skills/mulix-specify/SKILL.md", "skills/mulix-tasks/SKILL.md", "skills/mulix-archive/SKILL.md"
	requireSkillText(t, specify, texts[specify], "mulix approve mulix state transition single-task", "ask nothing yet")
	requireSkillText(t, tasks, texts[tasks], "Present the exact spec and the breakdown together", "Ask one question", "mulix approve mulix tracker publish", "mulix state transition tasks-complete")
	requireSkillText(t, archive, texts[archive], "so do both without asking", "merging it is their decision", "A local Markdown tracker names no project, so ask once")
}

// Walking a change, the skills call neither a separate guard check, the
// retired task runs and progress files nor the executor setting, and name none
// of the superpowers skills mulix no longer ships.
func TestSkillsCallNoRetiredCommandOrSkill(t *testing.T) {
	retired := append([]string{"mulix guard", "mulix test", "--stage", "ledger", "receipt", "sdd-workspace", "progress-init", "task-done", "task-brief"},
		slices.Concat(retiredSuperpowersSkills, retiredExecutorSkills, retiredRemainingSuperpowersSkills)...)
	for p, text := range mulixSkillTexts(t) {
		for _, name := range retired {
			if strings.Contains(text, name) {
				t.Errorf("%s still names %q", p, name)
			}
		}
	}
}

// Build runs Matt Pocock's thin loop: a fresh context per task,
// `tdd` with the project's test commands, a commit and its record; `/clear` is
// only advice when a context grows too large.
func TestBuildRunsTheThinLoop(t *testing.T) {
	texts := mulixSkillTexts(t)
	build := texts["skills/mulix-build/SKILL.md"]
	for _, want := range []string{"**One ticket:** build it yourself, in this session", "one fresh subagent and one worktree per ticket", "disjoint from each other", "at most three at the same time", `"tdd"`, "the project's own test command", "`mulix task done N`", "`Ruling:", "commit your work", "one two-axis review in verify", "references/review-fix.md", "blocked review"} {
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
