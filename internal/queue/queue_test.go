package queue

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

func repository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for a project's queue")
	}
	t.Setenv(quality.RegressionDirEnv, t.TempDir())
	t.Setenv(lockfile.MachineDirEnv, t.TempDir())
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return root
}

func open(t *testing.T, root string) *Store {
	t.Helper()
	s, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The queue is the project's, whatever checkout asks, and another project of
// the same repository has its own.
func TestAProjectHasOneQueue(t *testing.T) {
	root := repository(t)
	web := filepath.Join(root, "web")
	if err := os.Mkdir(web, 0755); err != nil {
		t.Fatal(err)
	}
	one, two := open(t, root), open(t, web)
	if one.RunKey() == two.RunKey() || one.Checkout() == two.Checkout() || one.Logs() == one.Checkout() {
		t.Fatalf("queues share a place: %s, %s", one.Checkout(), two.Checkout())
	}
	if err := one.Update(t.Context(), func(q *Queue) error { q.Add(Entry{Change: "a"}); return nil }); err != nil {
		t.Fatal(err)
	}
	if q, err := open(t, root).Load(); err != nil || q.Position("a") != 1 {
		t.Fatalf("queue = %+v, %v", q, err)
	}
	if q, err := two.Load(); err != nil || len(q.Entries) != 0 {
		t.Fatalf("the other project's queue = %+v, %v", q, err)
	}
	if _, err := Open(t.Context(), t.TempDir()); err == nil {
		t.Fatal("a queue without a repository")
	}
}

// A change that waits, leaves, comes back, merges and closes.
func TestAChangeGoesThroughTheQueue(t *testing.T) {
	var q Queue
	for _, id := range []string{"a", "b", "c"} {
		q.Add(Entry{Change: id, Root: "/" + id, Candidate: "1"})
	}
	at := time.Now()
	q.Leave("b", "it conflicts", at)
	q.Leave("nobody", "it never came", at)
	if q.Position("b") != 0 || q.Position("c") != 2 || !slices.Equal(q.Left, []Departure{{Change: "b", Root: "/b", Candidate: "1", Reason: "it conflicts", At: at}}) {
		t.Fatalf("queue = %+v", q)
	}
	q.Add(Entry{Change: "b", Candidate: "2"})
	if q.Position("b") != 3 || len(q.Left) != 0 {
		t.Fatalf("it came back: %+v", q)
	}
	q.Merged("a", "/a")
	q.Merged("a", "/a")
	q.Stuck("a", "the tracker is down")
	if q.Position("a") != 0 || !slices.Equal(q.Closing, []Closing{{Change: "a", Root: "/a", Why: "the tracker is down"}}) {
		t.Fatalf("it merged: %+v", q)
	}
	q.Closed("a")
	if len(q.Closing) != 0 || len(q.Entries) != 2 {
		t.Fatalf("it closed: %+v", q)
	}
}

// A change that fails writes nothing, and a file that another version wrote is
// never overwritten.
func TestTheQueuesFile(t *testing.T) {
	s := open(t, repository(t))
	if err := s.Update(t.Context(), func(q *Queue) error { q.Add(Entry{Change: "a"}); return errors.New("no") }); err == nil || err.Error() != "no" {
		t.Fatalf("update = %v", err)
	}
	if _, err := os.Stat(s.file()); !os.IsNotExist(err) {
		t.Fatalf("a failed update wrote the queue: %v", err)
	}
	const newer = "schema: mulix.queue.v2\n"
	if err := os.MkdirAll(filepath.Dir(s.file()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.file(), []byte(newer), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(t.Context(), func(*Queue) error { return nil }); err == nil || !strings.HasSuffix(err.Error(), `which another version may have written: its schema is "mulix.queue.v2", not "mulix.queue.v1"`) {
		t.Fatalf("update = %v", err)
	}
	if data, _ := os.ReadFile(s.file()); string(data) != newer {
		t.Fatalf("the file is %q", data)
	}
}

// Whether a run goes on shows in its lock, not in what a dead one wrote.
func TestARunThatIsAlive(t *testing.T) {
	s := open(t, repository(t))
	if s.Live(t.Context()) {
		t.Fatal("nobody runs the queue")
	}
	// Whoever looks at the same time is no run.
	other, err := lockfile.AcquireMachine(t.Context(), s.RunKey(), look, nil)
	if errors.Is(err, lockfile.ErrUnsupported) {
		t.Skip("no file locks here")
	}
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { _ = other.Release() })
	if s.Live(t.Context()) {
		t.Fatal("another look was taken for a run")
	}
	lock, err := lockfile.AcquireMachine(t.Context(), s.RunKey(), "a run", nil)
	if errors.Is(err, lockfile.ErrUnsupported) {
		t.Skip("no file locks here")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !s.Live(t.Context()) {
		t.Fatal("the run was not seen")
	}
	if err := lock.Release(); err != nil || s.Live(t.Context()) {
		t.Fatalf("the run has ended: %v", err)
	}
}
