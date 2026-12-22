package gitread

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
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
	out, err := Output(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--ignore-submodules=none", "--relative", a, b, "--")
	if err != nil {
		return nil, err
	}
	var files []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name != "" {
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

// Refs lists the commits that refs matching the patterns point to. A symbolic
// ref counts as what it names.
func Refs(ctx context.Context, root string, patterns ...string) ([]string, error) {
	out, err := Output(ctx, root, append([]string{"for-each-ref", "--format=%(objecttype) %(objectname)"}, patterns...)...)
	if err != nil {
		return nil, err
	}
	var oids []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if oid, ok := strings.CutPrefix(strings.TrimSpace(line), "commit "); ok && IsOID(oid) {
			oids = append(oids, oid)
		}
	}
	return oids, nil
}
