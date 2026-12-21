package quality

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// retiredSpecTemplate is a project rewrite of the pre-v0.4.0 spec template.
const retiredSpecTemplate = "# Feature Specification: [功能名]\n\n<!--\n  保持章节顺序。\n-->\n\n## Problem Statement\n\n[谁受影响]\n\n## Requirements\n\n- **FR-001**: [可测试的需求]\n\n## Acceptance\n\n```mulix-acceptance\ncriteria:\n  - id: AC-001\n```\n\n## Clarifications\n"

// retiredTaskTemplate is a project rewrite of the pre-v0.4.0 task template.
const retiredTaskTemplate = "## Task 1: [交付的可观察行为]\n\n<!-- 每个任务一个文件 -->\n\n**Blocked by:** none\n\n```mulix-tests\ntasks:\n  - number: 1\n```\n"

func TestShippedTemplatesHaveTheParsedShape(t *testing.T) {
	for name, check := range map[string]func([]byte) []string{
		"spec-template.md":       SpecTemplateProblems,
		"light-spec-template.md": LightSpecTemplateProblems,
		"issue-task-template.md": TaskTemplateProblems,
	} {
		data, err := os.ReadFile(filepath.Join("..", "..", "assets", "templates", name))
		if err != nil {
			t.Fatal(err)
		}
		if problems := check(data); problems != nil {
			t.Errorf("%s: %q", name, problems)
		}
	}
}

func TestTemplateProblemsNameRetiredWriting(t *testing.T) {
	spec := strings.Join(SpecTemplateProblems([]byte(retiredSpecTemplate)), "\n")
	for _, want := range []string{"`Spec: <outcome>`, not \"Feature Specification: [功能名]\"", "a retired `mulix-acceptance` fence", "template comments", "sections must be, in order: Problem Statement, Solution", "User Stories needs", "Acceptance criteria needs"} {
		if !strings.Contains(spec, want) {
			t.Errorf("spec problems lack %q:\n%s", want, spec)
		}
	}
	task := strings.Join(TaskTemplateProblems([]byte(retiredTaskTemplate)), "\n")
	for _, want := range []string{"must open with its H1 title", "a retired `## Task 1: [交付的可观察行为]` heading", "template comments", "a retired `mulix-tests` fence", "sections must be, in order: What to build, Acceptance criteria, Blocked by", "Blocked by needs"} {
		if !strings.Contains(task, want) {
			t.Errorf("task problems lack %q:\n%s", want, task)
		}
	}
}

// Neither spec template passes for the other: a spec written from the wrong one
// would only fail at the phase's exit.
func TestSpecTemplatesAreNotInterchangeable(t *testing.T) {
	light := "# Spec: [结果]\n\n## Problem Statement\n\n[谁受影响]\n\n## Acceptance criteria\n\n- **AC-001** [可观察结果]\n\n## Testing Decisions\n\n- **[Seam]**: [层级]\n\n## Assumptions\n\n- [默认值]\n"
	if problems := LightSpecTemplateProblems([]byte(light)); problems != nil {
		t.Errorf("a project's light skeleton was refused: %q", problems)
	}
	if SpecTemplateProblems([]byte(light)) == nil {
		t.Error("a light skeleton passed for the full spec")
	}
	bad := strings.Replace(light, "- **AC-001** [", "- **AC-001** (US 1) [", 1)
	got := strings.Join(LightSpecTemplateProblems([]byte(bad)), "\n")
	for _, want := range []string{"without a user story", "Acceptance criteria needs a `- **AC-001** …` line"} {
		if !strings.Contains(got, want) {
			t.Errorf("light spec problems lack %q:\n%s", want, got)
		}
	}
}

func TestTemplateProblemsAcceptAProjectSkeleton(t *testing.T) {
	spec := "# Spec: [结果]\n\n> Change: `[slug]`\n\n## Problem Statement\n\n[谁受影响]\n\n## Solution\n\n[做法]\n\n## User Stories\n\n1. 作为[角色]，我想要[能力]。\n\n## Acceptance criteria\n\n- **AC-001** (US 1) [可观察结果]\n\n## Implementation Decisions\n\n- **BC 与接口**: [改哪些 BC]\n\n## Testing Decisions\n\n- **[Seam]**: [层级]\n\n## Out of Scope\n\n- [不做的事]\n\n## Further Notes\n\n### Baseline & Scope\n\n- **Product authority**: [版本]\n\n### Assumptions\n\n- [默认值]\n"
	if problems := SpecTemplateProblems([]byte(spec)); problems != nil {
		t.Errorf("a project spec skeleton was refused: %q", problems)
	}
	task := "# [领域]: [行为]\n\n## What to build\n\n[端到端行为]\n\n```text\nexample\n```\n\n## Acceptance criteria\n\n- [ ] AC-001 [规格原文]\n\n## Blocked by\n\n- [前置任务标题]\n"
	if problems := TaskTemplateProblems([]byte(task)); problems != nil {
		t.Errorf("a project task skeleton was refused: %q", problems)
	}
}

func TestTemplateProblemsCheckLineForms(t *testing.T) {
	spec := "# Spec: [结果]\n\n## Problem Statement\n\n# Stray\n\n## Solution\n\n## User Stories\n\n1. [一]\n2. [二]\n\n## Acceptance criteria\n\n- AC-001 [缺少粗体]\n- **AC-002** (US 3) [引用不存在的故事]\n\n## Implementation Decisions\n\n## Testing Decisions\n\n## Out of Scope\n\n## Further Notes\n"
	got := strings.Join(SpecTemplateProblems([]byte(spec)), "\n")
	for _, want := range []string{"a second H1 \"# Stray\"", "must read `- **AC-NNN** (US n)", "user story US 1 has no acceptance criterion", "user story US 2 has no acceptance criterion", "reference US 3, which is not a user story"} {
		if !strings.Contains(got, want) {
			t.Errorf("spec problems lack %q:\n%s", want, got)
		}
	}
	if SpecTemplateProblems([]byte("no title\n")) == nil {
		t.Error("a spec template without an H1 passed")
	}
	task := "# Task 2: [行为]\n\n## Acceptance criteria\n\n```text\nx\n```\n\nAC-001 [没有复选框]\n\n## What to build\n\n## Blocked by\n\nNone (can start immediately)\n- [前置]\nnone\n"
	got = strings.Join(TaskTemplateProblems([]byte(task)), "\n")
	for _, want := range []string{"without a task number", "only What to build may hold a fenced block", "must read `- [ ] AC-NNN", "sections must be, in order", "What to build needs", "Blocked by lists `- <blocking task title>` lines", "together with"} {
		if !strings.Contains(got, want) {
			t.Errorf("task problems lack %q:\n%s", want, got)
		}
	}
}
