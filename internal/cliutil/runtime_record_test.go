package cliutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

// TestPrepareRequiresTheCommittedRecord: the change's record (spec, cards,
// report, authored tests, design) lands with the request, and committing it
// after the final verification keeps that verification current.
func TestPrepareRequiresTheCommittedRecord(t *testing.T) {
	f := newTrackerFixture(t)
	f.publishSpec()
	qualityCommand(t, "state", "set", "spec_approved", "true")
	qualityCommand(t, "state", "transition", "design-skipped")
	if err := os.MkdirAll(filepath.Join(f.root, filepath.FromSlash(f.s.TasksDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	qualityCLIFile(t, f.root, quality.PolicyPath, issueTaskPolicy)
	qualityCommand(t, "state", "transition", "tasks-complete", "--single-task")
	s := f.load()
	writeSingleTaskBuild(t, f.root, s)
	qualityCommand(t, "state", "transition", "build-complete")
	qualityCLIFile(t, f.root, s.ReportPath, singleTaskReport)

	deliveryGit(t, f.root, "init", "-q", "-b", "main")
	deliveryGit(t, f.root, "config", "core.autocrlf", "false")
	deliveryGit(t, f.root, "commit", "-q", "--allow-empty", "-m", "base")
	deliveryGit(t, f.root, "switch", "-qc", "feature")
	deliveryGit(t, f.root, "add", "-A", "--", ".", ":(exclude).mulix/.runtime")
	deliveryGit(t, f.root, "commit", "-qm", "delivery")
	verified := deliveryGit(t, f.root, "rev-parse", "HEAD")
	qualityCommand(t, "verify")
	recordFixtureReview(t)
	qualityCommand(t, "state", "transition", "verify-pass")
	recordDeliveryTarget(t, "local", "main")

	// Anything beyond the record still needs a new verification.
	qualityCLIFile(t, f.root, "NOTES.md", "not part of the record\n")
	deliveryGit(t, f.root, "add", "NOTES.md")
	deliveryGit(t, f.root, "commit", "-qm", "notes")
	rejectDeliveryCommand(t, "verification is stale", "integration", "prepare")
	deliveryGit(t, f.root, "reset", "-q", "--hard", verified)

	dir := ".mulix/.runtime/" + s.Change + "/"
	out, err := runPresetCLI(t, "integration", "prepare")
	if err != nil {
		out += err.Error()
	}
	if err == nil || !strings.Contains(out, "commit the change's record") || !strings.Contains(out, dir+"report.md") || !strings.Contains(out, dir+"spec.md") {
		t.Fatalf("prepare should name the uncommitted record: %v\n%s", err, out)
	}
	if strings.Contains(out, "state.yaml") || strings.Contains(out, "/sdd/") {
		t.Fatalf("state.yaml and the sdd/ ledger stay local:\n%s", out)
	}

	deliveryGit(t, f.root, "add", "-A", "--", ".mulix/.runtime", ":(exclude)"+dir+"state.yaml")
	deliveryGit(t, f.root, "commit", "-qm", "the change's record")
	qualityCommand(t, "integration", "prepare")
	if head := deliveryGit(t, f.root, "rev-parse", "HEAD"); head == verified || f.load().Integration.Candidate.OID != head {
		t.Fatalf("the candidate should be the record commit %s: %+v", head, f.load().Integration.Candidate)
	}
}
