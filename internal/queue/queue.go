// Package queue keeps a project's merge queue (合入队列, ADR 0020) on this
// machine: which changes wait, why others left, and what is not finished for
// those that merged. The commands decide; this package only remembers.
package queue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

const schema = "mulix.queue.v1"

// Entry is a change that waits, in the order it came.
type Entry struct {
	Change string `yaml:"change"`
	// Root is the project's directory in the checkout that has the change's
	// state.
	Root string `yaml:"root"`
	// Candidate is the verified commit that may merge, and Request the number
	// of its PR. When either is another one by now, the change has to join anew.
	Candidate string    `yaml:"candidate_oid"`
	Request   string    `yaml:"request"`
	Added     time.Time `yaml:"added_at"`
	// Contains are the waiting changes whose commits this one had when it
	// joined: it leaves with them, even once their own states are gone.
	Contains []string `yaml:"contains,omitempty"`
}

// Same reports whether o is the same delivery of the same change: one that was
// prepared anew and added again is another.
func (e Entry) Same(o Entry) bool {
	return e.Change == o.Change && e.Candidate == o.Candidate && e.Request == o.Request
}

// Departure is why a change left without merging, or how it is to go on.
type Departure struct {
	Change string `yaml:"change"`
	Root   string `yaml:"root"`
	// Candidate is the one that left: a change that joins with another, or
	// with the same again, makes it history.
	Candidate string    `yaml:"candidate_oid"`
	Reason    string    `yaml:"reason"`
	At        time.Time `yaml:"at"`
}

// Closing is a change that merged and whose end is not written yet: its
// archive or its Issues. Why says what stood in the way the last time.
type Closing struct {
	Change string `yaml:"change"`
	Root   string `yaml:"root"`
	Why    string `yaml:"why,omitempty"`
}

// Batch is a run in progress. Once Pushing is set its changes can no longer
// leave.
type Batch struct {
	Base    string    `yaml:"base"`
	Commit  string    `yaml:"commit"`
	Changes []string  `yaml:"changes"`
	Place   string    `yaml:"place,omitempty"`
	Started time.Time `yaml:"started_at"`
	PID     int       `yaml:"pid"`
	Pushing bool      `yaml:"pushing,omitempty"`
}

// Queue is the state of one project's queue.
type Queue struct {
	Schema  string      `yaml:"schema"`
	Entries []Entry     `yaml:"entries,omitempty"`
	Left    []Departure `yaml:"left,omitempty"`
	Closing []Closing   `yaml:"closing,omitempty"`
	Running *Batch      `yaml:"running,omitempty"`
	// Lost are the items that a list was seen to lack, and Missing those of
	// them that a human let go.
	Lost    []LostItem      `yaml:"lost,omitempty"`
	Missing []MissingWaiver `yaml:"missing,omitempty"`
	// Base are the tests that failed on the target branch itself, and Waivers
	// those that a human lets fail in every batch. Both hold until a batch that
	// reached the target branch passed the test, or defines its suite anew.
	Base    []quality.BaselineResult `yaml:"base_failures,omitempty"`
	Waivers []quality.BaselineWaiver `yaml:"waivers,omitempty"`
	// Stopped is why the last run ended before the queue was empty.
	Stopped *Stop `yaml:"stopped,omitempty"`
}

// Stop is the end of a run that did not finish its work. TargetFails is set when
// the target branch fails by itself: that takes a repair or a human's waiver.
type Stop struct {
	Why         string    `yaml:"why"`
	TargetFails bool      `yaml:"target_fails,omitempty"`
	At          time.Time `yaml:"at"`
}

// LostItem is an item that a suite's list named in the last batch that passed
// and no longer does, though its file did not change. Change is the one with
// which it went, or "" when the target branch itself lacks it.
type LostItem struct {
	Suite  string `yaml:"suite"`
	Item   string `yaml:"item"`
	Change string `yaml:"change,omitempty"`
}

// MissingWaiver is a human's word that a lost item is gone for good. It holds
// for the batches with its change, until one has reached the target branch.
type MissingWaiver struct {
	LostItem `yaml:",inline"`
	Reason   string    `yaml:"reason"`
	At       time.Time `yaml:"at"`
}

// Lose notes a lost item, once for every change.
func (q *Queue) Lose(item LostItem) {
	if !slices.Contains(q.Lost, item) {
		q.Lost = append(q.Lost, item)
	}
}

// Position is the change's place among those that wait, from 1, or 0.
func (q Queue) Position(change string) int {
	return 1 + slices.IndexFunc(q.Entries, func(e Entry) bool { return e.Change == change })
}

// Add puts a change at the end, whatever became of it before.
func (q *Queue) Add(e Entry) {
	q.drop(e.Change)
	q.Entries = append(q.Entries, e)
}

// Leave takes a waiting change out and keeps why.
func (q *Queue) Leave(change, reason string, at time.Time) {
	i := q.Position(change) - 1
	if i < 0 {
		return
	}
	e := q.Entries[i]
	q.drop(change)
	q.Left = append(q.Left, Departure{Change: e.Change, Root: e.Root, Candidate: e.Candidate, Reason: reason, At: at})
}

// Merged takes a change that is in the target branch by now out of those that
// wait, and notes that its end is still to be written.
func (q *Queue) Merged(change, root string) {
	q.drop(change)
	if !slices.ContainsFunc(q.Closing, func(c Closing) bool { return c.Change == change }) {
		q.Closing = append(q.Closing, Closing{Change: change, Root: root})
	}
}

// Stuck notes what stood in the way of a change's end, and Closed that nothing
// is left of it.
func (q *Queue) Stuck(change, why string) {
	for i := range q.Closing {
		if q.Closing[i].Change == change {
			q.Closing[i].Why = why
		}
	}
}

func (q *Queue) Closed(change string) {
	q.Lost = slices.DeleteFunc(q.Lost, func(l LostItem) bool { return l.Change == change })
	q.Missing = slices.DeleteFunc(q.Missing, func(m MissingWaiver) bool { return m.Change == change })
	q.Closing = slices.DeleteFunc(q.Closing, func(c Closing) bool { return c.Change == change })
	q.drop(change)
}

func (q *Queue) drop(change string) {
	q.Entries = slices.DeleteFunc(q.Entries, func(e Entry) bool { return e.Change == change })
	q.Left = slices.DeleteFunc(q.Left, func(d Departure) bool { return d.Change == change })
}

// Store is where a project's queue is kept on this machine.
type Store struct{ dir string }

// Open finds the queue of the project at root, whichever checkout of the
// repository that is.
func Open(ctx context.Context, root string) (*Store, error) {
	repository, err := gitread.Repository(ctx, root)
	if err != nil {
		return nil, err
	}
	_, prefix, err := gitread.Worktree(ctx, root)
	if err != nil {
		return nil, err
	}
	results, err := quality.RegressionDir()
	if err != nil {
		return nil, err
	}
	name := "queue"
	if prefix != "" {
		// Another project of the same repository has a queue of its own.
		name += "-" + quality.Digest([]byte(filepath.ToSlash(prefix)))[:8]
	}
	return &Store{dir: filepath.Join(results, quality.Digest([]byte(repository))[:16], name)}, nil
}

// Checkout is where the queue makes its own worktree, and Logs where its suites
// leave their output.
func (s *Store) Checkout() string { return filepath.Join(s.dir, "checkout") }
func (s *Store) Logs() string     { return filepath.Join(s.dir, "logs") }

// RunKey names the machine lock that the one run of the queue holds.
func (s *Store) RunKey() string { return "queue-" + quality.Digest([]byte(s.dir)) }

func (s *Store) file() string { return filepath.Join(s.dir, "queue.yaml") }

// Load reads the queue as it is now.
func (s *Store) Load() (Queue, error) {
	q := Queue{Schema: schema}
	data, err := os.ReadFile(s.file())
	if os.IsNotExist(err) {
		return q, nil
	}
	if err != nil {
		return q, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err = dec.Decode(&q)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	if q.Schema != schema {
		err = fmt.Errorf("its schema is %q, not %q", q.Schema, schema)
	}
	if err != nil {
		return q, fmt.Errorf("this mulix cannot read the merge queue in %s, which another version may have written: %w", s.file(), err)
	}
	return q, nil
}

// look is how Live names itself in the lock, and lookTime what it takes at most
// when others look too.
const (
	look     = "a look at whether the queue runs"
	lookTime = 10 * time.Second
)

// Live reports whether a run of the queue is under way on this machine: what
// Running says of a run that died is history.
func (s *Store) Live(ctx context.Context) bool {
	within, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	busy := false
	lock, err := lockfile.AcquireMachine(within, s.RunKey(), look, func(holder string) {
		if holder != "" && holder != look { // another look is over at once
			busy = true
			cancel()
		}
	})
	if err == nil {
		_ = lock.Release()
	}
	return busy || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// Update changes the queue while no other mulix does.
func (s *Store) Update(ctx context.Context, change func(*Queue) error) error {
	lock, err := lockfile.AcquireMachine(ctx, "queue-file-"+quality.Digest([]byte(s.dir)), fmt.Sprintf("pid %d", os.Getpid()), nil)
	if err != nil && !errors.Is(err, lockfile.ErrUnsupported) {
		return fmt.Errorf("the merge queue's lock: %w", err)
	}
	if lock != nil {
		defer func() { _ = lock.Release() }()
	}
	q, err := s.Load()
	if err != nil {
		return err
	}
	if err := change(&q); err != nil {
		return err
	}
	data, err := yaml.Marshal(q)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	return fileutil.WriteFile(s.file(), data, 0600)
}
