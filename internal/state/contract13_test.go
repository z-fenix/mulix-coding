package state

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What a mulix of contract 13 (v0.11.0) recorded of final runs, waivers, owed
// suites and merges is read and written back as it was: a project without a
// merge queue goes on with it (AC-040). The files are states that v0.11.0
// wrote, but for the path of a fixture's program.
func TestStatesOfContract13(t *testing.T) {
	stamp := regexp.MustCompile(`(?m)^updated_at: .*\n`)
	for _, name := range []string{"waived", "owed"} {
		data, err := os.ReadFile(filepath.Join("testdata", "contract-13-"+name+".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		before := strings.ReplaceAll(string(data), "\r\n", "\n")
		root := t.TempDir()
		const id = "2026-12-25-deliver-value"
		path := PathFor(root, id)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(before), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := Load(root, id)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch {
		case name == "waived" && (len(s.FinalRun.UsedWaivers()) != 1 || len(s.BaselineWaivers) != 1):
			t.Errorf("the waiver is lost: %+v", s.BaselineWaivers)
		case name == "owed" && (len(s.FinalRun.OwedSuites()) != 1 || len(s.OwedPayments) != 1 || s.Integration.Approval != nil):
			t.Errorf("the owed suite is lost: %+v", s.OwedPayments)
		}
		if err := Save(root, s); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := stamp.ReplaceAllString(string(after), ""), stamp.ReplaceAllString(before, ""); got != want {
			t.Errorf("%s was written back as another:\n%s", name, got)
		}
	}
}
