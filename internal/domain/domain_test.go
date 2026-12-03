package domain

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverReadsGlossaryAndADRLinksFromGuidance(t *testing.T) {
	root := t.TempDir()
	got, err := Discover(root)
	if err != nil || len(got.Glossary) != 0 || len(got.ADRDirs) != 0 || got.Glossary == nil || got.ADRDirs == nil {
		t.Fatalf("missing guidance registers nothing: %+v %v", got, err)
	}
	write(t, root, GuidancePath, strings.Join([]string{
		"Read the [glossary](../GLOSSARY.md#language) and [ADRs](../adr/).",
		"Also [root glossary](../../GLOSSARY.md), [again](../GLOSSARY.md), [context ADRs](../../src/billing/docs/adr).",
		"Ignored: [site](https://example.test/GLOSSARY.md) [abs](/etc/GLOSSARY.md) [escape](../../../GLOSSARY.md)",
		"[control](../../.mulix/GLOSSARY.md) [anchor](#adr) [plan](../PLAN.md) [git](../../.git/adr)",
	}, "\n"))
	got, err = Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"GLOSSARY.md", "docs/GLOSSARY.md"}; !slices.Equal(got.Glossary, want) {
		t.Errorf("glossary = %v, want %v", got.Glossary, want)
	}
	if want := []string{"docs/adr", "src/billing/docs/adr"}; !slices.Equal(got.ADRDirs, want) {
		t.Errorf("adr_dirs = %v, want %v", got.ADRDirs, want)
	}
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(GuidancePath))); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, filepath.FromSlash(GuidancePath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover(root); err == nil {
		t.Fatal("unreadable guidance must fail discovery")
	}
}

func TestSaveAndLoadKeepOnlySafeRegistrations(t *testing.T) {
	root := t.TempDir()
	if got, err := Load(root); err != nil || len(got.Glossary)+len(got.ADRDirs) != 0 {
		t.Fatalf("missing registration is empty: %+v %v", got, err)
	}
	in := Config{Glossary: []string{"docs/GLOSSARY.md", "GLOSSARY.md", "docs/GLOSSARY.md"}, ADRDirs: []string{"docs/adr"}}
	if err := Save(root, in, fileutil.WriteFile); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Glossary, []string{"GLOSSARY.md", "docs/GLOSSARY.md"}) || !slices.Equal(got.ADRDirs, []string{"docs/adr"}) {
		t.Fatalf("saved registration is sorted and deduplicated: %+v", got)
	}
	if err := Save(root, Config{}, fileutil.WriteFile); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(ConfigPath))); !strings.Contains(string(data), `"glossary": []`) {
		t.Fatalf("an empty registration is written explicitly: %s", data)
	}

	for _, unsafe := range []Config{
		{Glossary: []string{"."}},
		{Glossary: []string{"docs/notes.txt"}},
		{Glossary: []string{"../GLOSSARY.md"}},
		{Glossary: []string{"/etc/GLOSSARY.md"}},
		{Glossary: []string{`docs\GLOSSARY.md`}},
		{Glossary: []string{"docs/./GLOSSARY.md"}},
		{ADRDirs: []string{""}},
		{ADRDirs: []string{".."}},
		{ADRDirs: []string{".mulix/adr"}},
		{ADRDirs: []string{".GIT"}},
	} {
		if err := Save(root, unsafe, fileutil.WriteFile); err == nil {
			t.Errorf("Save accepted unsafe %+v", unsafe)
		}
		data := `{"glossary": ` + quote(unsafe.Glossary) + `, "adr_dirs": ` + quote(unsafe.ADRDirs) + `}`
		write(t, root, ConfigPath, data)
		if _, err := Load(root); err == nil {
			t.Errorf("Load accepted unsafe %s", data)
		}
	}
	write(t, root, ConfigPath, `{"glossary": [`)
	if _, err := Load(root); err == nil {
		t.Fatal("Load accepted malformed JSON")
	}
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(ConfigPath))); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, filepath.FromSlash(ConfigPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil {
		t.Fatal("Load accepted an unreadable registration")
	}
}

func quote(list []string) string {
	if list == nil {
		return "[]"
	}
	var parts []string
	for _, s := range list {
		parts = append(parts, `"`+strings.ReplaceAll(s, `\`, `\\`)+`"`)
	}
	return "[" + strings.Join(parts, ",") + "]"
}
