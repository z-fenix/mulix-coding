package scaffold

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// retiredHosts were once supported and may still be installed in a project.
// Setup refuses them; update removes what they left behind (ADR 0004).
var retiredHosts = []Host{HostDSH}

func retiredHost(h Host) bool {
	return slices.Contains(retiredHosts, h)
}

// retiredHostMessage explains why a retired host can no longer be selected.
func retiredHostMessage(h Host) string {
	return fmt.Sprintf("host %q (DeepSeek Harness) is no longer supported; select codex or claude", h)
}

// installedRetiredHosts reports the retired hosts a project still records,
// by host record or by a baseline file under the host's skills directory.
func installedRetiredHosts(root string, st *installState) ([]Host, error) {
	var out []Host
	for _, host := range retiredHosts {
		found := slices.Contains(st.Hosts, host)
		if !found {
			baselines, err := retiredBaselines(root, host)
			if err != nil {
				return nil, err
			}
			found = len(baselines) > 0
		}
		if found {
			out = append(out, host)
		}
	}
	return out, nil
}

// retiredBaselines lists the managed paths whose pure vendor baseline a
// retired host left under .mulix/.installed.
func retiredBaselines(root string, host Host) ([]string, error) {
	base := baselinePath(root, host.skillsDir())
	var out []string
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("scaffold: symlink in %s baseline: %s", host, p)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(baselinePath(root, ""), p)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scaffold: inspecting %s baseline: %w", host, err)
	}
	return out, nil
}

// retireHosts removes what retired hosts left behind. A file equal to its
// stored or recorded baseline is backed up and removed. A locally edited file
// is kept and reported, but loses its baseline and vendor record, so the host
// is not found again. An unresolved conflict loses its record but keeps the
// local file and the conflict material. Nothing for another host is installed.
func (r *updateRun) retireHosts(retiring []Host) error {
	for _, host := range retiring {
		prefix := managedPathIdentity(host.skillsDir()) + "/"
		label := fmt.Sprintf("retired host %s", host)
		for rel := range r.state.Pending {
			if strings.HasPrefix(managedPathIdentity(rel), prefix) {
				delete(r.state.Pending, rel)
				r.result.Retained = append(r.result.Retained, rel+" ("+label+": conflict record cleared; local file and conflict material kept)")
			}
		}
		installed, err := retiredBaselines(r.opts.Root, host)
		if err != nil {
			return err
		}
		for rel := range r.state.Files {
			if strings.HasPrefix(managedPathIdentity(rel), prefix) {
				installed = append(installed, rel)
			}
		}
		for _, rel := range uniquePaths(installed) {
			if err := r.retireFile(rel, label); err != nil {
				return err
			}
		}
		for rel := range r.state.Files {
			if strings.HasPrefix(managedPathIdentity(rel), prefix) {
				delete(r.state.Files, rel)
			}
		}
		r.state.Hosts = slices.DeleteFunc(r.state.Hosts, func(h Host) bool { return h == host })
	}
	return r.saveState(r.state)
}

func (r *updateRun) retireFile(rel, label string) error {
	local, exists, err := readInstalledFile(r.opts.Root, rel)
	if err != nil {
		return err
	}
	base, hasBase, err := readInstalledFile(r.opts.Root, ".mulix/.installed/"+rel)
	if err != nil {
		return err
	}
	full := filepath.Join(r.opts.Root, filepath.FromSlash(rel))
	switch {
	case exists && (hasBase && bytes.Equal(local, base) || r.state.recordedVendor(rel, local)):
		if err := r.preserve(rel); err != nil {
			return err
		}
		if err := r.remove(full); err != nil {
			return fmt.Errorf("scaffold: removing %s: %w", rel, err)
		}
		removeEmptyParents(r.opts.Root, filepath.Dir(full))
		r.result.Removed = append(r.result.Removed, rel+" ("+label+")")
	case exists:
		r.result.Retained = append(r.result.Retained, rel+" ("+label+", locally modified; kept, no longer managed)")
	}
	if !hasBase {
		return nil
	}
	baseFull := baselinePath(r.opts.Root, rel)
	if err := r.remove(baseFull); err != nil {
		return fmt.Errorf("scaffold: removing baseline for %s: %w", rel, err)
	}
	removeEmptyParents(r.opts.Root, filepath.Dir(baseFull))
	return nil
}
