package gitread

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Quick is how long a read may take: a hook or the start of a session cannot
// wait longer. Tests shorten it.
var Quick = 15 * time.Second

// ErrTooSlow is in the error of a read that took too long, which says something
// about the machine and nothing about the repository.
var ErrTooSlow = errors.New("the machine is too busy, or the disk does not respond")

type patience struct {
	limit time.Duration
	end   context.CancelCauseFunc
}

type patienceKey struct{}

// Patient lets every read under the context take up to limit, for work that is
// worth the wait on a busy machine. One that takes longer still ends the
// context, with an error of ErrTooSlow as its cause: many callers take a failed
// read for an answer about the repository, and no such answer may count.
func Patient(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	ctx, end := context.WithCancelCause(ctx)
	return context.WithValue(ctx, patienceKey{}, patience{limit, end}), func() { end(nil) }
}

func Output(ctx context.Context, root string, args ...string) ([]byte, error) {
	out, err := output(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// output also returns what Git printed before it failed.
func output(ctx context.Context, root string, args ...string) ([]byte, error) {
	p, patient := ctx.Value(patienceKey{}).(patience)
	if !patient {
		p.limit = Quick
	}
	within, cancel := context.WithTimeout(ctx, p.limit)
	defer cancel()
	cmd := exec.CommandContext(within, "git", append([]string{"--no-pager", "-C", root}, args...)...)
	for _, value := range cmd.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	// A local proof must not dereference replacement objects or fetch missing objects.
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil && ctx.Err() == nil && within.Err() != nil {
		err = fmt.Errorf("read local Git %s: no answer within %s: %w", args[0], p.limit, ErrTooSlow)
		if patient {
			p.end(err)
		}
	} else if err != nil {
		err = fmt.Errorf("read local Git %s: %w", args[0], err)
	}
	return out, err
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

// FirstParentAncestor reports whether commit is a strict ancestor of tip on
// tip's first-parent history: the commits a branch was at, not the ones it
// merged.
func FirstParentAncestor(ctx context.Context, root, commit, tip string) (bool, error) {
	line, err := FirstParentLine(ctx, root, commit, tip)
	return len(line) != 0, err
}

// MergeBase returns the commit two histories last had in common.
func MergeBase(ctx context.Context, root, a, b string) (string, error) {
	bases, err := MergeBases(ctx, root, a, b)
	if err != nil {
		return "", err
	}
	return bases[0], nil
}

// MergeBases are all the best common ancestors of the commits, at least one:
// branches that merged each other have several.
func MergeBases(ctx context.Context, root, a, b string) ([]string, error) {
	if !IsOID(a) || !IsOID(b) {
		return nil, fmt.Errorf("a merge base requires exact commit object IDs")
	}
	out, err := Output(ctx, root, "merge-base", "--all", a, b)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil, fmt.Errorf("the commits have no common history in this clone")
	}
	if err != nil {
		return nil, err
	}
	bases := strings.Fields(string(out))
	if len(bases) == 0 || slices.ContainsFunc(bases, func(oid string) bool { return !IsOID(oid) }) {
		return nil, fmt.Errorf("Git did not return an exact commit object ID")
	}
	return bases, nil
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

// Worktree returns the top directory of the worktree that holds dir, and
// dir's own path relative to it, "" at the top.
func Worktree(ctx context.Context, dir string) (top, prefix string, err error) {
	if top, err = worktreeTop(ctx, dir); err != nil {
		return "", "", err
	}
	prefix, err = revParsePath(ctx, dir, "--show-prefix")
	return top, strings.TrimSuffix(prefix, string(filepath.Separator)), err
}

func worktreeTop(ctx context.Context, dir string) (string, error) {
	top, err := revParsePath(ctx, dir, "--show-toplevel")
	if err == nil && !filepath.IsAbs(top) {
		err = fmt.Errorf("Git did not report an absolute worktree directory")
	}
	return top, err
}

func revParsePath(ctx context.Context, dir, option string) (string, error) {
	out, err := Output(ctx, dir, "rev-parse", option)
	return filepath.FromSlash(strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")), err
}

// Worktrees lists the top directory of every checkout of dir's repository,
// the main one first. A worktree whose directory is gone is left out. Git
// lists a submodule's main checkout by its repository under the superproject's
// .git/modules, which names the checkout; a repository that names none, such
// as a bare one, stays listed itself.
func Worktrees(ctx context.Context, dir string) ([]string, error) {
	out, err := Output(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("list the repository's worktrees: %w", err)
	}
	var tops []string
	main := true
	for line := range strings.SplitSeq(string(out), "\n") {
		top, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "worktree ")
		if !ok {
			continue
		}
		if main {
			main = false
			if checkout, err := worktreeTop(ctx, top); err == nil {
				top = checkout
			}
		}
		if info, err := os.Stat(top); err == nil && info.IsDir() {
			tops = append(tops, filepath.FromSlash(top))
		}
	}
	return tops, nil
}

// Uncommitted lists, relative to its top directory, the files of dir's whole
// worktree that differ from HEAD: staged, edited, deleted, or untracked and
// not ignored.
func Uncommitted(ctx context.Context, dir string) ([]string, error) {
	out, err := Output(ctx, dir, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	var files []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if len(entry) > 3 {
			files = append(files, entry[3:])
		}
	}
	slices.Sort(files)
	return files, nil
}
