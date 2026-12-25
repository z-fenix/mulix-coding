package gitread

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"sort"
	"strings"
)

// MergeTree merges two commits as git merge does by default, without touching
// the checkout, and returns the resulting tree. conflicts names, relative to
// the top of the worktree, the files Git could not merge; the tree then holds
// them with their markers. Git before 2.38 cannot do this and returns an error.
func MergeTree(ctx context.Context, root, ours, theirs string) (tree string, conflicts []string, err error) {
	if !IsOID(ours) || !IsOID(theirs) {
		return "", nil, fmt.Errorf("a merge requires exact commit object IDs")
	}
	out, err := output(ctx, root, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", ours, theirs)
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "", nil, err
	}
	tree, rest, _ := strings.Cut(string(out), "\x00")
	if !IsOID(tree) {
		return "", nil, fmt.Errorf("Git did not return the merged tree")
	}
	for name := range strings.SplitSeq(rest, "\x00") {
		if name != "" {
			conflicts = append(conflicts, name)
		}
	}
	return tree, conflicts, nil
}

// CommitLink is a commit with its parents, in order.
type CommitLink struct {
	OID     string
	Parents []string
}

// FirstParentLine lists the commits a branch made after commit up to tip, the
// newest first: tip's first-parent history. It lists none when commit is tip
// or not on that line, as after a rebase.
func FirstParentLine(ctx context.Context, root, commit, tip string) ([]CommitLink, error) {
	if !IsOID(commit) || !IsOID(tip) {
		return nil, fmt.Errorf("first-parent history requires exact commit object IDs")
	}
	out, err := Output(ctx, root, "rev-list", "--first-parent", "--parents", tip, "^"+commit, "--")
	if err != nil {
		return nil, err
	}
	var line []CommitLink
	for record := range strings.SplitSeq(string(out), "\n") {
		if fields := strings.Fields(record); len(fields) != 0 {
			line = append(line, CommitLink{OID: fields[0], Parents: fields[1:]})
		}
	}
	// The walk stops at the first commit that commit has: commit itself, when
	// it lies on the line.
	if n := len(line); n == 0 || len(line[n-1].Parents) == 0 || line[n-1].Parents[0] != commit {
		return nil, nil
	}
	return line, nil
}

// Parents lists the parents of a commit, in order.
func Parents(ctx context.Context, root, commit string) ([]string, error) {
	if !IsOID(commit) {
		return nil, fmt.Errorf("a commit's parents require its exact object ID")
	}
	out, err := Output(ctx, root, "rev-list", "--no-walk", "--parents", commit, "--")
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return nil, fmt.Errorf("Git did not return the parents of %s", commit)
	}
	return fields[1:], nil
}

// DiffNames lists the files under root, relative to it, that differ between
// two commits or trees. A moved file counts under both its names.
func DiffNames(ctx context.Context, root, a, b string) ([]string, error) {
	if !IsOID(a) || !IsOID(b) {
		return nil, fmt.Errorf("a comparison requires exact object IDs")
	}
	return names(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--ignore-submodules=none", "--relative", a, b, "--")
}

// TouchedNames lists, relative to root, every file under it that a commit
// touched which b has and a lacks, also when a later one put it back. A merge
// counts with what its author changed in it.
func TouchedNames(ctx context.Context, root, a, b string) ([]string, error) {
	if !IsOID(a) || !IsOID(b) {
		return nil, fmt.Errorf("a comparison requires exact object IDs")
	}
	files, err := names(ctx, root, "log", "--format=", "--name-only", "-z", "-c", "--no-renames", "--no-ext-diff", "--ignore-submodules=none", "--relative", "^"+a, b, "--")
	slices.Sort(files)
	return slices.Compact(files), err
}

// names are the paths a Git command printed, each ended by a zero byte.
func names(ctx context.Context, root string, args ...string) ([]string, error) {
	out, err := Output(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	var files []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		// The log ends a commit with a newline of its own.
		if name = strings.TrimPrefix(name, "\n"); name != "" {
			files = append(files, name)
		}
	}
	return files, nil
}

// Merging reports whether the checkout is in the middle of a merge.
func Merging(ctx context.Context, root string) bool {
	_, err := Output(ctx, root, "rev-parse", "--quiet", "--verify", "MERGE_HEAD")
	return err == nil
}

// Ref is a branch or tag and the commit it points to.
type Ref struct{ Name, OID string }

// Refs lists the refs matching the patterns that point to a commit. A symbolic
// ref counts as what it names.
func Refs(ctx context.Context, root string, patterns ...string) ([]Ref, error) {
	out, err := Output(ctx, root, append([]string{"for-each-ref", "--format=%(objecttype) %(objectname) %(refname)"}, patterns...)...)
	if err != nil {
		return nil, err
	}
	var refs []Ref
	for line := range strings.SplitSeq(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "commit" && IsOID(fields[1]) {
			refs = append(refs, Ref{Name: fields[2], OID: fields[1]})
		}
	}
	return refs, nil
}

// FullName is the full name of the ref a short name stands for, "" for a
// commit or anything else that is no ref.
func FullName(ctx context.Context, root, name string) (string, error) {
	out, err := Output(ctx, root, "rev-parse", "--symbolic-full-name", "--end-of-options", name)
	// Git repeats the end of its options.
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if full := strings.TrimSpace(lines[len(lines)-1]); strings.HasPrefix(full, "refs/") {
		return full, err
	}
	return "", err
}

// RemoteBranch splits a remote-tracking ref into its remote and the branch
// there; ok is false for any other ref.
func RemoteBranch(ctx context.Context, root, ref string) (remote, branch string, ok bool) {
	rest, ok := strings.CutPrefix(ref, "refs/remotes/")
	if !ok {
		return "", "", false
	}
	out, err := Output(ctx, root, "remote")
	if err != nil {
		return "", "", false
	}
	for name := range strings.SplitSeq(string(out), "\n") {
		// A remote's name may hold a slash itself.
		if name = strings.TrimSpace(name); name == "" || len(name) < len(remote) {
			continue
		}
		if b, found := strings.CutPrefix(rest, name+"/"); found {
			remote, branch = name, b
		}
	}
	return remote, branch, remote != ""
}

// Branch is the local branch checked out in dir, "" when it is on none.
func Branch(ctx context.Context, dir string) (string, error) {
	out, err := Output(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "refs/heads/"), err
}

// Ignored lists what Git ignores in the worktree at dir, a whole directory as
// one path.
func Ignored(ctx context.Context, dir string) ([]string, error) {
	out, err := Output(ctx, dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	var paths []string
	for path := range strings.SplitSeq(string(out), "\x00") {
		// Git can name what is in a directory it named too.
		if n := len(paths); path == "" || n > 0 && strings.HasSuffix(paths[n-1], "/") && strings.HasPrefix(path, paths[n-1]) {
			continue
		}
		paths = append(paths, path)
	}
	return paths, err
}

// EnteredAt is the first commit a branch at tip was at that contains commit:
// commit itself after a fast-forward, otherwise the merge that took it in.
func EnteredAt(ctx context.Context, root, commit, tip string) (string, error) {
	if in, err := IsAncestor(ctx, root, commit, tip); err != nil || !in {
		return "", errors.Join(err, fmt.Errorf("%s does not contain %s", tip, commit))
	}
	if on, err := FirstParentAncestor(ctx, root, commit, tip); err != nil || on || commit == tip {
		return commit, err
	}
	out, err := Output(ctx, root, "rev-list", "--first-parent", "--reverse", tip, "^"+commit, "--")
	if err != nil {
		return "", err
	}
	line := strings.Fields(string(out))
	// Once one of them contains the commit, each later one does.
	var failed error
	i := sort.Search(len(line), func(i int) bool {
		in, err := IsAncestor(ctx, root, commit, line[i])
		failed = errors.Join(failed, err)
		return in
	})
	if failed != nil || i == len(line) {
		return "", errors.Join(failed, fmt.Errorf("Git did not say where %s took in %s", tip, commit))
	}
	return line[i], nil
}
