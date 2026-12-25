// Package gitwrite holds the few Git commands with which mulix changes a
// repository: it fetches the target branch, moves a checkout of it, removes
// what an archived change leaves behind, and merges and pushes what the merge
// queue tested. Everything else reads, in gitread.
package gitwrite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// located are the variables that would point Git at another repository than
// the directory it is given, as inside a hook.
var located = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE"}

func run(ctx context.Context, dir string, args ...string) error {
	return runWith(ctx, dir, 2*time.Minute, nil, args...)
}

// slow bounds a command that may move the whole repository or, on a push,
// waits for the project's own hook.
const slow = 15 * time.Minute

// plain keeps the project's hooks and recorded conflict resolutions out of the
// queue's own worktree: they are meant for a person's checkout, and what the
// queue tests has to be what Git makes of the commits alone.
var plain = []string{"core.hooksPath=" + os.DevNull, "rerere.enabled=false"}

func runWith(ctx context.Context, dir string, limit time.Duration, config []string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	options := []string{"--no-pager", "-C", dir}
	for _, setting := range config {
		options = append(options, "-c", setting)
	}
	cmd := exec.CommandContext(ctx, "git", append(options, args...)...)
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

// AddWorktree makes a worktree of dir's repository at path, on commit and no
// branch.
func AddWorktree(ctx context.Context, dir, path, commit string) error {
	return runWith(ctx, dir, slow, plain, "worktree", "add", "--quiet", "--force", "--detach", path, commit)
}

// Reset checks out commit in dir, on no branch, and drops whatever dir holds
// beyond it, except what Git ignores. Only for a worktree mulix made itself.
func Reset(ctx context.Context, dir, commit string) error {
	if err := runWith(ctx, dir, slow, plain, "switch", "--quiet", "--discard-changes", "--detach", commit); err != nil {
		return err
	}
	return runWith(ctx, dir, slow, plain, "clean", "--quiet", "--force", "--force", "-d")
}

// DiscardWorktree deletes the worktree at path with all it holds, also when it
// is broken or gone. Only for one mulix made itself. dir is another worktree
// of the repository.
func DiscardWorktree(ctx context.Context, dir, path string) error {
	err := runWith(ctx, dir, slow, plain, "worktree", "remove", "--force", "--force", path)
	if _, statErr := os.Lstat(path); err == nil && os.IsNotExist(statErr) {
		return nil
	}
	return errors.Join(os.RemoveAll(path), run(ctx, dir, "worktree", "prune"))
}

// Merge merges commit into the commit dir has checked out, always with a merge
// commit. conflicts names the files Git could not merge; dir is then as it was
// before.
func Merge(ctx context.Context, dir, commit, message string) (conflicts []string, err error) {
	if err = runWith(ctx, dir, slow, plain, "merge", "--quiet", "--no-ff", "--no-edit", "--message", message, commit); err == nil {
		return nil, nil
	}
	if !gitread.Merging(ctx, dir) {
		return nil, err // it did not get as far as a merge
	}
	unmerged, readErr := gitread.Output(ctx, dir, "diff", "--name-only", "--diff-filter=U", "-z", "--")
	for name := range strings.SplitSeq(string(unmerged), "\x00") {
		if name != "" {
			conflicts = append(conflicts, name)
		}
	}
	if abortErr := runWith(ctx, dir, slow, plain, "merge", "--abort"); readErr != nil || abortErr != nil || len(conflicts) == 0 {
		return nil, errors.Join(err, readErr, abortErr)
	}
	return conflicts, nil
}

// Push moves a remote's branch forward to commit and nothing else. Git refuses
// it, and so does this, when the branch holds anything commit does not. The
// project's own pre-push hook runs.
func Push(ctx context.Context, dir, remote, commit, branch string) error {
	return runWith(ctx, dir, slow, nil, "push", "--quiet", "--no-follow-tags", "--no-force", "--end-of-options", remote, commit+":refs/heads/"+branch)
}
