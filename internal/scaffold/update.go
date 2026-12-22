package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/layout"
)

// UpdateResult reports completed per-file operations and preserved problems.
type UpdateResult struct {
	Written    []string
	Updated    []string
	Merged     []string
	Conflicted []string
	Removed    []string
	Skipped    []string
	Accepted   []string
	Migrated   []string
	Blocked    []string
	// Retained lists files a retired host left that update kept because
	// they differ from their baseline; they are no longer managed.
	Retained []string
	Backups  []string
	// Partial lists completed mutations whose later per-file stage failed.
	Partial []string
}

func (r UpdateResult) NeedsAttention() bool {
	return len(r.Conflicted) > 0 || len(r.Blocked) > 0 || len(r.Partial) > 0
}

// UpdateOptions controls resource updates, not updates to the CLI binary.
type UpdateOptions struct {
	Root string
	// Force discards managed local edits only after protective backups succeed.
	Force bool
	// Accept lists manually resolved pending files; paths are project-relative.
	Accept []string
}

type updateRun struct {
	opts      UpdateOptions
	result    UpdateResult
	state     *installState
	backups   *updateBackups
	write     func(string, []byte, fs.FileMode) error
	remove    func(string) error
	saveState func(*installState) error
}

func newUpdateRun(opts UpdateOptions) (*updateRun, error) {
	if opts.Force && len(opts.Accept) > 0 {
		return nil, fmt.Errorf("scaffold: --force and --accept are mutually exclusive")
	}
	seen := map[string]bool{}
	for _, rel := range opts.Accept {
		if !validManagedRel(rel) || seen[managedPathIdentity(rel)] {
			return nil, fmt.Errorf("scaffold: invalid or duplicate --accept path %q", rel)
		}
		seen[managedPathIdentity(rel)] = true
	}
	st, err := loadInstallState(opts.Root)
	if err != nil {
		return nil, err
	}
	for _, rel := range opts.Accept {
		if _, ok := st.Pending[managedMapKey(st.Pending, rel)]; !ok {
			return nil, fmt.Errorf("scaffold: %s has no pending update", rel)
		}
	}
	return &updateRun{
		opts: opts, state: st, backups: &updateBackups{root: opts.Root},
		write: fileutil.WriteFile, remove: os.Remove,
		saveState: func(st *installState) error { return saveInstallState(opts.Root, st) },
	}, nil
}

// Update refreshes only installed hosts and managed resources. Baselines hold
// pure vendor bytes; locally edited or unknown obsolete content is preserved.
// It does not update the constitution, runtime data, presets, or Claude
// settings; of the runtime it only adds missing rules to init's .gitignore.
// Callers must inspect both the partial result and error/NeedsAttention.
func Update(opts UpdateOptions) (result UpdateResult, err error) {
	run, err := newUpdateRun(opts)
	if err != nil {
		return result, err
	}
	defer func() {
		result = run.result
		if run.backups.dir != "" {
			result.Backups = []string{filepath.Join(opts.Root, filepath.FromSlash(run.backups.dir))}
		}
	}()
	retiring, err := installedRetiredHosts(opts.Root, run.state)
	if err != nil {
		return result, err
	}
	hosts, err := updateHosts(opts.Root, run.state)
	if err != nil {
		if len(retiring) > 0 {
			return result, fmt.Errorf("scaffold: %s. It is the only agent host installed here, so nothing was changed: run the setup-mulix skill with codex or claude, then run mulix update again to retire %s/", retiredHostMessage(retiring[0]), retiring[0].skillsDir())
		}
		return result, err
	}
	run.state.Hosts = hosts
	files, err := managedFiles(hosts)
	if err != nil {
		return result, err
	}
	byRel := make(map[string]managedFile, len(files))
	for _, f := range files {
		byRel[f.Rel] = f
	}
	for _, rel := range opts.Accept {
		f, ok := byRel[managedMapKey(byRel, rel)]
		if !ok {
			return result, fmt.Errorf("scaffold: pending %s is not shipped by this binary", rel)
		}
		if err := run.validateAcceptance(rel, f); err != nil {
			run.blockEntry(rel, err)
			return result, err
		}
	}
	accepted := map[string]bool{}
	for _, rel := range opts.Accept {
		if err := run.acceptPending(rel, byRel[managedMapKey(byRel, rel)]); err != nil {
			return result, err
		}
		accepted[rel] = true
	}
	missingPending := map[string]bool{}
	var pendingPaths []string
	for rel := range run.state.Pending {
		if _, shipped := byRel[managedMapKey(byRel, rel)]; !shipped {
			pendingPaths = append(pendingPaths, rel)
		}
	}
	sort.Strings(pendingPaths)
	for _, rel := range pendingPaths {
		missingPending[rel] = true
		if canonical := retiredExporterPath(rel); canonical != "" {
			// Protect both spellings before probing the canonical path. On a
			// case-insensitive filesystem the same file may own the conflict.
			missingPending[canonical] = true
			if err := run.removeObsolete(rel); err != nil {
				return result, err
			}
			continue
		}
		_, hasBase, err := readInstalledFile(opts.Root, ".mulix/.installed/"+rel)
		if err != nil {
			return result, err
		}
		if hasBase || opts.Force {
			if err := run.removeObsolete(rel); err != nil {
				return result, err
			}
		} else {
			run.result.Blocked = append(run.result.Blocked, rel+" (pending no longer shipped, baseline missing; retained)")
		}
	}
	// Probe only the known retired entry points, including installations
	// that predate managed metadata and have no baseline to sweep.
	for _, host := range hosts {
		rel := entryRel(host, retiredExporterSkill)
		if !missingPending[managedMapKey(missingPending, rel)] {
			if err := run.removeObsolete(rel); err != nil {
				return result, err
			}
		}
	}
	handledEntries := map[string]bool{}
	readyEntries := map[Host]bool{}
	for _, host := range hosts {
		target := entryRel(host, entrySkillName)
		incoming, ok := byRel[target]
		if !ok {
			return result, fmt.Errorf("scaffold: canonical entry bundle missing for %s", host)
		}
		handled, ready, err := run.migrateEntry(host, incoming)
		if err != nil {
			return result, err
		}
		readyEntries[host] = ready
		if handled {
			handledEntries[target] = true
			for _, alias := range entryAliases {
				handledEntries[entryRel(host, alias)] = true
			}
		}
	}
	shipped := make(map[string]bool, len(files))
	for _, f := range files {
		shipped[f.Rel] = true
		if accepted[managedMapKey(accepted, f.Rel)] || handledEntries[f.Rel] {
			continue
		}
		if err := run.updateFile(f); err != nil {
			return result, err
		}
	}
	obsolete, err := unshippedFiles(opts.Root, hosts, shipped, run.state)
	if err != nil {
		return result, err
	}
	for _, rel := range obsolete {
		if canonical := retiredExporterPath(rel); canonical != "" &&
			(managedPathIdentity(rel) == managedPathIdentity(canonical) || missingPending[canonical]) {
			continue // already checked by the probe or a pending alias
		}
		if missingPending[managedMapKey(missingPending, rel)] || handledEntries[managedMapKey(handledEntries, rel)] {
			continue
		}
		if err := run.removeObsolete(rel); err != nil {
			return result, err
		}
	}
	if len(retiring) > 0 {
		if err := run.retireHosts(retiring); err != nil {
			return result, err
		}
		if _, ok := bootstrapHost(hosts); !ok {
			removed, err := removeAgentsBootstrap(opts.Root)
			if err != nil {
				return result, err
			}
			if removed {
				run.result.Removed = append(run.result.Removed, agentsBootstrapFile+" (mulix section)")
			}
		}
	}
	if err := run.refreshBootstrap(hosts, handledEntries, readyEntries); err != nil {
		return result, err
	}
	if err := run.saveState(run.state); err != nil {
		return result, err
	}
	if err := run.refreshRuntimeIgnore(); err != nil {
		return result, err
	}
	return result, nil
}

// refreshRuntimeIgnore appends each rule init now writes to the runtime
// .gitignore that the file lacks, such as */state.yaml for installs from
// before archive committed the change's record. It keeps every existing line
// and touches only a file carrying init's header: a missing file, or one
// without the header, belongs to the project.
func (r *updateRun) refreshRuntimeIgnore() error {
	rel := path.Join(layout.RuntimeDir, ".gitignore")
	local, exists, err := readInstalledFile(r.opts.Root, rel)
	if err != nil || !exists {
		return err
	}
	text := string(local)
	if !slices.Contains(strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), runtimeIgnoreHeader) {
		return nil
	}
	rules := strings.Split(strings.TrimSuffix(runtimeGitignore, "\n"), "\n")[1:]
	updated, added := appendMissingLines(text, rules)
	if len(added) == 0 {
		return nil
	}
	full := filepath.Join(r.opts.Root, filepath.FromSlash(rel))
	info, err := os.Lstat(full)
	if err == nil {
		err = r.write(full, []byte(updated), info.Mode().Perm())
	}
	if err != nil {
		return fmt.Errorf("scaffold: adding ignore rules to %s: %w", rel, err)
	}
	r.result.Updated = append(r.result.Updated, rel+" (added "+strings.Join(added, ", ")+")")
	return nil
}

// refreshBootstrap rewrites the shared AGENTS.md section for the preferred
// bootstrap host, but only once its canonical entry is ready, so a blocked
// migration never points the section at a missing entry.
func (r *updateRun) refreshBootstrap(hosts []Host, handledEntries map[string]bool, readyEntries map[Host]bool) error {
	host, ok := bootstrapHost(hosts)
	if !ok {
		return nil
	}
	target := entryRel(host, entrySkillName)
	if !handledEntries[target] {
		ready, err := r.entryReady(target)
		if err != nil {
			return err
		}
		readyEntries[host] = ready
	}
	if !readyEntries[host] {
		r.result.Skipped = append(r.result.Skipped, agentsBootstrapFile+" (entry not ready; bootstrap retained)")
		return nil
	}
	changed, err := mergeAgentsBootstrap(r.opts.Root, host)
	if err != nil {
		return err
	}
	if changed {
		r.result.Updated = append(r.result.Updated, agentsBootstrapFile+" (mulix section)")
	} else {
		r.result.Skipped = append(r.result.Skipped, agentsBootstrapFile+" (mulix section, already current)")
	}
	return nil
}

// updateHosts is symmetric: there is no implicit Claude fallback. Historical
// installations without metadata/baselines can identify only exact old entries.
func updateHosts(root string, st *installState) ([]Host, error) {
	hosts, err := installedHosts(root, st)
	if err != nil {
		return nil, err
	}
	seen := map[Host]bool{}
	for _, host := range hosts {
		seen[host] = true
	}
	for _, host := range allHosts {
		if seen[host] {
			continue
		}
		for _, name := range append([]string{entrySkillName}, entryAliases...) {
			_, exists, err := readInstalledFile(root, entryRel(host, name))
			if err != nil {
				return nil, err
			}
			if exists {
				seen[host] = true
				break
			}
		}
	}
	hosts = nil
	for _, host := range allHosts {
		if seen[host] {
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("scaffold: no installed agent host found; run the setup-mulix skill and select claude or codex")
	}
	return hosts, nil
}

// unshippedFiles derives obsolete paths from actual ownership, a stored baseline
// or a vendor record, not from arbitrary files in a skill directory. A fresh
// clone has only the records.
func unshippedFiles(root string, hosts []Host, shipped map[string]bool, st *installState) ([]string, error) {
	out, err := unshippedBaselineFiles(root, hosts, shipped)
	if err != nil {
		return nil, err
	}
	for rel := range st.Files {
		if !shipped[managedMapKey(shipped, rel)] && mulixOwned(rel, hosts) {
			out = append(out, rel)
		}
	}
	return uniquePaths(out), nil
}

// uniquePaths sorts paths and drops repeated spellings of one managed path.
func uniquePaths(paths []string) []string {
	sort.Strings(paths)
	seen := map[string]bool{}
	return slices.DeleteFunc(paths, func(rel string) bool {
		identity := managedPathIdentity(rel)
		repeated := seen[identity]
		seen[identity] = true
		return repeated
	})
}

// unshippedBaselineFiles lists the stored baselines of files this binary no
// longer ships. Errors are not missing baselines.
func unshippedBaselineFiles(root string, hosts []Host, shipped map[string]bool) ([]string, error) {
	baseProbe, err := projectFilePath(root, ".mulix/.installed/.probe")
	if err != nil {
		return nil, err
	}
	base := filepath.Dir(baseProbe)
	var out []string
	err = filepath.WalkDir(base, func(full string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(base, full)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relative)
		if !validManagedRel(rel) || shipped[managedMapKey(shipped, rel)] {
			return nil
		}
		if !mulixOwned(rel, hosts) {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("scaffold: baseline %s is not a regular file", rel)
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scaffold: reading obsolete baselines: %w", err)
	}
	return out, nil
}

func mulixOwnedDirs(hosts []Host) []string {
	dirs := []string{SuperpowersDir, MattPocockDir, ".mulix/templates"}
	for _, host := range hosts {
		dirs = append(dirs, host.skillsDir())
	}
	return dirs
}

// mulixOwned reports whether rel lies in a directory mulix manages for hosts.
func mulixOwned(rel string, hosts []Host) bool {
	return slices.ContainsFunc(mulixOwnedDirs(hosts), func(dir string) bool {
		return strings.HasPrefix(managedPathIdentity(rel), managedPathIdentity(dir)+"/")
	})
}

// removeObsolete retires a file mulix no longer ships. Without force it deletes
// only an unmodified local file; once none is left, it clears the records.
func (r *updateRun) removeObsolete(rel string) (err error) {
	var completed []string
	stage := "obsolete local"
	defer func() { r.recordPartial(rel, completed, stage, err) }()
	if !validManagedRel(rel) {
		return fmt.Errorf("scaffold: cannot remove unmanaged path %q", rel)
	}
	retired := retiredExporterPath(rel) != ""
	pending, hasPending := r.state.Pending[managedMapKey(r.state.Pending, rel)]
	if hasPending && (retired || !r.opts.Force || pending.Stage != "conflict" || len(pending.Sources) > 0) {
		r.result.Blocked = append(r.result.Blocked, rel+" (obsolete with pending update; retained)")
		return nil
	}
	local, exists, err := readInstalledFile(r.opts.Root, rel)
	if err != nil {
		return err
	}
	_, hasBase, err := readInstalledFile(r.opts.Root, ".mulix/.installed/"+rel)
	if err != nil {
		return err
	}
	base, trusted, err := r.vendorBase(rel, local, exists, nil)
	if err != nil {
		return err
	}
	old, recorded := r.state.Files[managedMapKey(r.state.Files, rel)]
	modified := exists && !(trusted && bytes.Equal(local, base))
	// A record without its content still proves that other bytes are an edit.
	unverified := !trusted && !recorded
	switch {
	case retired && !exists && !hasBase && !recorded:
		return nil // an ordinary new installation has neither file
	case retired && modified && unverified:
		r.result.Blocked = append(r.result.Blocked, rel+" (retired exporter, unverified vendor bytes; retained even with --force)")
		return nil
	case retired && modified:
		r.result.Blocked = append(r.result.Blocked, rel+" (retired exporter, locally modified; retained even with --force)")
		return nil
	// A previous force may have removed L/B before a metadata save failed.
	// Only a forced ordinary pending retirement may finish in that case.
	case !retired && !hasBase && !recorded && !(r.opts.Force && hasPending):
		return fmt.Errorf("scaffold: obsolete baseline missing for %s", rel)
	case !modified || r.opts.Force:
	case retiredReleasedSuperpowersPath(rel):
		return r.releaseRetiredFile(rel)
	case unverified:
		r.result.Blocked = append(r.result.Blocked, rel+" (obsolete, no trusted baseline; retained)")
		return nil
	default:
		r.result.Blocked = append(r.result.Blocked, rel+" (obsolete, locally modified; retained)")
		return nil
	}
	if err := r.preserve(rel); err != nil {
		return err
	}
	full := filepath.Join(r.opts.Root, filepath.FromSlash(rel))
	baseFull := baselinePath(r.opts.Root, rel)
	if exists {
		if err := r.remove(full); err != nil {
			return fmt.Errorf("scaffold: removing %s: %w", rel, err)
		}
		completed = append(completed, "local removed")
	}
	stage = "obsolete baseline"
	if hasBase {
		if err := r.remove(baseFull); err != nil {
			return fmt.Errorf("scaffold: removing baseline for %s: %w", rel, err)
		}
		completed = append(completed, "vendor baseline removed")
	}
	stage = "obsolete metadata"
	delete(r.state.Files, managedMapKey(r.state.Files, rel))
	if hasPending {
		delete(r.state.Pending, managedMapKey(r.state.Pending, rel))
	}
	if err := r.saveState(r.state); err != nil {
		if hasPending {
			r.state.Pending[managedMapKey(r.state.Pending, rel)] = pending
		}
		if recorded {
			r.state.Files[managedMapKey(r.state.Files, rel)] = old
		}
		return fmt.Errorf("scaffold: saving obsolete removal for %s: %w", rel, err)
	}
	removed := rel
	if !exists && hasPending {
		removed += " (pending retirement completed; files already absent)"
	} else if !exists {
		removed += " (file already absent; records cleared)"
	}
	r.result.Removed = append(r.result.Removed, removed)
	if !retired {
		removeEmptyParents(r.opts.Root, filepath.Dir(full))
		removeEmptyParents(r.opts.Root, filepath.Dir(baseFull))
	}
	return nil
}

// releaseRetiredFile keeps an edited file of a retired superpowers asset as the
// user's own: like a retired host's file, it loses its baseline and vendor
// record and is reported, and update still succeeds. A pending record never
// reaches here: removeObsolete blocks it first.
func (r *updateRun) releaseRetiredFile(rel string) error {
	baseFull := baselinePath(r.opts.Root, rel)
	err := r.remove(baseFull)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		removeEmptyParents(r.opts.Root, filepath.Dir(baseFull))
		delete(r.state.Files, managedMapKey(r.state.Files, rel))
		err = r.saveState(r.state)
	}
	if err != nil {
		return fmt.Errorf("scaffold: releasing retired %s: %w", rel, err)
	}
	r.result.Retained = append(r.result.Retained, rel+" (retired skill, locally modified; kept, no longer managed)")
	return nil
}

func (r *updateRun) recordPartial(rel string, completed []string, stage string, err error) {
	if err != nil && len(completed) > 0 {
		r.result.Partial = append(r.result.Partial, fmt.Sprintf("%s (%s; failed: %s)", rel, strings.Join(completed, "; "), stage))
	}
}

func (r *updateRun) preserve(rel string) error {
	err := r.backups.preserve(rel)
	if r.backups.dir != "" {
		r.result.Backups = []string{filepath.Join(r.opts.Root, filepath.FromSlash(r.backups.dir))}
	}
	return err
}

// removeEmptyParents is best-effort empty-directory cleanup, never recursive.
func removeEmptyParents(root, dir string) {
	for dir = filepath.Clean(dir); dir != filepath.Clean(root); dir = filepath.Dir(dir) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			return
		}
		if os.Remove(dir) != nil {
			return
		}
	}
}

// baselinePath mirrors a project-relative path to its pure vendor ancestor.
func baselinePath(root, rel string) string {
	return filepath.Join(root, ".mulix", ".installed", filepath.FromSlash(rel))
}

func writeFile(full string, data []byte) error { return writeFileMode(full, data, 0o644) }
func writeFileMode(full string, data []byte, mode fs.FileMode) error {
	return fileutil.WriteFile(full, data, mode)
}

// Preserve the trailing-newline state through merge3's line representation.
func splitLines(data []byte) []string { return strings.Split(string(data), "\n") }
