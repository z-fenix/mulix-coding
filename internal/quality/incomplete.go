package quality

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// A suite that was kept from finishing says nothing about the tests it did
// not reach. Unless it had reported a failed test by then, it did not fail:
// the final run did not finish, and a retry runs that suite again (ADR 0013). A
// batch runs it once more in either case (ADR 0020).

// The kinds of a suite result that did not finish.
const (
	IncompleteTimeout = "timeout"
	IncompleteKilled  = "killed"
	IncompleteOutput  = "output-limit"
)

var errOutputLimit = fmt.Errorf("result output exceeds %d bytes", outputLimit)

// boundedFile keeps what a suite prints up to limit bytes. A stream that
// carries results ends there, which stops the suite; of a log the rest is
// dropped and counted.
type boundedFile struct {
	file    *os.File
	left    int
	log     bool
	dropped int64
	err     error
	// ended is set once the stream came to its end.
	ended atomic.Bool
}

// ReadFrom is what exec copies the command's output with. Only here can it be
// seen whether that came to its end: when the command fails, exec tells its exit
// code alone.
func (w *boundedFile) ReadFrom(r io.Reader) (n int64, err error) {
	buffer := make([]byte, 32<<10)
	for {
		read, err := r.Read(buffer)
		written, failed := w.Write(buffer[:read])
		n += int64(written)
		switch {
		case failed != nil:
			return n, failed
		case err == io.EOF:
			w.ended.Store(true)
			return n, nil
		case err != nil:
			return n, err
		}
	}
}

func (w *boundedFile) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	keep := p[:min(len(p), w.left)]
	n, err := w.file.Write(keep)
	w.left -= n
	if err != nil {
		w.err = err
		return n, err
	}
	if rest := len(p) - len(keep); rest > 0 {
		if !w.log {
			w.err = errOutputLimit
			return n, w.err
		}
		w.dropped += int64(rest)
	}
	return len(p), nil
}

// interrupted says what kept a suite's command from ending on its own, as a
// kind and in words, or returns "". ctx is the run's; expired says that the
// seconds were over before the command was.
func interrupted(ctx context.Context, expired bool, runErr, stdoutErr error, exit, seconds int) (kind, why string) {
	var ended *exec.ExitError
	switch {
	case errors.Is(stdoutErr, errOutputLimit):
		return IncompleteOutput, "its " + stdoutErr.Error()
	case runErr == nil:
		return "", ""
	case ctx.Err() != nil:
		return IncompleteKilled, "stopped with the run: " + ctx.Err().Error()
	case expired, errors.Is(runErr, context.DeadlineExceeded):
		return IncompleteTimeout, fmt.Sprintf("timed out after %ds", seconds)
	case !errors.As(runErr, &ended):
		return "", ""
	case exit == -1:
		return IncompleteKilled, "killed (" + runErr.Error() + ")"
	case exit > 128 && exit < 160 && runtime.GOOS != "windows":
		// A shell or wrapper passes on the signal that ended its child.
		return IncompleteKilled, fmt.Sprintf("killed (exit %d is signal %d)", exit, exit-128)
	}
	return "", ""
}

// ownOutputWait is how long the output of a command may go on after the command
// itself, in a change's own run, and batchOutputWait in a batch, where a machine
// that is only slow must not look like a suite that broke. Tests shorten it.
const ownOutputWait = 2 * time.Second

var batchOutputWait = time.Minute

// captured runs a command of the suite. In a batch, output that did not end is
// an error whatever the exit code: a failure may be in what is missing.
func (x execution) captured(ctx context.Context, argv []string, cwd string, env []string, output string, seconds int) (captured, error) {
	if x.stage != batchStage {
		return runCaptured(ctx, argv, cwd, env, output, seconds, ownOutputWait)
	}
	got, err := runCaptured(ctx, argv, cwd, env, output, seconds, batchOutputWait)
	if errors.Is(err, exec.ErrWaitDelay) || err == nil && got.incomplete == "" && got.cut {
		err = fmt.Errorf("its output did not end within %s of the command itself; does something that it started still run?", batchOutputWait)
	}
	return got, err
}

// machineErrors are those of a machine that lacks something for the moment.
var machineErrors = func() []syscall.Errno {
	if runtime.GOOS == "windows" {
		// Too many open files, no memory, a file in use, a full disk, no resources
		// and no page file left.
		return []syscall.Errno{4, 8, 14, 32, 39, 112, 1450, 1455}
	}
	return []syscall.Errno{syscall.ENOSPC, syscall.EDQUOT, syscall.EIO, syscall.EMFILE, syscall.ENFILE, syscall.EAGAIN, syscall.ENOMEM, syscall.ETXTBSY}
}()

// machines is how a suite did not finish when the machine kept its command from
// running: in a batch that must not count against a change. Elsewhere the suite
// fails.
func (x execution) machines(err error) string {
	if x.stage == batchStage && slices.ContainsFunc(machineErrors, func(e syscall.Errno) bool { return errors.Is(err, e) }) {
		return IncompleteKilled
	}
	return ""
}

// failures counts the failed tests that keep an interrupted suite from counting
// as not finished: in a batch not those that a waiver covers.
func (x execution) failures(r SuiteResult) int {
	if x.stage == batchStage {
		return len(r.unwaived(x.c.waivers))
	}
	return r.Failed
}

// killedTestBinary reports whether go test says that a signal ended a test
// binary: the line before the package's FAIL line then names the signal.
func killedTestBinary(out []byte) bool {
	last := map[string]string{}
	for line := range bytes.Lines(out) {
		var e struct{ Action, Package, Output string }
		if json.Unmarshal(line, &e) != nil || e.Action != "output" {
			continue
		}
		if strings.HasPrefix(e.Output, "FAIL\t") && strings.HasPrefix(last[e.Package], "signal: ") {
			return true
		}
		last[e.Package] = e.Output
	}
	return false
}

// reportedResults reads the results a suite had reported before it was kept
// from finishing. Whatever else its output holds is not judged.
func reportedResults(out []byte, format string) []TestResult {
	results := map[string]string{}
	for line := range bytes.Lines(out) {
		var e struct{ Name, Status, Action, Package, Test string }
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		name, status := e.Name, e.Status
		if format == "go-json" {
			name, status = e.Package+"#"+e.Test, e.Action
			if e.Test == "" {
				continue
			}
		}
		keepResult(results, name, status)
	}
	return sortedResults(results)
}

// reportedScenarios is reportedResults for a Karate event stream.
func reportedScenarios(data []byte, root string) []TestResult {
	results := map[string]string{}
	for line := range bytes.Lines(data) {
		var e struct {
			Type string
			Data karateCaseEvent
		}
		if json.Unmarshal(line, &e) != nil || e.Type != "SCENARIO_EXIT" || e.Data.Depth == nil || *e.Data.Depth != 0 || e.Data.Passed == nil {
			continue
		}
		status := "fail"
		if e.Data.Skipped != nil && *e.Data.Skipped {
			status = "skip"
		} else if *e.Data.Passed {
			status = "pass"
		}
		keepResult(results, root+"/"+strings.ReplaceAll(e.Data.Feature, `\`, "/")+"#"+e.Data.Name, status)
	}
	return sortedResults(results)
}

func keepResult(results map[string]string, name, status string) {
	if name != "" && results[name] != "fail" && slices.Contains([]string{"pass", "fail", "skip"}, status) {
		results[name] = status
	}
}

func sortedResults(results map[string]string) []TestResult {
	var out []TestResult
	for name, status := range results {
		out = append(out, TestResult{Name: name, Status: status})
	}
	slices.SortFunc(out, func(a, b TestResult) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// count sets the suite's totals from its results.
func (s *SuiteResult) count() {
	s.Passed, s.Failed, s.Skipped = 0, 0, 0
	for _, t := range s.Tests {
		switch t.Status {
		case "pass":
			s.Passed++
		case "fail":
			s.Failed++
		case "skip":
			s.Skipped++
		}
	}
}

// unfinishedSuites names each suite that did not finish and why.
func (r RunRecord) unfinishedSuites() []string {
	var out []string
	for _, s := range r.Suites {
		if s.Incomplete != "" {
			out = append(out, fmt.Sprintf("%s %s, %.1fs in", s.ID, s.Error, s.Seconds))
		}
	}
	return out
}

// noFailure reports whether no suite the run holds failed.
func (r RunRecord) noFailure() bool {
	return !slices.ContainsFunc(r.Suites, func(s SuiteResult) bool {
		return s.Incomplete == "" && !s.unrun() && !s.passedWith(r.Waivers)
	})
}
