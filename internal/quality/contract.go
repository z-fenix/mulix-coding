// Package quality implements local, source-bound test execution and acceptance
// contracts. Receipts reduce accidental false claims; they are not signatures
// or a sandbox against a writer who controls the project filesystem.
package quality

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
	Root, Change, SpecPath, TasksPath string
	TasksDir, ReportPath, DesignPath  string
	AmendedContract                   string
	RetainedTasks                     []int
	TaskSet                           *TaskSet
	// SingleTask derives a native plan's one task from the spec (ADR 0010):
	// TasksDir then holds no card.
	SingleTask bool
	// Light is a single-task plan that takes no task receipts and whose spec
	// has the light shape (ADR 0016).
	Light bool
	// Waivers are the human's recorded waivers of failures the change's base
	// commit has too (ADR 0015).
	Waivers []BaselineWaiver
	// Owed are the suites a human let the change merge without (ADR 0017).
	Owed []OwedSuite
}
type Criterion struct {
	ID          string `yaml:"id" json:"id"`
	Requirement string `yaml:"requirement" json:"requirement"`
	Expected    string `yaml:"expected" json:"expected"`
}
type Task struct {
	Number int    `yaml:"number" json:"number"`
	Kind   string `yaml:"kind" json:"kind"`
	Reason string `yaml:"reason,omitempty" json:"reason,omitempty"`
}
type Case struct {
	ID        string `yaml:"id" json:"id"`
	Criterion string `yaml:"criterion" json:"criterion"`
	Task      int    `yaml:"task" json:"task"`
	Point     string `yaml:"point" json:"point"`
	Given     string `yaml:"given" json:"given"`
	When      string `yaml:"when" json:"when"`
	Then      string `yaml:"then" json:"then"`
	Suite     string `yaml:"suite" json:"suite"`
	Test      string `yaml:"test" json:"test"`
	File      string `yaml:"file" json:"file"`
}
type Contract struct {
	Criteria    []Criterion `yaml:"criteria" json:"criteria"`
	Tasks       []Task      `yaml:"tasks" json:"tasks"`
	Cases       []Case      `yaml:"cases" json:"cases"`
	VerifyCases []Case      `yaml:"verify_cases,omitempty" json:"verify_cases,omitempty"`

	// Native contracts retain the exact version actually parsed. Receipts
	// must not bind a newer on-disk version to an older case selection.
	native *nativeContractVersion
	// light marks a light change's contract: its tests have no receipts.
	light bool
	// A native run adds what it was asked to prove: a task run's reason (its
	// tests are its Cases), the final run's acceptance mapping.
	runReason  string
	acceptance []AcceptanceEntry
	// The tests a baseline run repeats (ADR 0015).
	named []TestRef
	// The final run's tests that suites selecting by impact must run: those
	// the change names there (ADR 0015).
	included []TestRef
	// The waivers the final run may pass on (ADR 0015).
	waivers []BaselineWaiver
	// The suites the final run leaves out (ADR 0017).
	owed []OwedSuite
}
type testMatrix struct {
	Tasks       []Task `yaml:"tasks"`
	Cases       []Case `yaml:"cases"`
	VerifyCases []Case `yaml:"verify_cases"`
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
	Suites     []Suite     `yaml:"suites" json:"suites"`
}

// Preflight is the project's own check that the environment a verification
// needs is up: databases, ports, buckets, toolchains (ADR 0013). `mulix
// verify` runs it under the machine lock, before it invalidates the previous
// result; a failing preflight is an environment failure, not a test result,
// and leaves the change's state untouched.
type Preflight struct {
	Command        []string `yaml:"command" json:"command"`
	CWD            string   `yaml:"cwd,omitempty" json:"cwd,omitempty"`
	TimeoutSeconds int      `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
}

// DefaultPreflightTimeout bounds a preflight that declares no timeout.
const DefaultPreflightTimeout = 120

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

var frPattern = regexp.MustCompile(`\bFR-[0-9]{3,}\b`)
var acPattern = regexp.MustCompile(`^AC-[0-9]{3,}$`)
var casePattern = regexp.MustCompile(`^TC-[0-9]{3,}$`)

// ValidateSpec reads a change's acceptance criteria. A native change's spec
// uses the Matt-shaped format (ADR 0009); a legacy single-file change keeps
// its mulix-acceptance fence and FR requirements.
func ValidateSpec(p Project) ([]Criterion, error) {
	data, err := ReadProjectFile(p.Root, p.SpecPath)
	if err != nil {
		return nil, err
	}
	return validateSpecFor(p, data)
}

func validateSpecFor(p Project, data []byte) ([]Criterion, error) {
	switch {
	case p.Light:
		return validateLightSpec(data)
	case p.TasksDir != "":
		return validateNativeSpec(data)
	}
	return validateLegacySpec(data)
}

func validateLegacySpec(data []byte) ([]Criterion, error) {
	var spec struct {
		Criteria []Criterion `yaml:"criteria"`
	}
	if err := Block(data, "mulix-acceptance", &spec); err != nil {
		return nil, err
	}
	if len(spec.Criteria) == 0 {
		return nil, fmt.Errorf("acceptance criteria are empty")
	}
	ids := map[string]bool{}
	covered := map[string]bool{}
	for _, c := range spec.Criteria {
		if !acPattern.MatchString(c.ID) || ids[c.ID] || !frPattern.MatchString(c.Requirement) || !concrete(c.Expected) {
			return nil, fmt.Errorf("invalid or duplicate acceptance criterion %q", c.ID)
		}
		ids[c.ID] = true
		covered[c.Requirement] = true
	}
	requirements := frPattern.FindAllString(string(data), -1)
	for _, id := range requirements {
		if !covered[id] {
			return nil, fmt.Errorf("requirement %s has no acceptance criterion", id)
		}
	}
	// A criterion must reference a requirement in prose, not invent one solely
	// by mentioning it inside the acceptance block.
	proseRequirements := map[string]bool{}
	for _, id := range frPattern.FindAllString(proseOnly(string(data)), -1) {
		proseRequirements[id] = true
	}
	for id := range covered {
		if !proseRequirements[id] {
			return nil, fmt.Errorf("criterion references absent requirement %s", id)
		}
	}
	return spec.Criteria, nil
}

// TaskNumbers is shared by the acceptance contract and phase guards.
func TaskNumbers(md string) []int {
	var out []int
	re := regexp.MustCompile(`^#{2,}[ \t]+Task[ \t]+([0-9]+)([^0-9]|$)`)
	for line := range strings.SplitSeq(proseOnly(md), "\n") {
		line = strings.TrimRight(line, "\r")
		if m := re.FindStringSubmatch(line); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}
func LoadContract(p Project) (Contract, error) {
	if p.TasksDir != "" {
		_, c, err := readNativeContract(p)
		return c, err
	}
	var c Contract
	criteria, err := ValidateSpec(p)
	if err != nil {
		return c, err
	}
	c.Criteria = criteria
	data, err := ReadProjectFile(p.Root, p.TasksPath)
	if err != nil {
		return c, err
	}
	var matrix testMatrix
	if err := Block(data, "mulix-tests", &matrix); err != nil {
		return c, err
	}
	c.Tasks = matrix.Tasks
	c.Cases = matrix.Cases
	c.VerifyCases = matrix.VerifyCases
	return validateContract(p, c, TaskNumbers(string(data)))
}

func validateContract(p Project, c Contract, numbers []int) (Contract, error) {
	if len(c.Tasks) == 0 || len(c.Tasks) != len(numbers) {
		return c, fmt.Errorf("test matrix tasks must match all Task headings")
	}
	if err := p.TaskSet.CheckOrder(numbers); err != nil {
		return c, err
	}
	if p.TasksDir != "" {
		// Native tasks declare no tests: runs register them and verify maps
		// the acceptance criteria to them (ADR 0009).
		for i, task := range c.Tasks {
			if task.Number != numbers[i] || (p.TaskSet == nil && task.Number != i+1) {
				return c, fmt.Errorf("task documents must be numbered 1..n in order")
			}
		}
		return c, nil
	}
	taskKinds := map[int]string{}
	for i, task := range c.Tasks {
		if p.TaskSet == nil && (task.Number != i+1 || numbers[i] != task.Number) {
			return c, fmt.Errorf("matrix and plan tasks must be numbered 1..n in order")
		}
		if p.TaskSet != nil && numbers[i] != task.Number {
			return c, fmt.Errorf("matrix task IDs must match the approved order and the Task headings")
		}
		switch task.Kind {
		case "code":
		case "verification", "documentation":
			if !concrete(task.Reason) {
				return c, fmt.Errorf("non-code task %d needs an explicit reason", task.Number)
			}
		default:
			return c, fmt.Errorf("unknown kind for task %d", task.Number)
		}
		taskKinds[task.Number] = task.Kind
	}
	ids := map[string]bool{}
	known := map[string]bool{}
	covered := map[string]bool{}
	taskCovered := map[int]bool{}
	for _, a := range c.Criteria {
		known[a.ID] = true
	}
	for i, tc := range c.SelectedCases(0) {
		final := i >= len(c.Cases)
		if !casePattern.MatchString(tc.ID) || ids[tc.ID] {
			return c, fmt.Errorf("invalid or duplicate test case %q", tc.ID)
		}
		ids[tc.ID] = true
		if !known[tc.Criterion] || (final && tc.Task != 0) || (!final && taskKinds[tc.Task] == "") {
			return c, fmt.Errorf("case %s has an unknown criterion or invalid task ownership", tc.ID)
		}
		if !final {
			for _, text := range []string{tc.Point, tc.Given, tc.When, tc.Then} {
				if !concrete(text) {
					return c, fmt.Errorf("case %s needs a concrete point, precondition, action and expectation", tc.ID)
				}
			}
		}
		// Exact emitted names and physical paths are identifiers, not prose:
		// TODO can be a real test name and todo_test.go a real source file.
		for _, identity := range []string{tc.Suite, tc.Test, tc.File} {
			if strings.TrimSpace(identity) == "" {
				return c, fmt.Errorf("case %s needs a suite, exact test identity and test file", tc.ID)
			}
		}
		if (final || excluded(p, tc.File)) && !karateCasePath(p, tc, final) {
			return c, fmt.Errorf("case %s must map an owned Karate feature or ordinary project test input, not other runtime output", tc.ID)
		}
		if _, err := fileutil.ControlPath(p.Root, tc.File, false); err != nil {
			return c, err
		}
		if !final {
			covered[tc.Criterion] = true
			taskCovered[tc.Task] = true
		}
	}
	for _, a := range c.Criteria {
		if !covered[a.ID] {
			return c, fmt.Errorf("criterion %s has no test case", a.ID)
		}
	}
	for _, task := range c.Tasks {
		if !taskCovered[task.Number] {
			return c, fmt.Errorf("task %d has no executable case", task.Number)
		}
	}
	return c, nil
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

// executionPolicy keeps native execution and tool selection on the policy
// parsed from the versioned bytes, not a second read from a mutable file.
func executionPolicy(p Project, c Contract) (Policy, error) {
	if p.TasksDir == "" {
		return LoadPolicy(p.Root)
	}
	if c.native == nil {
		return Policy{}, fmt.Errorf("native contract lacks its accepted policy")
	}
	return c.native.policy, nil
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

func parsePolicy(root string, data []byte) (Policy, error) {
	var p Policy
	if err := decodeStrict(data, &p); err != nil {
		return p, err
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
	if strings.HasPrefix(p.Base, "-") || strings.ContainsAny(p.Base, " \t\r\n") {
		return p, fmt.Errorf("quality policy base %q must name the target branch, e.g. origin/main", p.Base)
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
	return p, nil
}
func (c Contract) Task(number int) (Task, bool) {
	for _, t := range c.Tasks {
		if t.Number == number {
			return t, true
		}
	}
	return Task{}, false
}
func (c Contract) SelectedCases(task int) []Case {
	if task == 0 {
		return append(append([]Case(nil), c.Cases...), c.VerifyCases...)
	}
	var out []Case
	for _, tc := range c.Cases {
		if tc.Task == task {
			out = append(out, tc)
		}
	}
	return out
}
