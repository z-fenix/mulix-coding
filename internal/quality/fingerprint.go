package quality

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// Snapshot includes physical project identity: copying a run record into another
// checkout is not evidence that commands ran there.
type Snapshot struct {
	Project       string `yaml:"project" json:"project"`
	Change        string `yaml:"change" json:"change"`
	Contract      string `yaml:"contract" json:"contract"`
	Source        string `yaml:"source" json:"source"`
	Tests         string `yaml:"tests" json:"tests"`
	Revision      string `yaml:"revision,omitempty" json:"revision,omitempty"`
	Karate        string `yaml:"karate,omitempty" json:"karate,omitempty"`
	KarateSources string `yaml:"karate_sources,omitempty" json:"karate_sources,omitempty"`
}

func Digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func excluded(rel string) bool {
	// Runtime output stays out of the implementation hash, even on platforms
	// that resolve case aliases to the same directory.
	if lower := strings.ToLower(rel); lower == ".mulix/.runtime" || strings.HasPrefix(lower, ".mulix/.runtime/") {
		return true
	}
	for _, prefix := range []string{".git", ".superpowers", ".idea", ".mulix/.locks", ".mulix/sessions", ".mulix/.installed"} {
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
	}
	return rel == ".mulix/context.json" || rel == ".mulix/active" || rel == ".mulix/install-state.json"
}
func sourcePaths(p Project) ([]string, string, error) {
	cmd := exec.Command("git", "-C", p.Root, "rev-parse", "--is-inside-work-tree")
	if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) == "true" {
		cmd = exec.Command("git", "-C", p.Root, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ".")
		out, err := cmd.Output()
		if err != nil {
			return nil, "", err
		}
		rev, _ := exec.Command("git", "-C", p.Root, "rev-parse", "--verify", "HEAD").Output()
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), strings.TrimSpace(string(rev)), nil
	}
	var paths []string
	err := filepath.WalkDir(p.Root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(p.Root, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if excluded(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			paths = append(paths, rel)
		}
		return nil
	})
	return paths, "", err
}
func stampKarateSource(h io.Writer, rel string, data []byte) {
	// Bind pathname and length as well as contents; the staged copies have
	// different filesystem modes from their sources by design.
	fmt.Fprintf(h, "%s\x00%d\x00", rel, len(data))
	h.Write(data)
	h.Write([]byte{0})
}

func hashFiles(p Project, paths []string, allowMissing, stampMissing bool, karate io.Writer) (string, error) {
	slices.Sort(paths)
	paths = slices.Compact(paths)
	h := sha256.New()
	for _, rel := range paths {
		runtimeTest := karate != nil && runtimeTestGroup(p, rel) != ""
		if rel == "" || (excluded(rel) && !runtimeTest) {
			continue
		}
		if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", fmt.Errorf("source path escapes project: %q", rel)
		}
		info, err := os.Lstat(filepath.Join(p.Root, filepath.FromSlash(rel)))
		if os.IsNotExist(err) && allowMissing {
			if stampMissing {
				fmt.Fprintf(h, "%s\x00deleted\x00", rel)
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("source input must be a regular non-linked file: %s", rel)
		}
		data, err := ReadProjectFile(p.Root, rel)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%o\x00%d\x00", rel, info.Mode().Perm(), len(data))
		h.Write(data)
		h.Write([]byte{0})
		if runtimeTest {
			stampKarateSource(karate, rel, data)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ArtifactInput identifies an exact file used by a run, not a path resolved
// again when rendering a report.
type ArtifactInput struct {
	Path   string `yaml:"path" json:"path"`
	SHA256 string `yaml:"sha256" json:"sha256"`
}

type contractVersion struct {
	digest string
	// plan is the digest of the spec and the task documents alone.
	plan   string
	inputs []ArtifactInput
	policy Policy
}

func versionContract(p Project, spec []byte, docs []TaskDocument, policyFiles []policyFile, policy Policy) *contractVersion {
	h := sha256.New()
	io.WriteString(h, "mulix.contract.v2\x00")
	v := &contractVersion{policy: policy}
	frame := func(rel string, data []byte) {
		// Length-frame both fields: moving a file or changing any byte
		// changes the contract, independently of the source fingerprint.
		fmt.Fprintf(h, "%d:%s%d:", len(rel), rel, len(data))
		h.Write(data)
		v.inputs = append(v.inputs, ArtifactInput{Path: rel, SHA256: Digest(data)})
	}
	frame(p.SpecPath, spec)
	for _, d := range docs {
		frame(d.Path, d.Markdown)
	}
	v.plan = hex.EncodeToString(h.Sum(nil))
	for _, f := range policyFiles {
		frame(f.Path, f.Data)
	}
	v.digest = hex.EncodeToString(h.Sum(nil))
	return v
}

func isPolicyInput(rel string) bool {
	return rel == PolicyPath || strings.HasPrefix(rel, PolicyDir+"/")
}

// suiteDigest identifies what a suite runs. Its preflight only says whether it
// can: declaring one keeps earlier results valid (ADR 0017).
func suiteDigest(s Suite) string {
	s.Preflight = nil
	data, err := json.Marshal(s)
	if err != nil {
		panic(err) // a Suite holds only strings, numbers and slices of them
	}
	return Digest(append([]byte("mulix.suite.v1\x00"), data...))
}

func suiteDigests(p Policy) map[string]string {
	out := map[string]string{}
	for _, s := range p.Suites {
		out[s.ID] = suiteDigest(s)
	}
	return out
}

func Fingerprint(p Project, c Contract) (Snapshot, error) {
	return fingerprint(p, c, true)
}

func fingerprint(p Project, c Contract, stampMissing bool) (Snapshot, error) {
	var s Snapshot
	root, err := filepath.Abs(p.Root)
	if err != nil {
		return s, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return s, err
	}
	s.Project = Digest([]byte(root))
	s.Change = p.Change
	live, err := LoadContract(p)
	if err != nil {
		return s, err
	}
	if c.version == nil || c.version.digest != live.version.digest || !reflect.DeepEqual(c.version.policy, live.version.policy) {
		return s, fmt.Errorf("the acceptance contract changed after it was read; retry with the current inputs")
	}
	s.Contract = live.version.digest
	paths, rev, err := sourcePaths(p)
	if err != nil {
		return s, err
	}
	// The policy is a contract input; a suite another change adds is not an
	// implementation change.
	paths = slices.DeleteFunc(paths, isPolicyInput)
	s.Revision = rev
	if rev != "" {
		ignored, err := ignoredGoInputs(context.Background(), p, c)
		if err != nil {
			return s, err
		}
		paths = append(paths, ignored...)
	}
	s.Source, err = hashFiles(p, paths, true, stampMissing, nil)
	if err != nil {
		return s, err
	}
	project := p
	project.Root = root
	tests, karateBound, err := fingerprintTestPaths(project, c)
	if err != nil {
		return s, err
	}
	stagedInputs := sha256.New()
	s.Tests, err = hashFiles(p, tests, false, false, stagedInputs)
	if karateBound && err == nil {
		s.KarateSources = hex.EncodeToString(stagedInputs.Sum(nil))
	}
	return s, err
}

// fingerprintTestPaths lists the change's own Karate files. Every other test
// is part of the source.
func fingerprintTestPaths(p Project, c Contract) ([]string, bool, error) {
	for _, suite := range c.Policy().Suites {
		if suite.Format == KarateFormat {
			selection, err := karateInputs(p, suite)
			return append(selection.Features, selection.Helpers...), err == nil, err
		}
	}
	return nil, false, nil
}
