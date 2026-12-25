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
	if policy.Base == "" {
		return queueBranch{}, fmt.Errorf("the project has a merge queue, but %s in this checkout names no base: it is older than the queue; merge the target branch in", quality.PolicyPath)
	}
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
	urls, err := pushURLs(ctx, root, base.remote)
	if err != nil {
		return err
	}
	for _, url := range urls {
		host, project := remoteProject(url)
		is := strings.TrimPrefix(host+"/"+project, "/")
		switch {
		case project == "":
			is = "a path on this machine"
		case !strings.EqualFold(project, t.Forge.Project):
		// ssh.github.com is github.com on another port, and a host without a
		// name of its own is an alias of the user's SSH configuration.
		case host == "" || strings.EqualFold(host, t.Forge.Host) || strings.EqualFold(host, "ssh."+t.Forge.Host):
			continue
		}
		return fmt.Errorf("remote %s, which the merge queue pushes to, is %s, but the change's PR is in %s/%s; name the remote of that project in base of %s", base.remote, is, t.Forge.Host, t.Forge.Project, quality.PolicyPath)
	}
	return nil
}

// pushURLs are all the URLs a push to the remote goes to, as the repository
// names them: before Git rewrites them for the way there.
func pushURLs(ctx context.Context, root, remote string) ([]string, error) {
	for _, key := range []string{"pushurl", "url"} {
		out, err := gitread.Output(ctx, root, "config", "--get-all", "remote."+remote+"."+key)
		if urls := strings.TrimSpace(string(out)); err == nil && urls != "" {
			return strings.Split(urls, "\n"), nil
		}
	}
	return nil, fmt.Errorf("remote %s, which the merge queue pushes to, has no URL", remote)
}

// remoteProject is the project a remote's URL names, and its host, "" when that
// is a name of the user's SSH configuration. A path on this machine has none.
func remoteProject(url string) (host, project string) {
	url = strings.TrimSpace(url)
	scheme, rest, ok := strings.Cut(url, "://")
	if ok {
		if strings.EqualFold(scheme, "file") {
			return "", ""
		}
		host, rest, ok = strings.Cut(rest, "/")
		host = host[strings.LastIndex(host, "@")+1:]
		if !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
			host, _, _ = strings.Cut(host, ":") // the port is SSH's, not the forge's
		}
	} else if name, path, scp := strings.Cut(url, ":"); scp && len(name) > 1 && !strings.ContainsAny(name, `/\`) {
		rest, ok = path, true
	}
	if !ok {
		return "", ""
	}
	return host, strings.TrimSuffix(strings.Trim(rest, "/"), ".git")
}
