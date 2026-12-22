package cliutil

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
	"github.com/z-fenix/mulix-coding/internal/state"
)

// mergeReady is a change in archive, reviewed and verified on committed
// content that is recorded for main.
func mergeReady(t *testing.T) (root, reviewed string) {
	t.Helper()
	root = deliveryInArchive(t)
	if err := exec.Command("git", "-C", root, "merge-tree", "--write-tree", "HEAD", "HEAD").Run(); err != nil {
		t.Skip("this Git cannot repeat a merge")
	}
	deliveryGit(t, root, "config", "user.name", "Mulix Fixture")
	deliveryGit(t, root, "config", "user.email", "fixture@example.invalid")
	qualityCLIFile(t, root, "note.txt", "ours\n")
	commitFixture(t, root, "own note")
	recordFixtureReview(t)
	qualityCommand(t, "verify")
	commitRecord(t, root)
	return root, deliveryGit(t, root, "rev-parse", "HEAD~1")
}

func othersOnMain(t *testing.T, root string, files map[string]string) {
	t.Helper()
	deliveryGit(t, root, "switch", "-q", "main")
	for name, text := range files {
		qualityCLIFile(t, root, name, text)
		deliveryGit(t, root, "add", "--", name)
	}
	deliveryGit(t, root, "commit", "-qm", "others' work")
	deliveryGit(t, root, "switch", "-q", "feature")
}

// A clean merge of the target branch keeps the approval and the final run, up
// to the archived change (AC-016). What merged is not what that run tested, so
// archive needs the full backstop.
func TestCleanMergeKeepsReviewAndFinalRun(t *testing.T) {
	for _, tc := range []struct{ name, merge string }{{"fast-forward", "--ff-only"}, {"merge commit", "--no-ff"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(quality.RegressionDirEnv, t.TempDir())
			root, reviewed := mergeReady(t)
			run := func() string {
				t.Helper()
				s, err := state.Load(root, "quality")
				if err != nil {
					t.Fatal(err)
				}
				return s.FinalRun.ID
			}
			before := run()
			othersOnMain(t, root, map[string]string{"other.go": "package fixture\nconst other = 1\n"})
			deliveryGit(t, root, "merge", "-q", "--no-edit", "main")

			// Until the target branch is known, the merge counts in full.
			v := readHandoffBlocked(t)
			if r := v.ReReview; r == nil || r.Since != reviewed || !slices.Equal(r.Files, []string{"other.go"}) || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "mulix integration target") {
				t.Fatalf("a merge of an unknown target: %+v", r)
			}

			recordDeliveryTarget(t, "local", "main")
			if v = readHandoffBlocked(t); v.ReReview != nil || !strings.Contains(v.Next, "Archive phase") {
				t.Fatalf("a clean merge asks for a re-review: %+v, %s", v.ReReview, v.Next)
			}
			qualityCommand(t, "integration", "prepare")
			deliveryGit(t, root, "switch", "-q", "main")
			deliveryGit(t, root, "merge", "-q", "--no-edit", tc.merge, "feature")
			qualityCommand(t, "state", "set", "archive_confirmation", "confirmed")
			rejectDeliveryCommand(t, "what merged differs from what the final run tested: other.go.", "state", "transition", "archived")
			target := filepath.Join(t.TempDir(), "main")
			deliveryGit(t, root, "worktree", "add", "-q", "--detach", target)
			qualityCommand(t, "regression", "run", "--checkout", target)
			qualityCommand(t, "state", "transition", "archived")
			if after := run(); after != before {
				t.Fatalf("the final run was repeated: %s, then %s", before, after)
			}
		})
	}
}

// What someone decided in a merge voids both, and the re-review is only about
// that (AC-017).
func TestHandWorkInAMergeIsReviewedAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		merge func(t *testing.T, root string)
		want  string
	}{
		{"a resolved conflict", func(t *testing.T, root string) {
			othersOnMain(t, root, map[string]string{"note.txt": "theirs\n", "other.go": "package fixture\nconst other = 1\n"})
			if err := exec.Command("git", "-C", root, "merge", "-q", "main").Run(); err == nil {
				t.Fatal("the fixture's merge has no conflict")
			}
			rejectDeliveryCommand(t, "a merge is in progress", "integration", "prepare")
			qualityCLIFile(t, root, "note.txt", "both\n")
			deliveryGit(t, root, "add", "--", "note.txt")
			deliveryGit(t, root, "commit", "-q", "--no-edit")
		}, "note.txt"},
		{"an edited merge", func(t *testing.T, root string) {
			othersOnMain(t, root, map[string]string{"other.go": "package fixture\nconst other = 1\n"})
			deliveryGit(t, root, "merge", "-q", "--no-commit", "--no-ff", "main")
			qualityCLIFile(t, root, "value.go", "package fixture\nfunc Value() int {return 1 + 1}\n")
			deliveryGit(t, root, "add", "--", "value.go")
			deliveryGit(t, root, "commit", "-q", "-m", "merge main")
		}, "value.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, reviewed := mergeReady(t)
			recordDeliveryTarget(t, "local", "main")
			tc.merge(t, root)
			rejectDeliveryCommand(t, "changed since revision "+reviewed+": "+tc.want, "integration", "prepare")
			v := readHandoffBlocked(t)
			if r := v.ReReview; r == nil || r.Since != reviewed || !slices.Equal(r.Files, []string{tc.want}) || !strings.Contains(v.Next, "Spec axis only what the change itself did") {
				t.Fatalf("re-review = %+v, %s", r, v.Next)
			}
			if text := qualityCommand(t, "handoff"); !strings.Contains(text, "re-review: what the change itself did since revision "+reviewed+"\n  - "+tc.want+"\n") {
				t.Fatalf("handoff does not list the file:\n%s", text)
			}

			qualityCommand(t, "verify")
			rejectDeliveryCommand(t, "obtain a new review (changed since revision "+reviewed+": "+tc.want, "integration", "prepare")
			report := trackerRead(t, filepath.Join(root, filepath.FromSlash(qualityReportPath)))
			qualityCLIFile(t, root, qualityReportPath, strings.Replace(report, fixtureReview, twoAxisVerdict("approved", specAxisApproved, "blocking: []\n"), 1))
			recordFixtureReview(t)
			commitRecord(t, root)
			qualityCommand(t, "integration", "prepare")
		})
	}
}
