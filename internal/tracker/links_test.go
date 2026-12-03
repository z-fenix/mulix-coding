package tracker_test

import (
	"context"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const githubGraphQLCall = "gh api graphql --hostname github.example.test --method POST --input - --header Content-Type: application/json"

var (
	linkGitHub = tracker.Target{Kind: "github", Host: "github.example.test", Project: "team/repo", ProjectID: "42"}
	linkGitLab = tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo", ProjectID: "74"}
	specIssue  = tracker.Issue{ID: "512", Number: "7", NodeID: "I_spec"}
	taskIssue  = tracker.Issue{ID: "513", Number: "8", NodeID: "I_task"}
)

func graphQL(query string, variables map[string]any) map[string]any {
	return map[string]any{"query": query, "variables": variables}
}

func TestGitHubLinksUseNodeIDs(t *testing.T) {
	const read = `query($issue:ID!){node(id:$issue){... on Issue{subIssues(first:100){nodes{id}} blockedBy(first:100){nodes{id}}}}}`
	ctx := context.Background()
	fakeProviderCLIs(t)
	setIssueRoutes(t, map[string]issueRoute{githubGraphQLCall: {
		Request:  graphQL(read, map[string]any{"issue": "I_spec"}),
		Response: `{"data":{"node":{"subIssues":{"nodes":[{"id":"I_task"}]},"blockedBy":{"nodes":[{"id":"I_first"}]}}}}`,
	}})
	links, err := (tracker.Client{}).Links(ctx, linkGitHub, specIssue)
	if err != nil || !links.Children["I_task"] || !links.Blockers["I_first"] || len(links.Children)+len(links.Blockers) != 2 {
		t.Fatalf("links = %+v, %v", links, err)
	}
	for _, bad := range []string{`{"errors":[{"message":"fake-auth-secret"}]}`, `{"data":{"node":null}}`, `{"data":{"node":{"subIssues":{"nodes":[]}}}}`} {
		setIssueRoutes(t, map[string]issueRoute{githubGraphQLCall: {Request: graphQL(read, map[string]any{"issue": "I_spec"}), Response: bad}})
		if _, err := (tracker.Client{}).Links(ctx, linkGitHub, specIssue); err == nil {
			t.Errorf("accepted incomplete link listing %s", bad)
		}
	}

	const sub = `mutation($issue:ID!,$child:ID!){addSubIssue(input:{issueId:$issue,subIssueId:$child}){issue{id}}}`
	const blocked = `mutation($issue:ID!,$blocker:ID!){addBlockedBy(input:{issueId:$issue,blockingIssueId:$blocker}){issue{id}}}`
	for _, tc := range []struct {
		name, query, variable, operation, response string
		add                                        func() error
		ok                                         bool
	}{
		{"sub-issue", sub, "child", "addSubIssue", `{"data":{"addSubIssue":{"issue":{"id":"I_spec"}}}}`, func() error { return (tracker.Client{}).AddChild(ctx, linkGitHub, specIssue, taskIssue) }, true},
		{"blocker", blocked, "blocker", "addBlockedBy", `{"data":{"addBlockedBy":{"issue":{"id":"I_spec"}}}}`, func() error { return (tracker.Client{}).AddBlocker(ctx, linkGitHub, specIssue, taskIssue) }, true},
		{"other issue confirmed", sub, "child", "addSubIssue", `{"data":{"addSubIssue":{"issue":{"id":"I_other"}}}}`, func() error { return (tracker.Client{}).AddChild(ctx, linkGitHub, specIssue, taskIssue) }, false},
		{"refused", blocked, "blocker", "addBlockedBy", `{"errors":[{"message":"fake-auth-secret"}]}`, func() error { return (tracker.Client{}).AddBlocker(ctx, linkGitHub, specIssue, taskIssue) }, false},
		{"missing payload", sub, "child", "addSubIssue", `{"data":{}}`, func() error { return (tracker.Client{}).AddChild(ctx, linkGitHub, specIssue, taskIssue) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setIssueRoutes(t, map[string]issueRoute{githubGraphQLCall: {
				Request:  graphQL(tc.query, map[string]any{"issue": "I_spec", tc.variable: "I_task"}),
				Response: tc.response,
			}})
			if err := tc.add(); (err == nil) != tc.ok {
				t.Fatalf("%s link: %v, want ok=%v", tc.operation, err, tc.ok)
			}
		})
	}
	if err := (tracker.Client{}).AddChild(ctx, linkGitHub, specIssue, tracker.Issue{ID: "9", Number: "9"}); err == nil {
		t.Fatal("a GitHub link needs both node IDs")
	}
}

func TestGitLabLinksUseWorkItemIDs(t *testing.T) {
	const read = `query($id:WorkItemID!){workItem(id:$id){id widgets{... on WorkItemWidgetLinkedItems{linkedItems{nodes{linkType workItem{id}}}}}}}`
	const add = `mutation($id:WorkItemID!,$target:WorkItemID!,$type:WorkItemRelatedLinkType!){workItemAddLinkedItems(input:{id:$id,workItemsIds:[$target],linkType:$type}){workItem{id} errors}}`
	ctx := context.Background()
	fakeProviderCLIs(t)
	readCall := "glab api graphql --hostname gitlab.com -f query=" + read + " -f id=gid://gitlab/WorkItem/512"
	setIssueRoutes(t, map[string]issueRoute{readCall: {Response: `{"data":{"workItem":{"id":"gid://gitlab/WorkItem/512","widgets":[{},{"linkedItems":{"nodes":[` +
		`{"linkType":"RELATED","workItem":{"id":"gid://gitlab/WorkItem/513"}},{"linkType":"BLOCKED_BY","workItem":{"id":"gid://gitlab/WorkItem/511"}},{"linkType":"BLOCKS","workItem":{"id":"gid://gitlab/WorkItem/514"}}]}}]}}}`}})
	links, err := (tracker.Client{}).Links(ctx, linkGitLab, specIssue)
	if err != nil || !links.Children["gid://gitlab/WorkItem/513"] || !links.Blockers["gid://gitlab/WorkItem/511"] || len(links.Children)+len(links.Blockers) != 2 {
		t.Fatalf("links = %+v, %v", links, err)
	}
	for _, bad := range []string{`{"data":{"workItem":{"id":"gid://gitlab/WorkItem/512","widgets":[{}]}}}`, `{"data":{"workItem":{"id":"gid://gitlab/WorkItem/9","widgets":[]}}}`, `{"errors":["fake-auth-secret"]}`} {
		setIssueRoutes(t, map[string]issueRoute{readCall: {Response: bad}})
		if _, err := (tracker.Client{}).Links(ctx, linkGitLab, specIssue); err == nil {
			t.Errorf("accepted incomplete linked items %s", bad)
		}
	}

	addCall := func(linkType string) string {
		return "glab api graphql --hostname gitlab.com -f query=" + add + " -f id=gid://gitlab/WorkItem/512 -f target=gid://gitlab/WorkItem/513 -f type=" + linkType
	}
	const confirmed = `{"data":{"workItemAddLinkedItems":{"workItem":{"id":"gid://gitlab/WorkItem/512"},"errors":[]}}}`
	setIssueRoutes(t, map[string]issueRoute{addCall("RELATED"): {Response: confirmed}, addCall("BLOCKED_BY"): {Response: confirmed}})
	if err := (tracker.Client{}).AddChild(ctx, linkGitLab, specIssue, taskIssue); err != nil {
		t.Fatalf("related link: %v", err)
	}
	if err := (tracker.Client{}).AddBlocker(ctx, linkGitLab, specIssue, taskIssue); err != nil {
		t.Fatalf("blocked-by link: %v", err)
	}
	setIssueRoutes(t, map[string]issueRoute{addCall("BLOCKED_BY"): {Response: strings.Replace(confirmed, `"errors":[]`, `"errors":["fake-auth-secret"]`, 1)}})
	if err := (tracker.Client{}).AddBlocker(ctx, linkGitLab, specIssue, taskIssue); err == nil {
		t.Fatal("accepted a link the server reported errors for")
	}
	if err := (tracker.Client{}).AddBlocker(ctx, linkGitLab, specIssue, tracker.Issue{Number: "8"}); err == nil {
		t.Fatal("a GitLab link needs the WorkItem ID, not the reusable IID")
	}
	if err := (tracker.Client{}).AddBlocker(ctx, tracker.Target{Kind: "gitlab", Host: "gitlab.com", Project: "team/repo"}, specIssue, taskIssue); err == nil {
		t.Fatal("an unverified project cannot be linked")
	}
}

func TestLinksRefuseMissingIdentityAndTransportFailure(t *testing.T) {
	ctx := context.Background()
	fakeProviderCLIs(t)
	setIssueRoutes(t, map[string]issueRoute{})
	c := tracker.Client{}
	if _, err := c.Links(ctx, linkGitHub, tracker.Issue{ID: "512", Number: "7"}); err == nil {
		t.Error("GitHub listing needs a node ID")
	}
	if _, err := c.Links(ctx, linkGitLab, tracker.Issue{Number: "7"}); err == nil {
		t.Error("GitLab listing needs a WorkItem ID")
	}
	for _, target := range []tracker.Target{linkGitHub, linkGitLab} {
		if _, err := c.Links(ctx, target, specIssue); err == nil {
			t.Errorf("%s listing ignored a transport failure", target.Kind)
		}
		if err := c.AddChild(ctx, target, specIssue, taskIssue); err == nil {
			t.Errorf("%s link ignored a transport failure", target.Kind)
		}
	}
	if err := c.AddChild(ctx, linkGitHub, tracker.Issue{ID: "512"}, taskIssue); err == nil {
		t.Error("a GitHub link needs the source node ID")
	}
}
