package cliutil

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

type registeredDomain struct {
	Glossary []string `json:"glossary"`
	ADRDirs  []string `json:"adr_dirs"`
}

func readRegisteredDomain(t *testing.T, root string) registeredDomain {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".mulix", "domain.json"))
	if err != nil {
		t.Fatalf("setup should register domain doc locations: %v", err)
	}
	var got registeredDomain
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("domain registration is not JSON: %v\n%s", err, data)
	}
	return got
}

// Setup registers the glossary and ADR locations its domain guidance
// points at, following where the project keeps its glossary.
func TestSetupRegistersDomainDocLocations(t *testing.T) {
	for _, tc := range []struct {
		name         string
		docsGlossary bool
		want         []string
	}{
		{"root glossary", false, []string{"GLOSSARY.md"}},
		{"docs glossary", true, []string{"docs/GLOSSARY.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.docsGlossary {
				writeTestFile(t, filepath.Join(root, "docs", "GLOSSARY.md"), "# Glossary\n")
			}
			for range 2 { // reconfiguring keeps the same registration
				if out, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"); err != nil {
					t.Fatalf("setup: %v %s", err, out)
				}
				got := readRegisteredDomain(t, root)
				if !slices.Equal(got.Glossary, tc.want) || !slices.Equal(got.ADRDirs, []string{"docs/adr"}) {
					t.Fatalf("registered %+v, want glossary %v and adr_dirs [docs/adr]", got, tc.want)
				}
			}
		})
	}
}

// Glossary and ADR writes are part of a change's specify and design
// conversation. Everything else keeps the phase whitelist, and a retired v1
// change gains nothing from the registration.
func TestHookPermitsRegisteredDomainDocsOnlyInSpecifyAndDesign(t *testing.T) {
	root := chdirTemp(t)
	writeTestFile(t, filepath.Join(root, "docs", "GLOSSARY.md"), "# Glossary\n")
	if out, err := runPresetCLI(t, "_setup", "--dir", root, "--host", "claude", "--tracker", "markdown"); err != nil {
		t.Fatalf("setup: %v %s", err, out)
	}
	if out, err := runPresetCLI(t, "new", "domain words"); err != nil {
		t.Fatalf("new: %v %s", err, out)
	}
	id, err := state.Active(root)
	if err != nil {
		t.Fatal(err)
	}
	statePath := state.PathFor(root, id)
	original, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	setState := func(phase string, workflow bool) {
		t.Helper()
		data := regexp.MustCompile(`(?m)^phase: \w+$`).ReplaceAll(original, []byte("phase: "+phase))
		if !workflow {
			data = regexp.MustCompile(`(?m)^workflow: v2\n`).ReplaceAll(data, nil)
		}
		if err := os.WriteFile(statePath, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	decide := func(path string) bool {
		t.Helper()
		out := evaluatePreToolUse(context.Background(), root, hookPayload(t, root, "", "Write", path))
		if out.Cause != nil {
			t.Fatalf("hook for %s failed: %v", path, out.Cause)
		}
		return out.Decision.Allow
	}
	domainDocs := []string{"docs/GLOSSARY.md", filepath.Join(root, "docs", "adr", "0004-new-decision.md")}
	elsewhere := []string{"docs/notes.md", "docs/adr", "src/main.go", "docs/adr/../plan.md", "GLOSSARY.md"}

	for _, phase := range []string{"specify", "design"} {
		setState(phase, true)
		for _, p := range domainDocs {
			if !decide(p) {
				t.Errorf("%s should permit %s", phase, p)
			}
		}
		for _, p := range elsewhere {
			if decide(p) {
				t.Errorf("%s must still deny %s", phase, p)
			}
		}
	}
	for _, phase := range []string{"tasks", "verify"} {
		setState(phase, true)
		for _, p := range domainDocs {
			if decide(p) {
				t.Errorf("%s must deny %s", phase, p)
			}
		}
	}
	setState("specify", false)
	for _, p := range domainDocs {
		out := evaluatePreToolUse(context.Background(), root, hookPayload(t, root, "", "Write", p))
		if out.Decision.Allow || out.Cause == nil || !strings.Contains(out.Cause.Error(), "workflow v1") {
			t.Errorf("a retired v1 change must not gain %s from the registration: %+v", p, out)
		}
	}

	setState("specify", true)
	registration := filepath.Join(root, ".mulix", "domain.json")
	for _, unsafe := range []string{
		`{"glossary": ["."], "adr_dirs": ["."]}`,
		`{"glossary": ["../GLOSSARY.md"], "adr_dirs": [".mulix"]}`,
		`{"glossary": ["docs/GLOSSARY.md"`,
	} {
		writeTestFile(t, registration, unsafe)
		for _, p := range append([]string{"src/main.go", ".mulix/notes.md"}, domainDocs...) {
			if decide(p) {
				t.Errorf("registration %s must not permit %s", unsafe, p)
			}
		}
	}
	if err := os.Remove(registration); err != nil {
		t.Fatal(err)
	}
	for _, p := range domainDocs {
		if decide(p) {
			t.Errorf("without a registration %s must be denied", p)
		}
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
