package scaffold

import (
	"fmt"
	"slices"
	"strings"
)

// Host is an agent host mulix can install project skills for. The bundled
// content itself is host-agnostic (SKILL.md directories); a host decides
// which project directory that content is copied into and which host
// specific integrations apply (the PreToolUse hook, an instruction-file
// bootstrap section).
type Host string

const (
	// HostClaude is Claude Code. Skills go to .claude/skills/, and init
	// merges the PreToolUse hook into .claude/settings.json.
	HostClaude Host = "claude"
	// HostDSH is DeepSeek Harness, a retired host (ADR 0004). Releases
	// before Codex support installed it into .dsh/skills/ with a bootstrap
	// section in AGENTS.md; setup now refuses it and update retires it.
	HostDSH Host = "dsh"
	// HostCodex is OpenAI Codex CLI. Skills go to .agents/skills/, the
	// documented project skills root Codex scans from any working directory
	// up to the repository root; init merges the bootstrap section into
	// AGENTS.md, which Codex loads for the project, and an apply_patch
	// PreToolUse hook into .codex/hooks.json, which runs once the user
	// trusts the project and approves it.
	HostCodex Host = "codex"
)

// SkillsDirPlaceholder appears in mulix's own skill bodies wherever they
// state the project skills directory. Init and update replace it with the
// installing host's skills directory, so an installed skill names a path
// that actually exists in that project. The embedded superpowers skills
// are copied verbatim and never contain the placeholder.
const SkillsDirPlaceholder = "{{SKILLS_DIR}}"

// allHosts lists every supported host, in a stable order.
var allHosts = []Host{HostClaude, HostCodex}

// skillsDir returns the root-relative project skills directory for h.
func (h Host) skillsDir() string {
	switch h {
	case HostDSH:
		return ".dsh/skills"
	case HostCodex:
		return ".agents/skills"
	default:
		return ".claude/skills"
	}
}

// writesBootstrap reports whether init merges a section into the host's
// project instruction file. Only Codex gets one: it loads AGENTS.md for the
// project, and the section anchors the entry skill and states what its
// hook does and does not check.
func (h Host) writesBootstrap() bool {
	return h == HostCodex
}

// bootstrapHost picks the one host whose skills directory the shared
// AGENTS.md section names, the first in allHosts order that writes one.
func bootstrapHost(hosts []Host) (Host, bool) {
	for _, h := range allHosts {
		if h.writesBootstrap() && slices.Contains(hosts, h) {
			return h, true
		}
	}
	return "", false
}

// ParseHosts parses --host flag values: each value may name one host or a
// comma-separated list, and the flag may repeat. Matching is
// case-insensitive and whitespace-tolerant; duplicates collapse while
// keeping first-seen order.
func ParseHosts(values []string) ([]Host, error) {
	var hosts []Host
	seen := map[Host]bool{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part == "" {
				continue
			}
			h := Host(part)
			if retiredHost(h) {
				return nil, fmt.Errorf("scaffold: %s", retiredHostMessage(h))
			}
			if !validHost(h) {
				return nil, fmt.Errorf("scaffold: unknown host %q (valid hosts: claude, codex)", part)
			}
			if !seen[h] {
				seen[h] = true
				hosts = append(hosts, h)
			}
		}
	}
	return hosts, nil
}

func validHost(h Host) bool {
	for _, known := range allHosts {
		if h == known {
			return true
		}
	}
	return false
}

// normalizeHosts validates a Hosts option and fills its zero value with
// the historical default (Claude Code alone), so Init and Update stay
// backward compatible for callers that don't set Hosts.
func normalizeHosts(hosts []Host) ([]Host, error) {
	if len(hosts) == 0 {
		return []Host{HostClaude}, nil
	}
	var out []Host
	seen := map[Host]bool{}
	for _, h := range hosts {
		if retiredHost(h) {
			return nil, fmt.Errorf("scaffold: %s", retiredHostMessage(h))
		}
		if !validHost(h) {
			return nil, fmt.Errorf("scaffold: unknown host %q (valid hosts: claude, codex)", h)
		}
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out, nil
}
