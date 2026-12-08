package quality

import (
	"strings"
	"testing"
)

// nativeSpecFixture is a minimal runtime-issues-v2 spec (ADR 0009).
const nativeSpecFixture = `# Spec: preserve the requested value

## Problem Statement

Callers lose the value they pass in.

## Solution

Return the value unchanged.

## User Stories

1. As a caller, I want my value back unchanged, so that I can rely on it.

## Acceptance criteria

- **AC-001** (US 1) The requested value is returned unchanged.

## Implementation Decisions

- The value module returns its input.

## Testing Decisions

- **Value seam**: the public operation, called with a literal.

## Out of Scope

- Transforming the value.

## Further Notes

### Assumptions

- **Classification**: bounded; one module, no public interface change.
`

func TestValidateNativeSpec_AcceptsMattShapedSpec(t *testing.T) {
	spec := strings.Replace(nativeSpecFixture, "## Acceptance criteria\n\n- **AC-001** (US 1) The requested value is returned unchanged.\n",
		"## Acceptance criteria\n\nEach criterion names the stories it proves.\n\n- **AC-001** (US 1) The requested value is returned unchanged.\n- **AC-002** (US 1, US 2) Errors keep their message.\n", 1)
	spec = strings.Replace(spec, "so that I can rely on it.\n", "so that I can rely on it.\n2. As a caller, I want errors kept, so that I can report them.\n", 1)
	spec = strings.Replace(spec, "## Problem Statement\n", "<!-- mulix:issue:0123abcd:spec -->\n\n## Problem Statement\n", 1)
	spec = strings.Replace(spec, "- The value module returns its input.\n", "- The value module returns its input:\n\n```go\nfunc Value(v int) int { return v }\n```\n", 1)
	got, err := validateNativeSpec([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	want := []Criterion{
		{ID: "AC-001", Requirement: "US 1", Expected: "The requested value is returned unchanged."},
		{ID: "AC-002", Requirement: "US 1, US 2", Expected: "Errors keep their message."},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("criteria = %#v, want %#v", got, want)
	}
}

func TestValidateNativeSpec_RefusesOffShapeSpecs(t *testing.T) {
	replace := func(old, new string) string {
		if !strings.Contains(nativeSpecFixture, old) {
			t.Fatalf("fixture lacks %q", old)
		}
		return strings.Replace(nativeSpecFixture, old, new, 1)
	}
	for _, tc := range []struct{ name, spec, want string }{
		{"no title", strings.TrimPrefix(nativeSpecFixture, "# Spec: preserve the requested value\n\n"), "H1 title"},
		{"title without Spec prefix", replace("# Spec: preserve", "# Feature Specification: preserve"), "Spec: "},
		{"placeholder title", replace("# Spec: preserve the requested value", "# Spec: [FEATURE NAME]"), "Spec: "},
		{"second H1", replace("## Solution", "# Solution"), "one H1"},
		{"missing section", replace("## Out of Scope\n\n- Transforming the value.\n\n", ""), "sections"},
		{"extra section", replace("## Solution", "## Requirements\n\n- FR-001: x\n\n## Solution"), "sections"},
		{"renamed section", replace("## Testing Decisions", "## Testing Decisions XX"), "sections"},
		{"template comment", replace("## Solution\n", "<!-- Write the solution. -->\n## Solution\n"), "comment"},
		{"acceptance fence", replace("## Implementation Decisions", "```mulix-acceptance\ncriteria: []\n```\n\n## Implementation Decisions"), "mulix-acceptance"},
		{"malformed criterion", replace("- **AC-001** (US 1)", "- AC-001 (US 1)"), "AC-NNN"},
		{"criterion without story", replace("- **AC-001** (US 1)", "- **AC-001** (FR-001)"), "AC-NNN"},
		{"unknown story", replace("(US 1)", "(US 2)"), "US 2"},
		{"story without criterion", replace("rely on it.\n", "rely on it.\n2. As an operator, I want logs, so that I can debug.\n"), "US 2"},
		{"duplicate criterion", replace("returned unchanged.\n", "returned unchanged.\n- **AC-001** (US 1) Again.\n"), "duplicate"},
		{"placeholder criterion", replace("The requested value is returned unchanged.", "TBD"), "AC-001"},
		{"no criteria", replace("- **AC-001** (US 1) The requested value is returned unchanged.\n", ""), "no acceptance criteria"},
		{"no stories", replace("1. As a caller, I want my value back unchanged, so that I can rely on it.\n", ""), "no user stories"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateNativeSpec([]byte(tc.spec)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateNativeSpec error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestValidateSpec_ChoosesFormatByLayout(t *testing.T) {
	native := Project{Root: t.TempDir(), Change: "001-x", SpecPath: ".mulix/.runtime/001-x/spec.md", TasksDir: ".mulix/.runtime/001-x/issues"}
	put(t, native.Root, native.SpecPath, nativeSpecFixture)
	if _, err := ValidateSpec(native); err != nil {
		t.Fatalf("native spec: %v", err)
	}
	put(t, native.Root, native.SpecPath, specFixture)
	if _, err := ValidateSpec(native); err == nil {
		t.Fatal("a native change accepted a mulix-acceptance spec")
	}
	legacy := Project{Root: t.TempDir(), Change: "001-x", SpecPath: "docs/specs/001-x/spec.md", TasksPath: "docs/changes/001-x/tasks.md"}
	put(t, legacy.Root, legacy.SpecPath, specFixture)
	if _, err := ValidateSpec(legacy); err != nil {
		t.Fatalf("legacy spec: %v", err)
	}
}

func TestSplitTitle(t *testing.T) {
	for _, tc := range []struct{ name, md, title, header, body string }{
		{"lf", "# Spec: x\n\n## A\n", "Spec: x", "# Spec: x\n\n", "## A\n"},
		{"crlf and extra blanks", "# Spec: x \r\n\r\n\r\n## A\r\n", "Spec: x", "# Spec: x \r\n\r\n\r\n", "## A\r\n"},
		{"title only", "# Spec: x", "Spec: x", "# Spec: x", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			title, header, body, ok := SplitTitle(tc.md)
			if !ok || title != tc.title || header != tc.header || body != tc.body || header+body != tc.md {
				t.Fatalf("SplitTitle = %q %q %q %v", title, header, body, ok)
			}
		})
	}
	for _, md := range []string{"", "## Task 1: x\n", "#Spec\n", "# \n", "text\n# Spec: x\n"} {
		if _, _, _, ok := SplitTitle(md); ok {
			t.Errorf("SplitTitle(%q) found a title", md)
		}
	}
}
