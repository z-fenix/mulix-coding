package scaffold

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/assets"
	"github.com/z-fenix/mulix-coding/internal/layout"
)

// InitOptions controls what mulix init writes into a target project.
type InitOptions struct {
	// Root is the target project directory (must already exist).
	Root string
	// Force overwrites files mulix owns even if they already exist and
	// differ from what mulix would write. Without Force, existing files
	// are left alone and reported as skipped.
	Force bool
	// Hosts selects the agent hosts to install skills for (claude, codex,
	// dsh). The zero value keeps the historical default, Claude Code alone.
	// The PreToolUse hook is installed for Claude Code only; the AGENTS.md
	// bootstrap section is written for Codex and DeepSeek Harness. The
	// host-independent scaffolding (.mulix/) is written either way.
	Hosts []Host
}

// InitResult reports what Init actually did, so the CLI can print a
// summary instead of staying silent.
type InitResult struct {
	Written []string
	Skipped []string
	Backups []string
}

// runtimeGitignore keeps the parts of .mulix/.runtime/ that must never be
// committed out of git: visual-companion sessions (they hold a session
// key) and the shared scratch directory. State, design docs, and
// execution workspaces stay trackable — they're the change's record.
const runtimeGitignore = "# Written by mulix init.\n*/" + layout.BrainstormDir + "/\n/" + layout.Shared + "/\n"

// Init materializes .mulix/ (templates, shared constitution, the runtime
// directory), the phase skills plus every embedded superpowers skill into
// each selected host's project skills directory (.claude/skills/ for
// Claude Code, .agents/skills/ for Codex, .dsh/skills/ for DeepSeek
// Harness), the PreToolUse hook entry in .claude/settings.json for Claude
// Code, and a bootstrap section in AGENTS.md for Codex and DeepSeek Harness. It does not create docs/changes/ or
// docs/specs/ — those come from `mulix new`, once there's an actual
// change to hold. It is idempotent: re-running without --force only
// fills in what's missing.
func Init(opts InitOptions) (res InitResult, err error) {
	hosts, err := normalizeHosts(opts.Hosts)
	if err != nil {
		return res, err
	}
	st, err := loadInstallState(opts.Root)
	if err != nil {
		return res, err
	}
	if len(st.Pending) > 0 {
		return res, fmt.Errorf("scaffold: unresolved updates exist; use mulix update --accept or --force before reinitializing")
	}
	existingHosts, err := installedHosts(opts.Root, st)
	if err != nil {
		return res, err
	}
	backups := &updateBackups{root: opts.Root}
	defer func() {
		if backups.dir != "" {
			res.Backups = []string{filepath.Join(opts.Root, filepath.FromSlash(backups.dir))}
		}
	}()

	if err := writeIfAbsentOrForced(&res, opts, st, backups, ".mulix/memory/constitution.md", 0o644, func() ([]byte, error) {
		return fs.ReadFile(assets.Templates, "templates/constitution-template.md")
	}); err != nil {
		return res, err
	}

	files, err := managedFiles(hosts)
	if err != nil {
		return res, fmt.Errorf("scaffold: reading bundled content: %w", err)
	}
	for _, f := range files {
		if err := writeIfAbsentOrForced(&res, opts, st, backups, f.Rel, f.Mode(), func() ([]byte, error) { return f.Data, nil }); err != nil {
			return res, err
		}
	}

	if err := writeIfAbsentOrForced(&res, opts, st, backups, path.Join(layout.RuntimeDir, ".gitignore"), 0o644, func() ([]byte, error) {
		return []byte(runtimeGitignore), nil
	}); err != nil {
		return res, err
	}

	if changed, err := ensureContextIgnore(opts.Root); err != nil {
		return res, err
	} else if changed {
		res.Written = append(res.Written, ".mulix/.gitignore")
	}

	for _, h := range hosts {
		if err := installHooks(h, &res, opts); err != nil {
			return res, err
		}
	}

	if _, selected := bootstrapHost(hosts); selected {
		h, _ := bootstrapHost(append(existingHosts, hosts...))
		changed, err := mergeAgentsBootstrap(opts.Root, h)
		if err != nil {
			return res, err
		}
		label := agentsBootstrapFile + " (mulix section)"
		if changed {
			res.Written = append(res.Written, label)
		} else {
			res.Skipped = append(res.Skipped, label+" (already current)")
		}
	}

	seen := map[Host]bool{}
	for _, host := range append(existingHosts, hosts...) {
		seen[host] = true
	}
	st.Hosts = nil
	for _, host := range allHosts {
		if seen[host] {
			st.Hosts = append(st.Hosts, host)
		}
	}
	if err := saveInstallState(opts.Root, st); err != nil {
		return res, err
	}
	return res, nil
}

// PreflightNativeSetup checks every host that will retain the project-wide layout.
func PreflightNativeSetup(root string, hosts []Host, force bool) error {
	st, err := loadInstallState(root)
	if err != nil {
		return err
	}
	installed, err := installedHosts(root, st)
	if err != nil {
		return err
	}
	var checked []Host
	for _, host := range allHosts {
		if slices.Contains(hosts, host) {
			if !force {
				checked = append(checked, host)
			}
		} else if slices.Contains(installed, host) {
			checked = append(checked, host)
		}
	}
	if len(checked) == 0 {
		return nil
	}
	files, err := managedFiles(checked)
	if err != nil {
		return err
	}
	sensitive := map[string]bool{
		"executing-plans/SKILL.md":                           true,
		"executing-plans/scripts/task-done":                  true,
		"executing-plans/scripts/task-start":                 true,
		"subagent-driven-development/SKILL.md":               true,
		"subagent-driven-development/implementer-prompt.md":  true,
		"subagent-driven-development/progress-format.md":     true,
		"subagent-driven-development/references/resuming.md": true,
		"subagent-driven-development/scripts/progress-init":  true,
		"subagent-driven-development/scripts/review-package": true,
		"subagent-driven-development/scripts/sdd-workspace":  true,
		"subagent-driven-development/scripts/task-brief":     true,
	}
	for _, f := range files {
		for _, h := range checked {
			prefix := h.skillsDir() + "/"
			if !strings.HasPrefix(f.Rel, prefix) {
				continue
			}
			rel := strings.TrimPrefix(f.Rel, prefix)
			phase := strings.HasPrefix(rel, "mulix-") && strings.HasSuffix(rel, "/SKILL.md")
			if !phase && !sensitive[rel] {
				continue
			}
			local, exists, err := readInstalledFile(root, f.Rel)
			if err != nil {
				return err
			}
			if !exists && slices.Contains(hosts, h) {
				continue
			}
			if !exists || !bytes.Equal(local, f.Data) {
				return fmt.Errorf("scaffold: %s is not the current managed workflow; reconcile with mulix update, then rerun setup", f.Rel)
			}
		}
	}
	return nil
}

// writeIfAbsentOrForced registers only bytes proven to equal bundled content.
// A skipped custom file keeps its old record; it is never newly claimed.
func writeIfAbsentOrForced(res *InitResult, opts InitOptions, st *installState, backups *updateBackups, relPath string, mode fs.FileMode, content func() ([]byte, error)) error {
	data, err := content()
	if err != nil {
		return fmt.Errorf("scaffold: reading bundled content for %s: %w", relPath, err)
	}
	local, exists, err := readInstalledFile(opts.Root, relPath)
	if err != nil {
		return err
	}
	managed := validManagedRel(relPath)
	if exists && !opts.Force && (!managed || !bytes.Equal(local, data)) {
		res.Skipped = append(res.Skipped, relPath)
		return nil
	}
	base, hasBase, err := readInstalledFile(opts.Root, ".mulix/.installed/"+relPath)
	if err != nil {
		return err
	}
	if (exists && !bytes.Equal(local, data)) || (hasBase && !bytes.Equal(base, data)) {
		if err := backups.preserve(relPath); err != nil {
			return err
		}
	}
	full, err := projectFilePath(opts.Root, relPath)
	if err != nil {
		return err
	}
	if !exists || opts.Force {
		if err := writeFileMode(full, data, mode); err != nil {
			return fmt.Errorf("scaffold: writing %s: %w", relPath, err)
		}
	}
	if !hasBase || !bytes.Equal(base, data) {
		if err := writeFile(baselinePath(opts.Root, relPath), data); err != nil {
			return fmt.Errorf("scaffold: writing baseline for %s: %w", relPath, err)
		}
	}
	if managed {
		record := vendorRecord{SHA256: contentDigest(data)}
		if st.Files[managedMapKey(st.Files, relPath)] != record {
			st.Files[managedMapKey(st.Files, relPath)] = record
			if err := saveInstallState(opts.Root, st); err != nil {
				return err
			}
		}
	}
	if exists && !opts.Force {
		res.Skipped = append(res.Skipped, relPath)
	} else {
		res.Written = append(res.Written, relPath)
	}
	return nil
}

// claudeSettings is the minimal shape of .claude/settings.json mulix
// reads/writes. Unknown top-level keys are preserved via Extra so init
// merges into a user's existing settings rather than clobbering them.
type claudeSettings struct {
	Hooks map[string][]hookMatcherGroup `json:"hooks,omitempty"`
	Extra map[string]json.RawMessage    `json:"-"`
}

type hookMatcherGroup struct {
	Matcher string                     `json:"matcher,omitempty"`
	Hooks   []hookEntry                `json:"hooks"`
	Extra   map[string]json.RawMessage `json:"-"`
}

type hookEntry struct {
	Type    string                     `json:"type"`
	Command string                     `json:"command,omitempty"`
	Timeout float64                    `json:"timeout,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}

// mulixHookCommand is the PreToolUse command for every host. Codex's hook
// approval hashes the command string, so it must stay stable.
const mulixHookCommand = "mulix hook"

// hookSpec is one mulix hook a host's hook file must contain.
type hookSpec struct{ event, matcher, command string }

// installHooks merges the host's mulix hooks into its hook file. DSH has no
// hook mechanism, so it gets none.
func installHooks(h Host, res *InitResult, opts InitOptions) error {
	switch h {
	case HostClaude:
		return installClaudeHooks(res, opts)
	case HostCodex:
		return installCodexHooks(res, opts)
	}
	return nil
}

// installClaudeHooks merges mulix's PreToolUse and SessionStart hooks into
// .claude/settings.json without disturbing hooks or settings the user
// already has, matching comet's settings.local.json merge behavior rather
// than overwriting the whole file.
func installClaudeHooks(res *InitResult, opts InitOptions) error {
	return mergeHookFile(res, opts, ".claude/settings.json", []hookSpec{
		{"PreToolUse", "Write|Edit", mulixHookCommand},
		{"SessionStart", "", "mulix hook session-start"},
	})
}

// installCodexHooks merges mulix's apply_patch PreToolUse hook into the
// project's .codex/hooks.json. Codex runs it only once the user trusts the
// project and approves the hook in /hooks; mulix never does either.
func installCodexHooks(res *InitResult, opts InitOptions) error {
	return mergeHookFile(res, opts, ".codex/hooks.json", []hookSpec{
		{"PreToolUse", "apply_patch", mulixHookCommand},
	})
}

// mergeHookFile adds specs to the "hooks" object of the JSON file at rel,
// keeping every other key, hook and unknown field as it was.
func mergeHookFile(res *InitResult, opts InitOptions, rel string, specs []hookSpec) error {
	path := filepath.Join(opts.Root, filepath.FromSlash(rel))

	raw := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("scaffold: parsing existing %s: %w", path, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("scaffold: reading %s: %w", path, err)
	}

	var hooks map[string][]hookMatcherGroup
	if existing, ok := raw["hooks"]; ok {
		if err := json.Unmarshal(existing, &hooks); err != nil {
			return fmt.Errorf("scaffold: parsing existing hooks in %s: %w", path, err)
		}
	}
	if hooks == nil {
		hooks = map[string][]hookMatcherGroup{}
	}

	changed := false
	for _, spec := range specs {
		if mergeHookEntry(hooks, spec.event, spec.matcher, spec.command, opts.Force) {
			changed = true
		}
		if ensureMulixHookTimeout(hooks, spec.event, spec.command) {
			changed = true
		}
	}

	if len(hooks) > 0 {
		encoded, err := json.MarshalIndent(hooks, "", "  ")
		if err != nil {
			return fmt.Errorf("scaffold: encoding hooks: %w", err)
		}
		raw["hooks"] = encoded
	}

	if !changed {
		res.Skipped = append(res.Skipped, rel+" (hooks already present)")
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("scaffold: creating %s: %w", filepath.Dir(rel), err)
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return fmt.Errorf("scaffold: encoding %s: %w", path, err)
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeFileMode(path, out, mode); err != nil {
		return fmt.Errorf("scaffold: writing %s: %w", path, err)
	}
	res.Written = append(res.Written, rel)
	return nil
}

// mergeHookEntry adds command under event/matcher if it isn't already
// present, returning whether it made a change. force also replaces a
// matcher group's hooks if only the command text differs (e.g. mulix's
// binary path changed), so re-running init after an upgrade stays in sync.
func mergeHookEntry(hooks map[string][]hookMatcherGroup, event, matcher, command string, force bool) bool {
	groups := hooks[event]
	for i, g := range groups {
		if g.Matcher != matcher {
			continue
		}
		for _, h := range g.Hooks {
			if h.Command == command {
				return false // already present, nothing to do
			}
		}
		groups[i].Hooks = append(groups[i].Hooks, hookEntry{Type: "command", Command: command})
		hooks[event] = groups
		return true
	}
	hooks[event] = append(groups, hookMatcherGroup{
		Matcher: matcher,
		Hooks:   []hookEntry{{Type: "command", Command: command}},
	})
	return true
}
