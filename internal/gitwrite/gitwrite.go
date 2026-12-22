// Package gitwrite holds the few Git commands with which mulix changes a
// repository: it fetches the target branch, moves a checkout of it and removes
// what an archived change leaves behind. Everything else reads, in gitread.
package gitwrite

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// located are the variables that would point Git at another repository than
// the directory it is given, as inside a hook.
var located = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE"}

func run(ctx context.Context, dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-C", dir}, args...)...)
	for _, value := range cmd.Environ() {
		if key, _, _ := strings.Cut(value, "="); !slices.Contains(located, strings.ToUpper(key)) {
			cmd.Env = append(cmd.Env, value)
		}
	}
	// Nobody is there to answer a prompt.
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		if why := strings.Join(strings.Fields(string(out)), " "); why != "" {
			return fmt.Errorf("git %s: %w: %s", args[0], err, why)
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}

// Fetch updates what dir's repository knows of a remote's branch.
func Fetch(ctx context.Context, dir, remote, branch string) error {
	return run(ctx, dir, "fetch", "--quiet", "--end-of-options", remote, "refs/heads/"+branch)
}

// SwitchDetached checks out commit in dir, on no branch.
func SwitchDetached(ctx context.Context, dir, commit string) error {
	return run(ctx, dir, "switch", "--quiet", "--detach", commit)
}

// Switch checks out a local branch in dir.
func Switch(ctx context.Context, dir, branch string) error {
	return run(ctx, dir, "switch", "--quiet", "--no-guess", branch)
}

// RemoveWorktree deletes the linked worktree at path, which Git refuses while
// it holds anything uncommitted. dir is another worktree of the repository.
func RemoveWorktree(ctx context.Context, dir, path string) error {
	return run(ctx, dir, "worktree", "remove", path)
}

// DeleteBranch deletes a local branch, merged or not, unless a worktree has it
// checked out.
func DeleteBranch(ctx context.Context, dir, branch string) error {
	return run(ctx, dir, "branch", "--quiet", "-D", "--", branch)
}
