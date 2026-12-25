// Package quality implements local, source-bound test execution and acceptance
// contracts. Recorded runs reduce accidental false claims; they are not
// signatures or a sandbox against a writer who controls the project filesystem.
package quality

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"gopkg.in/yaml.v3"
)

const PolicyPath = ".mulix/quality.yaml"

// PolicyDir holds further suites, read in file-name order after those of
// PolicyPath. Concurrent changes that each add a file there merge without
// conflicts.
const PolicyDir = ".mulix/quality.d"

type Project struct {
	Root, Change, SpecPath string
	TasksDir, ReportPath   string
	TaskSet                *TaskSet
	// SingleTask makes the spec the plan's one task: TasksDir then holds no
	// card.
	SingleTask bool
	// Waivers are the human's recorded waivers of failures the change's base
	// commit has too (ADR 0015).
	Waivers []BaselineWaiver
	// Owed are the suites a human let the change merge without (ADR 0017).
	Owed []OwedSuite
	// Target is the full ref of the branch the change merges into, once it is
	// recorded, and TargetBefore the commit a local one was at when the change
	// was prepared for it.
	Target, TargetBefore string
}
type Criterion struct {
	ID          string `yaml:"id" json:"id"`
	Requirement string `yaml:"requirement" json:"requirement"`
	Expected    string `yaml:"expected" json:"expected"`
}

// Contract is what a change has to prove: the acceptance criteria of its spec,
// the active tasks of its plan in order, and the quality policy that runs.
type Contract struct {
	Criteria []Criterion
	Tasks    []int

	// version is the exact version parsed. A run must not bind a newer
	// on-disk version to what it judged.
	version *contractVersion
	// The final run's acceptance mapping.
	acceptance []AcceptanceEntry
	// The tests a baseline run repeats (ADR 0015).
	named []TestRef
	// The final run's tests that suites selecting by impact must run: those
	// the mapping names there (ADR 0015).
	included []TestRef
	// The waivers the final run may pass on (ADR 0015).
	waivers []BaselineWaiver
	// The suites the final run leaves out (ADR 0017), and under a merge queue
	// those whose environment is missing here (ADR 0020).
	owed    []OwedSuite
	missing []MissingSuite
}

// TestRef names one test: the policy suite that emits it and its exact
// identity in that suite's results.
type TestRef struct {
	Suite string `yaml:"suite" json:"suite"`
	Test  string `yaml:"test" json:"test"`
}
type Suite struct {
	ID             string        `yaml:"id" json:"id"`
	Command        []string      `yaml:"command,omitempty" json:"command,omitempty"`
	CWD            string        `yaml:"cwd,omitempty" json:"cwd,omitempty"`
	Format         string        `yaml:"format" json:"format"`
	TimeoutSeconds int           `yaml:"timeout_seconds" json:"timeout_seconds"`
	Karate         *KaratePolicy `yaml:"karate,omitempty" json:"karate,omitempty"`
	// Impact marks a suite that selects its tests by the change (ADR 0015).
	Impact *Impact `yaml:"impact,omitempty" json:"impact,omitempty"`
	// Preflight checks the environment this suite alone needs. Without it a
	// human may let the change owe the suite until it merged (ADR 0017).
	// suiteDigest leaves it out: it changes no result.
	Preflight *Preflight `yaml:"preflight,omitempty" json:"preflight,omitempty"`
	// List prints what the suite runs, one name per line, and Shards is how
	// many parts of it may run at the same time (ADR 0020).
	List   []string `yaml:"list,omitempty" json:"list,omitempty"`
	Shards int      `yaml:"shards,omitempty" json:"shards,omitempty"`
	// EveryChange marks a suite that every change runs whole in its own final
	// run, although a merge queue runs every suite later (ADR 0020).
	EveryChange bool `yaml:"every_change,omitempty" json:"every_change,omitempty"`
	// regression marks the regression command run as a suite.
	regression bool
}
type Policy struct {
	Schema string `yaml:"schema" json:"schema"`
	// Base names the target branch, e.g. origin/main; the change is compared
	// with the commit where it left that branch (ADR 0015).
	Base string `yaml:"base,omitempty" json:"base,omitempty"`
	// Preflight is declared only in quality.yaml (ADR 0013); a suite may
	// declare its own.
	Preflight *Preflight `yaml:"preflight,omitempty" json:"preflight,omitempty"`
	// Regression is the full backstop a change needs before it archives,
	// when its final run need not run every test (ADR 0015).
	Regression *Regression `yaml:"regression,omitempty" json:"regression,omitempty"`
	// Parallel groups the suites that the final run may run at the same time,
	// by ID (ADR 0019); any other runs alone. It is declared only in
	// quality.yaml.
	Parallel [][]string `yaml:"parallel,omitempty" json:"parallel,omitempty"`
	// Queue puts a merge queue before the target branch (ADR 0020): a change's
	// own final run proves only the change, and the queue runs every test of
	// every suite before anything merges.
	Queue bool `yaml:"queue,omitempty" json:"queue,omitempty"`
	// Prepare readies the queue's checkout for the suites, after every move to
	// another commit.
	Prepare *Preflight `yaml:"prepare,omitempty" json:"prepare,omitempty"`
	// Places are where the queue may run instead of on this machine, by name.
	Places map[string]Place `yaml:"places,omitempty" json:"places,omitempty"`
	// Sensitive are the paths a change may touch only when a human approves
	// its merge on its own.
	Sensitive []string `yaml:"sensitive,omitempty" json:"sensitive,omitempty"`
	Suites    []Suite  `yaml:"suites" json:"suites"`
}

// Preflight is the project's own check that the environment a verification
// needs is up: databases, ports, buckets, toolchains (ADR 0013). `mulix
// verify` runs it under the verification lock, before it invalidates the previous
// result; a failing preflight is an environment failure, not a test result,
// and leaves the change's state untouched.
type Preflight struct {
	Command        []string `yaml:"command" json:"command"`
	CWD            string   `yaml:"cwd,omitempty" json:"cwd,omitempty"`
	TimeoutSeconds int      `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
}

// DefaultPreflightTimeout bounds a preflight that declares no timeout, and
// DefaultPrepareTimeout a prepare command: it may install dependencies.
const (
	DefaultPreflightTimeout = 120
	DefaultPrepareTimeout   = 1800
)

func ReadProjectFile(root, rel string) ([]byte, error) {
	p, err := fileutil.ControlPath(root, rel, false)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}
func decodeStrict(data []byte, value any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(value); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("exactly one YAML document is required")
	}
	return nil
}

// Block extracts exactly one explicitly tagged YAML fence. Ordinary examples
// inside another Markdown fence do not count as machine-readable contracts.
func Block(md []byte, tag string, value any) error {
	var blocks []string
	var fence string
	var selected bool
	var lines []string
	for _, line := range strings.Split(string(md), "\n") {
		line = strings.TrimSuffix(line, "\r")
		t := strings.TrimSpace(line)
		if fence == "" {
			if marker := fenceStart(t); marker != "" {
				fence = marker
				selected = strings.TrimSpace(t[len(marker):]) == tag
				lines = nil
			}
		} else if fenceEnd(t, fence) {
			if selected {
				// Every captured line ended before the closing fence. Retain its
				// final newline so YAML |+/>+ scalars keep their declared value.
				blocks = append(blocks, strings.Join(lines, "\n")+"\n")
			}
			fence = ""
			selected = false
		} else if selected {
			lines = append(lines, line)
		}
	}
	if len(blocks) != 1 || (selected && fence != "") {
		return fmt.Errorf("expected exactly one complete %s YAML fence", tag)
	}
	if err := decodeStrict([]byte(blocks[0]), value); err != nil {
		return fmt.Errorf("%s: %w", tag, err)
	}
	return nil
}
func concrete(s string) bool {
	t := strings.TrimSpace(s)
	upper := strings.ToUpper(t)
	if t == "" {
		return false
	}
	for _, marker := range []string{"TBD", "TODO", "NEEDS CLARIFICATION"} {
		if upper == marker || strings.HasPrefix(upper, marker+":") || strings.Contains(upper, "["+marker) {
			return false
		}
	}
	// A whole bracketed template slot is a placeholder; a literal JSON array
	// can be an independently observable expected result. Domain words such as
	// todo in ordinary prose are not placeholder markers.
	return !(strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") && !json.Valid([]byte(t)))
}

// ValidateSpec reads a change's acceptance criteria from its spec.
func ValidateSpec(p Project) ([]Criterion, error) {
	data, err := ReadProjectFile(p.Root, p.SpecPath)
	if err != nil {
		return nil, err
	}
	return validateNativeSpec(data)
}

// LoadContract reads the change's plan, spec and quality policy, and checks
// them against each other.
func LoadContract(p Project) (Contract, error) {
	_, c, err := readContract(p)
	return c, err
}

func SafeDir(root, rel string) (string, error) {
	if rel == "." {
		return filepath.Abs(root)
	}
	if rel == "" || filepath.IsAbs(rel) || strings.ContainsAny(rel, `\:`) {
		return "", fmt.Errorf("invalid suite cwd %q", rel)
	}
	p, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("invalid suite cwd %q", rel)
		}
		p = filepath.Join(p, part)
		info, err := os.Lstat(p)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("suite cwd is not a physical directory: %s", p)
		}
	}
	return p, nil
}

// Policy is the one parsed with the contract, not a second read of a file
// that may have changed. A contract that was never loaded has none.
func (c Contract) Policy() Policy {
	if c.version == nil {
		return Policy{}
	}
	return c.version.policy
}

func LoadPolicy(root string) (Policy, error) {
	files, err := readPolicyFiles(root)
	if err != nil {
		return Policy{}, err
	}
	return parsePolicyFiles(root, files)
}

type policyFile struct {
	Path string
	Data []byte
}

// readPolicyFiles reads PolicyPath, then each file in PolicyDir by name. A
// file there that is not a regular .yaml file is refused, not skipped.
func readPolicyFiles(root string) ([]policyFile, error) {
	data, err := ReadProjectFile(root, PolicyPath)
	if err != nil {
		return nil, fmt.Errorf("quality policy: %w", err)
	}
	files := []policyFile{{Path: PolicyPath, Data: data}}
	// Reading PolicyPath checked that .mulix is a directory, not a link.
	dir := filepath.Join(root, filepath.FromSlash(PolicyDir))
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return files, nil
	}
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%s is not a directory", PolicyDir)
	}
	if err != nil {
		return nil, fmt.Errorf("quality policy: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("quality policy: %w", err)
	}
	for _, entry := range entries {
		rel := PolicyDir + "/" + entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".yaml") {
			return nil, fmt.Errorf("quality policy: %s is not a regular .yaml file; %s holds only suite files", rel, PolicyDir)
		}
		data, err := ReadProjectFile(root, rel)
		if err != nil {
			return nil, fmt.Errorf("quality policy: %w", err)
		}
		files = append(files, policyFile{Path: rel, Data: data})
	}
	return files, nil
}

// parsePolicyFiles appends each PolicyDir file's suites to those of
// PolicyPath. A suite ID names one suite across all the files.
func parsePolicyFiles(root string, files []policyFile) (Policy, error) {
	var p Policy
	if err := decodeStrict(files[0].Data, &p); err != nil {
		return p, err
	}
	origin := map[string]string{}
	for _, s := range p.Suites {
		origin[s.ID] = files[0].Path
	}
	for _, f := range files[1:] {
		var more struct {
			Suites []Suite `yaml:"suites"`
		}
		if err := decodeStrict(f.Data, &more); err != nil {
			return p, fmt.Errorf("%s: %w", f.Path, err)
		}
		if len(more.Suites) == 0 {
			return p, fmt.Errorf("%s defines no suites", f.Path)
		}
		for _, s := range more.Suites {
			if at, ok := origin[s.ID]; ok {
				return p, fmt.Errorf("suite %q is defined in both %s and %s", s.ID, at, f.Path)
			}
			origin[s.ID] = f.Path
		}
		p.Suites = append(p.Suites, more.Suites...)
	}
	return validatePolicy(root, p)
}

func validatePolicy(root string, p Policy) (Policy, error) {
	if p.Schema != "mulix.quality.v1" || len(p.Suites) == 0 {
		return p, fmt.Errorf("quality policy needs schema mulix.quality.v1 and at least one suite")
	}
	if pf := p.Preflight; pf != nil {
		if err := pf.validate(root, "quality policy"); err != nil {
			return p, err
		}
	}
	if p.Prepare != nil {
		if err := p.Prepare.validateCommand(root, "quality policy prepare", 7200, DefaultPrepareTimeout); err != nil {
			return p, err
		}
	}
	if err := p.validatePlaces(root); err != nil {
		return p, err
	}
	if len(p.Sensitive) > 0 {
		if err := validatePatterns("sensitive", p.Sensitive); err != nil {
			return p, fmt.Errorf("quality policy: %w", err)
		}
	}
	if strings.HasPrefix(p.Base, "-") || strings.ContainsAny(p.Base, " \t\r\n") {
		return p, fmt.Errorf("quality policy base %q must name the target branch, e.g. origin/main", p.Base)
	}
	// Before what asks for the settings a queue takes the place of.
	if err := p.validateQueue(); err != nil {
		return p, err
	}
	if p.Regression != nil {
		if err := p.Regression.validate(root, p.Base); err != nil {
			return p, err
		}
	}
	seen := map[string]bool{}
	karate := false
	for i := range p.Suites {
		s := &p.Suites[i]
		if !validSuite(*s) || seen[s.ID] {
			return p, fmt.Errorf("invalid suite %q: use Go/JSON argv or a typed Karate version and SHA-256", s.ID)
		}
		seen[s.ID] = true
		if err := s.validateShards(); err != nil {
			return p, err
		}
		if s.Impact != nil {
			if s.Format != "json" {
				return p, fmt.Errorf("suite %s declares impact, but only a json suite can report its scope", s.ID)
			}
			if err := s.Impact.validate(); err != nil {
				return p, fmt.Errorf("suite %s: %w", s.ID, err)
			}
			if p.Base == "" {
				return p, fmt.Errorf("suite %s declares impact, so %s needs base: the target branch the change is compared with, e.g. origin/main", s.ID, PolicyPath)
			}
			// Selected suites leave tests out of the final run, so something
			// else must run them all before the change archives.
			if p.Regression == nil {
				return p, fmt.Errorf("suite %s declares impact, so the final run need not run every test; %s needs regression: the GitHub workflow, the local command or both that run every test once the change merged", s.ID, PolicyPath)
			}
		}
		if s.Preflight != nil {
			if s.Format == KarateFormat {
				return p, fmt.Errorf("suite %s declares a preflight, but Karate scenarios belong to the change and cannot wait until it merged; use the policy's own preflight", s.ID)
			}
			if p.Base == "" {
				return p, fmt.Errorf("suite %s declares a preflight, so %s needs base: the target branch the suite runs on after the merge when a change owes it, e.g. origin/main", s.ID, PolicyPath)
			}
			if err := s.Preflight.validate(root, "suite "+s.ID); err != nil {
				return p, err
			}
		}
		if s.Format == KarateFormat {
			if karate {
				return p, fmt.Errorf("only one Karate suite may own the change's tests directory")
			}
			karate = true
		} else if _, err := SafeDir(root, s.CWD); err != nil {
			return p, err
		}
		if s.TimeoutSeconds < 0 || s.TimeoutSeconds > 7200 {
			return p, fmt.Errorf("suite %s timeout must be 1..7200 seconds (0 uses 300)", s.ID)
		}
		if s.TimeoutSeconds == 0 {
			s.TimeoutSeconds = 300
		}
	}
	return p, p.validateParallel()
}

func (p Policy) validateParallel() error {
	named := map[string]bool{}
	for i, group := range p.Parallel {
		if len(group) < 2 {
			return fmt.Errorf("parallel group %d needs at least two suites that may run at the same time", i+1)
		}
		for _, id := range group {
			if _, ok := p.suite(id); !ok {
				return fmt.Errorf("parallel names suite %q, which the quality policy does not define", id)
			}
			if named[id] {
				return fmt.Errorf("parallel names suite %s more than once", id)
			}
			named[id] = true
		}
	}
	return nil
}

// groupOf returns the suites that run at the same time as suite id, itself
// included, in the policy's order.
func (p Policy) groupOf(id string) []Suite {
	group := []string{id}
	for _, declared := range p.Parallel {
		if slices.Contains(declared, id) {
			group = declared
		}
	}
	return slices.DeleteFunc(slices.Clone(p.Suites), func(s Suite) bool { return !slices.Contains(group, s.ID) })
}
