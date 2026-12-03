package scaffold

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The AGENTS.md bootstrap exists for Codex, which loads AGENTS.md from the
// project. It names the entry skill and states what enforces the phase
// whitelist there: a hook the user must approve, and discipline for every
// writer it does not see.
// mulix merges one sentinel-wrapped section stating that discipline and
// where the skills live. The markers make the section idempotent to
// install and refreshable later without touching any content the user
// wrote around it.

const (
	agentsBootstrapBegin = "<!-- mulix:begin (do not edit between these markers) -->"
	agentsBootstrapEnd   = "<!-- mulix:end -->"
	agentsBootstrapFile  = "AGENTS.md"
)

// agentsBootstrapSection renders mulix's AGENTS.md section for a project
// whose Codex skills live under h's skills directory. It carries no
// trailing newline, so the merge controls the file's exact line endings.
func agentsBootstrapSection(h Host) string {
	lines := []string{
		"",
		"# mulix — spec-driven workflow controls",
		"",
		"This project is managed by mulix. Invoke `mulix-using` from `" + h.skillsDir() + "/`",
		"before work to route exploration or delivery.",
		"",
		"1. Inspect selection with `mulix context show`. For a delivery change,",
		"   then read `mulix state show` and invoke the current phase's skill.",
		"   If its output has no `cli_contract:` line, or it reports a CLI",
		"   contract mismatch, the `mulix` on PATH is too old for this project",
		"   and its hook may allow every write: stay read-only and ask the user",
		"   to put a current mulix first on PATH.",
		"   Codex gives shell commands CODEX_SESSION_ID, which mulix uses as the",
		"   session identity unless --session-id or MULIX_SESSION_ID is set.",
		"2. A PreToolUse hook in `.codex/hooks.json` checks every path an",
		"   `apply_patch` call writes against the phase whitelist, once you trust",
		"   this project and approve the hook in `/hooks`; until then, and for Bash",
		"   or any other writer, follow phase discipline. Hook errors let the call",
		"   run. CLI transitions check recorded evidence, not authentic human",
		"   consent or proof of test execution. A failed guard is blocking.",
		"   Transition --force skips readiness only, never an illegal event;",
		"   do not use it to conceal missing consent or verification.",
		"   On Claude Code the hook covers only Write/Edit, not Bash, MCP,",
		"   NotebookEdit or other writers. Missing paths are allowed; legacy errors",
		"   fail open, while identifiable invalid session context blocks writes.",
		"   These are workflow controls, not a security sandbox.",
		"3. Keep delivery writes inside the current phase's permitted paths.",
		"   Use the paths reported by state show; see mulix-using for scratch rules.",
	}
	return agentsBootstrapBegin + "\n" + strings.Join(lines, "\n") + "\n" + agentsBootstrapEnd
}

// mergeAgentsBootstrap merges mulix's section into root/AGENTS.md. An
// existing section is replaced in place; without one the section is
// appended to the user's content (or becomes the whole file when the file
// doesn't exist yet). Content outside the markers is never modified. It
// reports whether the file changed.
func mergeAgentsBootstrap(root string, h Host) (bool, error) {
	full := filepath.Join(root, agentsBootstrapFile)
	existing, err := os.ReadFile(full)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("scaffold: reading %s: %w", full, err)
	}
	text := string(existing)
	section := agentsBootstrapSection(h)

	var out string
	begin := strings.Index(text, agentsBootstrapBegin)
	switch {
	case begin >= 0:
		relEnd := strings.Index(text[begin:], agentsBootstrapEnd)
		if relEnd < 0 {
			return false, fmt.Errorf("scaffold: %s has a mulix begin marker without an end marker; fix the file by hand", full)
		}
		end := begin + relEnd + len(agentsBootstrapEnd)
		out = text[:begin] + section + text[end:]
	case strings.TrimSpace(text) == "":
		out = section + "\n"
	default:
		out = strings.TrimRight(text, "\n") + "\n\n" + section + "\n"
	}
	if out == text {
		return false, nil
	}
	if err := writeFile(full, []byte(out)); err != nil {
		return false, fmt.Errorf("scaffold: writing %s: %w", full, err)
	}
	return true, nil
}

// removeAgentsBootstrap deletes mulix's section from root/AGENTS.md when no
// installed host reads it any more. Content outside the markers stays; a
// file left with nothing else is removed. It reports whether it changed
// anything.
func removeAgentsBootstrap(root string) (bool, error) {
	full := filepath.Join(root, agentsBootstrapFile)
	existing, err := os.ReadFile(full)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("scaffold: reading %s: %w", full, err)
	}
	text := string(existing)
	begin := strings.Index(text, agentsBootstrapBegin)
	if begin < 0 {
		return false, nil
	}
	relEnd := strings.Index(text[begin:], agentsBootstrapEnd)
	if relEnd < 0 {
		return false, fmt.Errorf("scaffold: %s has a mulix begin marker without an end marker; fix the file by hand", full)
	}
	before := strings.TrimRight(text[:begin], "\r\n")
	after := strings.TrimLeft(text[begin+relEnd+len(agentsBootstrapEnd):], "\r\n")
	out := before
	if before != "" && after != "" {
		out += "\n\n"
	}
	out += after
	if strings.TrimSpace(out) == "" {
		if err := os.Remove(full); err != nil {
			return false, fmt.Errorf("scaffold: removing %s: %w", full, err)
		}
		return true, nil
	}
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	if err := writeFile(full, []byte(out)); err != nil {
		return false, fmt.Errorf("scaffold: writing %s: %w", full, err)
	}
	return true, nil
}
