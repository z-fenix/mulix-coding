package cliutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/scaffold"
	"github.com/z-fenix/mulix-coding/internal/state"
)

func newUpdateCmd() *cobra.Command {
	var force bool
	var accept []string

	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update bundled skills and templates in this project, three-way merging local edits",
		Long: "Refresh skills for the installed agent hosts and templates to the " +
			"versions bundled with this mulix binary (not a CLI self-update). " +
			"Trusted vendor baselines support three-way merging; unknown content " +
			"is retained and reported as blocked. Conflicts retain the active local " +
			"file and vendor baseline, and require manual action. Resolve the sidecar " +
			"candidate into the reported target, then use repeatable --accept <file>; " +
			"accept only advances an existing pending update, not unknown legacy content. " +
			"Force overwrites managed content only after protective backups succeed. " +
			"An obsolete Issue exporter is only removed if it is a verified unmodified vendor copy without a pending conflict, even with force.",
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := state.FindRoot(".")
			if err != nil {
				return err
			}

			if err := refuseOpenOnV2(cmd.Context(), root); err != nil {
				return err
			}
			res, updateErr := scaffold.Update(scaffold.UpdateOptions{Root: root, Force: force, Accept: accept})
			printUpdateResult(res)
			if updateErr != nil {
				return updateErr
			}
			if res.NeedsAttention() {
				return fmt.Errorf("update requires manual action; resolve the reported conflicts or blocked files")
			}
			if needed, err := scaffold.NeedsSessionHook(root); err != nil {
				fmt.Fprintf(os.Stderr, "note: could not inspect session hook integration: %v\n", err)
			} else if needed {
				fmt.Println("note: session startup integration is missing; run the setup-mulix skill and select claude to merge hooks. update has not changed settings.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "back up managed content, then replace it with the bundled version, discarding local edits")
	cmd.Flags().StringArrayVar(&accept, "accept", nil, "accept one manually resolved pending update (project-relative file path; repeatable; not compatible with --force)")
	return cmd
}

// refuseOpenOnV2 keeps a project on its installed mulix while any worktree of
// its repository has a change workflow v2 has not archived yet: this mulix
// cannot continue one, and the project's files are shared by all of them.
func refuseOpenOnV2(ctx context.Context, root string) error {
	roots := []string{root}
	if insideGitWorktree(ctx, root) {
		_, prefix, err := gitread.Worktree(ctx, root)
		if err != nil {
			return err
		}
		tops, err := gitread.Worktrees(ctx, root)
		if err != nil {
			return err
		}
		roots = nil
		for _, top := range tops {
			roots = append(roots, filepath.Join(top, filepath.FromSlash(prefix)))
		}
	}
	var open []string
	for _, r := range roots {
		changes, err := state.OpenOnV2(r)
		if err != nil {
			return err
		}
		for _, change := range changes {
			open = append(open, fmt.Sprintf("  - %s in %s", change, r))
		}
	}
	if len(open) == 0 {
		return nil
	}
	return fmt.Errorf("nothing was changed: these changes still follow workflow v2, which this mulix cannot continue. Archive them with mulix v0.8.0 first:\n%s", strings.Join(open, "\n"))
}

func printUpdateResult(res scaffold.UpdateResult) {
	fmt.Printf("update: %d written, %d updated, %d merged, %d conflicted, %d removed, %d skipped, %d accepted, %d migrated, %d blocked, %d partial\n",
		len(res.Written), len(res.Updated), len(res.Merged), len(res.Conflicted), len(res.Removed), len(res.Skipped), len(res.Accepted), len(res.Migrated), len(res.Blocked), len(res.Partial))
	for _, category := range []struct {
		label string
		files []string
	}{
		{"written", res.Written}, {"updated", res.Updated}, {"merged", res.Merged},
		{"conflicted", res.Conflicted}, {"accepted", res.Accepted}, {"migrated", res.Migrated},
		{"removed", res.Removed}, {"retained", res.Retained}, {"blocked", res.Blocked}, {"partial", res.Partial},
	} {
		for _, file := range category.files {
			fmt.Printf("  - %s: %s\n", category.label, file)
		}
	}
	for _, backup := range res.Backups {
		fmt.Printf("  - backup: %s\n", backup)
	}
	printCategory("skipped", res.Skipped)
}

// printCategory caps informational already-current listings only.
func printCategory(label string, files []string) {
	const maxListed = 5
	if len(files) == 0 {
		return
	}
	for i, f := range files {
		if i == maxListed {
			fmt.Printf("  - %s: ... and %d more\n", label, len(files)-maxListed)
			return
		}
		fmt.Printf("  - %s: %s\n", label, f)
	}
}
