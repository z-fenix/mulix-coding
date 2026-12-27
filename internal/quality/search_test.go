package quality

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// searchFixture is a batch whose suites read what they report from the
// checkout, so that every commit has results of its own. A file tests/SUITE/F.t
// holds lines "NAME STATUS"; "broken" in one breaks the suite. Beside pass,
// fail and skip a status is fails-once, fails-among: only in a run of the whole
// suite, or fails-yet: as long as there is a file "failing". Files in
// MULIX_QUALITY_PRINT kill the named runs, have them write into the checkout, or
// let the preflight fail. "kill-failing" kills each run that fails, and
// "kill-next" as many as it has letters, of the suite in "kill-suite" if there is
// one: at an s before it reports, at an f after that, and at an l "failing" goes
// then as well.
type searchFixture struct {
	t       *testing.T
	root    string
	bench   *Bench
	base    string
	changes []BatchChange
	// before is done between the batch and the search.
	before func()
}

// filesProcess is a suite of the fixture.
func filesProcess(suite, mode string) int {
	dir := os.Getenv("MULIX_QUALITY_PRINT")
	files, _ := filepath.Glob(filepath.Join("tests", suite, "*.t"))
	told := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	log := func(line string) {
		if f, err := os.OpenFile(filepath.Join(dir, "files.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			fmt.Fprintln(f, line)
			_ = f.Close()
		}
	}
	if mode == "files-ready" && suite == "prepare" {
		out, _ := exec.Command("git", "rev-parse", "HEAD").Output()
		log("prepare " + strings.TrimSpace(string(out)))
		return 0
	}
	if mode == "files-ready" {
		if told("down") {
			return 1
		}
		return 0
	}
	if mode == "files-list" {
		log(suite + " list")
		skip, _ := os.ReadFile(filepath.Join("tests", suite, "skip"))
		for _, file := range files {
			if file = filepath.ToSlash(file); !slices.Contains(strings.Fields(string(skip)), file) {
				fmt.Println(file)
			}
		}
		return 0
	}
	data, _ := os.ReadFile(os.Getenv(TestsFileEnv))
	wanted := strings.Fields(string(data))
	if os.Getenv(ShardEnv) == "" {
		log(strings.TrimSpace(suite + " " + strings.Join(wanted, ",")))
		if told("kill-named") && len(wanted) > 0 {
			return 137
		}
		if told("write-named") && len(wanted) > 0 {
			_ = os.WriteFile("written.txt", nil, 0600)
		}
		if waived := os.Getenv(WaivedTestsEnv); waived != "" && len(wanted) > 0 {
			log("waived " + strings.Join(strings.Fields(waived), ","))
		}
	}
	code, found := 0, map[string]bool{}
	var out strings.Builder
	for _, file := range files {
		file = filepath.ToSlash(file)
		data, _ := os.ReadFile(file)
		for line := range strings.Lines(string(data)) {
			name, status, _ := strings.Cut(strings.TrimSpace(line), " ")
			if name == "broken" {
				return 2
			}
			test := file + "::" + name
			if suite == "unit" {
				test = os.Getenv("MULIX_QUALITY_PREFIX") + test
			}
			if len(wanted) > 0 && !slices.Contains(wanted, test) && !slices.Contains(wanted, file) {
				continue
			}
			found[test] = true
			if mark := filepath.Join(dir, "seen-"+name); status == "fails-once" {
				if status = "pass"; os.Mkdir(mark, 0700) == nil {
					status = "fail"
				}
			}
			if status == "fails-yet" {
				if status = "pass"; told("failing") {
					status = "fail"
				}
			}
			if status == "fails-among" {
				if status = "pass"; len(wanted) == 0 {
					status = "fail"
				}
			}
			if status == "fail" {
				code = 1
			}
			fmt.Fprintf(&out, "{\"name\":%q,\"status\":%q}\n", test, status)
		}
	}
	if os.Getenv("MULIX_QUALITY_STRICT") != "" && os.Getenv(ShardEnv) == "" && len(found) < len(wanted) {
		return 4
	}
	if only, err := os.ReadFile(filepath.Join(dir, "kill-suite")); code == 1 && (err != nil || string(only) == suite) {
		next := filepath.Join(dir, "kill-next")
		if kills, _ := os.ReadFile(next); len(kills) > 0 {
			_ = os.WriteFile(next, kills[1:], 0600)
			switch code = 137; kills[0] {
			case 's':
				return code
			case 'l':
				_ = os.Remove(filepath.Join(dir, "failing"))
			}
		} else if told("kill-failing") {
			code = 137
		}
	}
	fmt.Print(out.String())
	return code
}

func newSearchFixture(t *testing.T, files map[string]string) *searchFixture {
	t.Helper()
	setCores(t, 8, 0)
	t.Setenv("MULIX_QUALITY_PROCESS", "1")
	t.Setenv("MULIX_QUALITY_PRINT", t.TempDir())
	t.Setenv(RegressionDirEnv, t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &searchFixture{t: t, root: t.TempDir()}
	suite := func(id string, more string) string {
		command := func(mode string) string {
			return fmt.Sprintf(`["%s", "-test.run=^TestQualityProcess$", "--", %s, %s]`, filepath.ToSlash(exe), id, mode)
		}
		return fmt.Sprintf("  - {id: %s, command: %s, cwd: ., format: json, timeout_seconds: 20%s}\n", id, command("files"), strings.NewReplacer("LIST", command("files-list"), "READY", command("files-ready")).Replace(more))
	}
	put(t, f.root, PolicyPath, "schema: mulix.quality.v1\nbase: origin/main\nqueue: true\nsuites:\n"+suite("unit", ", preflight: {command: READY}")+suite("logic", ", list: LIST, shards: 2"))
	f.git("init", "-q", "-b", "main")
	f.git("config", "user.name", "Fixture")
	f.git("config", "user.email", "fixture@example.invalid")
	put(t, f.root, "tests/unit/base.t", "ok pass\n")
	put(t, f.root, "tests/logic/base.t", "ok pass\n")
	f.write(files)
	f.base = f.commit("base")
	if f.bench, err = OpenBench(f.root, t.TempDir(), t.Output()); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *searchFixture) git(args ...string) string {
	f.t.Helper()
	return strings.TrimSpace(gitOutput(f.t, f.root, args...))
}

func (f *searchFixture) write(files map[string]string) {
	f.t.Helper()
	for path, text := range files {
		if text == "" {
			f.git("rm", "-q", path)
			continue
		}
		put(f.t, f.root, path, text)
	}
}

func (f *searchFixture) commit(message string) string {
	f.t.Helper()
	f.git("add", "-A")
	f.git("commit", "-q", "--allow-empty", "-m", message)
	return f.git("rev-parse", "HEAD")
}

// change merges a change that writes files and maps tests.
func (f *searchFixture) change(name string, files map[string]string, tests ...string) {
	f.t.Helper()
	f.git("checkout", "-q", "-b", name)
	f.write(files)
	f.commit("deliver " + name)
	f.git("checkout", "-q", "main")
	f.git("merge", "-q", "--no-ff", "-m", "merge "+name, name)
	c := batched(name, tests...)
	c.Merge = f.git("rev-parse", "HEAD")
	f.changes = append(f.changes, c)
}

func (f *searchFixture) started() []string {
	f.t.Helper()
	path := filepath.Join(os.Getenv("MULIX_QUALITY_PRINT"), "files.log")
	data, _ := os.ReadFile(path)
	_ = os.Remove(path)
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// search runs the batch and looks for the cause of its failures.
func (f *searchFixture) search(in BatchRun) (Blame, error) {
	f.t.Helper()
	commit := f.git("rev-parse", "HEAD")
	if err := f.bench.Ready(f.t.Context(), commit); err != nil {
		f.t.Fatal(err)
	}
	in.Base, in.Changes = f.base, f.changes
	result, failures, err := f.bench.RunEvery(f.t.Context(), in)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(failures) == 0 {
		f.t.Fatal("the batch passed")
	}
	f.started()
	if f.before != nil {
		f.before()
	}
	blame, err := f.bench.Search(f.t.Context(), Search{Batch: in, Result: result, Failures: failures, Log: f.t.Output(), Move: func(_ context.Context, commit string) error {
		f.git("checkout", "-q", "--detach", commit)
		return nil
	}})
	f.git("checkout", "-q", "main")
	return blame, err
}

// text is the blame in short lines.
func (b Blame) text() string {
	var out []string
	for _, r := range b.Returned {
		for _, f := range r.Failures {
			out = append(out, r.Change+" "+f.Suite+" "+f.Test)
		}
	}
	for _, r := range b.Base {
		out = append(out, "base "+r.Suite+" "+r.Test)
	}
	for _, f := range b.Broken {
		out = append(out, "base "+f.Suite+" ")
	}
	for _, f := range b.Loose {
		out = append(out, "nobody "+f.Suite+" "+f.Test)
	}
	return strings.Join(out, "\n")
}

func (f *searchFixture) blames(want ...string) Blame {
	f.t.Helper()
	blame, err := f.search(BatchRun{})
	if err != nil {
		f.t.Fatal(err)
	}
	if got := blame.text(); got != strings.Join(want, "\n") {
		f.t.Fatalf("blamed:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	return blame
}

// The search runs only the tests that failed: on the target branch, on the
// batch, then in halves. A test that is not there yet does not fail there
// (AC-026).
func TestTheSearchFindsTheFirstBadChange(t *testing.T) {
	f := newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/logic/one.t": "one pass\n"}, "logic tests/logic/one.t::one")
	f.change("two", map[string]string{"tests/logic/new.t": "new pass\n"})
	f.change("three", map[string]string{"tests/unit/base.t": "ok fail\n"})
	f.change("four", map[string]string{"tests/logic/new.t": "new fail\n"})
	f.change("five", nil)
	f.blames("three unit tests/unit/base.t::ok", "four logic tests/logic/new.t::new")
	starts := f.started()
	for _, line := range starts {
		if line != "unit tests/unit/base.t::ok" && line != "logic tests/logic/new.t::new" {
			t.Errorf("the search ran %q", line)
		}
	}
	// base, batch and two halvings for the one; the other is not on the base,
	// and shares the halving where it can.
	if len(starts) > 8 {
		t.Errorf("the search took %d runs: %q", len(starts), starts)
	}
}

// Only one change needs no search beyond the target branch and itself.
func TestTheOnlyChangeIsToBlame(t *testing.T) {
	f := newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/base.t": "ok fail\n"})
	f.blames("one unit tests/unit/base.t::ok")
	if starts := f.started(); len(starts) != 2 {
		t.Fatalf("the search ran %q", starts)
	}
}

// What the target branch fails itself is no change's fault, also in a batch
// that is only the target branch (AC-030). A change that makes such a test pass
// is not to blame when a later one breaks it again.
func TestTheTargetBranchFailsItself(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fail\nolder fail\n"})
	f.change("one", map[string]string{"tests/unit/one.t": "one pass\n"}, "unit tests/unit/one.t::one")
	f.change("two", map[string]string{"tests/logic/base.t": "ok fail\n"})
	blame := f.blames("two logic tests/logic/base.t::ok", "base unit tests/unit/old.t::old", "base unit tests/unit/old.t::older")
	if b := blame.Base[0]; b.Commit != f.base || b.Failed != 1 || b.Total != 1 || b.Definition != suiteDigests(f.bench.policy)["unit"] {
		t.Fatalf("base = %+v", b)
	}

	f.change("mends", map[string]string{"tests/unit/old.t": "old pass\nolder pass\n"}, "unit tests/unit/old.t::old")
	f.change("breaks", map[string]string{"tests/unit/old.t": "old fail\nolder pass\n", "tests/logic/base.t": "ok pass\n"})
	f.blames("breaks unit tests/unit/old.t::old")

	// A change that only says so does not make it anybody's failure.
	f = newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fail\n"})
	f.change("one", nil, "unit tests/unit/old.t::old")
	f.change("two", nil)
	f.blames("base unit tests/unit/old.t::old")

	f = newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fail\n", "tests/logic/old.t": "broken\n"})
	f.blames("base unit tests/unit/old.t::old", "base logic ")
}

// A test that a change maps has to pass from its merge on: whoever takes it
// away or skips it is to blame, else the change itself (AC-018, AC-026).
func TestAMappedTestGoesMissing(t *testing.T) {
	f := newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/one.t": "one pass\nmine pass\n"}, "unit tests/unit/one.t::one", "unit tests/unit/one.t::mine")
	f.change("two", nil)
	f.change("three", map[string]string{"tests/unit/one.t": "one pass\n"})
	f.change("four", map[string]string{"tests/unit/one.t": "one skip\n"})
	f.change("five", map[string]string{"tests/logic/x.t": "x pass\n"}, "logic tests/logic/x.t::y")
	f.blames("four unit tests/unit/one.t::one", "three unit tests/unit/one.t::mine", "five logic tests/logic/x.t::y")

	// Two changes may map the same test.
	f = newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/one.t": "one pass\n"}, "unit tests/unit/one.t::one")
	f.change("deletes", map[string]string{"tests/unit/one.t": ""})
	f.change("two", nil, "unit tests/unit/one.t::one")
	f.blames("deletes unit tests/unit/one.t::one")

	// Its suite may be gone, or have another name by now (AC-041).
	f = newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/one.t": "one fail\n"}, "old tests/unit/one.t::one")
	f.change("two", nil, "old tests/unit/two.t::two")
	f.changes[0].Definitions, f.changes[1].Definitions = map[string]string{"old": "x"}, map[string]string{"old": "x"}
	f.blames("two old tests/unit/two.t::two", "one unit tests/unit/one.t::one")
}

// A suite that is broken hides what fails in it: whoever repairs the suite did
// not break that (AC-030).
func TestABrokenSuiteHidesAFailure(t *testing.T) {
	broken := map[string]string{"tests/unit/old.t": "old fail\nnew pass\n", "tests/unit/x.t": "broken\n"}
	f := newSearchFixture(t, broken)
	f.change("repairs", map[string]string{"tests/unit/x.t": "x pass\n"})
	// Nobody saw it fail on the target branch, and the record says so.
	if blame := f.blames("base unit tests/unit/old.t::old"); blame.Base[0].Commit != f.base || blame.Base[0].Seen != f.changes[0].Merge ||
		blame.Base[0].String() != "could not be seen on base "+f.base+", where its suite gives no result; it failed on "+f.changes[0].Merge {
		t.Fatalf("base = %+v", blame.Base)
	}
	f.change("two", nil)
	f.change("breaks", map[string]string{"tests/unit/old.t": "old fail\nnew fail\n"})
	f.change("three", map[string]string{"tests/unit/base.t": "ok pass\nmine fail\n"}, "unit tests/unit/base.t::mine")
	f.blames("three unit tests/unit/base.t::mine", "breaks unit tests/unit/old.t::new", "base unit tests/unit/old.t::old")

	// The change that repairs the suite answers for the test it brings.
	f = newSearchFixture(t, broken)
	f.change("one", nil)
	f.change("repairs", map[string]string{"tests/unit/x.t": "x pass\n", "tests/unit/old.t": "old pass\nmine fail\n"}, "unit tests/unit/old.t::mine")
	f.blames("repairs unit tests/unit/old.t::mine")

	// So it does for one that it broke on the way, mapped or not.
	f = newSearchFixture(t, map[string]string{"tests/unit/old.t": "old pass\n", "tests/unit/x.t": "broken\n"})
	f.change("repairs", map[string]string{"tests/unit/x.t": "x pass\n", "tests/unit/old.t": "old fail\n"})
	f.change("two", nil)
	f.blames("repairs unit tests/unit/old.t::old")

	// One that breaks it anew is to blame for that.
	f = newSearchFixture(t, broken)
	f.change("repairs", map[string]string{"tests/unit/x.t": "x pass\n", "tests/unit/old.t": "old pass\n"})
	f.change("two", nil)
	f.change("breaks", map[string]string{"tests/unit/x.t": "broken\n"})
	f.blames("breaks unit ")
}

// A test's name may begin with a path that mulix cannot find: it is run
// wherever the search looks (AC-030).
func TestAPathThatMulixDoesNotKnow(t *testing.T) {
	t.Setenv("MULIX_QUALITY_PREFIX", "backend/")
	f := newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fail\n"})
	f.change("one", nil)
	f.blames("base unit backend/tests/unit/old.t::old")
}

// A test that fails only among all the others is looked for that way on the
// target branch, before the last change is blamed for it (AC-028, AC-030).
func TestAFailureAmongAllTheOthers(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fails-among\n"})
	f.change("one", nil)
	f.blames("base unit tests/unit/old.t::old")

	f = newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/base.t": "ok fails-among\n"})
	f.blames("one unit tests/unit/base.t::ok")
}

// A suite that breaks without naming a test is searched whole, and a list that
// lost an item by the list (AC-027).
func TestTheSearchUsesTheWholeSuite(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/logic/lost.t": "lost pass\n", "tests/logic/more.t": "more pass\n"})
	first, failures, err := func() (BatchResult, []BatchFailure, error) {
		if err := f.bench.Ready(t.Context(), f.base); err != nil {
			t.Fatal(err)
		}
		return f.bench.RunEvery(t.Context(), BatchRun{Base: f.base})
	}()
	if err != nil || len(failures) != 0 {
		t.Fatalf("%v: %s", err, told(failures))
	}
	f.change("one", map[string]string{"tests/unit/one.t": "one pass\n"})
	f.change("two", map[string]string{"tests/unit/two.t": "broken\n"})
	f.change("three", map[string]string{"tests/logic/skip": "tests/logic/lost.t\n"})
	blame, err := f.search(BatchRun{Before: &first})
	if err != nil || blame.text() != "two unit \nthree logic " {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	for _, line := range f.started() {
		if line != "unit" && line != "logic list" {
			t.Errorf("the search ran %q", line)
		}
	}

	// Each item is looked for on its own: the target branch lost one, and a
	// change the other.
	f.base, f.changes = f.changes[2].Merge, nil
	f.change("mends", map[string]string{"tests/unit/two.t": "two pass\n"})
	f.base, f.changes = f.changes[0].Merge, nil
	f.change("four", map[string]string{"tests/logic/skip": "tests/logic/lost.t\ntests/logic/base.t\n"})
	blame, err = f.search(BatchRun{Before: &first})
	if err != nil || blame.text() != "four logic \nbase logic " || blame.Returned[0].Failures[0].Gone[0] != "tests/logic/base.t" || blame.Broken[0].Gone[0] != "tests/logic/lost.t" {
		t.Fatalf("%v, blamed: %+v", err, blame)
	}
}

// An item is looked for in every suite that may have it by then: neither who
// renamed its suite nor who dropped the list lost it (AC-019, AC-027).
func TestTheSearchFollowsAnItem(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/logic/lost.t": "lost pass\n"})
	data, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	policy := string(data)
	without, logic, _ := strings.Cut(policy, "  - {id: logic")
	renamed := without + "  - {id: rules" + logic
	command, _, _ := strings.Cut(logic, ", list: ")
	bare := without + "  - {id: rules" + command + "}\n"
	if err := f.bench.Ready(t.Context(), f.base); err != nil {
		t.Fatal(err)
	}
	first, failures, err := f.bench.RunEvery(t.Context(), BatchRun{Base: f.base})
	if err != nil || len(failures) != 0 {
		t.Fatalf("%v: %s", err, told(failures))
	}
	try := func(want string, starts ...string) Blame {
		t.Helper()
		blame, err := f.search(BatchRun{Before: &first})
		if err != nil || blame.text() != want {
			t.Fatalf("%v, blamed:\n%s", err, blame.text())
		}
		if got := f.started(); !slices.Equal(got, starts) {
			t.Fatalf("the search ran %q", got)
		}
		return blame
	}
	f.change("renames", map[string]string{PolicyPath: renamed})
	f.change("two", nil)
	f.change("loses", map[string]string{"tests/logic/skip": "tests/logic/lost.t\n"})
	// The target branch, the batch, and the two between them.
	try("loses logic ", "logic list", "logic list", "logic list", "logic list")

	// Without its list the suite tells only by running, once on a commit; what
	// it ran in the batch is known.
	f.base, f.changes = f.changes[1].Merge, nil
	f.change("bare", map[string]string{PolicyPath: bare})
	f.change("four", nil)
	f.change("removes", map[string]string{PolicyPath: without})
	blame := try("removes logic ", "logic list", "logic", "logic")
	if gone := blame.Returned[0].Failures[0].Gone; !slices.Equal(gone, []string{"tests/logic/base.t", "tests/logic/lost.t"}) {
		t.Fatalf("gone: %q", gone)
	}

	// A suite that is broken for a while hides nobody's loss.
	f.git("reset", "-q", "--hard", f.base)
	with := policy + "  - {id: extra" + strings.Replace(command, "logic", "extra", 1) + "}\n"
	f.changes = nil
	f.change("adds", map[string]string{PolicyPath: with, "tests/extra/x.t": "broken\n"})
	f.change("drops", map[string]string{"tests/logic/skip": "tests/logic/lost.t\n"})
	f.change("repairs", map[string]string{"tests/extra/x.t": "x pass\n"})
	blame, err = f.search(BatchRun{Before: &first})
	if err != nil || blame.text() != "drops logic " {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	// Nor does it make a loss of a new name.
	f.git("reset", "-q", "--hard", f.base)
	f.changes = nil
	f.change("breaks", map[string]string{PolicyPath: bare, "tests/logic/y.t": "broken\n"})
	f.change("mends", map[string]string{"tests/logic/y.t": "y pass\n"})
	f.change("empties", map[string]string{PolicyPath: without})
	blame, err = f.search(BatchRun{Before: &first})
	if err != nil || blame.text() != "empties logic " {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	// Nor one that the target branch had already the fault of a change.
	f.git("reset", "-q", "--hard", f.base)
	f.write(map[string]string{PolicyPath: policy, "tests/logic/skip": "tests/logic/lost.t\n"})
	f.base, f.changes = f.commit("past the queue"), nil
	f.change("broken", map[string]string{PolicyPath: with, "tests/extra/x.t": "broken\n"})
	f.change("mended", map[string]string{"tests/extra/x.t": "x pass\n"})
	f.change("last", nil)
	blame, err = f.search(BatchRun{Before: &first})
	if err != nil || blame.text() != "base logic " {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
}

// The queue's checkout is prepared after every move, also while mulix looks for
// a cause (AC-017).
func TestTheSearchPreparesEveryCommit(t *testing.T) {
	f := newSearchFixture(t, nil)
	data, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	f.write(map[string]string{PolicyPath: strings.Replace(string(data), "suites:\n", fmt.Sprintf("prepare: {command: [\"%s\", \"-test.run=^TestQualityProcess$\", \"--\", prepare, files-ready]}\nsuites:\n", filepath.ToSlash(exe)), 1)})
	f.base = f.commit("prepares")
	f.change("one", map[string]string{"tests/unit/base.t": "ok fail\n"})
	f.change("two", nil)
	f.blames("one unit tests/unit/base.t::ok")
	var prepared []string
	for _, line := range f.started() {
		if commit, ok := strings.CutPrefix(line, "prepare "); ok {
			prepared = append(prepared, commit)
		}
	}
	if want := []string{f.base, f.changes[1].Merge, f.changes[0].Merge}; !slices.Equal(prepared, want) {
		t.Fatalf("prepared %q, want %q", prepared, want)
	}
}

// The search names only the waivers that hold in the batch (AC-031).
func TestTheSearchWaivesNoMore(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fail\nmine fail\n"})
	f.change("one", map[string]string{"tests/unit/base.t": "ok fail\n"}, "unit tests/unit/old.t::mine")
	if err := f.bench.Ready(t.Context(), f.changes[0].Merge); err != nil {
		t.Fatal(err)
	}
	waiver := func(test string) BaselineWaiver {
		return BaselineWaiver{Baseline: BaselineResult{Suite: "unit", Test: test, Definition: suiteDigests(f.bench.policy)["unit"]}, Issue: "7", Reason: "known"}
	}
	blame, err := f.search(BatchRun{Waivers: []BaselineWaiver{waiver("tests/unit/old.t::old"), waiver("tests/unit/old.t::mine")}})
	if err != nil || blame.text() != "one unit tests/unit/base.t::ok\nbase unit tests/unit/old.t::mine" {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	if starts := f.started(); !slices.Contains(starts, "waived tests/unit/old.t::old") || slices.ContainsFunc(starts, func(line string) bool { return strings.HasPrefix(line, "waived") && strings.Contains(line, "mine") }) {
		t.Fatalf("the search ran %q", starts)
	}
}

// A failure that does not show again goes to whoever maps the test or touched
// its file; without one the batch has to be divided (AC-028).
func TestAFailureThatDoesNotShowAgain(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/unit/shaky.t": "shaky fails-once\n", "tests/unit/other.t": "other fails-once\n", "tests/unit/mapped.t": "mapped fails-once\n"})
	f.change("one", map[string]string{"tests/unit/shaky.t": "shaky fails-once\nmore pass\n"})
	f.change("two", map[string]string{"tests/unit/two.t": "two pass\n"})
	f.change("three", nil, "unit tests/unit/mapped.t::mapped")
	blame := f.blames("three unit tests/unit/mapped.t::mapped", "one unit tests/unit/shaky.t::shaky", "nobody unit tests/unit/other.t::other")
	if len(blame.Loose) != 1 {
		t.Fatalf("loose = %+v", blame.Loose)
	}
}

// Some suites report nothing at all when one of the tests they are given does
// not exist. The others are looked at on their own then (AC-026).
func TestAMissingTestHidesNoOther(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/unit/base.t": "ok pass\nold fail\n"})
	f.change("one", map[string]string{"tests/unit/base.t": "ok pass\nold fail\nstrict fail\n"})
	f.change("two", map[string]string{"tests/unit/two.t": "two fail\n"})
	t.Setenv("MULIX_QUALITY_STRICT", "1")
	f.blames("one unit tests/unit/base.t::strict", "two unit tests/unit/two.t::two", "base unit tests/unit/base.t::old")
	if starts := f.started(); starts[0] != "unit tests/unit/base.t::strict,tests/unit/base.t::old" && starts[0] != "unit tests/unit/base.t::old,tests/unit/base.t::strict" {
		t.Fatalf("a file that is not there was named, or a test left out: %q", starts)
	}
}

// A search that cannot be made returns nobody (AC-029).
func TestASearchThatStops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report signals")
	}
	f := newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/base.t": "ok fail\n"})
	f.change("two", nil)
	put(t, os.Getenv("MULIX_QUALITY_PRINT"), "kill-named", "")
	blame, err := f.search(BatchRun{})
	if err == nil || !strings.HasPrefix(err.Error(), "suite unit did not finish on "+f.base+", not the second time either: killed (exit 137") || blame.text() != "" {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	if starts := f.started(); !slices.Equal(starts, []string{"unit tests/unit/base.t::ok", "unit tests/unit/base.t::ok"}) {
		t.Fatalf("the search ran %q", starts)
	}
	if head, err := gitread.Commit(t.Context(), f.root, "HEAD"); err != nil || head != f.changes[1].Merge {
		t.Fatalf("the checkout is at %s, %v", head, err)
	}
}

// A suite that was killed after it had reported a failure of the target branch
// itself is no change's fault, in the batch or in the search (AC-027, AC-029). One
// that a change always gets killed is.
func TestASuiteIsKilledAfterAFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report signals")
	}
	kill := func(name, runs string) { put(t, os.Getenv("MULIX_QUALITY_PRINT"), name, runs) }
	stops := func(f *searchFixture, suite string) {
		t.Helper()
		blame, err := f.search(BatchRun{})
		if err == nil || !strings.HasPrefix(err.Error(), "suite "+suite+" did not finish") || !strings.Contains(err.Error(), "not the second time either: ") || !strings.Contains(err.Error(), "killed (exit 137") || !strings.Contains(err.Error(), "; no change is to blame for that") || blame.text() != "" {
			t.Errorf("%s: %v, blamed:\n%s", suite, err, blame.text())
		}
	}
	for _, suite := range []string{"unit", "logic"} { // logic runs in shards
		old, added := "tests/"+suite+"/old.t", "tests/"+suite+"/new.t"
		f := newSearchFixture(t, map[string]string{old: "old fail\n"})
		f.change("one", map[string]string{added: "new pass\n"})
		kill("kill-next", "f")
		f.blames("base " + suite + " " + old + "::old")
		// Both times in the batch, but not in the search.
		kill("kill-next", "ff")
		stops(f, suite)
		// Not even once in the search. A change that is to blame leaves all the same.
		f.before = func() { kill("kill-next", "fs") }
		stops(f, suite)
		f.before = nil
		other := map[string]string{"unit": "logic", "logic": "unit"}[suite]
		f.change("two", map[string]string{"tests/" + other + "/base.t": "ok fail\n"}, other+" tests/"+other+"/base.t::ok")
		kill("kill-next", "ff")
		put(t, os.Getenv("MULIX_QUALITY_PRINT"), "kill-suite", suite)
		f.blames("two " + other + " tests/" + other + "/base.t::ok")

		f = newSearchFixture(t, map[string]string{old: "old fail\n"})
		f.change("one", map[string]string{added: "broken\n"})
		f.before = func() { kill("kill-next", "f") }
		f.blames("one " + suite + " ")

		f = newSearchFixture(t, nil)
		f.change("one", nil)
		f.change("two", map[string]string{added: "new fail\n"})
		f.change("three", nil)
		kill("kill-failing", "")
		f.blames("two " + suite + " ")
	}

	// The search keeps what a run had reported before it was killed: a test that
	// failed on the target branch, and in the batch one of its own.
	f := newSearchFixture(t, map[string]string{"tests/unit/old.t": "old fails-yet\n"})
	f.change("one", map[string]string{"tests/unit/new.t": "new pass\n"})
	kill("failing", "")
	f.before = func() { kill("kill-next", "l") }
	f.blames("base unit tests/unit/old.t::old")

	f = newSearchFixture(t, nil)
	f.change("one", nil)
	f.change("two", map[string]string{"tests/unit/base.t": "ok fail\n"})
	kill("kill-next", "fs")
	f.before = func() { kill("kill-next", "fs") }
	f.blames("two unit ")

	// A lone change is to blame when what failed is its own, by its files or, in a
	// suite that it brings, by its mapping.
	f = newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/new.t": "new fails-yet\n"})
	kill("failing", "")
	kill("kill-next", "fl")
	f.blames("one unit ")

	f = newSearchFixture(t, map[string]string{"tests/extra/old.t": "old fail\n"})
	policy, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	_, logic, _ := strings.Cut(string(policy), "  - {id: logic")
	extra := "  - {id: extra" + strings.ReplaceAll(logic, ", logic, ", ", extra, ")
	f.change("one", map[string]string{PolicyPath: string(policy) + extra}, "extra tests/extra/old.t::old")
	kill("kill-next", "ff")
	f.blames("one extra ")

	broken := SuiteResult{ID: "unit", ExitCode: 2, Passed: 1, Tests: []TestResult{{Name: "a", Status: "pass"}}}
	if got := broken.withFailures(SuiteResult{Tests: []TestResult{{Name: "a", Status: "fail"}}}); got.broken() == "" || statusOf(got, "a") != "fail" {
		t.Fatalf("a run that broke by itself: %+v", got)
	}
}

// The search trusts its runs no more than the batch: it needs the suites'
// environment, an unchanged checkout and, at a place, the right commit
// (AC-006, AC-029).
func TestTheSearchTrustsNoRunBlindly(t *testing.T) {
	for want, break_ := range map[string]func(f *searchFixture){
		"the environment of some is missing: suite unit: ": func(f *searchFixture) { put(t, os.Getenv("MULIX_QUALITY_PRINT"), "down", "") },
		"suite unit changed the queue's checkout":          func(f *searchFixture) { put(t, os.Getenv("MULIX_QUALITY_PRINT"), "write-named", "") },
		"suite unit ran on " + batchCommit + " at place far, not on ": func(f *searchFixture) {
			t.Setenv("MULIX_QUALITY_SAYS", batchCommit)
			f.bench.at = &elsewhere{name: "far", command: place(t, 1).Command, shards: 1}
		},
	} {
		f := newSearchFixture(t, nil)
		f.change("one", map[string]string{"tests/unit/base.t": "ok fail\n"})
		f.before = func() { break_(f) }
		blame, err := f.search(BatchRun{})
		if err == nil || !strings.Contains(err.Error(), want) || blame.text() != "" {
			t.Errorf("%v, want %q, blamed:\n%s", err, want, blame.text())
		}
	}
}

// A suite that a later change removes takes the test of an earlier one along:
// the later one leaves (AC-026).
func TestASuiteIsRemoved(t *testing.T) {
	f := newSearchFixture(t, nil)
	policy, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	without, _, ok := strings.Cut(string(policy), "  - {id: logic")
	if !ok {
		t.Fatalf("policy:\n%s", policy)
	}
	f.change("one", map[string]string{"tests/logic/one.t": "one pass\n"}, "logic tests/logic/one.t::one")
	f.change("two", nil)
	f.change("removes", map[string]string{PolicyPath: without})
	f.change("three", nil)
	f.blames("removes logic tests/logic/one.t::one")

	// It was gone before the change that needs it came in.
	f.base, f.changes = f.git("rev-parse", "HEAD"), nil
	f.change("four", nil)
	f.change("five", map[string]string{"tests/logic/five.t": "five pass\n"}, "logic tests/logic/five.t::five")
	f.blames("five logic tests/logic/five.t::five")
}

// No waiver ends because the test passes by its name: it may still fail among
// all the others on the target branch (AC-031).
func TestAWaivedTestThatFailsOnlyAmongTheOthers(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/unit/among.t": "among fails-among\n", "tests/unit/old.t": "old pass\n"})
	f.change("one", nil)
	f.change("two", map[string]string{"tests/unit/old.t": "old fail\n"})
	waived := func(name string) BatchFailure {
		return BatchFailure{Suite: "unit", Test: "tests/unit/" + name + ".t::" + name, Why: "failed"}
	}
	commit := f.git("rev-parse", "HEAD")
	if err := f.bench.Ready(t.Context(), commit); err != nil {
		t.Fatal(err)
	}
	in := BatchRun{Base: f.base, Changes: f.changes}
	result, _, err := f.bench.RunEvery(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	f.started()
	blame, err := f.bench.Search(t.Context(), Search{Batch: in, Result: result, Waived: []BatchFailure{waived("among"), waived("old")}, Log: t.Output(), Move: func(_ context.Context, commit string) error {
		f.git("checkout", "-q", "--detach", commit)
		return nil
	}})
	if err != nil || blame.text() != "two unit tests/unit/old.t::old\nbase unit tests/unit/among.t::among" {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	if starts := f.started(); !slices.Equal(starts[:2], []string{"unit tests/unit/among.t::among,tests/unit/old.t::old", "unit"}) {
		t.Fatalf("the search ran %q", starts)
	}
}

// A human lets a test fail in every batch only when the queue has seen it fail
// on the target branch as it is now, under the suite's definition of now, and
// no change that waits has it for a criterion (AC-031).
func TestAQueueWaiverNeedsWhatTheQueueSaw(t *testing.T) {
	policy := Policy{Suites: []Suite{{ID: "logic", Command: []string{"make"}, CWD: ".", Format: "json"}}}
	mapping := []AcceptanceEntry{{Criterion: "AC-001 of another", Suite: "logic", Test: "mapped"}}
	seen := func(test string, edit func(*BaselineResult)) BaselineResult {
		b := BaselineResult{Suite: "logic", Test: test, Definition: suiteDigests(policy)["logic"], Commit: "tip", Failed: 1, Total: 1}
		if edit != nil {
			edit(&b)
		}
		return b
	}
	results := []BaselineResult{
		seen("old", nil), seen("mapped", nil),
		seen("anew", func(b *BaselineResult) { b.Definition = "before" }),
		seen("moved", func(b *BaselineResult) { b.Commit = "earlier" }),
	}
	for _, tc := range []struct{ test, reason, want string }{
		{"logic:old", "known", ""},
		{"logic:old", " ", "needs --reason"},
		{"old", "known", "as mulix queue run prints it"},
		{"logic:", "known", "as mulix queue run prints it"},
		{"logic:unseen", "known", "the queue has not seen `logic` `unseen` fail on the target branch"},
		{"gone:old", "known", "the queue has not seen `gone` `old` fail"},
		{"logic:anew", "known", "suite logic is defined anew since `anew` failed"},
		{"logic:moved", "known", "failed on earlier, and the target branch has moved to tip since"},
		{"logic:mapped", "known", "mapped to AC-001 of another"},
	} {
		w, err := NewQueueWaiver(policy, mapping, results, "tip", tc.test, "77", tc.reason)
		if tc.want == "" {
			if err != nil || w.Baseline != results[0] || w.Issue != "77" || w.At.IsZero() {
				t.Errorf("%s: %+v, %v", tc.test, w, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s (%q): %v, want %q", tc.test, tc.reason, err, tc.want)
		}
	}
}

// What archive keeps of a batch names its commit, place, counts and waivers,
// and the suites that passed there without one; and what was known of a test
// holds until it passes or its suite is defined anew (AC-022, AC-031).
func TestWhatABatchLeavesBehind(t *testing.T) {
	waived := BaselineWaiver{Baseline: BaselineResult{Suite: "logic", Test: "old", Definition: "d2"}, Issue: "77", Reason: "known"}
	batch := BatchResult{
		Commit: "tip", Definition: "policy", Place: "server", Waivers: []BaselineWaiver{waived},
		Suites:   []SuiteResult{{ID: "checks", Definition: "d1", Passed: 3, Skipped: 1}, {ID: "logic", Definition: "d2", ExitCode: 1, Passed: 4, Failed: 1}},
		statuses: map[string]map[string]string{"logic": {"old": "fail", "mended": "pass"}},
	}
	e := batch.Evidence()
	if e.Source != RegressionBatch || !slices.Equal(e.Suites, []string{"checks"}) || len(e.Waivers) != 1 ||
		e.String() != "the merge queue's batch on tip: passed 7, failed 1, skipped 1; at place server; 1 failure(s) waived, not every test passed" {
		t.Errorf("evidence = %+v\n%s", e, e)
	}
	for test, want := range map[string]bool{"logic old d2": false, "logic mended d2": true, "logic old d0": true, "gone old d2": true} {
		var b BaselineResult
		fmt.Sscan(test, &b.Suite, &b.Test, &b.Definition)
		if got := batch.Settled(b); got != want {
			t.Errorf("Settled(%s) = %v", test, got)
		}
	}
}
