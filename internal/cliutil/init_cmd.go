package cliutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/z-fenix/mulix-coding/internal/domain"
	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/scaffold"
	"github.com/z-fenix/mulix-coding/internal/tracker"
)

const setupBegin = "<!-- mulix setup:begin -->"
const setupEnd = "<!-- mulix setup:end -->"

func domainSetupSection(glossary string) string {
	return "# Domain docs\n\nRead the [glossary](" + glossary + ") and relevant [ADRs](../adr/) before using domain terms; proceed if absent. Do not move or replace existing domain documents."
}

func setupSections(root string, t tracker.Target) map[string]string {
	issue := "Issues and specs are local Markdown in this project. Do not assume a remote tracker."
	triageKind := "Local Markdown status"
	if t.Kind != "markdown" {
		state := "verified project ID " + t.ProjectID
		if t.ProjectID == "" {
			state = "pending verification; do not write remotely until verified and explicitly authorized"
		}
		issue = fmt.Sprintf("Issue tracker: %s at `%s`, project `%s` (%s). Pin this host and project in every command. Reading a project does not authorize remote writes.", t.Kind, t.Host, t.Project, state)
		triageKind = "Remote label"
	}
	triage := "| Role | " + triageKind + " | Meaning |\n|---|---|---|\n" +
		"| `needs-triage` | `needs-triage` | Needs maintainer evaluation |\n" +
		"| `needs-info` | `needs-info` | Waiting for more information |\n" +
		"| `ready-for-agent` | `ready-for-agent` | Specified and ready for an agent |\n" +
		"| `ready-for-human` | `ready-for-human` | Requires human implementation |\n" +
		"| `wontfix` | `wontfix` | Will not be actioned |\n\n" +
		"These are default role mappings; confirm project-specific conventions. Do not create remote labels without authorization."
	glossary := "../../GLOSSARY.md"
	if info, err := os.Stat(filepath.Join(root, "docs", "GLOSSARY.md")); err == nil && info.Mode().IsRegular() {
		glossary = "../GLOSSARY.md"
	}
	domain := domainSetupSection(glossary)
	return map[string]string{
		"docs/agents/issue-tracker.md": "# Issue tracker\n\n" + issue,
		"docs/agents/triage-labels.md": "# Triage labels\n\n" + triage,
		"docs/agents/domain.md":        domain,
		"CLAUDE.md":                    "## Mulix project guidance\n\nRead `docs/agents/issue-tracker.md`, `docs/agents/triage-labels.md`, and `docs/agents/domain.md` before using their respective conventions.",
		"AGENTS.md":                    "## Mulix project guidance\n\nRead `docs/agents/issue-tracker.md`, `docs/agents/triage-labels.md`, and `docs/agents/domain.md` before using their respective conventions.",
	}
}

// safeSetupPath rejects symlinks and non-directory ancestors beneath the selected root.
func safeSetupPath(root, rel string) (string, error) {
	current := root
	parts := strings.Split(filepath.FromSlash(rel), string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || (i < len(parts)-1 && !info.IsDir()) || (i == len(parts)-1 && !info.Mode().IsRegular()) {
			return "", fmt.Errorf("setup path %s is not a safe regular file path; resolve it manually", current)
		}
	}
	return current, nil
}

// prepareSetupDocs plans merges before installation, without changing user content.
func prepareSetupDocs(root string, target tracker.Target, previous tracker.Target, hasPrevious bool, hosts []scaffold.Host) (map[string][]byte, error) {
	sections := setupSections(root, target)
	old := setupSections(root, previous)
	wanted := map[string]bool{"docs/agents/issue-tracker.md": true, "docs/agents/triage-labels.md": true, "docs/agents/domain.md": true}
	for _, h := range hosts {
		if h == scaffold.HostClaude {
			wanted["CLAUDE.md"] = true
		}
		if h == scaffold.HostCodex {
			wanted["AGENTS.md"] = true
		}
	}
	result := map[string][]byte{}
	for rel := range wanted {
		full, err := safeSetupPath(root, rel)
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(full)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		text := string(b)
		begin, end := strings.Index(text, setupBegin), strings.Index(text, setupEnd)
		section := setupBegin + "\n" + sections[rel] + "\n" + setupEnd
		switch {
		case begin < 0 && end < 0:
			if strings.HasPrefix(rel, "docs/agents/") && strings.TrimSpace(text) != "" {
				return nil, fmt.Errorf("%s already has project guidance; reconcile it manually before setup", rel)
			}
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			if text != "" {
				text += "\n"
			}
			text += section + "\n"
		case begin < 0 || end < begin || strings.Count(text, setupBegin) != 1 || strings.Count(text, setupEnd) != 1:
			return nil, fmt.Errorf("%s has invalid mulix setup markers; repair them manually", rel)
		default:
			current := text[begin : end+len(setupEnd)]
			normalized := strings.ReplaceAll(current, "\r\n", "\n")
			previousSection := setupBegin + "\n" + old[rel] + "\n" + setupEnd
			knownDomain := hasPrevious && rel == "docs/agents/domain.md" &&
				(normalized == setupBegin+"\n"+domainSetupSection("../../GLOSSARY.md")+"\n"+setupEnd ||
					normalized == setupBegin+"\n"+domainSetupSection("../GLOSSARY.md")+"\n"+setupEnd)
			if normalized != section && (!hasPrevious || (normalized != previousSection && !knownDomain)) {
				return nil, fmt.Errorf("%s has edited mulix setup guidance; reconcile it manually", rel)
			}
			if normalized != section {
				if strings.Contains(current, "\r\n") {
					section = strings.ReplaceAll(section, "\n", "\r\n")
				}
				text = text[:begin] + section + text[end+len(setupEnd):]
			}
		}
		result[rel] = []byte(text)
	}
	return result, nil
}

func newInitCmd() *cobra.Command {
	var force, allowPending, createLabel bool
	var dir, kind, hostname, project, autonomy string
	var hosts []string
	cmd := &cobra.Command{Use: "_setup", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		parsed, err := scaffold.ParseHosts(hosts)
		if err != nil {
			return err
		}
		if len(parsed) == 0 {
			return fmt.Errorf("select at least one --host (claude or codex)")
		}
		if err := refuseOpenOnV2(cmd.Context(), dir); err != nil {
			return err
		}
		if err := scaffold.PreflightNativeSetup(dir, parsed, force); err != nil {
			return err
		}
		target := tracker.Target{Kind: kind, Host: hostname, Project: project}
		if err := target.Validate(); err != nil {
			return err
		}
		if _, err := safeSetupPath(dir, ".mulix/tracker.json"); err != nil {
			return err
		}
		existingConfig, exists, err := tracker.LoadProjectConfig(dir)
		if err != nil {
			return err
		}
		existing := existingConfig.Target
		sameTarget := exists && target.Kind == existing.Kind && strings.EqualFold(target.Host, existing.Host) && strings.EqualFold(target.Project, existing.Project)
		if sameTarget {
			target.ProjectID = existing.ProjectID
		}
		autonomous, err := setupAutonomy(autonomy, target.Kind, sameTarget, existingConfig.Autonomous)
		if err != nil {
			return err
		}
		if createLabel && target.Kind == "markdown" {
			return fmt.Errorf("--create-label applies only to GitHub or GitLab trackers")
		}
		checked, err := (tracker.Client{}).Probe(cmd.Context(), target)
		probeFailed := err != nil
		if err != nil {
			if !allowPending || !errors.Is(err, tracker.ErrUnreachable) {
				return err
			}
		} else {
			target = checked
		}
		docs, err := prepareSetupDocs(dir, target, existing, exists, parsed)
		if err != nil {
			return err
		}
		res, err := scaffold.Init(scaffold.InitOptions{Root: dir, Force: force, Hosts: parsed})
		for _, w := range res.Written {
			fmt.Printf("  wrote   %s\n", w)
		}
		for _, s := range res.Skipped {
			fmt.Printf("  skipped %s\n", s)
		}
		for _, b := range res.Backups {
			fmt.Printf("  - backup: %s\n", b)
		}
		if err != nil {
			return err
		}
		// Re-read host files after scaffold has merged its own bootstrap.
		docs, err = prepareSetupDocs(dir, target, existing, exists, parsed)
		if err != nil {
			return err
		}
		for rel, data := range docs {
			p, err := safeSetupPath(dir, rel)
			if err != nil {
				return err
			}
			mode := os.FileMode(0644)
			if info, err := os.Stat(p); err == nil {
				mode = info.Mode().Perm()
				old, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				if string(old) == string(data) {
					continue
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			if err := fileutil.WriteFile(p, data, mode); err != nil {
				return err
			}
		}
		// Register the glossary and ADR locations the domain guidance links
		// to; a change may update them during specify.
		registered, err := domain.Discover(dir)
		if err != nil {
			return err
		}
		if _, err := safeSetupPath(dir, domain.ConfigPath); err != nil {
			return err
		}
		if err := domain.Save(dir, registered, fileutil.WriteFile); err != nil {
			return err
		}
		if err := tracker.SaveProjectConfig(dir, tracker.ProjectConfig{Target: target, Autonomous: &autonomous}); err != nil {
			return err
		}
		fmt.Println("mulix setup complete. Run `mulix new \"<title>\"` to start a change.")
		fmt.Printf("Hooks and sessions run the `mulix` on PATH; it must support CLI contract %d, as this one (version %s) does. An older mulix refuses the project if it checks contracts, and otherwise fails open, so keep a current mulix first on PATH in your shell profile.\n", scaffold.CLIContract, Version)
		for _, h := range parsed {
			if h == scaffold.HostClaude {
				fmt.Println("Claude Code: project skills and hooks installed.")
			}
			if h == scaffold.HostCodex {
				fmt.Println("Codex: project skills installed in .agents/skills and an apply_patch hook in .codex/hooks.json.")
				fmt.Println("Codex: the hook runs only after you trust this project and approve it in /hooks; until then follow phase discipline. Bash is never checked.")
			}
		}
		if autonomous {
			fmt.Println("Autonomy: on. New changes publish, synchronize and close their Issues and commit locally without asking; pushing, opening a request and merging still need you. Rerun setup with --autonomy off to turn it off.")
		} else if target.Kind != "markdown" {
			fmt.Println("Autonomy: off. Each Issue write and the local commits of new changes need your authorization.")
		}
		if probeFailed {
			fmt.Println("Tracker live recheck failed; any previously verified project ID was retained. No remote writes are authorized.")
		}
		if target.Kind != "markdown" && target.ProjectID == "" {
			fmt.Println("Tracker configuration is pending verification; no remote writes are authorized.")
		}
		if target.Kind != "markdown" && !probeFailed {
			return setupLabels(cmd.Context(), target, createLabel)
		}
		return nil
	}}
	cmd.Flags().BoolVar(&force, "force", false, "back up and replace managed files")
	cmd.Flags().BoolVar(&allowPending, "allow-pending", false, "save an unreachable tracker as pending")
	cmd.Flags().BoolVar(&createLabel, "create-label", false, "create the ready-for-agent and needs-triage labels the project lacks (requires the user's authorization)")
	cmd.Flags().StringVar(&dir, "dir", ".", "target project directory")
	cmd.Flags().StringSliceVar(&hosts, "host", nil, "selected agent hosts: claude,codex")
	cmd.Flags().StringVar(&kind, "tracker", "", "tracker: markdown, github, gitlab")
	cmd.Flags().StringVar(&hostname, "hostname", "", "explicit remote hostname")
	cmd.Flags().StringVar(&project, "project", "", "explicit remote project path")
	cmd.Flags().StringVar(&autonomy, "autonomy", "", "on or off: whether new changes publish and close Issues and commit locally without asking (default: on for GitHub or GitLab, kept on rerun)")
	return cmd
}

// setupLabels checks the labels mulix writes (ADR 0009): ready-for-agent on
// spec and task Issues, needs-triage on the archive's follow-up Issue.
// Creating one is a remote write: only --create-label, which the
// setup skill passes after the user authorizes it, does that.
func setupLabels(ctx context.Context, target tracker.Target, create bool) error {
	c := tracker.Client{}
	for _, l := range []struct{ name, color, description, use string }{
		{tracker.ReadyLabel, "0e8a16", "Specified and ready for an agent", "publishing spec and task Issues"},
		{tracker.TriageLabel, "d93f0b", "Needs a human to triage", "archiving a change whose review deferred findings"},
	} {
		found, err := c.HasLabel(ctx, target, l.name)
		switch {
		case err != nil:
			fmt.Printf("Could not check the project for the %q label: %v. %s needs it.\n", l.name, err, capitalize(l.use))
		case found:
			fmt.Printf("Label %q: present.\n", l.name)
		case create:
			if err := c.CreateLabel(ctx, target, l.name, l.color, l.description); err != nil {
				return fmt.Errorf("setup is saved, but creating the %q label failed: %w", l.name, err)
			}
			fmt.Printf("Label %q: created.\n", l.name)
		default:
			fmt.Printf("Label %q: missing; %s needs it. With the user's authorization, rerun setup with --create-label.\n", l.name, l.use)
		}
	}
	return nil
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// setupAutonomy settles the project's autonomy setting (ADR 0005). An
// explicit --autonomy wins; a rerun for the same target keeps a recorded
// choice; otherwise GitHub and GitLab default to on and Markdown stays off.
func setupAutonomy(flag, kind string, sameTarget bool, recorded *bool) (bool, error) {
	switch flag {
	case "on":
		if kind == "markdown" {
			return false, fmt.Errorf("--autonomy on applies only to GitHub or GitLab trackers")
		}
		return true, nil
	case "off":
		return false, nil
	case "":
		if kind == "markdown" {
			return false, nil
		}
		if sameTarget && recorded != nil {
			return *recorded, nil
		}
		return true, nil
	}
	return false, fmt.Errorf("--autonomy must be on or off, not %q", flag)
}
