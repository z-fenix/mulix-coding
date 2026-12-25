package cliutil

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// fakePull answers for a PR of the queue's fixture. pull-NUMBER.json holds its
// head and state; like GitHub, the fake calls it merged once the remote's main
// contains the head, whoever pushed that, and names the commit that brought it
// in. A file "silent" makes it give no answer once. "lag" keeps it open all the same, and "result" names another commit.
func fakePull(dir, number string) {
	data, err := os.ReadFile(filepath.Join(dir, "pull-"+number+".json"))
	if err != nil || os.Remove(filepath.Join(dir, "silent")) == nil {
		os.Exit(1)
	}
	var pull struct {
		Head, State, Base, Result string
		Lag                       bool
	}
	if json.Unmarshal(data, &pull) != nil {
		os.Exit(2)
	}
	if pull.Base == "" {
		pull.Base = "main"
	}
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", os.Getenv("MULIX_TRACKER_WORKFLOW_REMOTE")}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	merged, at, result := false, "null", ""
	if _, err := git("merge-base", "--is-ancestor", pull.Head, "main"); err == nil && !pull.Lag {
		merged, pull.State, at = true, "closed", `"2026-12-20T03:00:00Z"`
		line, _ := git("rev-list", "--first-parent", "main")
		for commit := range strings.FieldsSeq(line) {
			if _, err := git("merge-base", "--is-ancestor", pull.Head, commit); err != nil {
				break
			}
			result = commit
		}
		if pull.Result != "" {
			result = pull.Result
		}
	}
	if pull.State == "squashed" {
		merged, pull.State, at, result = true, "closed", `"2026-12-20T03:00:00Z"`, pull.Result
	}
	fmt.Printf(`{"id":70%s,"number":%s,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":%q,"repo":{"id":42,"full_name":"team/project"}}}`,
		number, number, pull.State, merged, at, result, pull.Head, pull.Base)
	os.Exit(0)
}

// TestTreeSuiteProcess acts as a suite whose tests are in the tree it runs in:
// tests/SUITE/*.t, one test per line. "NAME pass", "NAME fail", "NAME is FILE
// TEXT" (the file holds just that), "NAME flaky KEY" (fails the first time) and
// "NAME without FILE" (fails beside that file, unless it runs by its name);
// "compile is FILE TEXT" breaks the suite when it does not hold. An empty file
// "fail-SUITE-MODE" or "kill-SUITE-MODE" there fails or kills those runs.
// Every start is logged in MULIX_FIXTURE_TREES. A script in its file "during"
// runs once, in the middle of the first suite that finds it. The file "skip",
// there or in tests/SUITE, names one that the lists leave out.
func TestTreeSuiteProcess(t *testing.T) {
	dir := os.Getenv("MULIX_FIXTURE_TREES")
	if dir == "" || os.Args[len(os.Args)-1] != "tree-suite" {
		return
	}
	suite, mode := os.Args[len(os.Args)-3], os.Args[len(os.Args)-2]
	os.Exit(treeSuite(dir, suite, mode))
}

func treeSuite(dir, suite, mode string) int {
	head, _ := exec.Command("git", "rev-parse", "HEAD").Output()
	commit := strings.TrimSpace(string(head))
	names, listed := "", os.Getenv(quality.TestsFileEnv)
	if data, err := os.ReadFile(listed); err == nil {
		names = strings.Join(strings.Split(strings.TrimSpace(string(data)), "\n"), ",")
	}
	if f, err := os.OpenFile(filepath.Join(dir, "log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
		fmt.Fprintf(f, "%s %s %s shard=%s place=%s names=%s\n", suite, mode, commit[:min(12, len(commit))], os.Getenv(quality.ShardEnv), os.Getenv(quality.CommitEnv), names)
		_ = f.Close()
	}
	if os.Getenv(quality.CommitEnv) != "" {
		fmt.Printf("{\"commit\":%q}\n", commit)
	}
	if _, err := os.Stat(filepath.Join(dir, "fail-"+suite+"-"+mode)); err == nil {
		fmt.Fprintln(os.Stderr, suite, mode, "is told to fail")
		return 4
	}
	if _, err := os.Stat(filepath.Join(dir, "kill-"+suite+"-"+mode)); err == nil {
		return 137
	}
	if mode == "prepare" || mode == "ready" {
		return 0
	}
	files, _ := filepath.Glob(filepath.Join("tests", suite, "*.t"))
	if mode == "list" {
		skip, _ := os.ReadFile(filepath.Join(dir, "skip"))
		here, _ := os.ReadFile(filepath.Join("tests", suite, "skip"))
		for _, file := range files {
			if file = filepath.ToSlash(file); file != string(skip) && file != string(here) {
				fmt.Println(file)
			}
		}
		return 0
	}
	during := filepath.Join(dir, "during")
	if script := during + ".taken"; os.Rename(during, script) == nil {
		if out, err := exec.Command("sh", script).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "during: %v\n%s", err, out)
			return 5
		}
	}
	holds := func(fields []string) bool {
		data, _ := os.ReadFile(fields[0])
		return strings.TrimSpace(string(data)) == strings.Join(fields[1:], " ")
	}
	code := 0
	wanted := strings.Split(names, ",")
	for _, file := range files {
		file = filepath.ToSlash(file)
		data, _ := os.ReadFile(file)
		for line := range strings.Lines(string(data)) {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			id, passed := file+"::"+fields[0], true
			if fields[0] == "compile" {
				if !holds(fields[2:]) {
					fmt.Fprintln(os.Stderr, "it does not compile")
					return 2
				}
				continue
			}
			if listed != "" && !slices.Contains(wanted, file) && !slices.Contains(wanted, id) {
				continue
			}
			switch fields[1] {
			case "fail":
				passed = false
			case "is":
				passed = holds(fields[2:])
			case "flaky":
				marker := filepath.Join(dir, "flaky-"+fields[2])
				_, err := os.Stat(marker)
				_ = os.WriteFile(marker, nil, 0600)
				passed = err == nil
			case "without":
				_, err := os.Stat(fields[2])
				passed = err != nil || slices.Contains(wanted, id)
			}
			status := "pass"
			if !passed {
				status, code = "fail", 1
			}
			fmt.Printf("{\"name\":%q,\"status\":%q}\n", id, status)
		}
	}
	return code
}

// queueProject is a project with a merge queue on GitHub, whose origin is a
// bare repository on this machine. root is its main checkout.
type queueProject struct {
	trackerFixture
	remote, trees string
	requests      int
	// published gives the next change a spec Issue and two task Issues.
	published bool
}

func treeCommand(t *testing.T, suite, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("[%q, '-test.run=^TestTreeSuiteProcess$', --, %s, %s, tree-suite]", exe, suite, mode)
}

// queuePolicy has a suite that every change runs whole, and one in shards. head
// goes before the suites.
func queuePolicy(t *testing.T, head string) string {
	t.Helper()
	return "schema: mulix.quality.v1\nbase: origin/main\nqueue: true\n" + head + "suites:\n" +
		"  - id: checks\n    command: " + treeCommand(t, "checks", "run") + "\n    cwd: .\n    format: json\n    timeout_seconds: 60\n    every_change: true\n" +
		"  - id: logic\n    command: " + treeCommand(t, "logic", "run") + "\n    list: " + treeCommand(t, "logic", "list") + "\n    shards: 2\n    cwd: .\n    format: json\n    timeout_seconds: 60\n"
}

func newQueueProject(t *testing.T, policy string) *queueProject {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for a merge queue")
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte("[user]\n\tname = Mulix Fixture\n\temail = fixture@example.invalid\n[maintenance]\n\tauto = false\n[core]\n\tautocrlf = false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv(quality.RegressionDirEnv, t.TempDir())
	shorten(t, &forgeWait, time.Millisecond)
	p := &queueProject{trackerFixture: fakeTrackerProject(t), trees: t.TempDir(), requests: 10}
	t.Setenv("MULIX_FIXTURE_TREES", p.trees)
	p.remote = filepath.Join(t.TempDir(), "origin.git")
	t.Setenv("MULIX_TRACKER_WORKFLOW_REMOTE", p.remote)
	git := func(args ...string) { p.git(p.root, args...) }
	git("init", "-q", "-b", "main")
	qualityCLIFile(t, p.root, ".git/info/exclude", "/.mulix/active\n")
	qualityCommand(t, "_setup", "--host", "claude", "--tracker", "github", "--hostname", "tracker.example.test", "--project", "team/project")
	qualityCLIFile(t, p.root, quality.PolicyPath, policy)
	qualityCLIFile(t, p.root, "value.txt", "one\n")
	qualityCLIFile(t, p.root, "tests/checks/style.t", "style pass\n")
	qualityCLIFile(t, p.root, "tests/logic/old.t", "old pass\n")
	git("add", "-A")
	git("commit", "-qm", "base")
	git("init", "-q", "--bare", "-b", "main", p.remote)
	// The remote is the forge's project; the machine's Git finds it here.
	git("config", "--global", "url."+p.remote+".insteadOf", "https://tracker.example.test/team/project.git")
	git("remote", "add", "origin", "https://tracker.example.test/team/project.git")
	git("push", "-q", "origin", "main")
	git("fetch", "-q", "origin")
	return p
}

func (p *queueProject) git(dir string, args ...string) string {
	p.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		p.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// remoteTip is the commit of the target branch on the forge.
func (p *queueProject) remoteTip() string {
	p.t.Helper()
	return p.git(p.remote, "rev-parse", "main")
}

// starts returns what the suites were started with since the last call.
func (p *queueProject) starts() []string {
	p.t.Helper()
	path := filepath.Join(p.trees, "log")
	data, _ := os.ReadFile(path)
	_ = os.Remove(path)
	return slices.DeleteFunc(strings.Split(string(data), "\n"), func(line string) bool { return line == "" })
}

// queuedChange is one change in a worktree of its own.
type queuedChange struct {
	p                *queueProject
	id, root, branch string
	number           string
}

// in runs do in the change's worktree.
func (c *queuedChange) in(do func()) {
	c.p.t.Helper()
	here, err := os.Getwd()
	if err != nil {
		c.p.t.Fatal(err)
	}
	if err := os.Chdir(c.root); err != nil {
		c.p.t.Fatal(err)
	}
	defer os.Chdir(here)
	do()
}

func (c *queuedChange) run(args ...string) string {
	c.p.t.Helper()
	var out string
	c.in(func() { out = qualityCommand(c.p.t, args...) })
	return out
}

func (c *queuedChange) refuses(reason string, args ...string) {
	c.p.t.Helper()
	c.in(func() { rejectDeliveryCommand(c.p.t, reason, args...) })
}

func (c *queuedChange) state() flow.State {
	c.p.t.Helper()
	s, err := state.Load(c.root, c.id)
	if err != nil {
		c.p.t.Fatal(err)
	}
	return s
}

func (c *queuedChange) commit(message string) string {
	c.p.t.Helper()
	c.p.git(c.root, "add", "-A")
	c.p.git(c.root, "commit", "-q", "--allow-empty", "-m", message)
	return c.p.git(c.root, "rev-parse", "HEAD")
}

// change takes a new change to verify, reviewed but not run: files are what it
// delivers, by path, and tests its acceptance mapping, "suite test" each. from
// is the commit it starts at, origin/main if empty.
func (p *queueProject) change(name, from string, files map[string]string, tests ...string) *queuedChange {
	p.t.Helper()
	if from == "" {
		from = "origin/main"
	}
	c := &queuedChange{p: p, root: filepath.Join(p.t.TempDir(), name)}
	p.git(p.root, "worktree", "add", "-q", "--detach", c.root, from)
	c.in(func() {
		t := p.t
		qualityCommand(t, "new", "Deliver "+name, "--global")
		id, err := state.Active(c.root)
		if err != nil {
			t.Fatal(err)
		}
		c.id = id
		s := c.state()
		c.branch = s.Branch
		qualityCLIFile(t, c.root, s.SpecPath, fakeTrackerSpec)
		if p.published {
			t.Setenv("MULIX_TRACKER_WORKFLOW_ROOT", c.root)
			t.Setenv("MULIX_TRACKER_WORKFLOW_CHANGE", c.id)
			f := trackerFixture{t: t, root: c.root, fake: p.fake, s: s}
			qualityCommand(t, "state", "transition", "spec-complete")
			for i, task := range []string{"Deliver " + name, "Deliver more"} {
				card := strings.ReplaceAll(issueTaskText(i+1, task, "code", "TestValue"), "`unit`", "`logic`")
				qualityCLIFile(t, c.root, fmt.Sprintf("%s/%02d-deliver.md", s.TasksDir, i+1), card)
			}
			f.publish()
			qualityCommand(t, "state", "transition", "tasks-complete")
		} else {
			qualityCommand(t, "approve")
			qualityCommand(t, "state", "transition", "single-task")
		}
		for path, text := range files {
			qualityCLIFile(t, c.root, path, text)
		}
		c.commit("deliver " + name)
		qualityCommand(t, "task", "done", "1")
		if p.published {
			qualityCLIFile(t, c.root, "second.txt", "the second task\n")
			c.commit("deliver more")
			qualityCommand(t, "task", "done", "2")
		}
		c.commit("the finished task's record")
		qualityCommand(t, "state", "transition", "build-complete")
		c.report(tests...)
		qualityCommand(t, "review")
	})
	return c
}

func (c *queuedChange) report(tests ...string) {
	c.p.t.Helper()
	var pairs []string
	for _, test := range tests {
		suite, name, _ := strings.Cut(test, " ")
		pairs = append(pairs, "`"+suite+"` `"+name+"`")
	}
	qualityCLIFile(c.p.t, c.root, c.state().ReportPath, "# Delivery review\n\n## Acceptance mapping\n\n- AC-001: "+strings.Join(pairs, "; ")+"\n\n"+fixtureReview)
}

// request opens or updates the change's PR as the forge has it.
func (c *queuedChange) request(fields string) {
	c.p.t.Helper()
	if fields == "" {
		fields = fmt.Sprintf(`"head":%q,"state":"open"`, c.p.git(c.root, "rev-parse", "HEAD"))
	}
	qualityCLIFile(c.p.t, c.p.fake, "pull-"+c.number+".json", "{"+fields+"}")
}

// deliver runs the change's final run and opens and links its PR; it returns
// what integration prepare printed.
func (c *queuedChange) deliver() string {
	c.p.t.Helper()
	var prepared string
	c.in(func() {
		t := c.p.t
		qualityCommand(t, "verify")
		qualityCommand(t, "state", "transition", "verify-pass")
		c.commit("the change's record")
		prepared = qualityCommand(t, "integration", "prepare")
		c.p.git(c.root, "push", "-q", "origin", c.branch)
		if c.number == "" {
			c.number = fmt.Sprint(c.p.requests)
			c.p.requests++
		}
		c.request("")
		qualityCommand(t, "integration", "link", c.number)
	})
	return prepared
}
