package state

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func TestSaveThenLoad_RoundTrips(t *testing.T) {
	root := t.TempDir()
	s := flow.New("add-login", "feat/add-login")
	s.SingleTask = true
	s.Approval = &flow.Approval{At: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC), Inputs: quality.AmendmentInputs{
		Spec: quality.ArtifactInput{Path: s.SpecPath, SHA256: strings.Repeat("b", 64)}}}
	s.RecordTaskCommit(2, strings.Repeat("a", 40))

	if err := Save(root, s); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := Load(root, "add-login")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Change != s.Change || loaded.Phase != s.Phase || !reflect.DeepEqual(loaded.Approval, s.Approval) || loaded.SingleTask != s.SingleTask || !maps.Equal(loaded.TaskCommits, s.TaskCommits) {
		t.Fatalf("round trip mismatch: got %+v, want fields from %+v", loaded, s)
	}
	if loaded.UpdatedAt.IsZero() {
		t.Fatal("expected UpdatedAt to be stamped on save")
	}
}

func stateWithMultilineQualityOutput() flow.State {
	s := flow.New("funds-read", "feature/funds-read")
	s.Phase = flow.PhaseBuild
	s.FinalRun = &quality.RunRecord{
		ID: "b21b6220bcce499bb26bb9795a201321", Success: true,
		Suites: []quality.SuiteResult{{
			ID: "ui", Command: []string{"ui-test"}, CWD: ".", Format: "json", ExitCode: 1, Failed: 1,
			Tests:        []quality.TestResult{{Name: "funds does not show old totals", Status: "fail"}},
			StdoutDigest: strings.Repeat("a", 64), StderrDigest: strings.Repeat("b", 64),
			Output: "     <p>diagnostic</p>\n  </section>\n</div>\n    at assertion\n",
		}},
	}
	return s
}

func TestSaveWritesReadableQualityOutput(t *testing.T) {
	for name, output := range map[string]string{
		"uneven spaces": stateWithMultilineQualityOutput().FinalRun.Suites[0].Output,
		"leading tab":   "\tfirst line\nsecond line\n",
		"binary tail":   "\xfffirst line\nsecond line\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			want := stateWithMultilineQualityOutput()
			want.FinalRun.Suites[0].Output = output
			if err := Save(root, want); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(PathFor(root, want.Change))
			if err != nil {
				t.Fatal(err)
			}
			var got flow.State
			if err := yaml.Unmarshal(data, &got); err != nil {
				t.Fatalf("Save wrote unreadable YAML: %v", err)
			}
			if got.FinalRun.Suites[0].Output != output || !reflect.DeepEqual(got.FinalRun, want.FinalRun) {
				t.Fatalf("quality receipt changed after saving: %+v", got.FinalRun)
			}
		})
	}
}

func TestSavePreservesQualityCommandArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
	}{
		{name: "mixed arguments", argv: []string{
			"example", "\tfirst argument\nnext line\n", "", "true", "  spaces  ", "line\r\nnext", "\xffbinary argument\n",
		}},
		{name: "empty list", argv: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := stateWithMultilineQualityOutput()
			want.FinalRun.Suites[0].Command = append([]string{}, tc.argv...)
			root := t.TempDir()
			if err := Save(root, want); err != nil {
				t.Fatalf("could not save command arguments: %v", err)
			}
			if command := want.FinalRun.Suites[0].Command; !reflect.DeepEqual(command, tc.argv) {
				t.Fatalf("save modified its input argv: got %q, want %q", command, tc.argv)
			}
			data, err := os.ReadFile(PathFor(root, want.Change))
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeStateYAML(data)
			if err != nil {
				t.Fatalf("saved argv did not parse directly: %v", err)
			}
			if !reflect.DeepEqual(got.FinalRun, want.FinalRun) {
				t.Fatalf("argv or quality receipt changed after saving: %+v", got.FinalRun)
			}
		})
	}
}

func TestLoadKeepsTheDeclaredIndentOfReadableYAML(t *testing.T) {
	s := stateWithMultilineQualityOutput()
	s.FinalRun.Suites[0].Output = "  expected\n    actual\n"
	readable, err := yaml.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	// These are also valid YAML bytes: the declared indentation is four,
	// and both lines have at least four spaces past the key's column.
	const want = "expected\n  actual\n"
	var direct flow.State
	if err := yaml.Unmarshal(readable, &direct); err != nil {
		t.Fatalf("fixture must be valid YAML: %v", err)
	}
	if direct.FinalRun.Suites[0].Output != want {
		t.Fatal("fixture did not produce the intended explicitly indented scalar")
	}
	root := t.TempDir()
	p := PathFor(root, s.Change)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, readable, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root, s.Change)
	if err != nil {
		t.Fatal(err)
	}
	if got.FinalRun.Suites[0].Output != want {
		t.Fatalf("reading valid YAML changed the diagnostic: got %q, want %q", got.FinalRun.Suites[0].Output, want)
	}
}

func TestLoadRecoversLegacyTestNameWithoutRewritingDiagnosticText(t *testing.T) {
	want := stateWithMultilineQualityOutput()
	suite := &want.FinalRun.Suites[0]
	suite.Command = []string{"bash", "-c", "  first command\nsecond command\n"}
	suite.Tests[0].Name = "  invalid label\nunexpected total\n"
	suite.Output = "  suite log\n- name: |4\n    this line is diagnostic text\n"
	legacy, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var direct flow.State
	if err := yaml.Unmarshal(legacy, &direct); err == nil {
		t.Fatal("fixture did not reproduce the historical indentation error")
	}
	root := t.TempDir()
	p := PathFor(root, want.Change)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root, want.Change)
	if err != nil {
		t.Fatalf("historical receipt with a multiline test name could not be read: %v", err)
	}
	if !reflect.DeepEqual(got.FinalRun, want.FinalRun) {
		t.Fatalf("recovery changed the receipt, including its diagnostic text: %+v", got.FinalRun)
	}
	if err := Save(root, got); err != nil {
		t.Fatal(err)
	}
	fixed, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(fixed, &direct); err != nil || !reflect.DeepEqual(direct.FinalRun, want.FinalRun) {
		t.Fatalf("resaving did not persist a standard, lossless YAML receipt: %v", err)
	}
}

func TestLoadRejectsAdditionalYAMLDocuments(t *testing.T) {
	root := t.TempDir()
	s := flow.New("documents", "")
	if err := Save(root, s); err != nil {
		t.Fatal(err)
	}
	p := PathFor(root, s.Change)
	original, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"---\nextra_document: true\n", "---\n", "---\nbroken: [\n"} {
		if err := os.WriteFile(p, append(bytes.Clone(original), suffix...), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, s.Change); err == nil {
			t.Errorf("Load ignored a trailing YAML document: %q", suffix)
		}
	}
}

func TestLoadRecoversLegacyQualityOutputWithoutChangingEvidence(t *testing.T) {
	want := stateWithMultilineQualityOutput()
	legacy, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var direct flow.State
	if err := yaml.Unmarshal(legacy, &direct); err == nil {
		t.Fatal("expected old encoder to emit the malformed diagnostic fixture")
	}
	root := t.TempDir()
	p := PathFor(root, want.Change)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root, want.Change)
	if err != nil {
		t.Fatalf("Load could not recover the old receipt: %v", err)
	}
	if !reflect.DeepEqual(got.FinalRun, want.FinalRun) || got.Phase != want.Phase || got.VerifyResult != want.VerifyResult {
		t.Fatalf("legacy receipt or workflow changed: %+v", got)
	}
	stillLegacy, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(stillLegacy, legacy) {
		t.Fatalf("read-only recovery modified the file: %v", err)
	}
	if err := Save(root, got); err != nil {
		t.Fatal(err)
	}
	fixed, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(fixed, &direct); err != nil || !reflect.DeepEqual(direct.FinalRun, want.FinalRun) {
		t.Fatalf("resaving did not preserve a readable receipt: %v", err)
	}
}

func TestLoadRecoversLegacyLeadingTabs(t *testing.T) {
	for _, tc := range []struct {
		name, output      string
		mixed, commandTab bool
	}{
		{name: "strip", output: "\tfirst line\nsecond line"},
		{name: "clip tab-only first line", output: "\t\nsecond line\n"},
		{name: "keep", output: "\tfirst line\nsecond line\n\n"},
		{name: "mixed with later explicit indent", output: "\tfirst line\nsecond line\n", mixed: true},
		{name: "legacy sequence item", output: "\tfirst line\nsecond line\n", mixed: true, commandTab: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := stateWithMultilineQualityOutput()
			if tc.mixed {
				tab := stateWithMultilineQualityOutput().FinalRun.Suites[0]
				tab.ID = "tabs"
				if tc.commandTab {
					tab.Command = []string{"example", "\tfirst argument line\nsecond argument line\n"}
				}
				tab.Output = tc.output
				want.FinalRun.Suites = append([]quality.SuiteResult{tab}, want.FinalRun.Suites...)
			} else {
				want.FinalRun.Suites[0].Output = tc.output
			}
			legacy, err := yaml.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeStateYAML(legacy); err == nil || !strings.Contains(err.Error(), "found a tab character") {
				t.Fatalf("fixture did not reproduce the legacy Tab failure: %v", err)
			}
			root := t.TempDir()
			p := PathFor(root, want.Change)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, legacy, 0o600); err != nil {
				t.Fatal(err)
			}
			checkEvidence := func(got flow.State) {
				t.Helper()
				if got.Change != want.Change || got.Phase != want.Phase || got.VerifyResult != want.VerifyResult || !reflect.DeepEqual(got.FinalRun, want.FinalRun) {
					t.Fatalf("legacy Tab recovery changed workflow or receipt bytes: %+v", got.FinalRun)
				}
			}
			got, err := Load(root, want.Change)
			if err != nil {
				t.Fatalf("could not load legacy Tab output: %v", err)
			}
			checkEvidence(got)
			if raw, err := os.ReadFile(p); err != nil || !bytes.Equal(raw, legacy) {
				t.Fatalf("loading rewrote the original legacy state: %v", err)
			}
			if err := Save(root, got); err != nil {
				t.Fatal(err)
			}
			fixed, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := decodeStateYAML(fixed)
			if err != nil {
				t.Fatalf("resaved receipt is not directly readable: %v", err)
			}
			checkEvidence(decoded)
		})
	}
}

func TestLoadRejectsEditedLegacyLeadingTabs(t *testing.T) {
	want := stateWithMultilineQualityOutput()
	want.FinalRun.Suites[0].Output = "\tfirst line\nsecond line\n"
	legacy, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	p := PathFor(root, want.Change)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"# not canonical old emitter output\n", "---\nextra_document: true\n"} {
		altered := append(bytes.Clone(legacy), suffix...)
		if err := os.WriteFile(p, altered, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, want.Change); err == nil {
			t.Fatalf("accepted a noncanonical legacy Tab state with suffix %q", suffix)
		}
		if raw, err := os.ReadFile(p); err != nil || !bytes.Equal(raw, altered) {
			t.Fatalf("failed recovery rewrote the source: %v", err)
		}
	}
}

func TestLoadRejectsNoncanonicalLegacyQualityOutput(t *testing.T) {
	want := stateWithMultilineQualityOutput()
	legacy, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	p := PathFor(root, want.Change)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"unrecognized_field: true\n", "---\nextra_document: true\n", "# not the canonical encoder output\n"} {
		if err := os.WriteFile(p, append(bytes.Clone(legacy), suffix...), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, want.Change); err == nil {
			t.Fatalf("accepted malformed state with extra content %q", suffix)
		}
	}
}

func TestLoad_UnknownFieldFailsClosed(t *testing.T) {
	root := t.TempDir()
	path := PathFor(root, "x")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	bad := []byte("schema: mulix.state.v1\nchange: x\nphase: specify\nverify_failures: 0\narchived: false\ntotally_unknown_field: true\n")
	if err := os.WriteFile(path, bad, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := Load(root, "x"); err == nil {
		t.Fatal("expected Load to fail on unknown field, got nil error")
	}
}

func TestLoad_WrongSchemaVersionFailsClosed(t *testing.T) {
	root := t.TempDir()
	path := PathFor(root, "x")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	bad := []byte("schema: mulix.state.v0\nchange: x\nphase: specify\nverify_failures: 0\narchived: false\n")
	if err := os.WriteFile(path, bad, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := Load(root, "x"); err == nil {
		t.Fatal("expected Load to fail on schema mismatch, got nil error")
	}
}

func TestExists(t *testing.T) {
	root := t.TempDir()
	if Exists(root, "nope") {
		t.Fatal("expected Exists to be false before Save")
	}
	if err := Save(root, flow.New("nope", "")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !Exists(root, "nope") {
		t.Fatal("expected Exists to be true after Save")
	}
}

func TestPathFor_LivesUnderMulixRuntime(t *testing.T) {
	got := filepath.ToSlash(PathFor("/repo", "001-x"))
	if got != "/repo/.mulix/.runtime/001-x/state.yaml" {
		t.Fatalf("PathFor = %s", got)
	}
}

func TestLoad_PointsAtLegacyStateLocation(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "docs", "changes", "001-x", ".runtime", "state.yaml")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("schema: mulix.state.v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(root, "001-x")
	if err == nil || !strings.Contains(err.Error(), "mulix.state.v1") {
		t.Fatalf("expected an error naming the legacy state file, got %v", err)
	}
}

func TestSave_RejectsSymlinkWithoutChangingTarget(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "original.yaml")
	if err := os.WriteFile(original, []byte("keep original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := PathFor(root, "001-x")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := Save(root, flow.New("001-x", "")); err == nil {
		t.Fatal("Save followed a symlink")
	}
	data, err := os.ReadFile(original)
	if err != nil || string(data) != "keep original\n" {
		t.Fatalf("symlink target changed: %q, %v", data, err)
	}
}

func TestSave_RejectsReservedSharedID(t *testing.T) {
	if err := Save(t.TempDir(), flow.New("_shared", "")); err == nil {
		t.Fatal("expected _shared to be rejected as a change id")
	}
}
