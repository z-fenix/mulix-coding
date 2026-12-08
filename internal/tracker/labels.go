package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"
)

// ReadyLabel marks a spec or task Issue as ready for an agent. mulix creates
// both with it (ADR 0009); setup creates the label only when authorized.
const ReadyLabel = "ready-for-agent"

// TriageLabel marks the one Issue that collects the findings a review
// deferred or waived, created at archive (ADR 0009).
const TriageLabel = "needs-triage"

// ErrMissingLabel reports a label the project does not have.
var ErrMissingLabel = errors.New("tracker project has no label")

func missingLabel(name string) error {
	return fmt.Errorf("%w %q; rerun setup-mulix to create it with the user's authorization", ErrMissingLabel, name)
}

// HasLabel reports whether the verified project has a label named name.
func (Client) HasLabel(ctx context.Context, target Target, name string) (bool, error) {
	if err := requireVerifiedTarget(target); err != nil {
		return false, err
	}
	var err error
	if target.Kind == "github" {
		var node string
		if node, err = githubRepositoryNode(ctx, target); err == nil {
			_, err = githubLabel(ctx, target, node, name)
		}
	} else {
		_, err = gitlabLabel(ctx, target, name)
	}
	if errors.Is(err, ErrMissingLabel) {
		return false, nil
	}
	return err == nil, err
}

const githubCreateLabel = `mutation($repository:ID!,$name:String!,$color:String!,$description:String!){createLabel(input:{repositoryId:$repository,name:$name,color:$color,description:$description}){label{id name}}}`

// CreateLabel is a provider primitive, not permission to create a label.
// color is six hex digits without '#'.
func (Client) CreateLabel(ctx context.Context, target Target, name, color, description string) error {
	if err := requireVerifiedTarget(target); err != nil {
		return err
	}
	var created struct {
		ID   json.RawMessage `json:"id"`
		Name string          `json:"name"`
	}
	if target.Kind == "github" {
		node, err := githubRepositoryNode(ctx, target)
		if err != nil {
			return err
		}
		out, err := runAPI(ctx, target, "graphql", "POST", false, graphQLRequest{githubCreateLabel, map[string]string{"repository": node, "name": name, "color": color, "description": description}})
		if err != nil {
			return err
		}
		var response struct {
			Data struct {
				CreateLabel *struct {
					Label *struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"label"`
				} `json:"createLabel"`
			} `json:"data"`
			Errors []json.RawMessage `json:"errors"`
		}
		if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 ||
			response.Data.CreateLabel == nil || response.Data.CreateLabel.Label == nil || !validNodeID(response.Data.CreateLabel.Label.ID) {
			return fmt.Errorf("GitHub did not confirm the %q label", name)
		}
		created.Name = response.Data.CreateLabel.Label.Name
	} else {
		out, err := runAPI(ctx, target, "projects/"+target.ProjectID+"/labels", "POST", false, map[string]string{"name": name, "color": "#" + color, "description": description})
		if err != nil {
			return err
		}
		if !utf8.Valid(out) || json.Unmarshal(out, &created) != nil || !decimalID(string(created.ID)) {
			return fmt.Errorf("GitLab did not confirm the %q label", name)
		}
	}
	if !strings.EqualFold(created.Name, name) {
		return fmt.Errorf("tracker confirmed a different label than %q", name)
	}
	return nil
}

// githubRepositoryNode returns the immutable node of the verified repository.
// Writes address it, never the mutable owner/name slug.
func githubRepositoryNode(ctx context.Context, target Target) (string, error) {
	_, node, err := probeProject(ctx, target)
	if err != nil {
		return "", err
	}
	if !validNodeID(node) {
		return "", fmt.Errorf("verified GitHub repository response is missing its immutable node ID")
	}
	return node, nil
}

const githubRepositoryLabel = `query($repository:ID!,$name:String!){node(id:$repository){... on Repository{label(name:$name){id name}}}}`

// githubLabel returns the node ID of the repository's label named name.
func githubLabel(ctx context.Context, target Target, repository, name string) (string, error) {
	out, err := runAPI(ctx, target, "graphql", "POST", false, graphQLRequest{githubRepositoryLabel, map[string]string{"repository": repository, "name": name}})
	if err != nil {
		return "", err
	}
	var response struct {
		Data struct {
			Node *struct {
				Label *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"label"`
			} `json:"node"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 || response.Data.Node == nil {
		return "", fmt.Errorf("GitHub did not return the repository's labels")
	}
	label := response.Data.Node.Label
	if label == nil {
		return "", missingLabel(name)
	}
	if !validNodeID(label.ID) || !strings.EqualFold(label.Name, name) {
		return "", fmt.Errorf("GitHub returned a different label than %q", name)
	}
	return label.ID, nil
}

// gitlabLabel finds a project or ancestor group label by name, returning its
// name as GitLab spells it.
func gitlabLabel(ctx context.Context, target Target, name string) (string, error) {
	endpoint := "projects/" + target.ProjectID + "/labels?search=" + url.QueryEscape(name) + "&include_ancestor_groups=true&per_page=100"
	out, err := runAPI(ctx, target, endpoint, "", true, nil)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(out) {
		return "", fmt.Errorf("invalid GitLab label listing encoding")
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for seen := false; ; seen = true {
		var page []struct {
			Name string `json:"name"`
		}
		if err := dec.Decode(&page); err == io.EOF && seen {
			return "", missingLabel(name)
		} else if err != nil || page == nil {
			return "", fmt.Errorf("invalid GitLab label listing; expected JSON array pages")
		}
		for _, l := range page {
			if strings.EqualFold(l.Name, name) {
				return l.Name, nil
			}
		}
	}
}
