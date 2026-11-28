package tracker_test

import (
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

func TestReadIntegrationRequestUsesActualForgeMerge(t *testing.T) {
	fakeProviderCLIs(t)
	const head = "0123456789abcdef0123456789abcdef01234567"
	const result = "fedcba9876543210fedcba9876543210fedcba98"
	gh := tracker.Target{Kind: "github", Host: "github.example.test", Project: "team/repo", ProjectID: "42"}
	gl := tracker.Target{Kind: "gitlab", Host: "git.example.test", Project: "team/sub/repo", ProjectID: "73"}
	ghRoute := "gh api repos/team/repo/pulls/5 --hostname github.example.test"
	glRoute := "glab api projects/73/merge_requests/5 --hostname git.example.test"
	ghMerged := `{"id":19001,"number":5,"state":"closed","merged":true,"merged_at":"2026-11-28T02:03:04Z","head":{"sha":"` + head + `"},"base":{"ref":"main","repo":{"id":42,"full_name":"team/repo"}},"merge_commit_sha":"` + result + `"}`
	glMerged := `{"id":29001,"iid":5,"state":"merged","merged_at":"2026-11-28T02:03:04Z","sha":"` + head + `","diff_refs":{"head_sha":"` + head + `"},"target_branch":"main","target_project_id":73,"merge_commit_sha":null,"squash_commit_sha":"` + result + `"}`
	for _, tc := range []struct {
		name, route, response, wantState, wantID, wantResult string
		target                                               tracker.Target
		fail                                                 bool
	}{
		{"github squash", ghRoute, ghMerged, "merged", "19001", result, gh, false},
		{"github test merge is not evidence", ghRoute, strings.Replace(ghMerged, `"state":"closed","merged":true,"merged_at":"2026-11-28T02:03:04Z"`, `"state":"open","merged":false,"merged_at":null`, 1), "open", "19001", "", gh, false},
		{"gitlab squash", glRoute, glMerged, "merged", "29001", result, gl, false},
		{"gitlab wrong target", glRoute, strings.Replace(glMerged, `"target_project_id":73`, `"target_project_id":99`, 1), "", "", "", gl, true},
		{"gitlab different source revisions", glRoute, strings.Replace(glMerged, `"head_sha":"`+head, `"head_sha":"`+result, 1), "", "", "", gl, true},
		{"github wrong base repository", ghRoute, strings.Replace(ghMerged, `"id":42`, `"id":99`, 1), "", "", "", gh, true},
		{"github closed unmerged", ghRoute, strings.Replace(ghMerged, `"merged":true,"merged_at":"2026-11-28T02:03:04Z"`, `"merged":false,"merged_at":null`, 1), "closed", "19001", "", gh, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setIssueRoutes(t, map[string]issueRoute{
				"gh api repos/team/repo --hostname github.example.test":           {Response: `{"id":42,"full_name":"team/repo"}`},
				"glab api projects/team%2Fsub%2Frepo --hostname git.example.test": {Response: `{"id":73,"path_with_namespace":"team/sub/repo"}`},
				tc.route: {Response: tc.response},
			})
			got, err := (tracker.Client{}).ReadIntegrationRequest(t.Context(), tc.target, "5")
			if tc.fail {
				if err == nil {
					t.Fatalf("wrong or ambiguous request accepted: %+v", got)
				}
				return
			}
			if err != nil || got.State != tc.wantState || got.ID != tc.wantID || got.HeadOID != head || got.Base != "main" || got.ResultOID != tc.wantResult {
				t.Fatalf("request evidence: %+v, %v", got, err)
			}
		})
	}
}
