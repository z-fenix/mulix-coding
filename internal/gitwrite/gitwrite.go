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
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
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

// plain keeps out of the queue's own worktree what is meant for a person's
// checkout: hooks, recorded conflict resolutions and a sparse checkout. What
// the queue tests has to be all that Git makes of the commits alone.
var plain = []string{"core.hooksPath=" + os.DevNull, "rerere.enabled=false", "core.sparseCheckout=false"}

// runPlain runs a command in the queue's own worktree, or one that makes it.
func runPlain(ctx context.Context, dir string, args ...string) error {
	config := slices.Clone(plain)
	// Hooks that the configuration names itself, which hooksPath leaves alone.
	hooks, _ := gitread.Output(ctx, dir, "config", "--null", "--name-only", "--get-regexp", `^hook\..*\.command$`)
	for key := range strings.SplitSeq(string(hooks), "\x00") {
		if name, ok := strings.CutSuffix(key, ".command"); ok && !strings.Contains(name, "=") {
			config = append(config, name+".enabled=false")
		}
	}
	return runWith(ctx, dir, slow, config, args...)
}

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
	if config != nil {
		// Merge reads what Git says. No hook gets to see this.
		cmd.Env = append(cmd.Env, "LC_ALL=C")
	}
	// Git removes its lock files when it is asked to stop. A hook that goes on
	// does not hold mulix up.
	cmd.Cancel = func() error {
		if runtime.GOOS == "windows" {
			return cmd.Process.Kill()
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			err = errors.Join(ctx.Err(), err)
		}
		if why := strings.Join(strings.Fields(string(out)), " "); why != "" {
			return fmt.Errorf("git %s: %w: %s", args[0], err, why)
		}
		return fmt.Errorf("git %s: %w", args[0], err)
	}
	return nil
}

// Fetch updates what dir's repository knows of a remote's branch.
func Fetch(ctx context.Context, dir, remote, branch string) error {
	for attempt := 1; ; attempt++ {
		// With settings, if none, Git speaks English.
		err := runWith(ctx, dir, 2*time.Minute, []string{}, "fetch", "--quiet", "--end-of-options", remote, "refs/heads/"+branch)
		// Another fetch of the same branch, from any worktree, got there first.
		if err == nil || attempt == 5 || !strings.Contains(err.Error(), "cannot lock ref") {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
		}
	}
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
	return runPlain(ctx, dir, "worktree", "add", "--quiet", "--force", "--detach", path, commit)
}

// Reset checks out commit in dir, on no branch, and drops whatever dir holds
// beyond it, an unfinished merge included, except what Git ignores. Only for a
// worktree mulix made itself.
func Reset(ctx context.Context, dir, commit string) error {
	if err := runPlain(ctx, dir, "checkout", "--quiet", "--force", "--detach", commit, "--"); err != nil {
		return err
	}
	return runPlain(ctx, dir, "clean", "--quiet", "--force", "--force", "-d")
}

// DiscardWorktree deletes the worktree at path with all it holds, also when it
// is broken, locked or gone. Only for one mulix made itself: it refuses a
// repository of its own and whatever holds dir, another worktree of the
// repository.
func DiscardWorktree(ctx context.Context, dir, path string) error {
	remove := func() error { return runPlain(ctx, dir, "worktree", "remove", "--force", "--force", path) }
	err := remove()
	if _, statErr := os.Lstat(path); os.IsNotExist(statErr) {
		if err != nil {
			err = stillRegistered(ctx, dir, path, err)
		}
		return err
	}
	if info, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && info.IsDir() {
		return fmt.Errorf("%s is a repository of its own, not a worktree mulix made: %w", path, err)
	}
	inside, relErr := filepath.Rel(path, dir)
	if relErr != nil || inside != ".." && !strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s holds the worktree in use, %s: %w", path, dir, err)
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	// Not `worktree prune`: it forgets every worktree whose disk is not there now.
	if err := remove(); err != nil {
		return stillRegistered(ctx, dir, path, err)
	}
	return nil
}

// stillRegistered returns why Git did not remove a worktree that is gone, if it
// still knows one at path.
func stillRegistered(ctx context.Context, dir, path string, why error) error {
	known, err := gitread.Output(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return errors.Join(why, err)
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(parent, filepath.Base(path))
	}
	if strings.Contains("\x00"+string(known), "\x00worktree "+filepath.ToSlash(path)+"\x00") {
		return why
	}
	return nil
}

// Merge merges commit into the commit dir has checked out, always with a merge
// commit. conflicts names the files Git could not merge, or says what else
// keeps the two apart; dir is then as it was before. It is an error when dir
// holds commit already, or an unfinished merge.
func Merge(ctx context.Context, dir, commit, message string) (conflicts []string, err error) {
	if gitread.Merging(ctx, dir) {
		return nil, fmt.Errorf("%s holds an unfinished merge", dir)
	}
	head, err := gitread.Commit(ctx, dir, "HEAD")
	if err != nil {
		return nil, err
	}
	if err = runPlain(ctx, dir, "merge", "--quiet", "--no-ff", "--no-edit", "--message", message, commit); err == nil {
		if now, err := gitread.Commit(ctx, dir, "HEAD"); err != nil || now == head {
			return nil, errors.Join(err, fmt.Errorf("%s has nothing to merge: %s holds it already", commit, head))
		}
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
	// Two sides that renamed the same directory leave no file unmerged.
	if _, what, ok := strings.Cut(err.Error(), "CONFLICT ("); ok && len(conflicts) == 0 {
		conflicts = append(conflicts, "("+what)
	}
	if abortErr := runPlain(ctx, dir, "merge", "--abort"); readErr != nil || abortErr != nil || len(conflicts) == 0 {
		return nil, errors.Join(err, readErr, abortErr)
	}
	return conflicts, nil
}

// Push moves a remote's branch from base, the commit it was at when the work
// began, forward to commit, and nothing else. It is refused when the branch is
// anywhere else by now. The project's own pre-push hook runs.
func Push(ctx context.Context, dir, remote, branch, base, commit string) error {
	if forward, err := gitread.IsAncestor(ctx, dir, base, commit); err != nil || !forward || base == commit {
		return errors.Join(err, fmt.Errorf("push: %s does not move %s forward from %s", commit, branch, base))
	}
	ref := "refs/heads/" + branch
	return runWith(ctx, dir, slow, nil, "push", "--quiet", "--no-follow-tags", "--no-recurse-submodules", "--force-with-lease="+ref+":"+base, "--end-of-options", remote, commit+":"+ref)
}
