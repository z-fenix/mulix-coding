package quality

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const dirSuite = "  - id: %s\n    command: [go, test, -json, ./%s/...]\n    cwd: .\n    format: go-json\n    timeout_seconds: 30\n"

func suiteFile(ids ...string) string {
	out := "suites:\n"
	for _, id := range ids {
		out += strings.ReplaceAll(dirSuite, "%s", id)
	}
	return out
}

func suiteIDs(p Policy) []string {
	var ids []string
	for _, s := range p.Suites {
		ids = append(ids, s.ID)
	}
	return ids
}

// Suites in quality.d follow those of quality.yaml, file by file in name
// order; quality.yaml may hold only the schema.
func TestQualityDirAppendsSuitesByFileName(t *testing.T) {
	root := t.TempDir()
	put(t, root, PolicyPath, policyFixture)
	put(t, root, PolicyDir+"/b.yaml", suiteFile("b1", "b2"))
	put(t, root, PolicyDir+"/a.yaml", suiteFile("a"))
	policy, err := LoadPolicy(root)
	if err != nil || !slices.Equal(suiteIDs(policy), []string{"unit", "a", "b1", "b2"}) {
		t.Fatalf("suites = %v, %v", suiteIDs(policy), err)
	}
	put(t, root, PolicyPath, "schema: mulix.quality.v1\n")
	if policy, err := LoadPolicy(root); err != nil || !slices.Equal(suiteIDs(policy), []string{"a", "b1", "b2"}) {
		t.Fatalf("a schema-only quality.yaml: %v, %v", suiteIDs(policy), err)
	}
	if err := os.RemoveAll(filepath.Join(root, ".mulix", "quality.d")); err != nil {
		t.Fatal(err)
	}
	put(t, root, PolicyDir, suiteFile("a"))
	if _, err := LoadPolicy(root); err == nil || !strings.Contains(err.Error(), ".mulix/quality.d is not a directory") {
		t.Fatalf("a quality.d file was accepted: %v", err)
	}
}

func TestQualityDirRefusesDuplicatesAndStrayEntries(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		setup      func(t *testing.T, root string)
	}{
		{"duplicate across files", `suite "unit" is defined in both .mulix/quality.yaml and .mulix/quality.d/a.yaml`, func(t *testing.T, root string) {
			put(t, root, PolicyDir+"/a.yaml", suiteFile("unit"))
		}},
		{"duplicate between files", `suite "x" is defined in both .mulix/quality.d/a.yaml and .mulix/quality.d/b.yaml`, func(t *testing.T, root string) {
			put(t, root, PolicyDir+"/a.yaml", suiteFile("x"))
			put(t, root, PolicyDir+"/b.yaml", suiteFile("x"))
		}},
		{"another file", ".mulix/quality.d/notes.md is not a regular .yaml file", func(t *testing.T, root string) {
			put(t, root, PolicyDir+"/notes.md", "suites live in the .yaml files\n")
		}},
		{"a directory", ".mulix/quality.d/nested.yaml is not a regular .yaml file", func(t *testing.T, root string) {
			put(t, root, PolicyDir+"/nested.yaml/a.yaml", suiteFile("a"))
		}},
		{"a link", ".mulix/quality.d/link.yaml is not a regular .yaml file", func(t *testing.T, root string) {
			put(t, root, "elsewhere.yaml", suiteFile("a"))
			if err := os.Symlink(filepath.Join(root, "elsewhere.yaml"), filepath.Join(root, ".mulix", "quality.d", "link.yaml")); err != nil {
				t.Skipf("links unavailable: %v", err)
			}
		}},
		{"no suites", ".mulix/quality.d/a.yaml defines no suites", func(t *testing.T, root string) {
			put(t, root, PolicyDir+"/a.yaml", "suites: []\n")
		}},
		{"another field", ".mulix/quality.d/a.yaml", func(t *testing.T, root string) {
			put(t, root, PolicyDir+"/a.yaml", "schema: mulix.quality.v1\n"+suiteFile("a"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, root, PolicyPath, policyFixture)
			if err := os.MkdirAll(filepath.Join(root, ".mulix", "quality.d"), 0755); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, root)
			if _, err := LoadPolicy(root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
		})
	}
}

// Each quality.d file is a contract input of its own, for the native contract
// and the legacy contract version alike.
func TestQualityDirFilesAreContractInputs(t *testing.T) {
	p := nativeApprovalFixture(t)
	before := mustLoadQualityContract(t, p)
	put(t, p.Root, PolicyDir+"/extra.yaml", suiteFile("extra"))
	added := mustLoadQualityContract(t, p)
	want := ArtifactInput{Path: PolicyDir + "/extra.yaml", SHA256: Digest([]byte(suiteFile("extra")))}
	if !slices.Contains(added.native.inputs, want) || added.native.digest == before.native.digest {
		t.Fatalf("quality.d file is not a native contract input: %+v", added.native.inputs)
	}
	if !slices.Equal(planInputs(added.native.inputs), planInputs(before.native.inputs)) {
		t.Fatal("a quality.d file changed the plan inputs")
	}

	legacy := fixture(t)
	c, err := LoadContract(legacy)
	if err != nil {
		t.Fatal(err)
	}
	was, err := ContractVersion(legacy, c)
	if err != nil {
		t.Fatal(err)
	}
	put(t, legacy.Root, PolicyDir+"/extra.yaml", suiteFile("extra"))
	if now, err := ContractVersion(legacy, c); err != nil || now == was {
		t.Fatalf("a quality.d file did not change the legacy contract version: %v", err)
	}
}

// Two branches that each add a quality.d file merge without a conflict.
func TestQualityDirFilesMergeWithoutConflict(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required to merge branches")
	}
	p := Project{Root: t.TempDir()}
	put(t, p.Root, PolicyPath, policyFixture)
	fixtureGit(t, p, "init", "-q", "-b", "main")
	fixtureGit(t, p, "add", "-A")
	fixtureGit(t, p, "commit", "-qm", "base")
	for _, branch := range []string{"left", "right"} {
		fixtureGit(t, p, "checkout", "-qb", branch, "main")
		put(t, p.Root, PolicyDir+"/"+branch+".yaml", suiteFile(branch))
		fixtureGit(t, p, "add", "-A")
		fixtureGit(t, p, "commit", "-qm", branch)
	}
	fixtureGit(t, p, "checkout", "-q", "left")
	fixtureGit(t, p, "merge", "-q", "--no-edit", "right")
	policy, err := LoadPolicy(p.Root)
	if err != nil || !slices.Equal(suiteIDs(policy), []string{"unit", "left", "right"}) {
		t.Fatalf("merged suites = %v, %v", suiteIDs(policy), err)
	}
}
