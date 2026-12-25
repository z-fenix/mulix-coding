package quality

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

type committedEntry struct{ mode, oid string }

// CheckCommittedInputs checks that HEAD holds exactly the content the final
// run r proves.
func CheckCommittedInputs(ctx context.Context, p Project, c Contract, r RunRecord) error {
	head, err := gitread.Commit(ctx, p.Root, "HEAD")
	same := false
	if err == nil {
		// HEAD may add the change's record to the verified revision, and clean
		// merges of the target branch.
		same, err = OnlyTookIn(ctx, p, c.Policy().Base, r.Snapshot.Revision, head)
	}
	if err != nil || !same {
		return fmt.Errorf("verification must match the current committed Git revision")
	}
	if err := checkCommitted(ctx, p, c, head); err != nil {
		return err
	}
	live, err := ExecutionFingerprint(ctx, p, c)
	if err != nil {
		return err
	}
	if !currentSnapshot(ctx, p, r.Snapshot, live) {
		if _, err := runCarried(ctx, p, c, r); err != nil {
			return fmt.Errorf("verification inputs changed; verify the exact committed candidate again (%w)", err)
		}
	}
	return nil
}

// checkCommitted checks that the checkout's delivery content is exactly that
// of its commit head: committed, indexed, and byte for byte the same.
func checkCommitted(ctx context.Context, p Project, c Contract, head string) error {
	ignored, err := ignoredGoInputs(ctx, p, c)
	if err != nil {
		return err
	}
	if len(ignored) > 0 {
		return fmt.Errorf("Go input is ignored and not committed: %q", ignored[0])
	}
	tests, _, err := fingerprintTestPaths(p, c)
	if err != nil {
		return err
	}
	selectedTests := make(map[string]bool, len(tests))
	paths := make(map[string]bool, len(tests))
	for _, path := range tests {
		selectedTests[path], paths[path] = true, true
	}
	inScope := func(path string) bool { return selectedTests[path] || !excluded(path) }
	tree, err := gitread.Output(ctx, p.Root, "ls-tree", "-rz", head, "--", ".")
	if err != nil {
		return err
	}
	committed := map[string]committedEntry{}
	for record := range strings.SplitSeq(string(tree), "\x00") {
		if record == "" {
			continue
		}
		header, path, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 {
			return fmt.Errorf("invalid Git tree entry")
		}
		if !inScope(path) {
			continue
		}
		if fields[1] != "blob" || !gitread.IsOID(fields[2]) || (fields[0] != "100644" && fields[0] != "100755") {
			return fmt.Errorf("committed input is not a regular file: %q", path)
		}
		committed[path] = committedEntry{fields[0], fields[2]}
		paths[path] = true
	}
	entries, err := gitread.Output(ctx, p.Root, "ls-files", "-v", "--stage", "-z", "--", ".")
	if err != nil {
		return err
	}
	indexed := map[string]bool{}
	for record := range strings.SplitSeq(string(entries), "\x00") {
		if record == "" {
			continue
		}
		header, path, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 4 {
			return fmt.Errorf("invalid Git index entry")
		}
		if !inScope(path) {
			continue
		}
		if fields[0] != "H" || fields[3] != "0" || indexed[path] || committed[path] != (committedEntry{fields[1], fields[2]}) {
			return fmt.Errorf("Git index input differs from the committed version or has hidden/unmerged flags: %q", path)
		}
		indexed[path] = true
	}
	untracked, err := gitread.Output(ctx, p.Root, "ls-files", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return err
	}
	for path := range strings.SplitSeq(string(untracked), "\x00") {
		if path != "" && inScope(path) {
			return fmt.Errorf("untracked input is not committed: %q", path)
		}
	}
	for path := range paths {
		entry, ok := committed[path]
		if !ok || !indexed[path] {
			return fmt.Errorf("tested input is not committed and indexed: %q", path)
		}
		data, err := ReadProjectFile(p.Root, path)
		if err != nil {
			return fmt.Errorf("cannot read committed input %q: %w", path, err)
		}
		info, err := os.Lstat(filepath.Join(p.Root, filepath.FromSlash(path)))
		if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && (info.Mode().Perm()&0100 != 0) != (entry.mode == "100755")) {
			return fmt.Errorf("working tree mode differs from the committed input: %q", path)
		}
		var blob hash.Hash = sha1.New()
		if len(entry.oid) == 64 {
			blob = sha256.New()
		}
		fmt.Fprintf(blob, "blob %d\x00", len(data))
		blob.Write(data)
		if hex.EncodeToString(blob.Sum(nil)) != entry.oid {
			return fmt.Errorf("working tree bytes differ from the committed input: %q", path)
		}
	}
	return nil
}
