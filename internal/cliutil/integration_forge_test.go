package cliutil

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/state"
)

func TestIntegrationForgeSquashRequiresCurrentMatchedRequest(t *testing.T) {
	root := deliveryInArchive(t)
	f := fakeTrackerForRoot(t, root)
	recordDeliveryTarget(t, "github", "main", "--host", "tracker.example.test", "--project", "team/project")
	commitAndPrepareDelivery(t, root)
	head := deliveryGit(t, root, "rev-parse", "HEAD")
	const elsewhere = "feda0987654321feda0987654321feda09876543"
	result := deliveryGit(t, root, "commit-tree", head+"^{tree}", "-p", deliveryGit(t, root, "rev-parse", "main"), "-m", "squashed")
	request := func(status string, merged bool, mergedAt, base, source string, id int) {
		qualityCLIFile(t, f.fake, "pull.json", fmt.Sprintf(`{"id":%d,"number":5,"state":%q,"merged":%t,"merged_at":%s,"merge_commit_sha":%q,"head":{"sha":%q},"base":{"ref":%q,"repo":{"id":42,"full_name":"team/project"}}}`, id, status, merged, mergedAt, result, source, base))
	}
	request("open", false, "null", "main", head, 700)
	// The forge's merge of the linked request is the human's archive choice:
	// no archive_confirmation is set on this route.
	rejectDeliveryCommand(t, "archive_confirmation confirmed", "guard", "archived")
	qualityCommand(t, "integration", "link", "5")
	original := trackerRead(t, state.PathFor(root, "quality"))
	rejectDeliveryCommand(t, "not verifiably merged", "guard", "archived")
	request("closed", false, "null", "main", head, 700)
	rejectDeliveryCommand(t, "not verifiably merged", "state", "transition", "archived")
	const time = `"2026-11-28T03:00:00Z"`
	request("closed", true, time, "other", head, 700)
	rejectDeliveryCommand(t, "pinned base", "guard", "archived")
	request("closed", true, time, "main", elsewhere, 700)
	rejectDeliveryCommand(t, "verified candidate", "guard", "archived")
	request("closed", true, time, "main", head, 701)
	rejectDeliveryCommand(t, "not verifiably merged", "state", "transition", "archived")
	request("closed", true, time, "main", head, 700)
	rejectDeliveryCommand(t, "already integrated", "state", "transition", "archive-feedback", "--reason", "feedback after merge")
	t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "1")
	rejectDeliveryCommand(t, "cannot read", "state", "transition", "archived")
	t.Setenv("MULIX_TRACKER_WORKFLOW_OFFLINE", "")
	qualityCommand(t, "guard", "archived")
	value := trackerRead(t, filepath.Join(root, "value.go"))
	t.Setenv("MULIX_TRACKER_WORKFLOW_EDIT_ON_PR_READ", filepath.Join(root, "value.go"))
	rejectDeliveryCommand(t, "verification is stale", "state", "transition", "archived")
	t.Setenv("MULIX_TRACKER_WORKFLOW_EDIT_ON_PR_READ", "")
	qualityCLIFile(t, root, "value.go", value)
	if trackerRead(t, state.PathFor(root, "quality")) != original {
		t.Fatal("a failed forge check rewrote archive state")
	}
	qualityCommand(t, "state", "transition", "archived")
	s, err := state.Load(root, "quality")
	if err != nil || !s.Archived || s.Integration.Evidence == nil || s.Integration.Evidence.ResultOID != result || s.Integration.Candidate.OID != head {
		t.Fatalf("expected exact squashed result distinct from tested head: archive=%v error=%v", s.Archived, err)
	}
	if calls := f.calls("calls"); strings.Contains(calls, "POST") || strings.Contains(calls, "PATCH") {
		t.Fatalf("forge evidence issued a mutation: %s", calls)
	}
}
