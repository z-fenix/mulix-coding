package hook

import "encoding/json"

// hookSpecificOutput mirrors Claude Code's PreToolUse response shape:
// https://docs.claude.com/en/docs/claude-code/hooks-guide
type hookSpecificOutput struct {
	HookEventName      string `json:"hookEventName"`
	PermissionDecision string `json:"permissionDecision,omitempty"`
	PermissionReason   string `json:"permissionDecisionReason,omitempty"`
	AdditionalContext  string `json:"additionalContext,omitempty"`
}

type response struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

// Render encodes d as the JSON Claude Code expects on stdout. Callers are
// responsible for the process exit code: allow -> 0, block -> 2 (per
// Claude Code's PreToolUse hook contract, where a non-zero exit plus this
// JSON is what actually stops the tool call, not the JSON alone).
func Render(d Decision) ([]byte, error) {
	out := response{HookSpecificOutput: hookSpecificOutput{HookEventName: "PreToolUse"}}
	if d.Allow {
		out.HookSpecificOutput.PermissionDecision = "allow"
	} else {
		out.HookSpecificOutput.PermissionDecision = "deny"
		reason := d.Reason
		if d.Next != "" {
			reason += " Next: " + d.Next
		}
		out.HookSpecificOutput.PermissionReason = reason
	}
	return json.Marshal(out)
}

// ExitCode returns the process exit code matching d, per Claude Code's
// PreToolUse contract.
func ExitCode(d Decision) int {
	if d.Allow {
		return 0
	}
	return 2
}

// RenderCodex encodes d for Codex's PreToolUse contract (codex-rs
// hooks/src/events/pre_tool_use.rs at rust-v0.172.0). Codex blocks on exit 0
// with a deny decision and a non-empty reason. It records
// permissionDecision "allow" without updatedInput as a failed hook, so an
// allow writes nothing.
func RenderCodex(d Decision) ([]byte, error) {
	if d.Allow {
		return nil, nil
	}
	if d.Reason == "" {
		d.Reason = "mulix blocked this write."
	}
	return Render(d)
}

// CodexExitCode is always 0: Codex reads the decision from the JSON, and an
// exit 2 without a reason on stderr would let the call through.
func CodexExitCode(Decision) int {
	return 0
}
