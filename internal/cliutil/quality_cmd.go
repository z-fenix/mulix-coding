package cliutil

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/guard"
	"github.com/z-fenix/mulix-coding/internal/lockfile"
	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newVerifyCmd() *cobra.Command {
	var change string
	var fresh bool
	cmd := &cobra.Command{Use: "verify", Short: "Run the change's final run and bind the delivery report to current inputs", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		// One full run per project (ADR 0013): its runs fight over the same
		// databases, ports and memory, and lose hours to failures that are
		// not test results. The lock is taken before any input is read.
		store, r, err := resolveCommandContext(cmd, change, sessionctx.Inspect)
		if err != nil || r.State == nil {
			// Report the resolution error without queueing for it.
			return runVerification(cmd, change, fresh)
		}
		release, err := holdVerifyLock(cmd, "mulix verify", store.Root(), r.State.Change)
		if err != nil {
			return err
		}
		defer release()
		return runVerification(cmd, change, fresh)
	}}
	cmd.Flags().StringVar(&change, "change", "", "change id (must match effective session context)")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "run every suite again instead of reusing those the previous run passed on the same inputs")
	return cmd
}

// holdVerifyLock waits for the verification lock of root's project, which every
// worktree of its repository on this machine shares, printing who holds it
// while it waits, and returns its release. A platform without file locks runs
// unqueued, with a note.
func holdVerifyLock(cmd *cobra.Command, command, root, change string) (func(), error) {
	project, err := gitread.Repository(cmd.Context(), root)
	if err != nil {
		return nil, fmt.Errorf("verification lock: %w", err)
	}
	where, _ := os.Getwd()
	holder := fmt.Sprintf("%s of change %q in %s (pid %d, since %s)", command, change, where, os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	errOut := cmd.ErrOrStderr()
	lock, err := lockfile.AcquireMachine(cmd.Context(), lockfile.VerifyKey(project), holder, func(current string) {
		if current == "" {
			current = "another run"
		}
		fmt.Fprintf(errOut, "waiting for this project's verification lock, held by %s; Ctrl-C stops waiting\n", current)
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

// appendQualityReport rewrites the report's quality runs section for record
// (ADR 0013) and returns the report's digest. A non-nil reviewed snapshot must
// still match the report.
func appendQualityReport(root, rel string, record quality.RunRecord, reviewed []byte) (string, error) {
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
	return quality.ReportDigest(data), nil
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

// ownSuites are the suites a change's final run needs the environment of: all,
// or under a merge queue those it takes tests of. A mapping that cannot be read
// is reported by the run itself.
func ownSuites(p quality.Project, policy quality.Policy) []string {
	if !policy.Queue {
		return nil
	}
	report, _ := quality.ReadProjectFile(p.Root, p.ReportPath)
	mapping, _ := quality.ParseAcceptanceMap(report)
	return quality.OwnSuites(policy, mapping)
}

// runVerification takes the change's final run, on the content that is
// delivered: every suite of the policy or, under a merge queue, what proves
// the change alone.
func runVerification(cmd *cobra.Command, change string, fresh bool) error {
	store, r, err := resolveCommandContext(cmd, change, sessionctx.Mutate)
	if err != nil {
		return err
	}
	if err := requireChange(r); err != nil {
		return err
	}
	initial := *r.State
	// Finishing can change the Git revision or source after verify-pass.
	// Recheck in place without bypassing archive's current-evidence guard.
	if initial.Phase != flow.PhaseVerify && initial.Phase != flow.PhaseArchive || initial.Archived {
		return fmt.Errorf("verify runs only in an active verify or archive phase; this change is in %s", initial.Phase)
	}
	if err := guard.CheckAmendment(store.Root(), initial); err != nil {
		return err
	}
	p := initial.QualityProject(store.Root())
	contract, err := quality.LoadContract(p)
	if err != nil {
		return err
	}
	policy := contract.Policy()
	// Before the previous result is touched: an environment that is not ready
	// is not a test result (ADR 0013), nor is a target branch this clone does
	// not have.
	if _, err := quality.ChangeBase(cmd.Context(), p.Root, policy); err != nil {
		return err
	}
	if err := quality.RunPreflight(cmd.Context(), p, policy, cmd.ErrOrStderr()); err != nil {
		return err
	}
	// Then the suites that need more than the project does: one whose
	// environment is missing runs only elsewhere, or later if a human said so
	// (ADR 0017).
	missing, err := quality.RunSuitePreflights(cmd.Context(), p, policy, ownSuites(p, policy), cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	if contract, err = contract.WithOwed(policy, missing, p.Owed); err != nil {
		return missingSuitesAdvice(err, initial)
	}
	if policy.Queue && len(missing) > 0 {
		now, err := quality.ExecutionFingerprint(cmd.Context(), p, contract)
		if err != nil {
			return err
		}
		if err := contract.CheckLeftToQueue(suiteFailures(initial), now.Source); err != nil {
			return err
		}
	}
	inputsMatch := func(s *flow.State) bool {
		return s.Phase == initial.Phase && !s.Archived && len(s.Amendments) == len(initial.Amendments)
	}
	// Invalidate the old result before starting subprocesses. Interruptions and
	// failed final writes must never leave an earlier green usable.
	pending := quality.RunRecord{ID: "pending-" + rand.Text(), Started: time.Now().UTC(), Error: "execution started but has not completed"}
	opts := quality.RunOptions{Fresh: fresh}
	_, err = state.Update(cmd.Context(), p.Root, r.Change, func(current *flow.State) error {
		if !inputsMatch(current) {
			return fmt.Errorf("change phase or inputs changed before execution")
		}
		opts.Failures = current.SuiteFailures
		if previous := current.FinalRun; previous != nil {
			// The run it replaces is what it may reuse (ADR 0013).
			opts.Previous = previous
			current.SuiteFailures = quality.AddSuiteFailures(current.SuiteFailures, *previous)
		}
		current.FinalRun, current.VerifyResult = &pending, flow.VerifyPending
		return nil
	}, nil)
	if err != nil {
		return err
	}
	// The review may already be recorded (ADR 0013); only keep the report from
	// changing during the run.
	reviewed, runErr := readReportSnapshot(p.Root, p.ReportPath)
	if runErr == nil {
		// The acceptance mapping is written before the run and judged by it;
		// the report digest binds it to the record (ADR 0009).
		var mapping []quality.AcceptanceEntry
		if mapping, runErr = quality.ParseAcceptanceMap(reviewed); runErr == nil {
			if runErr = quality.CheckAcceptanceMap(contract, mapping); runErr == nil {
				runErr = contract.CheckOwedMapping(mapping)
			}
		}
		contract = contract.ForFinal(mapping).WithWaivers(mapping, p.Waivers)
	}
	record := pending
	if runErr == nil {
		record, runErr = quality.Run(cmd.Context(), p, contract, path.Join(r.ScratchDir, "verification"), opts)
	} else {
		record.Finished = time.Now().UTC()
		record.Error = runErr.Error()
	}
	// Persist a failed/cancelled attempt using a bounded independent context.
	// The test command itself never runs under the change lock.
	uncancelled := context.WithoutCancel(cmd.Context())
	persistCtx, cancel := context.WithTimeout(uncancelled, 5*time.Second)
	defer cancel()
	_, saveErr := state.Update(persistCtx, p.Root, r.Change, func(current *flow.State) error {
		if !inputsMatch(current) {
			return fmt.Errorf("change phase or inputs changed during execution; result not accepted")
		}
		if latest := current.FinalRun; latest == nil || latest.ID != pending.ID || latest.Error != pending.Error {
			return fmt.Errorf("this execution attempt was replaced or invalidated")
		}
		fail := func(err error) {
			record.Success, record.Error, runErr = false, err.Error(), err
			record.Incomplete = cmd.Context().Err() != nil
		}
		if record.Success {
			if now, err := quality.ExecutionFingerprint(uncancelled, p, contract); err != nil || now != record.Snapshot {
				fail(errors.New("inputs changed before evidence persistence"))
			}
		}
		// The independent context permits persisting failure after cancellation;
		// it must not turn a cancelled successful subprocess into pass evidence.
		if err := cmd.Context().Err(); err != nil && record.Success {
			fail(fmt.Errorf("execution cancelled before evidence persistence: %w", err))
		}
		digest, err := appendQualityReport(p.Root, p.ReportPath, record, reviewed)
		if err != nil {
			record.Success, record.Error = false, err.Error()
			return err
		}
		record.ReportDigest = digest
		current.FinalRun = &record
		if record.Success {
			current.ReviewApproval = current.ReviewApproval.ProvenBy(uncancelled, p, contract, record)
		}
		current.OwedSuites = quality.RemainingOwed(policy, current.OwedSuites, record)
		current.VerifyResult = flow.VerifyFail
		if record.Success {
			current.VerifyResult = flow.VerifyPass
		} else if record.Incomplete {
			current.VerifyResult = flow.VerifyIncomplete
		}
		return nil
	}, nil)
	fmt.Print(quality.Summary(record))
	if reused := quality.ReusedSuites(record); len(reused) > 0 {
		fmt.Printf("note: reused %d suite(s) from run %s on the same inputs (%s); mulix verify --fresh runs them again\n", len(reused), opts.Previous.ID, strings.Join(reused, ", "))
	}
	if record.Success {
		for _, suite := range quality.UnstableSuites(record) {
			fmt.Printf("note: unstable %s\n", suite)
		}
	}
	for _, note := range record.QueueNotes() {
		fmt.Println("note: " + note)
	}
	for _, o := range record.OwedSuites() {
		fmt.Printf("note: suite %s did not run, so not every suite passed; the change owes it: %s. %s\n", o.Suite, o.Reason, owedPayoff(policy, o.Suite))
	}
	if saveErr != nil {
		return fmt.Errorf("could not persist execution evidence (previous result remains invalidated): %w", saveErr)
	}
	if runErr != nil {
		if record.Incomplete {
			fmt.Println(guard.RetryIncomplete)
		}
		return runErr
	}
	printContextSummary(r)
	return nil
}
