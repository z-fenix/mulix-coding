package cliutil

import (
	"context"
	"fmt"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

// queueBranch is the branch a merge queue pushes to: the policy's base, as a
// branch of a remote. ref is its remote-tracking ref in this clone.
type queueBranch struct{ ref, remote, branch string }

func findQueueBranch(ctx context.Context, root string, policy quality.Policy) (queueBranch, error) {
	ref, err := gitread.FullName(ctx, root, policy.Base)
	if err != nil || ref == "" {
		return queueBranch{}, fmt.Errorf("%s has queue: true, but its base %q names no branch this clone knows; fetch it, or name the forge's branch like origin/main", quality.PolicyPath, policy.Base)
	}
	remote, branch, ok := gitread.RemoteBranch(ctx, root, ref)
	if !ok {
		return queueBranch{}, fmt.Errorf("%s has queue: true, but its base %q is a local branch; name the branch on the forge that the queue pushes to, like origin/main", quality.PolicyPath, policy.Base)
	}
	return queueBranch{ref: ref, remote: remote, branch: branch}, nil
}

// checkQueueTarget refuses to deliver a change of a project with a merge queue
// anywhere but where the queue pushes to (ADR 0020).
func checkQueueTarget(ctx context.Context, root string, policy quality.Policy, t integration.Target) error {
	if !policy.Queue {
		return nil
	}
	base, err := findQueueBranch(ctx, root, policy)
	if err != nil {
		return err
	}
	record := "record it with mulix integration target github " + base.branch + " --host HOST --project OWNER/NAME"
	switch {
	case t.Kind == "gitlab":
		return fmt.Errorf("the merge queue pushes a batch and relies on the forge to mark its requests merged, which is proven for GitHub only; on GitLab remove queue: true from %s for now", quality.PolicyPath)
	case t.Kind != "github":
		return fmt.Errorf("the project has a merge queue, so a change merges through a PR into %s, never into a local branch; %s", policy.Base, record)
	case t.BaseRef != "refs/heads/"+base.branch:
		return fmt.Errorf("the project has a merge queue, which pushes to %s only, but this change targets %s; %s, or change base in %s", policy.Base, strings.TrimPrefix(t.BaseRef, "refs/heads/"), record, quality.PolicyPath)
	}
	url, err := gitread.Output(ctx, root, "remote", "get-url", "--push", base.remote)
	if err != nil {
		return err
	}
	if project := remoteProject(string(url)); project != "" && !strings.EqualFold(project, t.Forge.Project) {
		return fmt.Errorf("remote %s, which the merge queue pushes to, is %s, but the change's PR is in %s; name the remote of that project in base of %s", base.remote, project, t.Forge.Project, quality.PolicyPath)
	}
	return nil
}

// remoteProject is the project a remote's URL names on its host, "" for a path
// on this machine.
func remoteProject(url string) string {
	url = strings.TrimSpace(url)
	_, rest, ok := strings.Cut(url, "://")
	if ok {
		if strings.HasPrefix(url, "file:") {
			return ""
		}
		_, rest, ok = strings.Cut(rest, "/")
	} else if host, path, scp := strings.Cut(url, ":"); scp && len(host) > 1 && !strings.ContainsAny(host, `/\`) {
		rest, ok = path, true
	}
	if !ok {
		return ""
	}
	return strings.TrimSuffix(strings.Trim(rest, "/"), ".git")
}
