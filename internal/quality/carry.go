package quality

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A review and a final run bind the content they saw. They stay valid while
// the change's branch, from the commit that held this content, took in only
// the change's own record and merges of the target branch that Git resolves
// alone (ADR 0018). A conflict someone resolved and a merge result someone
// edited are the change's own work again.

// BranchChanges is what the change's own work did to the project since a
// revision: its commits and the hand-made part of its merges, but neither its
// record nor what a clean merge of the target branch brought in.
type BranchChanges struct {
	Files []string
	// Notes explain why a merge counts in full.
	Notes []string
}

// ChangesSince reads the change's own work since revision, uncommitted files
// included. base is the quality policy's.
func ChangesSince(ctx context.Context, p Project, base, revision string) (BranchChanges, error) {
	if gitread.Merging(ctx, p.Root) {
		return BranchChanges{}, fmt.Errorf("a merge is in progress; commit it first")
	}
	head, err := gitread.Commit(ctx, p.Root, "HEAD")
	if err != nil {
		return BranchChanges{}, err
	}
	changes, err := changesBetween(ctx, p, base, revision, head)
	if err != nil {
		return changes, err
	}
	uncommitted, err := changedFiles(ctx, p, head)
	if err != nil {
		return changes, err
	}
	changes.Files = append(changes.Files, uncommitted...)
	slices.Sort(changes.Files)
	changes.Files = slices.Compact(changes.Files)
	return changes, nil
}

// changesBetween is ChangesSince for two commits of the branch.
func changesBetween(ctx context.Context, p Project, base, from, to string) (BranchChanges, error) {
	var changes BranchChanges
	if from == to {
		return changes, nil
	}
	line, err := gitread.FirstParentLine(ctx, p.Root, from, to)
	if err != nil {
		return changes, err
	}
	if len(line) == 0 {
		return changesIntegrated(ctx, p, base, from, to)
	}
	_, prefix, err := gitread.Worktree(ctx, p.Root)
	if err != nil {
		return changes, err
	}
	if prefix = filepath.ToSlash(prefix); prefix != "" {
		prefix += "/"
	}
	for _, c := range line {
		// What the commit is compared with: the branch before it, or for a
		// merge of the target branch, what Git makes of it alone.
		before := c.Parents[0]
		if len(c.Parents) == 2 {
			tree, conflicts, note := mergedAlone(ctx, p, base, c.Parents[0], c.Parents[1])
			if note != "" {
				changes.Notes = append(changes.Notes, fmt.Sprintf("merge %s counts in full: %s", c.OID, note))
			} else {
				before = tree
			}
			for _, name := range conflicts {
				if rel, ok := strings.CutPrefix(name, prefix); ok {
					changes.Files = append(changes.Files, rel)
				}
			}
		}
		names, err := gitread.DiffNames(ctx, p.Root, before, c.OID)
		if err != nil {
			return changes, err
		}
		changes.Files = append(changes.Files, names...)
	}
	changes.Files = slices.DeleteFunc(changes.Files, excluded)
	slices.Sort(changes.Files)
	changes.Files = slices.Compact(changes.Files)
	return changes, nil
}

// changesIntegrated is changesBetween once the target branch, checked out at
// to, merged the change's branch. What it holds beyond that branch counts.
func changesIntegrated(ctx context.Context, p Project, base, from, to string) (BranchChanges, error) {
	parents, err := gitread.Parents(ctx, p.Root, to)
	if err != nil {
		return BranchChanges{}, err
	}
	if len(parents) != 2 {
		return BranchChanges{}, fmt.Errorf("the branch no longer contains revision %s", from)
	}
	changes, err := changesBetween(ctx, p, base, from, parents[1])
	if err != nil {
		return changes, err
	}
	names, err := gitread.DiffNames(ctx, p.Root, parents[1], to)
	if err != nil {
		return changes, err
	}
	changes.Files = append(changes.Files, slices.DeleteFunc(names, excluded)...)
	slices.Sort(changes.Files)
	changes.Files = slices.Compact(changes.Files)
	return changes, nil
}

// mergedAlone is the tree Git makes of merging theirs, a commit the target
// branch was at, into ours, and the files it could not merge. note says why there is
// none to compare with.
func mergedAlone(ctx context.Context, p Project, base, ours, theirs string) (tree string, conflicts []string, note string) {
	tips, err := targetTips(ctx, p, base)
	if err != nil {
		return "", nil, err.Error()
	}
	if len(tips) == 0 {
		return "", nil, fmt.Sprintf("mulix cannot tell the target branch; name it as base in %s, or record it with mulix integration target", PolicyPath)
	}
	for _, tip := range tips {
		// Any other branch the change merged is an ancestor too once the target
		// branch has the change, but never a commit the target branch was at.
		if on, err := gitread.FirstParentAncestor(ctx, p.Root, theirs, tip); theirs != tip && (err != nil || !on) {
			continue
		}
		if tree, conflicts, err = gitread.MergeTree(ctx, p.Root, ours, theirs); err != nil {
			return "", nil, "Git cannot repeat the merge: " + err.Error()
		}
		return tree, conflicts, ""
	}
	return "", nil, "what it merged is not on the target branch, as far as this clone knows"
}

// targetTips are the commits this clone knows the target branch at: the
// policy's base and the recorded integration target, or without either the
// default branch of a remote.
func targetTips(ctx context.Context, p Project, base string) ([]string, error) {
	var tips []string
	if base != "" {
		tip, err := gitread.Commit(ctx, p.Root, base)
		if err != nil {
			return nil, fmt.Errorf("quality policy base %q is not a commit in this repository", base)
		}
		tips = append(tips, tip)
	}
	// Where the target was before it took in the change: a fast-forward puts
	// the target on the change's own line.
	if p.TargetBefore != "" {
		tips = append(tips, p.TargetBefore)
	}
	var patterns []string
	if base != "" {
		patterns = append(patterns, "refs/remotes/*/"+base)
	}
	if branch, ok := strings.CutPrefix(p.Target, "refs/heads/"); ok {
		patterns = append(patterns, p.Target, "refs/remotes/*/"+branch)
	}
	if len(patterns) == 0 {
		patterns = []string{"refs/remotes/*/HEAD"}
	}
	refs, err := gitread.Refs(ctx, p.Root, patterns...)
	for _, ref := range refs {
		tips = append(tips, ref.OID)
	}
	return tips, err
}

// OnlyTookIn reports whether the branch, from one commit to a later one, took
// in only the change's record and clean merges of the target branch.
func OnlyTookIn(ctx context.Context, p Project, base, from, to string) (bool, error) {
	if same, err := RecordOnlyChange(ctx, p, from, to); same || err != nil {
		return same, err
	}
	changes, err := changesBetween(ctx, p, base, from, to)
	return err == nil && len(changes.Files) == 0, err
}

// carried returns the contract that evidence was judged by when that evidence,
// recorded at revision, still holds although the content moved on; otherwise
// the error says why not. A merge may bring in another quality policy: the
// evidence answers to the one it was judged by, and the full backstop after
// the merge covers what the target branch added.
func carried(ctx context.Context, p Project, c Contract, revision string, committed bool, contract string) (Contract, error) {
	if revision == "" {
		return c, fmt.Errorf("it records no Git revision")
	}
	changes, err := ChangesSince(ctx, p, c.Policy().Base, revision)
	if err != nil {
		return c, err
	}
	if len(changes.Files) != 0 {
		return c, fmt.Errorf("changed since revision %s: %s", revision, strings.Join(append([]string{listFiles(changes.Files)}, changes.Notes...), "; "))
	}
	if !committed {
		return c, fmt.Errorf("it was recorded with uncommitted content")
	}
	head, err := gitread.Commit(ctx, p.Root, "HEAD")
	if err != nil {
		return c, err
	}
	if err := checkCommitted(ctx, p, c, head); err != nil {
		return c, err
	}
	then, err := c.withPolicyAt(ctx, p, revision)
	if err != nil {
		return c, fmt.Errorf("read the quality policy of revision %s: %w", revision, err)
	}
	if then.version.digest != contract {
		return c, fmt.Errorf("the spec, the task cards or the quality policy changed")
	}
	return then, nil
}

// policyFilesAt reads the files of the quality policy as they were at revision,
// quality.yaml first.
func policyFilesAt(ctx context.Context, root, revision string) ([]policyFile, error) {
	out, err := gitread.Output(ctx, root, "ls-tree", "-rz", revision, "--", PolicyPath, PolicyDir)
	if err != nil {
		return nil, err
	}
	var files []policyFile
	for record := range strings.SplitSeq(string(out), "\x00") {
		header, name, ok := strings.Cut(record, "\t")
		if fields := strings.Fields(header); ok && len(fields) == 3 {
			data, err := gitread.Output(ctx, root, "cat-file", "blob", fields[2])
			if err != nil {
				return nil, err
			}
			files = append(files, policyFile{Path: name, Data: data})
		}
	}
	slices.SortStableFunc(files, func(a, b policyFile) int {
		if a.Path == PolicyPath || b.Path == PolicyPath {
			return strings.Compare(b.Path, a.Path) // quality.yaml sorts after quality.d/
		}
		return strings.Compare(a.Path, b.Path)
	})
	if len(files) == 0 || files[0].Path != PolicyPath {
		return nil, errNoPolicy
	}
	return files, nil
}

var errNoPolicy = errors.New("it has none")

// PolicyAt is the project's quality policy as it was at revision, as far as
// this mulix understands it and without checking it against any checkout: what
// a commit says of the queue and of sensitive paths. A revision without a
// policy has an empty one.
func PolicyAt(ctx context.Context, root, revision string) (Policy, error) {
	var p Policy
	files, err := policyFilesAt(ctx, root, revision)
	if errors.Is(err, errNoPolicy) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	for i, f := range files {
		part := &p
		if i > 0 {
			part = &Policy{}
		}
		if err := yaml.Unmarshal(f.Data, part); err != nil {
			return p, fmt.Errorf("%s on %s: %w", f.Path, revision, err)
		}
		if i > 0 {
			p.Suites = append(p.Suites, part.Suites...)
		}
	}
	return p, nil
}

// DefinesAnew reports whether the merge commit gave the suite another
// definition than its first parent has.
func DefinesAnew(ctx context.Context, root, merge, suite string) (bool, error) {
	var digests [2]string
	for i, revision := range []string{merge + "^1", merge} {
		files, err := policyFilesAt(ctx, root, revision)
		if err != nil {
			return false, err
		}
		policy, err := parsePolicyFiles(root, files)
		if err != nil {
			return false, err
		}
		digests[i] = suiteDigests(policy)[suite]
	}
	return digests[0] != digests[1], nil
}

// withPolicyAt is c with the quality policy as it was at revision.
func (c Contract) withPolicyAt(ctx context.Context, p Project, revision string) (Contract, error) {
	files, err := policyFilesAt(ctx, p.Root, revision)
	if err != nil {
		return c, err
	}
	policy, err := parsePolicyFiles(p.Root, files)
	if err != nil {
		return c, err
	}
	spec, err := ReadProjectFile(p.Root, p.SpecPath)
	if err != nil {
		return c, err
	}
	docs, err := ReadTaskSnapshotInputs(p)
	if err != nil {
		return c, err
	}
	c.version = versionContract(p, spec, docs, files, policy)
	return c, nil
}

// testInputs digests the change's own Karate files that c selects, and the
// staged copies a run makes of them.
func testInputs(p Project, c Contract) (tests, karateSources string, err error) {
	paths, karateBound, err := fingerprintTestPaths(p, c)
	if err != nil {
		return "", "", err
	}
	staged := sha256.New()
	tests, err = hashFiles(p, paths, false, false, staged)
	if karateBound && err == nil {
		karateSources = hex.EncodeToString(staged.Sum(nil))
	}
	return tests, karateSources, err
}

// checkReviewed checks that a review of subject, recorded at revision, is a
// review of the current content.
func checkReviewed(ctx context.Context, p Project, c Contract, subject ReviewSubject, revision string, committed bool) error {
	now, err := CurrentReviewSubject(ctx, p, c)
	if err != nil || now == subject {
		return err
	}
	if subject.Project != now.Project || subject.Change != now.Change {
		return fmt.Errorf("it belongs to another checkout or change")
	}
	then, err := carried(ctx, p, c, revision, committed, subject.Contract)
	if err != nil {
		return err
	}
	if tests, _, err := testInputs(p, then); err != nil || tests != subject.Tests {
		return fmt.Errorf("the change's authored tests changed")
	}
	return nil
}

// runCarried returns the contract a final run on other content was judged by,
// when that run still holds.
func runCarried(ctx context.Context, p Project, c Contract, r RunRecord) (Contract, error) {
	now, err := Fingerprint(ctx, p, c)
	if err != nil {
		return c, err
	}
	if r.Snapshot.Project != now.Project || r.Snapshot.Change != now.Change {
		return c, fmt.Errorf("it belongs to another checkout or change")
	}
	then, err := carried(ctx, p, c, r.Snapshot.Revision, r.Committed, r.Snapshot.Contract)
	if err != nil {
		return c, err
	}
	tests, karateSources, err := testInputs(p, then)
	if err != nil {
		return c, err
	}
	tool, err := karateDigest(then)
	if err != nil {
		return c, err
	}
	if tests != r.Snapshot.Tests || karateSources != r.Snapshot.KarateSources || tool != r.Snapshot.Karate {
		return c, fmt.Errorf("the change's authored tests or their runner changed")
	}
	return then, nil
}

// CommittedRevision returns the checked-out commit, "" outside Git, and
// whether it holds exactly the content a review or a run would bind.
func CommittedRevision(ctx context.Context, p Project, c Contract) (string, bool) {
	head, err := gitread.Commit(ctx, p.Root, "HEAD")
	if err != nil {
		return "", false
	}
	return head, checkCommitted(ctx, p, c, head) == nil
}
