package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// WorkflowRun is one run of a GitHub Actions workflow on a branch of the
// target repository. Conclusion is set once Status is completed.
type WorkflowRun struct {
	ID, SHA, Event, Status, Conclusion, URL string
}

// WorkflowRuns lists, newest first, the runs of workflow, a file in
// .github/workflows, created since then on branch of the target repository.
// Pull request runs test a merge with another branch, so they are left out.
func (c Client) WorkflowRuns(ctx context.Context, target Target, workflow, branch string, since time.Time) ([]WorkflowRun, error) {
	if target.Kind != "github" || target.Validate() != nil || target.ProjectID == "" {
		return nil, fmt.Errorf("workflow runs need a verified GitHub repository")
	}
	if workflow == "" || strings.ContainsAny(workflow, "/?#%") || branch == "" {
		return nil, fmt.Errorf("workflow runs need a workflow file and a branch")
	}
	if _, err := c.Probe(ctx, target); err != nil {
		return nil, err
	}
	query := url.Values{"branch": {branch}, "created": {">=" + since.UTC().Format(time.RFC3339)}, "exclude_pull_requests": {"true"}, "per_page": {"100"}}
	var response struct {
		Runs []struct {
			ID         json.RawMessage `json:"id"`
			SHA        string          `json:"head_sha"`
			Branch     string          `json:"head_branch"`
			Event      string          `json:"event"`
			Status     string          `json:"status"`
			Conclusion *string         `json:"conclusion"`
			URL        string          `json:"html_url"`
			Repository struct {
				ID json.RawMessage `json:"id"`
			} `json:"head_repository"`
		} `json:"workflow_runs"`
	}
	if err := integrationGET(ctx, target, "repos/"+target.Project+"/actions/workflows/"+workflow+"/runs?"+query.Encode(), &response); err != nil {
		return nil, err
	}
	var out []WorkflowRun
	for _, r := range response.Runs {
		if !decimalID(string(r.ID)) || !gitread.IsOID(r.SHA) || r.Status == "" || r.Status == "completed" && r.Conclusion == nil {
			return nil, fmt.Errorf("GitHub did not report an exact workflow run")
		}
		if r.Branch != branch || string(r.Repository.ID) != target.ProjectID || strings.HasPrefix(r.Event, "pull_request") {
			continue
		}
		run := WorkflowRun{ID: string(r.ID), SHA: r.SHA, Event: r.Event, Status: r.Status, URL: r.URL}
		if r.Conclusion != nil {
			run.Conclusion = *r.Conclusion
		}
		out = append(out, run)
	}
	return out, nil
}

// Contains reports whether descendant is ancestor or a later commit, as the
// target repository knows them.
func (c Client) Contains(ctx context.Context, target Target, ancestor, descendant string) (bool, error) {
	if target.Kind != "github" || !gitread.IsOID(ancestor) || !gitread.IsOID(descendant) {
		return false, fmt.Errorf("a commit comparison needs a GitHub repository and exact commits")
	}
	if ancestor == descendant {
		return true, nil
	}
	var response struct {
		Status string `json:"status"`
	}
	if err := integrationGET(ctx, target, "repos/"+target.Project+"/compare/"+ancestor+"..."+descendant+"?per_page=1", &response); err != nil {
		return false, err
	}
	switch response.Status {
	case "ahead", "identical":
		return true, nil
	case "behind", "diverged":
		return false, nil
	}
	return false, fmt.Errorf("GitHub did not report how two commits relate")
}

// RanSteps reports whether any job of the run's latest attempt ran a step. A
// run whose jobs never started, as when the account cannot pay for runners,
// ends failed without one.
func (c Client) RanSteps(ctx context.Context, target Target, run string) (bool, error) {
	if target.Kind != "github" || !decimalID(run) {
		return false, fmt.Errorf("a run's jobs need a GitHub repository and a run ID")
	}
	var response struct {
		Jobs []struct {
			Steps []json.RawMessage `json:"steps"`
		} `json:"jobs"`
	}
	if err := integrationGET(ctx, target, "repos/"+target.Project+"/actions/runs/"+run+"/jobs?per_page=100", &response); err != nil {
		return false, err
	}
	for _, job := range response.Jobs {
		if len(job.Steps) > 0 {
			return true, nil
		}
	}
	return false, nil
}
