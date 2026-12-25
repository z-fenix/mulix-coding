package quality

import (
	"context"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/gitread"
	"github.com/z-fenix/mulix-coding/internal/layout"
)

// RecordOnlyChange reports whether commits a and b differ, within the
// project, only inside the change's runtime directory. Archive commits the
// change's record (spec, task cards, report, authored tests, design) after
// the final verification; runtime files are outside the implementation hash
// and the contract and review bind their content, so such a commit leaves
// the verification current.
func RecordOnlyChange(ctx context.Context, p Project, a, b string) (bool, error) {
	if a == b {
		return true, nil
	}
	if !gitread.IsOID(a) || !gitread.IsOID(b) {
		return false, nil
	}
	out, err := gitread.Output(ctx, p.Root, "diff", "--no-renames", "--relative", "--name-only", "-z", a, b, "--")
	prefix := layout.ChangeRuntimeDir(p.Change) + "/"
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name != "" && !strings.HasPrefix(name, prefix) {
			return false, nil
		}
	}
	return err == nil, err
}

// currentSnapshot reports whether a recorded verification still describes
// the current inputs: the snapshots match except, at most, for a revision
// that only adds the change's record.
func currentSnapshot(ctx context.Context, p Project, recorded, current Snapshot) bool {
	moved := recorded
	moved.Revision = current.Revision
	same, err := RecordOnlyChange(ctx, p, recorded.Revision, current.Revision)
	return moved == current && same && err == nil
}
