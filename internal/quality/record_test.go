package quality

import (
	"os/exec"
	"strings"
	"testing"
)

// TestRecordOnlyChangeAllowsOnlyTheChangesRecord: a revision that adds only
// the change's runtime record keeps a verification current; anything else,
// including another change's runtime, does not.
func TestRecordOnlyChangeAllowsOnlyTheChangesRecord(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for revision checks")
	}
	p := Project{Root: t.TempDir(), Change: "demo"}
	fixtureGit(t, p, "init", "-q")
	commit := func(rel, body string) string {
		t.Helper()
		put(t, p.Root, rel, body)
		fixtureGit(t, p, "add", "-A")
		fixtureGit(t, p, "commit", "-qm", rel)
		out, err := exec.Command("git", "-C", p.Root, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	verified := commit("value.go", "package fixture\n")
	record := commit(".mulix/.runtime/demo/spec.md", "# Spec\n")
	other := commit(".mulix/.runtime/other/spec.md", "# Other\n")
	source := commit("value.go", "package fixture // changed\n")

	for _, tc := range []struct {
		name, a, b string
		want       bool
	}{
		{"same revision", verified, verified, true},
		{"the change's record", verified, record, true},
		{"another change's runtime", record, other, false},
		{"source", other, source, false},
		{"not a revision", verified, "HEAD", false},
	} {
		got, err := RecordOnlyChange(t.Context(), p, tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}

	recorded := Snapshot{Change: "demo", Source: "s", Revision: verified}
	moved := recorded
	moved.Revision = record
	if !currentSnapshot(t.Context(), p, recorded, moved) {
		t.Error("a record-only revision should keep the verification current")
	}
	moved.Source = "changed"
	if currentSnapshot(t.Context(), p, recorded, moved) {
		t.Error("changed inputs kept the verification current")
	}
	moved = recorded
	moved.Revision = source
	if currentSnapshot(t.Context(), p, recorded, moved) {
		t.Error("a source revision kept the verification current")
	}
}
