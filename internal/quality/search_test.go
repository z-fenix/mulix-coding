package quality

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// searchFixture is a batch whose suites read what they report from the
// checkout, so that every commit has results of its own. A file tests/SUITE/F.t
// holds lines "NAME STATUS"; "broken" in one breaks the suite.
type searchFixture struct {
	t       *testing.T
	root    string
	bench   *Bench
	base    string
	changes []BatchChange
}

// filesProcess is a suite of the fixture.
func filesProcess(suite, mode string) int {
	dir := os.Getenv("MULIX_QUALITY_PRINT")
	files, _ := filepath.Glob(filepath.Join("tests", suite, "*.t"))
	log := func(line string) {
		if f, err := os.OpenFile(filepath.Join(dir, "files.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			fmt.Fprintln(f, line)
			_ = f.Close()
		}
	}
	if mode == "files-list" {
		log(suite + " list")
		skip, _ := os.ReadFile(filepath.Join("tests", suite, "skip"))
		for _, file := range files {
			if file = filepath.ToSlash(file); file != string(skip) {
				fmt.Println(file)
			}
		}
		return 0
	}
	data, _ := os.ReadFile(os.Getenv(TestsFileEnv))
	wanted := strings.Fields(string(data))
	if os.Getenv(ShardEnv) == "" {
		log(strings.TrimSpace(suite + " " + strings.Join(wanted, ",")))
		if _, err := os.Stat(filepath.Join(dir, "kill-named")); err == nil && len(wanted) > 0 {
			return 137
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
			if len(wanted) > 0 && !slices.Contains(wanted, test) && !slices.Contains(wanted, file) {
				continue
			}
			found[test] = true
			if mark := filepath.Join(dir, "seen-"+name); status == "fails-once" {
				if status = "pass"; os.Mkdir(mark, 0700) == nil {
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
		return fmt.Sprintf("  - {id: %s, command: %s, cwd: ., format: json, timeout_seconds: 20%s}\n", id, command("files"), strings.ReplaceAll(more, "LIST", command("files-list")))
	}
	put(t, f.root, PolicyPath, "schema: mulix.quality.v1\nbase: origin/main\nqueue: true\nsuites:\n"+suite("unit", "")+suite("logic", ", list: LIST, shards: 2"))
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
	_, failures, err := f.bench.RunEvery(f.t.Context(), in)
	if err != nil {
		f.t.Fatal(err)
	}
	if len(failures) == 0 {
		f.t.Fatal("the batch passed")
	}
	f.started()
	blame, err := f.bench.Search(f.t.Context(), Search{Batch: in, Failures: failures, Log: f.t.Output(), Move: func(_ context.Context, commit string) error {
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

// Only one change needs no search beyond the target branch.
func TestTheOnlyChangeIsToBlame(t *testing.T) {
	f := newSearchFixture(t, nil)
	f.change("one", map[string]string{"tests/unit/base.t": "ok fail\n"})
	f.blames("one unit tests/unit/base.t::ok")
	if starts := f.started(); len(starts) != 1 {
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
}

// A suite that breaks without naming a test is searched whole, and a list that
// lost an item by the list (AC-027).
func TestTheSearchUsesTheWholeSuite(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"tests/logic/lost.t": "lost pass\n"})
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
	f.change("three", map[string]string{"tests/logic/skip": "tests/logic/lost.t"})
	blame, err := f.search(BatchRun{Before: &first})
	if err != nil || blame.text() != "two unit \nthree logic " {
		t.Fatalf("%v, blamed:\n%s", err, blame.text())
	}
	for _, line := range f.started() {
		if line != "unit" && line != "logic list" {
			t.Errorf("the search ran %q", line)
		}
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
