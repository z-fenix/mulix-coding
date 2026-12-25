package scaffold

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// The spec template is the spec Issue in Matt Pocock's to-spec sections, with
// acceptance criteria as a list on the user stories (ADR 0009).
func TestSpecTemplateUsesMattSpecSections(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/spec-template.md")
	if err != nil {
		t.Fatal(err)
	}
	// Templates follow the checkout's line endings (CRLF on Windows).
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "# Spec: ") {
		t.Error("the spec template should open with its `# Spec: ` Issue title")
	}
	var headings []string
	for line := range strings.SplitSeq(text, "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			headings = append(headings, h)
		}
	}
	if !slices.Equal(headings, quality.SpecSections) {
		t.Errorf("spec template sections = %q, want %q", headings, quality.SpecSections)
	}
	if !regexp.MustCompile(`(?m)^- \*\*AC-001\*\* \(US 1\) `).MatchString(text) {
		t.Error("the spec template should show an acceptance criterion hung on a user story")
	}
	for _, stale := range []string{"mulix-acceptance", "<!--", "FR-001", "Clarifications"} {
		if strings.Contains(text, stale) {
			t.Errorf("the spec template should not carry %q", stale)
		}
	}
	if _, notes, _ := strings.Cut(text, "\n## Further Notes\n"); !strings.Contains(notes, "### Assumptions") || strings.Contains(text, "Classification") {
		t.Error("the spec template records rulings under Further Notes' Assumptions, and no class")
	}
	if _, err := fs.Stat(assets.Templates, "templates/light-spec-template.md"); err == nil {
		t.Error("every change writes the same spec")
	}
}

func TestSpecifySkillAsksThenWrites(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-specify/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Skills follow the checkout's line endings (CRLF on Windows).
	body = []byte(strings.ReplaceAll(string(body), "\r\n", "\n"))
	// Questions are for product decisions; Mulix's bookkeeping is decided and
	// listed under Assumptions for the one delivery confirmation (#57).
	for _, want := range []string{`"grilling" and "domain-modeling"`, "`codebase-design`", "mulix approve", "transition single-task", "transition spec-complete", "Testing Decisions", "Ask only about the product", "never ask it as a question", "under Assumptions", "Reproduce a reported defect", "`diagnosing-bugs`", "under `verification/` in `mulix context show --field scratch-dir`", "**A request over two repositories** gets one change in each, one round of questions and one confirmation"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-specify SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-specify", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
	for _, retired := range []string{"skills/mulix-clarify", "skills/mulix-design", "skills/mulix-using/references/light.md"} {
		if _, err := fs.Stat(assets.Skills, retired); err == nil {
			t.Errorf("%s belongs to a flow mulix no longer has (ADR 0018)", retired)
		}
	}
}

// One flow (ADR 0018): no skill or template sorts changes into classes, names
// the design phase or picks an executor.
func TestSkillsKnowOneFlow(t *testing.T) {
	retired := regexp.MustCompile(`\blight (change|spec|track)\b|light-ready|\bbounded\b|\b[Aa]rchitectural (?:change|spec|track)|design-(skipped|approved)|\bdesign_\w+|design phase|mulix-design|execution_method`)
	for p, text := range mulixSkillTexts(t) {
		if m := retired.FindString(text); m != "" {
			t.Errorf("%s still names %q", p, m)
		}
	}
	const using = "skills/mulix-using/SKILL.md"
	requireSkillText(t, using, mulixSkillTexts(t)[using],
		"Only pure documentation, or a chore that touches no product code, may ship without a registered change",
		"all changes follow one flow", "with a single task, the spec is the task",
		"`spec-complete`, or `single-task` straight to build",
	)
}

// The README, docs/ and what mulix installs describe one flow (AC-030). The ADRs name what
// they decided against, and a history document says at its top that it is one.
func TestDocsKnowOneFlow(t *testing.T) {
	retired := regexp.MustCompile(`(?i)\b(?:light|bounded|architectural) (?:change|spec|track)|design[- ]phase|\breceipts?\b|\bautonom\w+|two-axis-review|seven phase|分级|轻量|有界变更|架构型|设计阶段|design 阶段|=design\b|七阶段|七个阶段|回执|自主`)
	const current = "adr/0018-one-flow-on-matts-skills.md"
	root := filepath.Join("..", "..")
	files := []string{filepath.Join(root, "README.md")}
	for _, dir := range []string{"docs", "assets/templates", "assets/presets", "assets/skills"} {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir)), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "adr" {
				return fs.SkipDir
			}
			if filepath.Ext(p) == ".md" {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		if parts := strings.SplitN(text, "\n\n", 3); len(parts) == 3 && (strings.HasPrefix(parts[1], "> **History.**") || strings.HasPrefix(parts[1], "> **历史记录。**")) && strings.Contains(parts[1], current) {
			continue
		}
		if m := retired.FindString(text); m != "" {
			t.Errorf("%s still describes %q", p, m)
		}
	}
}

// Task cards are the task Issue: title and three sections (ADR 0009).
func TestTaskTemplateAndSkill(t *testing.T) {
	raw, err := fs.ReadFile(assets.Templates, "templates/issue-task-template.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	// The template is the task Issue's skeleton (ADR 0009): its title and
	// three sections; the writing guidance lives in mulix-tasks.
	if !strings.HasPrefix(text, "# [area]: ") {
		t.Error("task cards open with the `<area>: <behavior>` title")
	}
	var sections []string
	for line := range strings.SplitSeq(text, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			sections = append(sections, heading)
		}
	}
	if !slices.Equal(sections, quality.TaskSections) {
		t.Errorf("task card sections = %v, want %v", sections, quality.TaskSections)
	}
	for _, unwanted := range []string{"mulix-tests", "**Blocked by:**", "## Task", "## Parent", "<!--", "--test"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("task cards are a bare skeleton without %q", unwanted)
		}
	}
	if !strings.Contains(text, "- [ ] AC-001 ") || !strings.HasSuffix(text, "\n"+quality.NoBlockers+"\n") {
		t.Error("task cards quote their criteria and default to no blockers")
	}

	body, err := fs.ReadFile(assets.Skills, "skills/mulix-tasks/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Skills follow the checkout's line endings (CRLF on Windows).
	body = []byte(strings.ReplaceAll(string(body), "\r\n", "\n"))
	for _, want := range []string{"single fresh context window", "\n# <area>: <behavior>", "\n- [ ] AC-NNN <the spec's text", quality.NoBlockers, "`## Parent`", "mulix tracker publish", "references/remote.md"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-tasks SKILL.md should mention %s", want)
		}
	}
	// A behavior's tests belong to the task that builds it (ADR 0009); the
	// legacy layout is routed once, in mulix-using's session context.
	if text := strings.Join(strings.Fields(string(body)), " "); !strings.Contains(text, "No ticket only checks") || strings.Contains(text, "legacy") {
		t.Error("mulix-tasks SKILL.md should rule out check-only tasks and leave legacy routing to mulix-using")
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-tasks", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}

func TestArchiveSkillOpensThePR(t *testing.T) {
	body, err := fs.ReadFile(assets.Skills, "skills/mulix-archive/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Archive opens the PR without another question.
	for _, want := range []string{"`pr`", "Summary", "Evidence", "Merge Danger", "mulix tracker close --change", "`/retro`", "Push and open the PR", "mulix integration link"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("mulix-archive SKILL.md should mention %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`\]\((references/[^)#]+)`).FindAllStringSubmatch(string(body), -1) {
		if _, err := fs.Stat(assets.Skills, path.Join("skills/mulix-archive", m[1])); err != nil {
			t.Errorf("linked reference %s is missing: %v", m[1], err)
		}
	}
}

// Once the human says to merge, archive goes through to the cleanup without
// another question; a merge on the platform is closed by the next session, and
// two repositories merge in dependency order (AC-027).
func TestArchiveSkillClosesInOneGo(t *testing.T) {
	const rel = "skills/mulix-archive/SKILL.md"
	text := mulixSkillTexts(t)[rel]
	requireSkillText(t, rel, text,
		"once the human says to merge, do all of this without another question",
		"A PR they merge on the platform is closed, from step 2 on, by the project's next session",
		"over two repositories, first the one the other depends on",
		"[full backstop](references/regression.md) in the background",
		"The PRs of a request over two repositories go to them together, once both are ready",
		"also after the human said to merge: that stands",
	)
	steps := []string{"1. Merge the PR", "2. Start the [full backstop]", "3. [Pay each owed suite]", "4. `mulix state transition archived`", "5. GitHub/GitLab: `mulix tracker close --change ID`", "6. From the main checkout, `mulix cleanup --change ID`"}
	for i := 1; i < len(steps); i++ {
		if before, after := strings.Index(text, steps[i-1]), strings.Index(text, steps[i]); before < 0 || after < before {
			t.Errorf("%s should put %q before %q", rel, steps[i-1], steps[i])
		}
	}
}

// Every phase skill keeps its main path short and links only references that
// ship with it. Those generated from upstream carry its longer text (ADR 0018).
func TestPhaseSkillsStayShortWithResolvableReferences(t *testing.T) {
	for _, name := range []string{"mulix-using", "mulix-specify", "mulix-tasks", "mulix-build", "mulix-verify", "mulix-archive", "mulix-lead"} {
		body, err := fs.ReadFile(assets.Skills, "skills/"+name+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, generated := generatedSkills[name]; generated {
			if words := len(strings.Fields(string(body))); words > 1500 {
				t.Errorf("%s SKILL.md has %d words, want at most 1500", name, words)
			}
		} else if lines := strings.Count(string(body), "\n"); lines > 80 {
			t.Errorf("%s SKILL.md has %d lines, want at most 80", name, lines)
		}
		for _, m := range regexp.MustCompile(`\]\(((?:\.\./)*[^)#:]+\.md)`).FindAllStringSubmatch(string(body), -1) {
			if _, err := fs.Stat(assets.Skills, path.Join("skills", name, m[1])); err != nil {
				t.Errorf("%s links %s, which does not ship: %v", name, m[1], err)
			}
		}
	}
	using, err := fs.ReadFile(assets.Skills, "skills/mulix-using/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`prototype`", "`research`", "scratch-dir", "never a repository branch", "/clear", "mulix handoff", "single-task", "two review subagents, one per axis", "{{SKILLS_DIR}}", "references/session-context.md", "references/shared-rules.md"} {
		if !strings.Contains(string(using), want) {
			t.Errorf("mulix-using should mention %s", want)
		}
	}
}
