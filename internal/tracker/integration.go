package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// IntegrationRequest is a pull/merge request, not an Issue or an authorization.
type IntegrationRequest struct {
	ID, Number, State, Base, HeadOID, ResultOID string
	MergedAt                                    time.Time
}

func (c Client) ReadIntegrationRequest(ctx context.Context, target Target, number string) (IntegrationRequest, error) {
	if target.Validate() != nil || target.ProjectID == "" || !decimalID(number) || (target.Kind != "github" && target.Kind != "gitlab") {
		return IntegrationRequest{}, fmt.Errorf("integration requires a verified forge target and a positive request number")
	}
	if _, err := c.Probe(ctx, target); err != nil {
		return IntegrationRequest{}, err
	}
	if target.Kind == "gitlab" {
		return readGitLabIntegration(ctx, target, number)
	}
	return readGitHubIntegration(ctx, target, number)
}

func readGitHubIntegration(ctx context.Context, target Target, number string) (IntegrationRequest, error) {
	var response struct {
		ID       json.RawMessage `json:"id"`
		Number   json.RawMessage `json:"number"`
		State    string          `json:"state"`
		Merged   *bool           `json:"merged"`
		MergedAt time.Time       `json:"merged_at"`
		Result   string          `json:"merge_commit_sha"`
		Head     struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref  string `json:"ref"`
			Repo struct {
				ID       json.RawMessage `json:"id"`
				FullName string          `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
	}
	if err := integrationGET(ctx, target, "repos/"+target.Project+"/pulls/"+number, &response); err != nil {
		return IntegrationRequest{}, err
	}
	if string(response.Base.Repo.ID) != target.ProjectID || !strings.EqualFold(response.Base.Repo.FullName, target.Project) {
		return IntegrationRequest{}, fmt.Errorf("pull request has a different target repository")
	}
	if response.Merged == nil || (response.State != "open" && response.State != "closed") || (*response.Merged && response.State != "closed") {
		return IntegrationRequest{}, fmt.Errorf("pull request did not report a consistent merge state")
	}
	r := IntegrationRequest{ID: string(response.ID), Number: string(response.Number), State: response.State, Base: response.Base.Ref, HeadOID: response.Head.SHA, MergedAt: response.MergedAt}
	if *response.Merged {
		r.State, r.ResultOID = "merged", response.Result
	}
	return checkedIntegrationRequest(r, number)
}

func readGitLabIntegration(ctx context.Context, target Target, number string) (IntegrationRequest, error) {
	var response struct {
		ID       json.RawMessage `json:"id"`
		IID      json.RawMessage `json:"iid"`
		TargetID json.RawMessage `json:"target_project_id"`
		Base     string          `json:"target_branch"`
		State    string          `json:"state"`
		Head     string          `json:"sha"`
		Merge    string          `json:"merge_commit_sha"`
		Squash   string          `json:"squash_commit_sha"`
		MergedAt time.Time       `json:"merged_at"`
		DiffRefs struct {
			Head string `json:"head_sha"`
		} `json:"diff_refs"`
	}
	if err := integrationGET(ctx, target, "projects/"+target.ProjectID+"/merge_requests/"+number, &response); err != nil {
		return IntegrationRequest{}, err
	}
	if string(response.TargetID) != target.ProjectID {
		return IntegrationRequest{}, fmt.Errorf("merge request has a different target project")
	}
	if response.Head == "" {
		response.Head = response.DiffRefs.Head
	} else if response.DiffRefs.Head != "" && response.Head != response.DiffRefs.Head {
		return IntegrationRequest{}, fmt.Errorf("merge request has inconsistent source commits")
	}
	r := IntegrationRequest{ID: string(response.ID), Number: string(response.IID), State: response.State, Base: response.Base, HeadOID: response.Head, MergedAt: response.MergedAt}
	switch r.State {
	case "opened":
		r.State = "open"
	case "closed":
	case "merged":
		r.ResultOID = response.Merge
		if r.ResultOID == "" {
			r.ResultOID = response.Squash
		}
	default:
		return IntegrationRequest{}, fmt.Errorf("merge request did not report a recognized state")
	}
	return checkedIntegrationRequest(r, number)
}

func integrationGET(ctx context.Context, target Target, endpoint string, into any) error {
	out, err := runAPI(ctx, target, endpoint, "", false, nil)
	if err != nil {
		return err
	}
	if !utf8.Valid(out) || json.Unmarshal(out, into) != nil {
		return fmt.Errorf("invalid integration response from %s", target.Kind)
	}
	return nil
}

func checkedIntegrationRequest(r IntegrationRequest, number string) (IntegrationRequest, error) {
	if !decimalID(r.ID) || r.Number != number || r.Base == "" || !gitread.IsOID(r.HeadOID) {
		return IntegrationRequest{}, fmt.Errorf("forge did not report an exact request, base and source commit")
	}
	if r.State == "merged" && (r.MergedAt.IsZero() || !gitread.IsOID(r.ResultOID)) {
		return IntegrationRequest{}, fmt.Errorf("forge marked the request merged without an exact merge result and timestamp")
	}
	if r.State != "merged" && !r.MergedAt.IsZero() {
		return IntegrationRequest{}, fmt.Errorf("unmerged request reported a merge timestamp")
	}
	return r, nil
}
