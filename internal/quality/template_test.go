package quality

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

// Every whole policy that the template shows is one that mulix takes, and its
// parts are too (AC-044).
func TestThePoliciesOfTheTemplateLoad(t *testing.T) {
	data, err := fs.ReadFile(assets.Templates, "templates/quality-template.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "```yaml\n")
	var queued, divided, whole int
	for more := true; more; {
		var block string
		block, rest, _ = strings.Cut(rest, "```")
		if strings.HasPrefix(block, "places:") {
			block = "schema: mulix.quality.v1\nbase: origin/main\nqueue: true\n" + block + "suites:\n  - {id: unit, command: [make, test], cwd: ., format: json, timeout_seconds: 60}\n"
		}
		if strings.Contains(block, "impact:") {
			block += "regression: {workflow: ci.yml}\n" // which the text asks for
		}
		if strings.HasPrefix(block, "schema:") {
			root := t.TempDir()
			put(t, root, PolicyPath, block)
			policy, err := LoadPolicy(root)
			if err != nil {
				t.Errorf("%v:\n%s", err, block)
			}
			whole++
			if policy.Queue {
				queued++
			}
			if slices.ContainsFunc(policy.Suites, func(s Suite) bool { return s.Shards > 1 && s.List != nil }) {
				divided++
			}
		}
		_, rest, more = strings.Cut(rest, "```yaml\n")
	}
	if whole < 7 || queued != 2 || divided != 2 {
		t.Fatalf("%d policies, %d with a queue, %d with shards", whole, queued, divided)
	}
}

// The constitution that setup installs approves no merge (AC-034, AC-044).
func TestTheConstitutionTemplateApprovesNothing(t *testing.T) {
	data, err := fs.ReadFile(assets.Templates, "templates/constitution-template.md")
	if err != nil {
		t.Fatal(err)
	}
	if got := standingApproval(string(data)); got != "" {
		t.Fatalf("it approves: %q", got)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n") // as a Windows checkout has it
	_, example, found := strings.Cut(text, "     ## Standing merge approval\n")
	if example, _, _ = strings.Cut(example, "     mulix still asks"); !found || standingApproval("## Standing merge approval\n"+strings.ReplaceAll(example, "     ", "")) == "" {
		t.Fatalf("the example it shows is no approval:\n%s", example)
	}
}
