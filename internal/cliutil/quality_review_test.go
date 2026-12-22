package cliutil

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// Cancel a real context deterministically at the runner's post-suite check,
// rather than relying on a timer to hit the small final-suite/persistence gap.
type cancelAfterSuiteContext struct {
	context.Context
	cancel context.CancelFunc
}

func (c *cancelAfterSuiteContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	if fn := runtime.FuncForPC(pc); fn != nil && strings.HasSuffix(fn.Name(), "/quality.Run") {
		c.cancel()
	}
	return c.Context.Err()
}
func prepareQualityVerification(t *testing.T, root string) {
	t.Helper()
	initMulixRoot(t, root)
	setupQualityCLI(t, root, "quality")
	buildValue(t, root)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, root, qualityReportPath, approvedReport)
}
func TestQualityCLICancelledAfterFinalSuiteCannotPersistPass(t *testing.T) {
	root := chdirTemp(t)
	prepareQualityVerification(t, root)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &cancelAfterSuiteContext{Context: parent, cancel: cancel}
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"verify"})
	err := cmd.ExecuteContext(ctx)
	if parent.Err() == nil {
		t.Fatal("cancellation boundary was not reached")
	}
	if err == nil {
		t.Fatal("cancelled final-suite execution returned success")
	}
	loaded, err := state.Load(root, "quality")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.FinalRun == nil || loaded.FinalRun.Success || loaded.FinalRun.Error == "" || loaded.VerifyResult == flow.VerifyPass {
		t.Fatalf("cancelled execution persisted pass: %+v", loaded)
	}
	if _, err := runPresetCLI(t, "state", "transition", "verify-pass"); err == nil {
		t.Fatal("cancelled run accepted by normal gate")
	}
}
func TestQualityCLIVerificationCannotSurviveCorrectivePhaseCycle(t *testing.T) {
	for _, start := range []string{"verify", "archive"} {
		t.Run(start, func(t *testing.T) {
			root := chdirTemp(t)
			prepareQualityVerification(t, root)
			qualityCommand(t, "verify")
			before, err := state.Load(root, "quality")
			if err != nil {
				t.Fatal(err)
			}
			if start == "archive" {
				recordFixtureReview(t)
				qualityCommand(t, "state", "transition", "verify-pass")
			}
			// A blocked review returns the change to build while its final
			// verification still passed.
			report := qualityReportPath
			approved := trackerRead(t, filepath.Join(root, report))
			qualityCLIFile(t, root, report, issueAcceptanceMap+"```mulix-review\nreviewer: independent test reviewer\nresult: blocked\naxes:\n  standards: approved\n  spec: blocked\nblocking:\n  - 'spec: AC-001 needs another case'\n```\n")
			recordFixtureReview(t)
			qualityCommand(t, "state", "transition", "verify-fail")
			qualityCommand(t, "state", "transition", "build-complete")
			qualityCLIFile(t, root, report, strings.Replace(approved, fixtureReview, twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"+resolved("spec: AC-001 needs another case")), 1))
			recordFixtureReview(t)
			if _, err := runPresetCLI(t, "state", "transition", "verify-pass"); err == nil {
				t.Fatal("old final verification accepted after corrective phase cycle")
			}
			qualityCommand(t, "verify")
			after, err := state.Load(root, "quality")
			if err != nil {
				t.Fatal(err)
			}
			if after.FinalRun.ID == before.FinalRun.ID {
				t.Fatal("fresh verification did not replace the old run")
			}
			recordFixtureReview(t)
			qualityCommand(t, "state", "transition", "verify-pass")
			prepareLocalArchiveFixture(t, root)
			qualityCommand(t, "state", "transition", "archived")
		})
	}
}
