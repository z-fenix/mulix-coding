package quality

import (
	"strings"
	"testing"
)

func TestContractAllowsTodoDomainValues(t *testing.T) {
	const old, todo = "The requested value is returned unchanged.", "Creating a todo returns its identifier."
	p := fixture(t)
	put(t, p.Root, p.SpecPath, strings.Replace(specFixture, old, todo, 1))
	put(t, p.Root, p.TasksDir+"/01-value.md", strings.Replace(nativeTaskCard("store: a created todo has an identifier"), old, todo, 1))
	put(t, p.Root, PolicyPath, strings.Replace(policyFixture, "id: unit", "id: todo", 1))
	c, err := LoadContract(p)
	if err != nil {
		t.Fatalf("legitimate todo domain value rejected: %v", err)
	}
	if err := CheckAcceptanceMap(c, []AcceptanceEntry{{Criterion: "AC-001", Suite: "todo", Test: "TODO"}}); err != nil {
		t.Fatal(err)
	}
}
func TestConcreteRecognizesExplicitPlaceholders(t *testing.T) {
	for _, text := range []string{"", "TBD", "TODO", "TODO: define the expected value", "[expected observable outcome]", "[NEEDS CLARIFICATION: retention policy]"} {
		if concrete(text) {
			t.Errorf("placeholder accepted: %q", text)
		}
	}
	for _, text := range []string{"Creating a todo returns its identifier.", "The literal result is TODO.", "[1, 2]", "[\"todo\"]"} {
		if !concrete(text) {
			t.Errorf("observable result rejected: %q", text)
		}
	}
}
