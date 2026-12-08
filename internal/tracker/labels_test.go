package tracker_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const (
	testGitHubProbe   = "gh api repos/team/repo --hostname github.com"
	testGitHubGraphQL = "gh api graphql --hostname github.com --method POST --input - --header Content-Type: application/json"
	testGitLabLabels  = "glab api projects/74/labels?search=ready-for-agent&include_ancestor_groups=true&per_page=100 --hostname gitlab.com --paginate"
)

var (
	testGitHubTarget = tracker.Target{Kind: "github", Host: "github.com", Project: "team/repo", ProjectID: "42"}
	testGitLabTarget = tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo", ProjectID: "74"}
)

func testGitHubProbeRoute() issueRoute {
	return issueRoute{Response: `{"id":42,"node_id":"R_original","full_name":"team/repo"}`}
}

func TestHasLabelFindsTheReadyLabel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target tracker.Target
		routes map[string]issueRoute
		want   bool
		fails  bool
	}{
		{"GitHub label", testGitHubTarget, map[string]issueRoute{testGitHubProbe: testGitHubProbeRoute(), testGitHubGraphQL: testGitHubLabelRoute("R_original", `{"id":"LA_ready","name":"Ready-For-Agent"}`)}, true, false},
		{"GitHub without the label", testGitHubTarget, map[string]issueRoute{testGitHubProbe: testGitHubProbeRoute(), testGitHubGraphQL: testGitHubLabelRoute("R_original", "null")}, false, false},
		{"GitHub another label", testGitHubTarget, map[string]issueRoute{testGitHubProbe: testGitHubProbeRoute(), testGitHubGraphQL: testGitHubLabelRoute("R_original", `{"id":"LA_other","name":"bug"}`)}, false, true},
		{"GitHub schema error", testGitHubTarget, map[string]issueRoute{testGitHubProbe: testGitHubProbeRoute(), testGitHubGraphQL: {Request: testGitHubLabelRoute("R_original", "").Request, Response: `{"errors":[{"message":"no"}]}`}}, false, true},
		{"GitLab group label among similar ones", testGitLabTarget, map[string]issueRoute{testGitLabLabels: {Response: `[{"id":2,"name":"ready-for-agent-later"}]` + "\n" + `[{"id":3,"name":"ready-for-agent"}]`}}, true, false},
		{"GitLab without the label", testGitLabTarget, map[string]issueRoute{testGitLabLabels: {Response: `[]`}}, false, false},
		{"GitLab bad listing", testGitLabTarget, map[string]issueRoute{testGitLabLabels: {Response: `{"message":"no"}`}}, false, true},
		{"GitLab unreachable", testGitLabTarget, map[string]issueRoute{testGitLabLabels: {Fail: true}}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeProviderCLIs(t)
			setIssueRoutes(t, tc.routes)
			got, err := (tracker.Client{}).HasLabel(t.Context(), tc.target, tracker.ReadyLabel)
			if got != tc.want || (err != nil) != tc.fails || err != nil && strings.Contains(err.Error(), "fake-auth-secret") {
				t.Fatalf("HasLabel = %v, %v", got, err)
			}
		})
	}
	if _, err := (tracker.Client{}).HasLabel(t.Context(), tracker.Target{Kind: "github", Host: "github.com", Project: "team/repo"}, tracker.ReadyLabel); err == nil {
		t.Fatal("an unverified project was read for labels")
	}
}

func TestCreateRefusesAMissingLabelBeforePosting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target tracker.Target
		routes map[string]issueRoute
	}{
		{"GitHub", testGitHubTarget, map[string]issueRoute{testGitHubProbe: testGitHubProbeRoute(), testGitHubGraphQL: testGitHubLabelRoute("R_original", "null")}},
		// GitLab would create the label on first use, so it is checked first.
		{"GitLab", testGitLabTarget, map[string]issueRoute{testGitLabLabels: {Response: `[]`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := fakeProviderCLIs(t)
			setIssueRoutes(t, tc.routes)
			_, err := (tracker.Client{}).Create(t.Context(), tc.target, "Spec: a", "body", []string{tracker.ReadyLabel})
			if !errors.Is(err, tracker.ErrMissingLabel) || !strings.Contains(err.Error(), "setup-mulix") {
				t.Fatalf("Create = %v, want a missing-label error naming setup", err)
			}
			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "issues --hostname") || strings.Count(string(calls), "graphql") > 1 {
				t.Fatalf("an Issue was posted without its label:\n%s", calls)
			}
		})
	}
}

func TestCreateLabelAddressesTheVerifiedProject(t *testing.T) {
	const create = `mutation($repository:ID!,$name:String!,$color:String!,$description:String!){createLabel(input:{repositoryId:$repository,name:$name,color:$color,description:$description}){label{id name}}}`
	github := func(response string) map[string]issueRoute {
		return map[string]issueRoute{
			testGitHubProbe: testGitHubProbeRoute(),
			testGitHubGraphQL: {
				Request: map[string]any{"query": create, "variables": map[string]any{
					"repository": "R_original", "name": "ready-for-agent", "color": "0e8a16", "description": "Ready",
				}},
				Response: response,
			},
		}
	}
	const gitlabCreate = "glab api projects/74/labels --hostname gitlab.com --method POST --input - --header Content-Type: application/json"
	gitlab := func(response string) map[string]issueRoute {
		return map[string]issueRoute{gitlabCreate: {
			Request:  map[string]any{"name": "ready-for-agent", "color": "#0e8a16", "description": "Ready"},
			Response: response,
		}}
	}
	for _, tc := range []struct {
		name   string
		target tracker.Target
		routes map[string]issueRoute
		ok     bool
	}{
		{"GitHub", testGitHubTarget, github(`{"data":{"createLabel":{"label":{"id":"LA_ready","name":"ready-for-agent"}}}}`), true},
		{"GitHub refused", testGitHubTarget, github(`{"errors":[{"message":"already exists"}]}`), false},
		{"GitHub another label", testGitHubTarget, github(`{"data":{"createLabel":{"label":{"id":"LA_bug","name":"bug"}}}}`), false},
		{"GitLab", testGitLabTarget, gitlab(`{"id":3,"name":"ready-for-agent"}`), true},
		{"GitLab no ID", testGitLabTarget, gitlab(`{"name":"ready-for-agent"}`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeProviderCLIs(t)
			setIssueRoutes(t, tc.routes)
			err := (tracker.Client{}).CreateLabel(t.Context(), tc.target, tracker.ReadyLabel, "0e8a16", "Ready")
			if (err == nil) != tc.ok {
				t.Fatalf("CreateLabel = %v", err)
			}
		})
	}
	fakeProviderCLIs(t)
	setIssueRoutes(t, map[string]issueRoute{testGitHubProbe: {Fail: true}})
	if err := (tracker.Client{}).CreateLabel(t.Context(), testGitHubTarget, tracker.ReadyLabel, "0e8a16", "Ready"); err == nil {
		t.Fatal("created a label without re-reading the repository node")
	}
	if err := (tracker.Client{}).CreateLabel(t.Context(), tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo"}, tracker.ReadyLabel, "0e8a16", "Ready"); err == nil {
		t.Fatal("created a label on an unverified project")
	}
}
