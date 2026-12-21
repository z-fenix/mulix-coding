package cliutil

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/layout"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newTestCmd() *cobra.Command {
	var change, stage, reason string
	var task int
	var tests []string
	parent := &cobra.Command{Use: "test", Short: "Run configured tests and record actual task evidence"}
	run := &cobra.Command{Use: "run", Short: "Execute a task's red, green or non-code check stage", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if task < 1 || (stage != "red" && stage != "green" && stage != "check") {
			return fmt.Errorf("use --task N and --stage red|green|check")
		}
		var refs []quality.TestRef
		for _, arg := range tests {
			ref, err := quality.ParseTestRef(arg)
			if err != nil {
				return err
			}
			refs = append(refs, ref)
		}
		return executeQuality(cmd, change, task, stage, qualityRequest{tests: refs, reason: reason})
	}}
	run.Flags().IntVar(&task, "task", 0, "approved task number")
	run.Flags().StringVar(&stage, "stage", "", "red, green, or check for a reasoned non-code task")
	run.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	run.Flags().StringArrayVar(&tests, "test", nil, "a test this run proves, as suite:file:identity (repeatable; native changes)")
	run.Flags().StringVar(&reason, "reason", "", "why a CHECK task has no RED (native changes)")
	parent.AddCommand(run)
	return parent
}

func newVerifyCmd() *cobra.Command {
	var change string
	var fresh bool
	cmd := &cobra.Command{Use: "verify", Short: "Run every mandatory suite and bind the delivery report to current inputs", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		// One full run per machine (ADR 0013): concurrent runs fight over
		// memory, databases and ports, and lose hours to failures that are
		// not test results. The lock is taken before any input is read.
		_, r, err := resolveCommandContext(cmd, change, sessionctx.Inspect)
		if err != nil || r.State == nil {
			// Report the resolution error without queueing for it.
			return executeQuality(cmd, change, 0, "verify", qualityRequest{fresh: fresh})
		}
		release, err := holdVerifyLock(cmd, "mulix verify", r.State.Change)
		if err != nil {
			return err
		}
		defer release()
		return executeQuality(cmd, change, 0, "verify", qualityRequest{fresh: fresh})
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "run every suite again instead of reusing those the previous run passed on the same inputs")
	return cmd
}

// holdVerifyLock waits for the machine-wide verification lock, printing who
// holds it while it waits, and returns its release. A platform without file
// locks runs unqueued, with a note.
func holdVerifyLock(cmd *cobra.Command, command, change string) (func(), error) {
	where, _ := os.Getwd()
	holder := fmt.Sprintf("%s of change %q in %s (pid %d, since %s)", command, change, where, os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	errOut := cmd.ErrOrStderr()
	lock, err := lockfile.AcquireMachine(cmd.Context(), lockfile.VerifyKey, holder, func(current string) {
		if current == "" {
			current = "another run"
		}
		fmt.Fprintf(errOut, "waiting for this machine's verification lock, held by %s; Ctrl-C stops waiting\n", current)
	})
	if errors.Is(err, lockfile.ErrUnsupported) {
		fmt.Fprintln(errOut, "note: this platform has no file locks; verification runs unqueued")
		return func() {}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("verification lock: %w", err)
	}
	return func() {
		if err := lock.Release(); err != nil {
			fmt.Fprintf(errOut, "warning: releasing the verification lock: %v\n", err)
		}
	}, nil
}

// printCheckedTasks lists the tasks that close on a CHECK, which has no RED,
// so the Spec axis and the PR's Evidence can weigh each reason (ADR 0011).
func printCheckedTasks(checked []quality.CheckedTask) {
	if len(checked) == 0 {
		return
	}
	fmt.Println("\nTasks closed by CHECK, without a RED; weigh each reason:")
	for _, c := range checked {
		fmt.Printf("- Task %d: CHECK %s: %s\n", c.Task, c.ID, c.Reason)
	}
}

func replaceRun(s *flow.State, record quality.RunRecord) {
	var records []quality.RunRecord
	for _, old := range s.QualityRuns {
		if old.Task != record.Task || old.Stage != record.Stage {
			records = append(records, old)
		}
	}
	s.QualityRuns = append(records, record)
}

// appendQualityReport rewrites the report's quality runs section for record
// (ADR 0013) and returns the report digest under rule. A non-nil reviewed
// snapshot must still match the report.
func appendQualityReport(root, rel string, record quality.RunRecord, reviewed []byte, rule string) (string, error) {
	full, err := fileutil.ControlPath(root, rel, true)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(full)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if reviewed != nil && !bytes.Equal(data, reviewed) {
		return "", fmt.Errorf("reviewed report changed during verification")
	}
	if len(data) == 0 {
		data = []byte("# Execution evidence\n")
	}
	data = quality.ReportWithRun(data, record)
	if err := fileutil.WriteFile(full, data, 0644); err != nil {
		return "", err
	}
	return quality.ReportDigest(rule, data)
}

// readReportSnapshot returns the report's current bytes, empty when it does
// not exist yet, so appendQualityReport can refuse edits made during a run.
func readReportSnapshot(root, rel string) ([]byte, error) {
	full, err := fileutil.ControlPath(root, rel, true)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if os.IsNotExist(err) {
		return []byte{}, nil
	}
	return data, err
}

// claimTaskWorkspace binds the plan's execution workspace, which holds its
// ledger, to the plan on the first task run; it returns the workspace path.
func claimTaskWorkspace(root string, s flow.State) (string, error) {
	workspace, ok := guard.FindWorkspace(root, s)
	if !ok && s.ArtifactLayout == flow.RuntimeIssuesLayout {
		rel := layout.ChangeRuntimePath(s.Change, layout.SddDir, layout.RuntimeIssuesDir)
		// Create the SDD parent, but claim only a new workspace. An existing
		// directory without the exact marker must not be adopted.
		probe, err := fileutil.ControlPath(root, path.Dir(rel)+"/.probe", true)
		if err != nil {
			return "", err
		}
		dir := filepath.Join(filepath.Dir(probe), path.Base(rel))
		if err := os.Mkdir(dir, 0700); err != nil {
			if os.IsExist(err) {
				if _, ok := guard.FindWorkspace(root, s); ok {
					return rel, nil
				}
				return "", fmt.Errorf("existing SDD workspace is not bound to %s", s.PlanPath())
			}
			return "", err
		}
		if err := fileutil.WriteFile(filepath.Join(dir, "plan-path"), []byte(s.PlanPath()+"\n"), 0644); err != nil {
			_ = os.Remove(dir) // only remove the empty directory this call created
			return "", err
		}
		return rel, initLedger(root, s, rel)
	}
	if !ok {
		rel := path.Join(".mulix/.runtime", s.Change, "sdd", "tasks", "plan-path")
		full, err := fileutil.ControlPath(root, rel, true)
		if err != nil {
			return "", err
		}
		if _, err := os.Lstat(full); err == nil {
			return "", fmt.Errorf("existing SDD workspace belongs to another plan")
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if err := fileutil.WriteFile(full, []byte(s.TasksPath+"\n"), 0644); err != nil {
			return "", err
		}
		workspace = filepath.Dir(full)
	}
	rel, err := filepath.Rel(root, workspace)
	if err == nil {
		rel = filepath.ToSlash(rel)
		err = initLedger(root, s, rel)
	}
	return rel, err
}

// initLedger creates, once, the plan's ledger with its identity line and the
// self-ignoring .gitignore that keeps every workspace out of git status. The
// executor appends one "- Task N: complete" line per closed task.
func initLedger(root string, s flow.State, workspace string) error {
	for rel, data := range map[string]string{
		path.Dir(workspace) + "/.gitignore": "*\n",
		workspace + "/progress.md":          "# SDD progress — plan: " + s.PlanPath() + "\n\n",
	} {
		// An existing file is history, or the project's own ignore rules.
		full, err := fileutil.ControlPath(root, rel, false)
		if _, missing := os.Lstat(full); err == nil && os.IsNotExist(missing) {
			err = fileutil.WriteFile(full, []byte(data), 0644)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// qualityRequest is what a native task run registers: its tests, and a
// CHECK's reason.
type qualityRequest struct {
	tests  []quality.TestRef
	reason string
	// fresh runs every suite of a final run again (ADR 0013).
	fresh bool
}

func executeQuality(cmd *cobra.Command, change string, task int, stage string, req qualityRequest) error {
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	initial := *r.State
	want := flow.PhaseBuild
	final := task == 0 && stage == "verify"
	if final {
		want = flow.PhaseVerify
		// Finishing can change the Git revision or source after verify-pass.
		// Recheck in place without bypassing archive's current-evidence guard.
		if initial.Phase == flow.PhaseArchive {
			want = flow.PhaseArchive
		}
	}
	if initial.Phase != want || initial.Archived {
		return fmt.Errorf("%s runs only in active %s phase", stage, want)
	}
	if err := guard.CheckAmendment(store.Root(), initial); err != nil {
		return err
	}
	p := initial.QualityProject(store.Root())
	contract, err := quality.LoadContract(p)
	if err != nil {
		return err
	}
	policy, err := quality.LoadPolicy(p.Root)
	if err != nil {
		return err
	}
	if task != 0 {
		if contract, err = contract.ForRun(p, task, stage, req.tests, req.reason); err != nil {
			return err
		}
		// Refuse a run that would break the task's slice record before it
		// replaces the earlier receipt (ADR 0011).
		if err := quality.CheckSlice(p, contract, initial.QualityRuns, task, stage, req.tests); err != nil {
			return err
		}
	}
	if err := quality.ValidateMapping(contract, policy); err != nil {
		return err
	}
	report, err := quality.VerificationReportPath(p)
	if err != nil {
		return err
	}
	if task != 0 {
		// A task run's receipt lives only in state (ADR 0010); the run still
		// claims the plan's execution workspace for its ledger.
		if _, err := claimTaskWorkspace(p.Root, initial); err != nil {
			return err
		}
	} else {
		// Before the previous result is touched: an environment that is
		// not ready is not a test result (ADR 0013), nor is a target branch
		// this clone does not have.
		if final {
			if _, err := quality.ChangeBase(cmd.Context(), p.Root, policy); err != nil {
				return err
			}
		}
		if err := quality.RunPreflight(cmd.Context(), p, policy, cmd.ErrOrStderr()); err != nil {
			return err
		}
		// Then the suites that need more than the project does: one whose
		// environment is missing runs only elsewhere, or later if a human
		// said so (ADR 0017).
		missing, err := quality.RunSuitePreflights(cmd.Context(), p, policy, nil, cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		if contract, err = contract.WithOwed(policy, missing, p.Owed); err != nil {
			return missingSuitesAdvice(err, initial)
		}
	}
	inputsMatch := func(s *flow.State) bool {
		return s.Phase == want && !s.Archived && len(s.Amendments) == len(initial.Amendments) && s.SpecPath == p.SpecPath &&
			s.ArtifactLayout == initial.ArtifactLayout && s.PlanPath() == initial.PlanPath() &&
			(p.TasksDir == "" || s.ReportPath == p.ReportPath)
	}
	// Invalidate the old result before starting subprocesses. Interruptions and
	// failed final writes must never leave an earlier green usable.
	pending := quality.RunRecord{Schema: quality.RunRecordSchema, ID: "pending-" + rand.Text(), Task: task, Stage: stage, Started: time.Now().UTC(), Error: "execution started but has not completed"}
	var opts quality.RunOptions
	_, err = state.Update(cmd.Context(), p.Root, r.Change, func(current *flow.State) error {
		if !inputsMatch(current) {
			return fmt.Errorf("change phase or inputs changed before execution")
		}
		// The run it replaces is what it may reuse (ADR 0013).
		if previous, ok := quality.Latest(current.QualityRuns, task, stage); ok && final && !req.fresh {
			opts.Previous = &previous
		}
		if previous, ok := quality.Latest(current.QualityRuns, task, stage); ok && final {
			current.SuiteFailures = quality.AddSuiteFailures(current.SuiteFailures, previous)
		}
		replaceRun(current, pending)
		if final {
			current.VerifyResult = flow.VerifyPending
			if p.TasksDir == "" {
				current.ReportPath = report
			}
		}
		return nil
	}, nil)
	if err != nil {
		return err
	}
	var runErr error
	var reviewed []byte
	if task == 0 {
		var mapping []quality.AcceptanceEntry
		runErr = quality.ValidateTaskEvidence(p, contract, initial.QualityRuns)
		if runErr == nil {
			// The review may already be recorded (ADR 0013); only keep the
			// report from changing during the run.
			reviewed, runErr = readReportSnapshot(p.Root, report)
		}
		if runErr == nil && p.TasksDir != "" {
			// The acceptance mapping is written before the run and judged by
			// it; the report digest binds it to the receipt (ADR 0009).
			if mapping, runErr = quality.ParseAcceptanceMap(reviewed); runErr == nil {
				if runErr = quality.CheckAcceptanceMap(p, contract, mapping); runErr == nil {
					runErr = contract.CheckOwedMapping(mapping)
				}
				if runErr == nil {
					mapping = contract.MarkUnregistered(initial.QualityRuns, mapping)
					contract = contract.ForFinal(initial.QualityRuns, mapping)
				}
			}
		}
		if final && runErr == nil {
			contract = contract.WithWaivers(policy, initial.QualityRuns, mapping, p.Waivers)
		}
	}
	record := pending
	if runErr == nil {
		record, runErr = quality.RunWith(cmd.Context(), p, contract, policy, task, stage, path.Join(r.ScratchDir, "verification"), opts)
		record.Schema = quality.RunRecordSchema
	} else {
		record.Finished = time.Now().UTC()
		record.Error = runErr.Error()
	}
	// Persist a failed/cancelled attempt using a bounded independent context.
	// The test command itself never runs under the change lock.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(cmd.Context()), 5*time.Second)
	defer cancel()
	_, saveErr := state.Update(persistCtx, p.Root, r.Change, func(current *flow.State) error {
		if !inputsMatch(current) {
			return fmt.Errorf("change phase or inputs changed during execution; result not accepted")
		}
		if task != 0 && p.TasksDir != "" {
			if _, ok := guard.FindWorkspace(p.Root, *current); !ok {
				return fmt.Errorf("SDD workspace no longer belongs to %s", p.TasksDir)
			}
		}
		latest, ok := quality.Latest(current.QualityRuns, task, stage)
		if !ok || latest.ID != pending.ID || latest.Error != pending.Error {
			return fmt.Errorf("this execution attempt was replaced or invalidated")
		}
		if record.Success {
			now, e := quality.ExecutionFingerprint(p, contract, task)
			if e != nil || now != record.Snapshot {
				record.Success = false
				record.Error = "inputs changed before evidence persistence"
				runErr = fmt.Errorf("%s", record.Error)
			}
		}
		if record.Success && task == 0 {
			if e := quality.ValidateTaskEvidence(p, contract, current.QualityRuns); e != nil {
				record.Success = false
				record.Error = e.Error()
				runErr = e
			}
		}
		// The independent context permits persisting failure after cancellation;
		// it must not turn a cancelled successful subprocess into pass evidence.
		if e := cmd.Context().Err(); e != nil && record.Success {
			record.Success = false
			record.Error = fmt.Sprintf("execution cancelled before evidence persistence: %v", e)
			runErr = e
		}
		if task == 0 {
			rule := quality.ReportDigestExcludesReview
			digest, e := appendQualityReport(p.Root, report, record, reviewed, rule)
			if e != nil {
				if p.TasksDir != "" {
					record.Success = false
					record.Error = e.Error()
				}
				return e
			}
			record.ReportDigest = digest
			record.ReportDigestRule = rule
		}
		replaceRun(current, record)
		if final {
			current.OwedSuites = quality.RemainingOwed(policy, current.OwedSuites, record)
			if record.Success {
				current.VerifyResult = flow.VerifyPass
			} else {
				current.VerifyResult = flow.VerifyFail
			}
		}
		return nil
	}, nil)
	fmt.Print(quality.Summary(record))
	if task == 0 {
		printCheckedTasks(quality.CheckedTasks(contract, initial.QualityRuns))
	}
	for _, b := range quality.SuitesBeyondNamed(record) {
		fmt.Printf("note: suite %s ran %d test(s) beyond the %d this run names; its command can read %s to run only the named tests\n", b.Suite, b.Extra, b.Named, quality.TestsEnv)
	}
	if reused := quality.ReusedSuites(record); len(reused) > 0 {
		fmt.Printf("note: reused %d suite(s) from run %s on the same inputs (%s); mulix verify --fresh runs them again\n", len(reused), opts.Previous.ID, strings.Join(reused, ", "))
	}
	for _, o := range record.OwedSuites() {
		fmt.Printf("note: suite %s did not run, so not every suite passed; the change owes it: %s. %s\n", o.Suite, o.Reason, owedPayoff(policy, o.Suite))
	}
	if saveErr != nil {
		return fmt.Errorf("could not persist execution evidence (previous result remains invalidated): %w", saveErr)
	}
	if runErr != nil {
		return runErr
	}
	printContextSummary(r)
	return nil
}
