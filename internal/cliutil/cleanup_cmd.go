package cliutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/gitwrite"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newCleanupCmd() *cobra.Command {
	var change string
	cmd := &cobra.Command{
		Use: "cleanup", Short: "Remove an archived change's local worktree and branch",
		Long: `Remove the worktree an archived change was made in and its local branch, from
any other checkout of the repository. A change made in the main checkout loses
only its branch: the checkout goes back to the target branch.

It refuses, and removes nothing, when the change is not archived, when the
worktree holds anything uncommitted, another branch or another open change, and
when the branch has commits that did not merge. Files Git ignores go with the
worktree; the state of its changes moves to the main checkout. Branches on a
remote stay.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(change) == "" {
				return fmt.Errorf("name the archived change with --change ID")
			}
			store, err := sessionctx.Open(".")
			if err != nil {
				return err
			}
			if err := requireCLIContract(store.Root(), os.Stderr); err != nil {
				return err
			}
			return cleanUp(cmd.Context(), store.Root(), change)
		},
	}
	cmd.Flags().StringVar(&change, "change", "", "the archived change, whichever checkout it was made in")
	return cmd
}

func cleanUp(ctx context.Context, root, change string) error {
	found := changesEverywhere(ctx, root, func(id string, _ []byte) bool { return id == change })
	if len(found) == 0 {
		// Say why its state does not load, if it is here.
		_, err := state.Load(root, change)
		return errors.Join(fmt.Errorf("no checkout of this repository holds change %s", change), err)
	}
	for _, c := range found {
		if !c.state.Archived {
			return fmt.Errorf("change %s in %s is not archived but in %s; nothing was removed", change, c.top, c.state.Phase)
		}
	}
	// A worktree comes before the copy of its state in the main checkout.
	c := found[len(found)-1]
	dirty, err := gitread.Uncommitted(ctx, c.top)
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		return fmt.Errorf("%s holds uncommitted files; nothing was removed. Ask the human what to do with them:\n%s", c.top, strings.Join(dirty, "\n"))
	}
	branch, tip, err := c.deliveredBranch(ctx)
	if err != nil {
		return err
	}
	if !c.linked {
		return c.leaveBranch(ctx, branch, tip)
	}
	here, err := archivedChanges(c)
	if err != nil {
		return err
	}
	if cwd, err := os.Getwd(); err != nil || inside(cwd, c.top) {
		return fmt.Errorf("this is the worktree to remove; run it from another checkout: cd %s && mulix cleanup --change %s", mainCheckout(ctx, root), change)
	}
	main := mainCheckout(ctx, root)
	var kept []string
	for _, id := range here {
		path, err := c.keepState(ctx, main, id)
		if err != nil {
			return fmt.Errorf("keep the state of change %s: %w; nothing was removed", id, err)
		}
		if path != "" {
			kept = append(kept, path)
		}
	}
	ignored, err := gitread.Ignored(ctx, c.top)
	if err != nil {
		return err
	}
	if err := gitwrite.RemoveWorktree(ctx, main, c.top); err != nil {
		return err
	}
	fmt.Printf("Removed the worktree %s.\n", c.top)
	if len(ignored) > 0 {
		fmt.Printf("What Git ignores there went with it: %s.\n", strings.Join(ignored, ", "))
	}
	if len(kept) > 0 {
		fmt.Printf("Kept from there: %s.\n", strings.Join(kept, ", "))
	}
	return deleteBranch(ctx, main, branch, tip)
}

// archivedChanges are the changes whose state is in c's checkout. Git ignores a
// state, so removing the worktree would lose that of an open change, or of one
// this mulix cannot read, without a word.
func archivedChanges(c checkoutChange) ([]string, error) {
	ids, err := state.List(c.root)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		s, err := state.Load(c.root, id)
		if retired := new(state.RetiredWorkflowError); errors.As(err, &retired) && retired.Archived {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s also holds change %s, whose state cannot be read; nothing was removed: %w", c.top, id, err)
		}
		if !s.Archived {
			return nil, fmt.Errorf("%s also holds change %s, in %s; nothing was removed", c.top, id, s.Phase)
		}
	}
	return ids, nil
}

// deliveredBranch is the change's local branch and its commit, or "" when
// there is none left. It refuses one with commits that did not merge.
func (c checkoutChange) deliveredBranch(ctx context.Context) (branch, tip string, err error) {
	in := c.state.Integration
	if in == nil || in.Candidate == nil || in.Evidence == nil {
		return "", "", fmt.Errorf("change %s has no record of its merge; nothing was removed", c.state.Change)
	}
	target := strings.TrimPrefix(in.Target.BaseRef, "refs/heads/")
	if branch, err = gitread.Branch(ctx, c.top); err != nil {
		return "", "", err
	}
	if own := c.state.Branch; branch == "" || branch == target {
		branch = own
	} else if own != "" && branch != own {
		return "", "", fmt.Errorf("%s has %s checked out, not %s, the change's branch; nothing was removed", c.top, branch, own)
	}
	tips := map[string]string{}
	if tip, err = gitread.BranchTip(ctx, c.root, "refs/heads/"+branch); branch != "" && branch != target && err == nil {
		tips["branch "+branch] = tip
	} else {
		branch, tip = "", ""
	}
	if head, err := gitread.Commit(ctx, c.top, "HEAD"); err != nil {
		return "", "", err
	} else if c.linked {
		tips["the worktree"] = head
	}
	for what, at := range tips {
		args := []string{"log", "--format=%h %s", at, "^" + in.Candidate.OID}
		// A squash merge leaves the candidate out of the target branch, and
		// this clone may not have fetched the result.
		if _, err := gitread.Commit(ctx, c.root, in.Evidence.ResultOID); err == nil {
			args = append(args, "^"+in.Evidence.ResultOID)
		}
		out, err := gitread.Output(ctx, c.root, append(args, "--")...)
		if err != nil {
			return "", "", err
		}
		if extra := strings.TrimSpace(string(out)); extra != "" {
			return "", "", fmt.Errorf("%s has commits that did not merge; nothing was removed. Ask the human what to do with them:\n%s", what, extra)
		}
	}
	return branch, tip, nil
}

// leaveBranch deletes the branch of a change made in the main checkout, which
// first goes back to the target branch.
func (c checkoutChange) leaveBranch(ctx context.Context, branch, tip string) error {
	if branch == "" {
		fmt.Printf("Change %s left no worktree and no local branch.\n", c.state.Change)
		return nil
	}
	on, err := gitread.Branch(ctx, c.top)
	if err != nil {
		return err
	}
	if on == branch {
		target := strings.TrimPrefix(c.state.Integration.Target.BaseRef, "refs/heads/")
		if err := gitwrite.Switch(ctx, c.top, target); err != nil {
			return fmt.Errorf("%s has branch %s checked out and cannot go back to %s: %w; nothing was removed", c.top, branch, target, err)
		}
		fmt.Printf("%s is on %s again.\n", c.top, target)
	}
	return deleteBranch(ctx, c.top, branch, tip)
}

func deleteBranch(ctx context.Context, dir, branch, tip string) error {
	if branch == "" {
		return nil
	}
	if err := gitwrite.DeleteBranch(ctx, dir, branch); err != nil {
		return err
	}
	fmt.Printf("Deleted the local branch %s, which was at %s.\n", branch, tip)
	return nil
}

// keepState copies a change's state, which Git ignores, to the main checkout:
// it holds the proof that the change was archived. It returns where, or "" when
// the main checkout has no mulix or already holds it.
func (c checkoutChange) keepState(ctx context.Context, main, change string) (string, error) {
	_, prefix, err := gitread.Worktree(ctx, c.root)
	if err != nil {
		return "", err
	}
	root := filepath.Join(main, prefix)
	if info, err := os.Stat(filepath.Join(root, ".mulix")); err != nil || !info.IsDir() {
		return "", nil
	}
	path := state.PathFor(root, change)
	if _, err := os.Lstat(path); err == nil {
		return "", nil
	}
	data, err := os.ReadFile(state.PathFor(c.root, change))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return "", err
	}
	return path, fileutil.WriteFile(path, data, 0644)
}

// mainCheckout is the repository's main checkout.
func mainCheckout(ctx context.Context, root string) string {
	if tops, err := gitread.Worktrees(ctx, root); err == nil && len(tops) > 0 {
		return tops[0]
	}
	return root
}

// inside reports whether dir is top or below it.
func inside(dir, top string) bool {
	paths := []string{dir, top}
	for i, p := range paths {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			paths[i] = real
		}
	}
	rel, err := filepath.Rel(paths[1], paths[0])
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
