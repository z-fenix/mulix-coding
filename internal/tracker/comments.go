package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// EventMarker names one of mulix's timeline writes for a change: a comment
// or an Issue it creates besides the spec and tasks. Reruns find a write by
// its marker and do not repeat it.
func (b ChangeBinding) EventMarker(event string) string {
	return "<!-- mulix:issue:" + b.RemoteKey + ":" + event + " -->"
}

const githubAddComment = `mutation($issue:ID!,$body:String!){addComment(input:{subjectId:$issue,body:$body}){subject{id}}}`
const gitlabCreateNote = `mutation($id:NoteableID!,$body:String!){createNote(input:{noteableId:$id,body:$body}){note{id} errors}}`

// Comment adds a comment to a verified Issue, addressed by its immutable ID.
func (Client) Comment(ctx context.Context, target Target, issue Issue, body string) error {
	if err := requireVerifiedTarget(target); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" || !utf8.ValidString(body) {
		return fmt.Errorf("a comment needs nonempty UTF-8 text")
	}
	if target.Kind == "github" {
		if !validNodeID(issue.NodeID) {
			return fmt.Errorf("GitHub comments require the Issue's node ID")
		}
		out, err := runAPI(ctx, target, "graphql", "POST", false, graphQLRequest{githubAddComment, map[string]string{"issue": issue.NodeID, "body": body}})
		if err != nil {
			return err
		}
		var response struct {
			Data struct {
				AddComment *struct {
					Subject *struct{ ID string } `json:"subject"`
				} `json:"addComment"`
			} `json:"data"`
			Errors []json.RawMessage `json:"errors"`
		}
		if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 ||
			response.Data.AddComment == nil || response.Data.AddComment.Subject == nil || response.Data.AddComment.Subject.ID != issue.NodeID {
			return fmt.Errorf("GitHub did not confirm the comment on Issue #%s", issue.Number)
		}
		return nil
	}
	if !decimalID(issue.ID) {
		return fmt.Errorf("GitLab comments require the Issue's ID")
	}
	// The REST notes route takes the reusable IID; the global ID does not.
	out, err := runAPIArgs(ctx, target, "graphql", []string{"-f", "query=" + gitlabCreateNote, "-f", "id=gid://gitlab/Issue/" + issue.ID, "-f", "body=" + body}, nil)
	if err != nil {
		return err
	}
	var response struct {
		Data struct {
			CreateNote *struct {
				Note   *struct{ ID string } `json:"note"`
				Errors []json.RawMessage    `json:"errors"`
			} `json:"createNote"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if !utf8.Valid(out) || json.Unmarshal(out, &response) != nil || len(response.Errors) != 0 || response.Data.CreateNote == nil ||
		len(response.Data.CreateNote.Errors) != 0 || response.Data.CreateNote.Note == nil || response.Data.CreateNote.Note.ID == "" {
		return fmt.Errorf("GitLab did not confirm the note on Issue #%s", issue.Number)
	}
	return nil
}

// HasComment reports whether a comment on the Issue carries marker on a line
// of its own. A listing that cannot be read never means no comment.
func (c Client) HasComment(ctx context.Context, target Target, issue Issue, marker string) (bool, error) {
	if marker == "" || strings.ContainsAny(marker, "\r\n") {
		return false, fmt.Errorf("expected one nonempty comment marker line")
	}
	if !decimalID(issue.Number) {
		return false, fmt.Errorf("Issue number must be a positive decimal integer")
	}
	endpoint, err := c.issuesEndpoint(ctx, target)
	if err != nil {
		return false, err
	}
	route := endpoint + "/" + issue.Number + "/comments?per_page=100"
	if target.Kind == "gitlab" {
		route = endpoint + "/" + issue.Number + "/notes?per_page=100"
	}
	out, err := runAPI(ctx, target, route, "", true, nil)
	if err != nil {
		return false, err
	}
	if !utf8.Valid(out) {
		return false, fmt.Errorf("invalid tracker comment listing encoding")
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for seen := false; ; seen = true {
		var page []struct {
			Body *string `json:"body"`
		}
		if err := dec.Decode(&page); err == io.EOF && seen {
			return false, nil
		} else if err != nil || page == nil {
			return false, fmt.Errorf("invalid tracker comment listing; expected JSON array pages")
		}
		for _, comment := range page {
			if comment.Body == nil {
				return false, fmt.Errorf("tracker comment listing is missing a comment body")
			}
			if markerCount(*comment.Body, marker) != 0 {
				return true, nil
			}
		}
	}
}
