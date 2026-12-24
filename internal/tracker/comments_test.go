package tracker_test

import (
	"os"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const (
	testGitHubComment = `mutation($issue:ID!,$body:String!){addComment(input:{subjectId:$issue,body:$body}){subject{id}}}`
	testGitLabNote    = `mutation($id:NoteableID!,$body:String!){createNote(input:{noteableId:$id,body:$body}){note{id} errors}}`
)

func TestEventMarkerNamesTheChangeAndEvent(t *testing.T) {
	b := tracker.ChangeBinding{RemoteKey: "c362d35f"}
	if got := b.EventMarker("landed"); got != "<!-- mulix:issue:c362d35f:landed -->" {
		t.Fatalf("EventMarker = %q", got)
	}
}

func TestCommentAddressesTheImmutableIssue(t *testing.T) {
	const body = "<!-- marker -->\nLanded in abc (PR #5)."
	githubRequest := map[string]any{"query": testGitHubComment, "variables": map[string]any{"issue": "I_original", "body": body}}
	gitlabCall := "glab api graphql --hostname gitlab.com -f query=" + testGitLabNote + " -f id=gid://gitlab/Issue/512 -f body=" + body
	const noted = `{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/1"},"errors":[]}}}`
	for _, tc := range []struct {
		name   string
		target tracker.Target
		routes map[string]issueRoute
		ok     bool
	}{
		{"GitHub", testGitHubTarget, map[string]issueRoute{testGitHubGraphQL: {Request: githubRequest, Response: `{"data":{"addComment":{"subject":{"id":"I_original"}}}}`}}, true},
		{"GitHub other subject", testGitHubTarget, map[string]issueRoute{testGitHubGraphQL: {Request: githubRequest, Response: `{"data":{"addComment":{"subject":{"id":"I_other"}}}}`}}, false},
		{"GitHub error", testGitHubTarget, map[string]issueRoute{testGitHubGraphQL: {Request: githubRequest, Response: `{"errors":[{"message":"fake-auth-secret"}]}`}}, false},
		{"GitHub failure", testGitHubTarget, map[string]issueRoute{testGitHubGraphQL: {Request: githubRequest, Fail: true}}, false},
		{"GitLab", testGitLabTarget, map[string]issueRoute{gitlabCall: {Response: noted}}, true},
		{"GitLab mutation error", testGitLabTarget, map[string]issueRoute{gitlabCall: {Response: strings.Replace(noted, `"errors":[]`, `"errors":["fake-auth-secret"]`, 1)}}, false},
		{"GitLab no note", testGitLabTarget, map[string]issueRoute{gitlabCall: {Response: `{"data":{"createNote":{"errors":[]}}}`}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeProviderCLIs(t)
			setIssueRoutes(t, tc.routes)
			err := (tracker.Client{}).Comment(t.Context(), tc.target, tracker.Issue{ID: "512", Number: "7", NodeID: "I_original"}, body)
			if (err == nil) != tc.ok || (err != nil && strings.Contains(err.Error(), "fake-auth-secret")) {
				t.Fatalf("unexpected or unsanitized comment result: %v", err)
			}
		})
	}

	log := fakeProviderCLIs(t)
	setIssueRoutes(t, map[string]issueRoute{})
	for name, call := range map[string]func() error{
		"GitHub without node ID": func() error {
			return (tracker.Client{}).Comment(t.Context(), testGitHubTarget, tracker.Issue{ID: "512", Number: "7"}, body)
		},
		"GitLab without ID": func() error {
			return (tracker.Client{}).Comment(t.Context(), testGitLabTarget, tracker.Issue{Number: "7"}, body)
		},
		"blank body": func() error {
			return (tracker.Client{}).Comment(t.Context(), testGitLabTarget, tracker.Issue{ID: "512", Number: "7"}, " \n")
		},
		"unverified target": func() error {
			return (tracker.Client{}).Comment(t.Context(), tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo"}, tracker.Issue{ID: "512", Number: "7"}, body)
		},
	} {
		if call() == nil {
			t.Errorf("%s: expected a refusal", name)
		}
	}
	if calls, _ := os.ReadFile(log); len(calls) != 0 {
		t.Fatalf("refused comments must not call the provider:\n%s", calls)
	}
}

func TestHasCommentReadsEveryPage(t *testing.T) {
	const marker = "<!-- mulix:issue:k:landed -->"
	for _, tc := range []struct {
		name, pages string
		fail        bool
		found, ok   bool
	}{
		{"second page", `[{"body":"thanks"}]` + "\n" + `[{"body":"` + marker + `\nLanded."}]` + "\n", false, true, true},
		{"inline mention", `[{"body":"see ` + marker + ` above"}]` + "\n", false, false, true},
		{"none", "[]\n", false, false, true},
		{"missing body", `[{"id":1}]` + "\n", false, false, false},
		{"not pages", `{"body":"x"}`, false, false, false},
		{"empty listing", "", false, false, false},
		{"provider failure", "", true, false, false},
	} {
		for _, target := range []tracker.Target{testGitHubTarget, testGitLabTarget} {
			t.Run(tc.name+" "+target.Kind, func(t *testing.T) {
				fakeProviderCLIs(t)
				listing := "gh api repos/team/repo/issues/7/comments?per_page=100 --hostname github.com --paginate"
				if target.Kind == "gitlab" {
					listing = "glab api projects/74/issues/7/notes?per_page=100 --hostname gitlab.com --paginate"
				}
				setIssueRoutes(t, map[string]issueRoute{
					testGitHubProbe: testGitHubProbeRoute(),
					listing:         {Response: tc.pages, Fail: tc.fail},
				})
				found, err := (tracker.Client{}).HasComment(t.Context(), target, tracker.Issue{ID: "512", Number: "7"}, marker)
				if found != tc.found || (err == nil) != tc.ok {
					t.Fatalf("HasComment = %v, %v", found, err)
				}
			})
		}
	}
	for name, input := range map[string][2]string{"multiline marker": {"7", "a\nb"}, "blank marker": {"7", ""}, "reusable path": {"7/../8", marker}} {
		if _, err := (tracker.Client{}).HasComment(t.Context(), testGitLabTarget, tracker.Issue{Number: input[0]}, input[1]); err == nil {
			t.Errorf("%s: expected a refusal", name)
		}
	}
}

func TestCloseNotPlannedRecordsTheReasonOnGitHub(t *testing.T) {
	log := fakeProviderCLIs(t)
	const get = "gh api repos/team/repo/issues/7 --hostname github.com"
	setIssueRoutes(t, map[string]issueRoute{
		testGitHubProbe: testGitHubProbeRoute(),
		get:             {Response: `{"id":512,"number":7,"node_id":"I_original","repository_url":"https://api.github.com/repos/team/repo","state":"open","body":"body"}`},
		testGitHubGraphQL: {
			Request: map[string]any{
				"query":     `mutation($issue:ID!){closeIssue(input:{issueId:$issue,stateReason:NOT_PLANNED}){issue{id number state}}}`,
				"variables": map[string]any{"issue": "I_original"},
			},
			Response: `{"data":{"closeIssue":{"issue":{"id":"I_original","number":7,"state":"CLOSED"}}}}`,
		},
	})
	issue := tracker.Issue{ID: "512", Number: "7", NodeID: "I_original", Body: "body"}
	if err := (tracker.Client{}).CloseNotPlanned(t.Context(), testGitHubTarget, issue); err != nil {
		t.Fatalf("CloseNotPlanned: %v", err)
	}
	if calls, err := os.ReadFile(log); err != nil || !strings.HasSuffix(string(calls), testGitHubGraphQL+"\n") {
		t.Fatalf("expected the not-planned mutation last: %v\n%s", err, calls)
	}
}

func TestReopenConfirmsTheSameIssue(t *testing.T) {
	const github, gitlab = "gh api repos/team/repo/issues/7 --hostname github.com", "glab api projects/74/issues/7 --hostname gitlab.com"
	gitlabReopen := strings.Replace(testGitLabCloseCall("gitlab.com"), "stateEvent:CLOSE", "stateEvent:REOPEN", 1)
	for _, tc := range []struct {
		name, state string
		ok          bool
	}{{"open", "OPEN", true}, {"still closed", "CLOSED", false}} {
		t.Run(tc.name, func(t *testing.T) {
			fakeProviderCLIs(t)
			setIssueRoutes(t, map[string]issueRoute{
				testGitHubProbe: testGitHubProbeRoute(),
				github:          {Response: `{"id":512,"number":7,"node_id":"I_original","repository_url":"https://api.github.com/repos/team/repo","state":"closed","body":"body"}`},
				testGitHubGraphQL: {
					Request: map[string]any{
						"query":     `mutation($issue:ID!){reopenIssue(input:{issueId:$issue}){issue{id number state}}}`,
						"variables": map[string]any{"issue": "I_original"},
					},
					Response: `{"data":{"reopenIssue":{"issue":{"id":"I_original","number":7,"state":"` + tc.state + `"}}}}`,
				},
				gitlab:       {Response: `{"id":512,"iid":7,"project_id":74,"description":"body","state":"closed"}`},
				gitlabReopen: {Response: strings.Replace(testGitLabClosed, "CLOSED", tc.state, 1)},
			})
			if err := (tracker.Client{}).Reopen(t.Context(), testGitHubTarget, tracker.Issue{ID: "512", Number: "7", NodeID: "I_original", Body: "body"}); (err == nil) != tc.ok {
				t.Errorf("GitHub: %v", err)
			}
			if err := (tracker.Client{}).Reopen(t.Context(), testGitLabTarget, tracker.Issue{ID: "512", Number: "7", Body: "body"}); (err == nil) != tc.ok {
				t.Errorf("GitLab: %v", err)
			}
		})
	}
}

func TestCloseNotPlannedOnGitLabClosesTheWorkItem(t *testing.T) {
	fakeProviderCLIs(t)
	setIssueRoutes(t, map[string]issueRoute{
		"glab api projects/74/issues/7 --hostname gitlab.com": {Response: `{"id":512,"iid":7,"project_id":74,"description":"body","state":"opened"}`},
		testGitLabCloseCall("gitlab.com"):                     {Response: testGitLabClosed},
	})
	if err := (tracker.Client{}).CloseNotPlanned(t.Context(), testGitLabTarget, tracker.Issue{ID: "512", Number: "7", Body: "body"}); err != nil {
		t.Fatalf("CloseNotPlanned: %v", err)
	}
}
