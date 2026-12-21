package quality

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const lightSpecFixture = `# Spec: preserve the requested value

## Problem Statement

Callers lose the value they pass in.

## Acceptance criteria

- **AC-001** The requested value is returned unchanged.
- **AC-002** Errors keep their message.

## Testing Decisions

- **Value seam**: the public operation, called with a literal.

## Assumptions

- **Classification**: light; one module, one task, two criteria.
`

// A light change's spec has four sections and criteria without user stories;
// neither shape passes for the other (ADR 0016).
func TestLightSpecHasItsOwnShape(t *testing.T) {
	got, err := validateLightSpec([]byte(lightSpecFixture))
	want := []Criterion{{ID: "AC-001", Expected: "The requested value is returned unchanged."}, {ID: "AC-002", Expected: "Errors keep their message."}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("validateLightSpec = %+v (%v), want %+v", got, err, want)
	}
	criteria := func(n int) string {
		var list strings.Builder
		for i := range n {
			fmt.Fprintf(&list, "- **AC-%03d** Result %d is returned.\n", i+1, i+1)
		}
		return strings.Replace(lightSpecFixture, "- **AC-001** The requested value is returned unchanged.\n- **AC-002** Errors keep their message.\n", list.String(), 1)
	}
	if got, err := validateLightSpec([]byte(criteria(MaxLightCriteria))); err != nil || len(got) != MaxLightCriteria {
		t.Fatalf("%d criteria are allowed: %d (%v)", MaxLightCriteria, len(got), err)
	}
	for _, tc := range []struct{ name, spec, want string }{
		{"too many criteria", criteria(MaxLightCriteria + 1), "at most 5 acceptance criteria, this spec has 6"},
		{"no criterion", criteria(0), "no acceptance criteria"},
		{"user story", strings.Replace(lightSpecFixture, "- **AC-001** ", "- **AC-001** (US 1) ", 1), "without a user story"},
		{"missing section", strings.Replace(lightSpecFixture, "## Problem Statement\n", "", 1), "a light change's spec sections must be, in order: Problem Statement, Acceptance criteria, Testing Decisions, Assumptions; found:"},
		{"duplicate", strings.Replace(lightSpecFixture, "AC-002", "AC-001", 1), "duplicate acceptance criterion AC-001"},
		{"full spec", nativeSpecFixture, "without a user story"},
	} {
		if _, err := validateLightSpec([]byte(tc.spec)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	if _, err := validateNativeSpec([]byte(lightSpecFixture)); err == nil || !strings.Contains(err.Error(), "(US n)") {
		t.Errorf("a light spec passed for a full one: %v", err)
	}
}
