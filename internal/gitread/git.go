package gitread

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func Output(ctx context.Context, root string, args ...string) ([]byte, error) {
	return OutputWithInput(ctx, root, "", args...)
}

// OutputWithInput is Output with stdin, for batch commands such as cat-file.
func OutputWithInput(ctx context.Context, root, stdin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-C", root}, args...)...)
	for _, value := range cmd.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	// A local proof must not dereference replacement objects or fetch missing objects.
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read local Git %s: %w", args[0], err)
	}
	return out, nil
}

func IsOID(value string) bool {
	return (len(value) == 40 || len(value) == 64) && strings.Trim(value, "0123456789abcdef") == "" && strings.Trim(value, "0") != ""
}

func Commit(ctx context.Context, root, ref string) (string, error) {
	out, err := Output(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !IsOID(oid) {
		return "", fmt.Errorf("Git did not return an exact commit object ID")
	}
	return oid, nil
}

func BranchTip(ctx context.Context, root, ref string) (string, error) {
	if !strings.HasPrefix(ref, "refs/heads/") {
		return "", fmt.Errorf("expected an exact local branch ref")
	}
	out, err := Output(ctx, root, "for-each-ref", "--format=%(refname)%09%(objectname)%09%(symref)", ref)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		name, rest, _ := strings.Cut(line, "\t")
		if name != ref {
			continue
		}
		oid, symref, ok := strings.Cut(rest, "\t")
		if !ok || symref != "" || !IsOID(oid) {
			return "", fmt.Errorf("the exact branch must be a direct commit ref")
		}
		kind, err := Output(ctx, root, "cat-file", "-t", oid)
		if err != nil || strings.TrimSpace(string(kind)) != "commit" {
			return "", fmt.Errorf("the exact branch ref does not point to a readable commit")
		}
		return oid, nil
	}
	return "", fmt.Errorf("exact local branch ref was not found")
}

func Repository(ctx context.Context, root string) (string, error) {
	inside, err := Output(ctx, root, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(inside)) != "true" {
		return "", fmt.Errorf("a local Git worktree is required")
	}
	out, err := Output(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("Git did not report an absolute repository directory")
	}
	return filepath.EvalSymlinks(path)
}

func IsAncestor(ctx context.Context, root, ancestor, descendant string) (bool, error) {
	if !IsOID(ancestor) || !IsOID(descendant) {
		return false, fmt.Errorf("Git ancestry requires exact commit object IDs")
	}
	_, err := Output(ctx, root, "merge-base", "--is-ancestor", ancestor, descendant)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// MergeBase returns the commit two histories last had in common.
func MergeBase(ctx context.Context, root, a, b string) (string, error) {
	if !IsOID(a) || !IsOID(b) {
		return "", fmt.Errorf("a merge base requires exact commit object IDs")
	}
	out, err := Output(ctx, root, "merge-base", a, b)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", fmt.Errorf("the commits have no common history in this clone")
	}
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !IsOID(oid) {
		return "", fmt.Errorf("Git did not return an exact commit object ID")
	}
	return oid, nil
}

// ChangedFiles lists, relative to root and sorted, every file under root that
// differs from commit: committed since, staged, edited, deleted, or untracked
// and not ignored. A moved file counts under both its names.
func ChangedFiles(ctx context.Context, root, commit string) ([]string, error) {
	if !IsOID(commit) {
		return nil, fmt.Errorf("changed files require an exact commit object ID")
	}
	tracked, err := Output(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--ignore-submodules=none", "--relative", commit, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := Output(ctx, root, "ls-files", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return nil, err
	}
	var files []string
	for path := range strings.SplitSeq(string(tracked)+string(untracked), "\x00") {
		if path != "" {
			files = append(files, path)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}
