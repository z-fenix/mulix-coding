package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Links are the native relationships already recorded on one Issue, keyed by
// the related Issue's immutable link ID (GitHub node ID or GitLab WorkItem
// global ID). Children are sub-issues on GitHub and related items on GitLab.
type Links struct {
	Children map[string]bool
	Blockers map[string]bool
}

// LinkID is the immutable identity a link write addresses. GitLab IIDs are
// project-scoped and reusable, so they never address a write.
func LinkID(target Target, issue Issue) (string, error) {
	if target.Kind == "github" {
		if !validNodeID(issue.NodeID) {
			return "", fmt.Errorf("GitHub links require the Issue's node ID")
		}
		return issue.NodeID, nil
	}
	if !decimalID(issue.ID) {
		return "", fmt.Errorf("GitLab links require the Issue's WorkItem ID")
	}
	return "gid://gitlab/WorkItem/" + issue.ID, nil
}

const githubIssueLinks = `query($issue:ID!){node(id:$issue){... on Issue{subIssues(first:100){nodes{id}} blockedBy(first:100){nodes{id}}}}}`
const githubAddSubIssue = `mutation($issue:ID!,$child:ID!){addSubIssue(input:{issueId:$issue,subIssueId:$child}){issue{id}}}`
const githubAddBlockedBy = `mutation($issue:ID!,$blocker:ID!){addBlockedBy(input:{issueId:$issue,blockingIssueId:$blocker}){issue{id}}}`
const gitlabWorkItemLinks = `query($id:WorkItemID!){workItem(id:$id){id widgets{... on WorkItemWidgetLinkedItems{linkedItems{nodes{linkType workItem{id}}}}}}}`
const gitlabAddLinkedItem = `mutation($id:WorkItemID!,$target:WorkItemID!,$type:WorkItemRelatedLinkType!){workItemAddLinkedItems(input:{id:$id,workItemsIds:[$target],linkType:$type}){workItem{id} errors}}`

type graphQLRequest struct {
	Query     string            `json:"query"`
	Variables map[string]string `json:"variables"`
}

// Links reads the relationships recorded on issue.
func (Client) Links(ctx context.Context, target Target, issue Issue) (Links, error) {
	id, err := LinkID(target, issue)
	if err != nil {
		return Links{}, err
	}
	links := Links{Children: map[string]bool{}, Blockers: map[string]bool{}}
	if target.Kind == "github" {
		out, err := runAPI(ctx, target, "graphql", "POST", false, graphQLRequest{githubIssueLinks, map[string]string{"issue": id}})
		if err != nil {
			return Links{}, err
		}
		type nodes struct {
			Nodes []struct{ ID string } `json:"nodes"`
		}
		var response struct {
			Data struct {
				Node *struct {
					SubIssues *nodes `json:"subIssues"`
					BlockedBy *nodes `json:"blockedBy"`
				} `json:"node"`
			} `json:"data"`
			Errors []json.RawMessage `json:"errors"`
		}
		if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 ||
			response.Data.Node == nil || response.Data.Node.SubIssues == nil || response.Data.Node.BlockedBy == nil {
			return Links{}, fmt.Errorf("GitHub did not return the Issue's sub-issues and blockers")
		}
		for _, n := range response.Data.Node.SubIssues.Nodes {
			links.Children[n.ID] = true
		}
		for _, n := range response.Data.Node.BlockedBy.Nodes {
			links.Blockers[n.ID] = true
		}
		return links, nil
	}
	out, err := runAPIArgs(ctx, target, "graphql", []string{"-f", "query=" + gitlabWorkItemLinks, "-f", "id=" + id}, nil)
	if err != nil {
		return Links{}, err
	}
	var response struct {
		Data struct {
			Item *struct {
				ID      string `json:"id"`
				Widgets []struct {
					LinkedItems *struct {
						Nodes []struct {
							LinkType string `json:"linkType"`
							WorkItem struct {
								ID string `json:"id"`
							} `json:"workItem"`
						} `json:"nodes"`
					} `json:"linkedItems"`
				} `json:"widgets"`
			} `json:"workItem"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 || response.Data.Item == nil || response.Data.Item.ID != id {
		return Links{}, fmt.Errorf("GitLab did not return the WorkItem's linked items")
	}
	found := false
	for _, w := range response.Data.Item.Widgets {
		if w.LinkedItems == nil {
			continue
		}
		found = true
		for _, n := range w.LinkedItems.Nodes {
			switch n.LinkType {
			case "relates_to", "RELATED":
				links.Children[n.WorkItem.ID] = true
			case "is_blocked_by", "BLOCKED_BY":
				links.Blockers[n.WorkItem.ID] = true
			}
		}
	}
	if !found {
		return Links{}, fmt.Errorf("GitLab WorkItem has no linked items widget; check server support")
	}
	return links, nil
}

// AddChild records child as a sub-issue (GitHub) or related item (GitLab) of parent.
func (c Client) AddChild(ctx context.Context, target Target, parent, child Issue) error {
	return c.addLink(ctx, target, parent, child, githubAddSubIssue, "addSubIssue", "child", "RELATED")
}

// AddBlocker records that issue is blocked by blocker.
func (c Client) AddBlocker(ctx context.Context, target Target, issue, blocker Issue) error {
	return c.addLink(ctx, target, issue, blocker, githubAddBlockedBy, "addBlockedBy", "blocker", "BLOCKED_BY")
}

func (Client) addLink(ctx context.Context, target Target, from, to Issue, githubQuery, operation, variable, linkType string) error {
	if err := requireVerifiedTarget(target); err != nil {
		return err
	}
	fromID, err := LinkID(target, from)
	if err != nil {
		return err
	}
	toID, err := LinkID(target, to)
	if err != nil {
		return err
	}
	var out []byte
	if target.Kind == "github" {
		out, err = runAPI(ctx, target, "graphql", "POST", false, graphQLRequest{githubQuery, map[string]string{"issue": fromID, variable: toID}})
	} else {
		operation = "workItemAddLinkedItems"
		out, err = runAPIArgs(ctx, target, "graphql", []string{"-f", "query=" + gitlabAddLinkedItem, "-f", "id=" + fromID, "-f", "target=" + toID, "-f", "type=" + linkType}, nil)
	}
	if err != nil {
		return err
	}
	var response struct {
		Data map[string]*struct {
			Issue    *struct{ ID string } `json:"issue"`
			WorkItem *struct{ ID string } `json:"workItem"`
			Errors   []json.RawMessage    `json:"errors"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 {
		return fmt.Errorf("tracker did not confirm the %s link", operation)
	}
	result := response.Data[operation]
	if result == nil || len(result.Errors) != 0 {
		return fmt.Errorf("tracker did not confirm the %s link", operation)
	}
	confirmed := ""
	if result.Issue != nil {
		confirmed = result.Issue.ID
	} else if result.WorkItem != nil {
		confirmed = result.WorkItem.ID
	}
	if confirmed != fromID {
		return fmt.Errorf("tracker confirmed the %s link on a different Issue", operation)
	}
	return nil
}
