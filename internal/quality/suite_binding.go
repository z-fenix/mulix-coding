package quality

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// SuiteInput binds a task receipt to the definition of one suite it ran. A
// task receipt depends on the suites it ran, not on the whole quality policy:
// a suite another change adds leaves it valid (ADR 0012).
type SuiteInput struct {
	ID     string `yaml:"id" json:"id"`
	SHA256 string `yaml:"sha256" json:"sha256"`
}

// suiteDigest identifies what a suite runs. Its preflight only says whether it
// can: declaring one keeps earlier receipts valid (ADR 0017).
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

func isPolicyInput(rel string) bool {
	return rel == PolicyPath || strings.HasPrefix(rel, PolicyDir+"/")
}

// planInputs keeps a native run's spec and task documents, dropping its
// quality policy.
func planInputs(inputs []ArtifactInput) []ArtifactInput {
	return slices.DeleteFunc(slices.Clone(inputs), func(in ArtifactInput) bool { return isPolicyInput(in.Path) })
}

func policyInputs(inputs []ArtifactInput) []ArtifactInput {
	return slices.DeleteFunc(slices.Clone(inputs), func(in ArtifactInput) bool { return !isPolicyInput(in.Path) })
}

// An approved amendment records its plan as planVersionPrefix plus a digest
// of the spec and task documents. Earlier amendments recorded the whole
// contract digest, which also covered the quality policy.
const planVersionPrefix = "plan-v1:"

func planVersion(inputs []ArtifactInput) string {
	data, err := json.Marshal(planInputs(inputs))
	if err != nil {
		panic(err)
	}
	return planVersionPrefix + Digest(data)
}

// ApprovedPlanVersion is what an approved amendment records as its plan: the
// spec and task documents of a native change, without the quality policy.
func ApprovedPlanVersion(p Project, c Contract) (string, error) {
	if c.native == nil {
		return ContractVersion(p, c)
	}
	return planVersion(c.native.inputs), nil
}

// ApprovedPlanMatches reports whether the current plan is the approved one.
// A quality policy change alone never makes it differ (ADR 0012). For a plan
// approved before that, whose digest also covered the policy of the time,
// the policy versions in the repository's history are tried.
func ApprovedPlanMatches(p Project, c Contract, approved string) (bool, error) {
	if approved == "" {
		return false, nil
	}
	if c.native == nil {
		version, err := ContractVersion(p, c)
		return version == approved, err
	}
	if strings.HasPrefix(approved, planVersionPrefix) {
		return approved == planVersion(c.native.inputs), nil
	}
	if approved == c.native.digest {
		return true, nil
	}
	history, err := policyHistory(p.Root)
	if err != nil {
		return false, err
	}
	for _, data := range history {
		if c.native.withPolicy(data) == approved {
			return true, nil
		}
	}
	return false, nil
}

// UnderApprovedPlan reports whether r was recorded under the approved plan.
func UnderApprovedPlan(r RunRecord, approved string) bool {
	if strings.HasPrefix(approved, planVersionPrefix) {
		return len(r.ArtifactInputs) > 0 && planVersion(r.ArtifactInputs) == approved
	}
	return r.Snapshot.Contract == approved
}

// SuiteChangedError reports a task receipt that ran a suite whose definition
// has changed since, or that the policy no longer has.
type SuiteChangedError struct {
	Run    string
	Task   int
	Stage  string
	Suites []string
}

func (e *SuiteChangedError) Error() string {
	again := strings.ToUpper(e.Stage)
	if e.Stage == "green" {
		again = "GREEN; its RED stands while the task's test files are unchanged"
	}
	return fmt.Sprintf("task %d's %s %s ran suite %s, whose definition in the quality policy has changed since; take %s",
		e.Task, strings.ToUpper(e.Stage), e.Run, strings.Join(e.Suites, ", "), again)
}

// receiptSuitesCurrent checks a task receipt against the current definition
// of each suite it ran. A receipt recorded before ADR 0012 bound the whole
// policy; its policy is looked up in the repository's history by SHA-256.
func receiptSuitesCurrent(p Project, c Contract, r RunRecord) error {
	current := suiteDigests(c.native.policy)
	var changed []string
	if len(r.SuiteInputs) > 0 {
		for _, in := range r.SuiteInputs {
			if current[in.ID] != in.SHA256 {
				changed = append(changed, in.ID)
			}
		}
	} else {
		recorded := policyInputs(r.ArtifactInputs)
		if slices.Equal(recorded, policyInputs(c.native.inputs)) {
			return nil
		}
		if len(recorded) != 1 {
			return fmt.Errorf("run %s does not match the current native contract inputs", r.ID)
		}
		old, found, err := historicalPolicy(p, recorded[0].SHA256)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("run %s was recorded under a version of %s that is not current and is not in the repository's history, so the suites it ran cannot be compared; take its %s again",
				r.ID, PolicyPath, strings.ToUpper(r.Stage))
		}
		was := suiteDigests(old)
		for _, s := range r.Suites {
			if was[s.ID] == "" || was[s.ID] != current[s.ID] {
				changed = append(changed, s.ID)
			}
		}
	}
	if len(changed) > 0 {
		return &SuiteChangedError{Run: r.ID, Task: r.Task, Stage: r.Stage, Suites: changed}
	}
	return nil
}

// withPolicy is the contract digest the same spec and task documents would
// have with the given policy, as an earlier plan approval recorded it.
func (v *nativeContractVersion) withPolicy(data []byte) string {
	h := sha256.New()
	if err := h.(encoding.BinaryUnmarshaler).UnmarshalBinary(v.planState); err != nil {
		return ""
	}
	frameInput(h, PolicyPath, data)
	return hex.EncodeToString(h.Sum(nil))
}

func frameInput(h io.Writer, rel string, data []byte) {
	// Length-frame both fields: moving a file or changing any Markdown
	// byte changes the contract, independently of the source fingerprint.
	fmt.Fprintf(h, "%d:%s%d:", len(rel), rel, len(data))
	h.Write(data)
}

func historicalPolicy(p Project, sha string) (Policy, bool, error) {
	history, err := policyHistory(p.Root)
	if err != nil {
		return Policy{}, false, err
	}
	for _, data := range history {
		if Digest(data) == sha {
			policy, err := parsePolicy(p.Root, data)
			return policy, err == nil, nil
		}
	}
	return Policy{}, false, nil
}

var policyHistoryCache sync.Map

// policyHistory returns every version of the quality policy committed on any
// ref, merge results included. Outside a Git repository there is none. The
// history is read once per process: versions found are immutable.
func policyHistory(root string) ([][]byte, error) {
	if cached, ok := policyHistoryCache.Load(root); ok {
		return cached.([][]byte), nil
	}
	log, err := gitread.Output(context.Background(), root, "log", "--all", "-m", "--raw", "--no-abbrev", "--format=", "--", PolicyPath)
	if err != nil {
		return nil, nil
	}
	var objects []string
	for _, line := range strings.Split(string(log), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || !strings.HasPrefix(fields[0], ":") {
			continue
		}
		for _, id := range fields[2:4] {
			if strings.Trim(id, "0") != "" && !slices.Contains(objects, id) {
				objects = append(objects, id)
			}
		}
	}
	history, err := readBlobs(root, objects)
	if err != nil {
		return nil, err
	}
	policyHistoryCache.Store(root, history)
	return history, nil
}

func readBlobs(root string, ids []string) ([][]byte, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, err := gitread.OutputWithInput(context.Background(), root, strings.Join(ids, "\n")+"\n", "cat-file", "--batch")
	if err != nil {
		return nil, fmt.Errorf("read %s history: %w", PolicyPath, err)
	}
	var blobs [][]byte
	r := bufio.NewReader(bytes.NewReader(out))
	for range ids {
		header, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("read %s history: %w", PolicyPath, err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil {
			return nil, fmt.Errorf("read %s history: %w", PolicyPath, err)
		}
		data := make([]byte, size+1)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, fmt.Errorf("read %s history: %w", PolicyPath, err)
		}
		blobs = append(blobs, data[:size])
	}
	return blobs, nil
}
