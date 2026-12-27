package quality

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A suite that can name what it runs (`list`) may run in shards (分份, ADR
// 0020): mulix divides the names, runs the parts at the same time and checks
// that every name came out with a result.

const (
	// TestsFileEnv names the file that tells a suite what to run, one name per
	// line: items of its own list for a shard, and tests as the suite reports
	// them where a run names tests. A list outgrows what the system allows an
	// environment variable to hold.
	TestsFileEnv = "MULIX_TESTS_FILE"
	// ShardEnv is the number of the shard, from 1.
	ShardEnv = "MULIX_SHARD"
	// RunIDEnv is new for every run of a suite or a preflight; the shards of one
	// run share it. A project names its databases, ports and directories by
	// the two, so that runs at the same time stay apart.
	RunIDEnv = "MULIX_RUN_ID"
	// CommitEnv is the commit a command has to run on at another place.
	CommitEnv = "MULIX_COMMIT"
)

const maxShards = 64

func (s Suite) validateShards() error {
	switch {
	case s.Shards != 0 && s.List == nil:
		return fmt.Errorf("suite %s declares shards but no list: the command that prints what the suite runs, one name per line", s.ID)
	case s.List == nil:
		return nil
	case len(s.List) == 0 || strings.TrimSpace(s.List[0]) == "":
		return fmt.Errorf("suite %s list needs a command argv", s.ID)
	case s.Shards < 0 || s.Shards > maxShards:
		return fmt.Errorf("suite %s shards must be 1..%d", s.ID, maxShards)
	case s.Format == KarateFormat:
		return fmt.Errorf("suite %s declares a list, but mulix picks the scenarios of a Karate suite itself", s.ID)
	case s.Impact != nil:
		return fmt.Errorf("suite %s declares both impact and list: a suite that selects its tests by the change has no fixed list", s.ID)
	}
	return nil
}

// machineCores and machineLoad are replaced in tests.
var (
	machineCores = runtime.NumCPU
	machineLoad  = readLoad
)

// readLoad is the machine's load average over the last minute.
func readLoad() (float64, error) {
	var data []byte
	var err error
	switch runtime.GOOS {
	case "linux":
		data, err = os.ReadFile("/proc/loadavg")
	case "darwin":
		cmd := exec.Command("/usr/sbin/sysctl", "-n", "vm.loadavg")
		cmd.Env = []string{"LC_ALL=C"} // others write 1,5
		data, err = cmd.Output()
	default:
		return 0, fmt.Errorf("no load average on %s", runtime.GOOS)
	}
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(strings.Trim(strings.TrimSpace(string(data)), "{}"))
	if len(fields) == 0 {
		return 0, fmt.Errorf("the system reported no load average")
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	if err == nil && !(load >= 0 && load < math.MaxInt32) {
		err = fmt.Errorf("the system reported load average %s", fields[0])
	}
	return load, err
}

// idleCores are the cores nothing uses now, at least one.
func idleCores() int {
	cores := machineCores()
	load, err := machineLoad()
	if err != nil {
		return max(1, cores/2)
	}
	return max(1, cores-int(math.Ceil(load)))
}

// slots limits how many commands of a group of suites run at the same time.
type slots struct {
	limit int
	mu    sync.Mutex
	used  int
	freed chan struct{}
}

func newSlots(limit int) *slots { return &slots{limit: limit, freed: make(chan struct{})} }

// take counts a command that need not wait: on this machine every suite of a
// group runs, in one shard at least, and holds its place before the first one
// starts.
func (s *slots) take() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.used++
}

// wait takes a slot once one is free.
func (s *slots) wait(ctx context.Context) error {
	for {
		s.mu.Lock()
		if s.used < s.limit {
			s.used++
			s.mu.Unlock()
			return ctx.Err()
		}
		freed := s.freed
		s.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
			s.take() // the caller releases what it waited for either way
			return ctx.Err()
		}
	}
}

func (s *slots) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.used--
	close(s.freed)
	s.freed = make(chan struct{})
}

// ShardResult is one shard of a suite's run.
type ShardResult struct {
	Items        int     `yaml:"items" json:"items"`
	ExitCode     int     `yaml:"exit_code" json:"exit_code"`
	Passed       int     `yaml:"passed" json:"passed"`
	Failed       int     `yaml:"failed" json:"failed"`
	Skipped      int     `yaml:"skipped" json:"skipped"`
	Seconds      float64 `yaml:"seconds" json:"seconds"`
	StdoutDigest string  `yaml:"stdout_sha256" json:"stdout_sha256"`
	StderrDigest string  `yaml:"stderr_sha256" json:"stderr_sha256"`
	Error        string  `yaml:"error,omitempty" json:"error,omitempty"`
}

// wholeRun is one run of all of a suite. A suite with a list keeps its shards,
// so that a second attempt can run only those that failed.
type wholeRun struct {
	SuiteResult
	// named marks a run of the tests a change names, not of all (ADR 0020).
	named  bool
	items  []string
	shards []shardRun
}

type shardRun struct {
	items   []string
	result  SuiteResult
	results parsedResults
}

// alone runs all of a suite that no other runs beside.
func (x execution) alone(ctx context.Context, s Suite, id string) wholeRun {
	x.slots = newSlots(x.limit())
	x.slots.take()
	return x.whole(ctx, s, id)
}

// whole runs all of a suite, in shards when it has a list. The caller has taken
// a slot for it, which this releases. id names its output.
func (x execution) whole(ctx context.Context, s Suite, id string) wholeRun {
	started := time.Now()
	release := sync.OnceFunc(x.slots.release)
	defer release()
	run, err := newRunID()
	if err == nil && len(s.List) == 0 {
		result, _ := x.part(ctx, s, id, suitePart{run: run})
		return wholeRun{SuiteResult: result}
	}
	w := wholeRun{SuiteResult: SuiteResult{ID: s.ID, Command: slices.Clone(s.Command), CWD: s.CWD, Format: s.Format, ExitCode: -1}}
	if err == nil {
		w.items, w.Incomplete, err = x.list(ctx, s, id, run)
	}
	if err != nil {
		w.Error, w.Seconds = err.Error(), tookSeconds(time.Since(started))
		return w
	}
	times := x.timesPath(ctx, s)
	for _, items := range splitItems(w.items, readTimes(times), min(max(1, s.Shards), x.slots.limit)) {
		w.shards = append(w.shards, shardRun{items: items})
	}
	var running sync.WaitGroup
	for i := range w.shards {
		running.Go(func() {
			if i == 0 {
				defer release()
			} else {
				defer x.slots.release()
				if err := x.slots.wait(ctx); err != nil {
					w.shards[i].result = SuiteResult{ID: s.ID, ExitCode: -1, Incomplete: IncompleteKilled, Error: "stopped with the run: " + err.Error()}
					return
				}
			}
			w.runShard(ctx, x, s, id, run, i)
		})
	}
	running.Wait()
	w.merge(x, s)
	w.Seconds = tookSeconds(time.Since(started))
	w.saveTimes(times)
	return w
}

// again is the suite's second attempt, alone: every shard with a failure no
// waiver covers runs once more, whole, one after another, and the others keep
// their results.
func (x execution) again(ctx context.Context, s Suite, first wholeRun, id string, waivers []BaselineWaiver) wholeRun {
	if first.named {
		x.slots = newSlots(1)
		x.slots.take()
		return x.own(ctx, s, id)
	}
	if len(first.shards) == 0 {
		return x.alone(ctx, s, id)
	}
	started := time.Now()
	w := first
	w.shards = slices.Clone(first.shards)
	run, err := newRunID()
	if err != nil {
		w.Error = err.Error()
		return w
	}
	for _, i := range first.failedShards(waivers) {
		w.runShard(ctx, x, s, id, run, i)
	}
	w.merge(x, s)
	w.Seconds = tookSeconds(time.Since(started))
	return w
}

func (w *wholeRun) runShard(ctx context.Context, x execution, s Suite, id, run string, i int) {
	sh := &w.shards[i]
	sh.result, sh.results = x.part(ctx, s, id, suitePart{run: run, shard: i + 1, tests: sh.items})
}

// failedShards are the shards with a failure no waiver covers.
func (w wholeRun) failedShards(waivers []BaselineWaiver) []int {
	var out []int
	for i, sh := range w.shards {
		if len(sh.result.unwaived(waivers)) > 0 {
			out = append(out, i)
		}
	}
	return out
}

// merge makes the suite's one result out of those of its shards. A shard that
// broke, a listed item without a result, a result that belongs to none and a
// test that two shards ran each leave the suite without a complete result.
func (w *wholeRun) merge(x execution, s Suite) {
	r := SuiteResult{ID: s.ID, Command: slices.Clone(s.Command), CWD: s.CWD, Format: s.Format}
	var broke, unfinished, kinds, stdout, stderr, output []string
	at := map[string]int{}
	var twice []string
	cut := true
	for i, sh := range w.shards {
		got := sh.result
		name := ""
		if len(w.shards) > 1 {
			name = fmt.Sprintf("shard %d of %d: ", i+1, len(w.shards))
		}
		why := got.broken()
		if got.Incomplete != "" {
			unfinished, kinds = append(unfinished, name+got.Error), append(kinds, got.Incomplete)
		} else if why != "" {
			broke, cut = append(broke, name+why), cut && got.cut
		}
		for _, t := range got.Tests {
			if before, ok := at[t.Name]; ok {
				twice = append(twice, t.Name)
				if t.Status == "fail" {
					r.Tests[before].Status = t.Status
				}
				continue
			}
			at[t.Name] = len(r.Tests)
			r.Tests = append(r.Tests, t)
		}
		if r.ExitCode == 0 {
			r.ExitCode = got.ExitCode
		}
		if got.ExitCode != 0 || why != "" {
			output = append(output, got.Output)
		}
		r.StoppedEarly = r.StoppedEarly || got.StoppedEarly
		r.StderrDropped += got.StderrDropped
		stdout, stderr = append(stdout, got.StdoutDigest), append(stderr, got.StderrDigest)
		r.Shards = append(r.Shards, ShardResult{Items: len(sh.items), ExitCode: got.ExitCode, Passed: got.Passed, Failed: got.Failed, Skipped: got.Skipped,
			Seconds: got.Seconds, StdoutDigest: got.StdoutDigest, StderrDigest: got.StderrDigest, Error: got.Error})
	}
	slices.SortFunc(r.Tests, func(a, b TestResult) int { return strings.Compare(a.Name, b.Name) })
	r.count()
	if len(output) == 0 && len(w.shards) > 0 {
		output = append(output, w.shards[len(w.shards)-1].result.Output)
	}
	for i, out := range output {
		output[i] = out[max(0, len(out)-maxExcerpt/len(output)):]
	}
	r.Output = strings.Join(output, "")
	r.StdoutDigest, r.StderrDigest = digestAll(stdout), digestAll(stderr)
	switch failed := x.failures(r); {
	case len(broke) > 0 || len(unfinished) > 0 && failed > 0:
		why := append(broke, unfinished...)
		if len(broke) == 0 {
			why = append(why, fmt.Sprintf("%d test(s) failed", failed))
		}
		r.Error, r.cut = strings.Join(why, "; "), cut
	case len(unfinished) > 0:
		r.Incomplete, r.Error = kinds[0], strings.Join(unfinished, "; ")
	default:
		r.Error = coverage(w.items, r.Tests, twice)
		if r.Error == "" && r.Passed+r.Failed == 0 {
			r.Error = noTestsError(s.ID)
		}
	}
	r.items = w.items
	w.SuiteResult = r
}

// digestAll is the digest of several streams, or of the one there is.
func digestAll(digests []string) string {
	if len(digests) == 1 {
		return digests[0]
	}
	return Digest([]byte(strings.Join(digests, "\n")))
}

// coverage says how the results do not fit the list, or returns "".
func coverage(items []string, tests []TestResult, twice []string) string {
	owner := itemsOf(items)
	ran := map[string]bool{}
	var stray, why []string
	for _, t := range tests {
		if item := owner(t.Name); item != "" {
			ran[item] = true
		} else {
			stray = append(stray, t.Name)
		}
	}
	missing := slices.DeleteFunc(slices.Clone(items), func(item string) bool { return ran[item] })
	if len(missing) > 0 {
		why = append(why, fmt.Sprintf("%d listed item(s) have no result: %s", len(missing), quoteTests(missing)))
	}
	if len(stray) > 0 {
		why = append(why, fmt.Sprintf("%d result(s) belong to no listed item: %s", len(stray), quoteTests(stray)))
	}
	if len(twice) > 0 {
		slices.Sort(twice)
		twice = slices.Compact(twice)
		why = append(why, fmt.Sprintf("%d test(s) ran in more than one shard: %s", len(twice), quoteTests(twice)))
	}
	return strings.Join(why, "; ")
}

// itemsOf returns the function that finds a test's item: the one of the same
// name, or else the longest that the name goes on from with ::, #, / or a
// dot. It returns "" for a test that belongs to none.
func itemsOf(items []string) func(test string) string {
	known := map[string]bool{}
	for _, item := range items {
		known[item] = true
	}
	return func(test string) string {
		if known[test] {
			return test
		}
		for i := len(test) - 1; i > 0; i-- {
			if goesOn(test, i) && known[test[:i]] {
				return test[:i]
			}
		}
		return ""
	}
}

// goesOn reports whether name, from i on, names something within what it names
// up to there.
func goesOn(name string, i int) bool {
	return strings.ContainsRune("#/.", rune(name[i])) || strings.HasPrefix(name[i:], "::")
}

// splitItems divides the items into at most n parts that take about the same
// time, by the seconds each took before; one without any counts as the
// average. Every part keeps the order of the list.
func splitItems(items []string, seconds map[string]float64, n int) [][]string {
	n = max(1, min(n, len(items)))
	average, known := 0.0, 0
	for _, item := range items {
		if s, ok := seconds[item]; ok {
			average += s
			known++
		}
	}
	if known > 0 {
		average /= float64(known)
	}
	if average <= 0 {
		average = 1
	}
	type weighed struct {
		at      int
		seconds float64
	}
	var order []weighed
	for i, item := range items {
		s, ok := seconds[item]
		if !ok {
			s = average
		}
		order = append(order, weighed{at: i, seconds: s})
	}
	slices.SortStableFunc(order, func(a, b weighed) int { return cmp.Compare(b.seconds, a.seconds) })
	parts, sums := make([][]int, n), make([]float64, n)
	for _, o := range order {
		// The part with the least to do, then the one with the fewest items.
		least := 0
		for i := range parts {
			if c := cmp.Compare(sums[i], sums[least]); c < 0 || c == 0 && len(parts[i]) < len(parts[least]) {
				least = i
			}
		}
		parts[least], sums[least] = append(parts[least], o.at), sums[least]+o.seconds
	}
	out := make([][]string, n)
	for i, part := range parts {
		slices.Sort(part)
		for _, at := range part {
			out[i] = append(out[i], items[at])
		}
	}
	return out
}

// list runs the suite's list command.
func (x execution) list(ctx context.Context, s Suite, id, run string) (items []string, incomplete string, err error) {
	cwd, err := SafeDir(x.p.Root, s.CWD)
	if err != nil {
		return nil, "", err
	}
	env := x.at.env(numbered((&exec.Cmd{Dir: cwd}).Environ(), run))
	got, err := x.captured(ctx, x.at.argv(s.List), cwd, env, filepath.Join(x.scratch, id+"-"+s.ID+".list"), s.timeout())
	if lost := x.at.prove(ctx, "the list command of suite "+s.ID, got.stdout, got.how(err)); lost != nil && ctx.Err() == nil {
		return nil, "", lost
	}
	if err != nil {
		return nil, x.machines(err), fmt.Errorf("its list command: %w", err)
	}
	if got.incomplete != "" {
		return nil, got.incomplete, fmt.Errorf("its list command: %s", got.why)
	}
	if lost := x.at.lost(got.exit); lost != "" {
		return nil, IncompleteKilled, fmt.Errorf("its list command: %s", lost)
	}
	if got.exit != 0 {
		return nil, "", fmt.Errorf("its list command exited %d: %s", got.exit, oneLine(excerpt(got.stderr)))
	}
	seen := map[string]bool{}
	for line := range strings.Lines(string(got.stdout)) {
		item := strings.TrimSpace(line)
		if commit, _ := commitLine([]byte(item)); item == "" || commit != "" {
			continue
		}
		if seen[item] {
			return nil, "", fmt.Errorf("its list names `%s` more than once", item)
		}
		seen[item] = true
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, "", errors.New("its list command printed no item")
	}
	return items, "", nil
}

// commitLine reads the line on which a command says which commit it ran on.
func commitLine(line []byte) (string, bool) {
	var e map[string]json.RawMessage
	if !bytes.Contains(line, []byte(`"commit"`)) || json.Unmarshal(line, &e) != nil || len(e) != 1 {
		return "", false
	}
	var commit string
	err := json.Unmarshal(e["commit"], &commit)
	return commit, err == nil && commit != ""
}

// writeTests puts the names a command is to run into a file of their own.
func writeTests(path string, tests []string) error {
	for _, test := range tests {
		if strings.ContainsAny(test, "\r\n") {
			return fmt.Errorf("test identity %q spans lines; %s carries one per line", test, TestsFileEnv)
		}
	}
	return os.WriteFile(path, []byte(strings.Join(tests, "\n")+"\n"), 0600)
}

// timesPath is where this machine keeps how long the items of a suite took,
// "" outside Git.
func (x execution) timesPath(ctx context.Context, s Suite) string {
	repository, err := gitread.Repository(ctx, x.p.Root)
	if err != nil {
		return ""
	}
	dir, err := RegressionDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, Digest([]byte(repository))[:16], "times-"+s.ID+".json")
}

func readTimes(path string) map[string]float64 {
	var times map[string]float64
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &times) != nil {
		return nil
	}
	return times
}

// saveTimes keeps the seconds of the items for the next run to divide by. It
// is only a hint: a run without it divides evenly.
func (w wholeRun) saveTimes(path string) {
	times := map[string]float64{}
	for _, sh := range w.shards {
		if sh.result.broken() != "" {
			continue // it may have stopped in the middle of an item
		}
		for item, seconds := range itemSeconds(w.items, sh.results) {
			times[item] += seconds
		}
	}
	if path == "" || len(times) == 0 {
		return
	}
	for item, seconds := range readTimes(path) {
		if _, ok := times[item]; !ok && slices.Contains(w.items, item) {
			times[item] = seconds
		}
	}
	if data, err := json.Marshal(times); err == nil && os.MkdirAll(filepath.Dir(path), 0700) == nil {
		_ = fileutil.WriteFile(path, data, 0600)
	}
}

// itemSeconds adds up what the results of each item took. The time of a test
// holds that of its subtests.
func itemSeconds(items []string, r parsedResults) map[string]float64 {
	owner := itemsOf(items)
	out := map[string]float64{}
	for test, seconds := range r.seconds {
		item := owner(test)
		if item == "" {
			continue
		}
		inner := false
		for i := len(test) - 1; i > len(item); i-- {
			if test[i] == '/' {
				_, timed := r.seconds[test[:i]]
				inner = inner || timed
			}
		}
		if !inner {
			out[item] += seconds
		}
	}
	return out
}

func shardSummary(s SuiteResult) string {
	items := 0
	var took []string
	for _, sh := range s.Shards {
		items += sh.Items
		took = append(took, fmt.Sprintf("%.1fs", sh.Seconds))
	}
	return fmt.Sprintf("%d for %d listed item(s); took %s", len(s.Shards), items, strings.Join(took, ", "))
}

// Files says where the output of a single suite's run is.
func (r RegressionResult) Files() string {
	prefix := r.Output + "-" + r.Suite.ID
	if n := len(r.Suite.Shards); n > 0 {
		return fmt.Sprintf("%s.shardN-stdout.log and -stderr.log, N from 1 to %d, and what each was to run in -tests.txt", prefix, n)
	}
	if _, err := os.Stat(prefix + ".list-stderr.log"); err == nil {
		prefix += ".list" // it ran no shard
	}
	return prefix + "-stdout.log and -stderr.log"
}
