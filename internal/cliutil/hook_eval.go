package cliutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/hook"
	"github.com/z-fenix/mulix-coding/internal/sessionctx"
	"github.com/z-fenix/mulix-coding/internal/state"
)

type hookOutcome struct {
	Decision hook.Decision
	Resolved sessionctx.Resolved
	Cause    error
	// Codex marks a Codex apply_patch request, which answers by Codex's
	// output contract instead of Claude Code's.
	Codex bool
}

func contextFailure(r sessionctx.Resolved, cause error) hookOutcome {
	allow := (r.Root == "" || r.Mode == sessionctx.Legacy) && !errors.Is(cause, state.ErrInvalidArtifacts)
	next := "Repair the context with mulix context mode, state select --session-id <id>, or context unbind --session-id <id>; an invalid binding never falls back."
	if errors.Is(cause, state.ErrInvalidArtifacts) {
		next = "Repair the invalid native artifact layout or remove the unsafe link before writing."
	}
	return hookOutcome{Resolved: r, Cause: cause, Decision: hook.Decision{
		Allow:  allow,
		Reason: fmt.Sprintf("change=%s phase=%s source=%s: %v", r.Change, r.Phase, r.Source, cause),
		Next:   next,
	}}
}

func malformedHook(ctx context.Context, cwd string, cause error) hookOutcome {
	s, err := sessionctx.Open(cwd)
	if err != nil {
		return contextFailure(sessionctx.Resolved{}, cause)
	}
	mode, modeErr := s.Mode(ctx)
	if modeErr != nil {
		// A broken lock must not prevent confirming an opt-out/legacy policy.
		// Only the policy file is inspected; no change selection occurs here.
		var hintErr error
		mode, hintErr = s.ModeHint()
		cause = errors.Join(cause, modeErr, hintErr)
	}
	return contextFailure(sessionctx.Resolved{Root: s.Root(), Mode: mode, Source: sessionctx.Global}, cause)
}

func evaluatePreToolUse(ctx context.Context, processCWD string, payload []byte) hookOutcome {
	req, err := hook.ParseRequest(bytes.NewReader(payload))
	if err != nil {
		return malformedHook(ctx, processCWD, err)
	}
	out := evaluateWrites(ctx, processCWD, req)
	out.Codex = req.ToolName == "apply_patch"
	return out
}

// writePaths lists the files a request would write: the file_path of Claude
// Code's Write/Edit, or every file a Codex apply_patch names.
func writePaths(req hook.Request) []string {
	switch req.ToolName {
	case "Write", "Edit":
		if req.ToolInput.FilePath != "" {
			return []string{req.ToolInput.FilePath}
		}
	case "apply_patch":
		return hook.PatchPaths(req.ToolInput.Command)
	}
	return nil
}

func evaluateWrites(ctx context.Context, processCWD string, req hook.Request) hookOutcome {
	paths := writePaths(req)
	if len(paths) == 0 {
		return hookOutcome{Decision: hook.Decision{Allow: true}}
	}
	start := req.CWD
	if start == "" {
		start = processCWD
	}
	info, err := os.Stat(start)
	if err != nil {
		return contextFailure(sessionctx.Resolved{}, fmt.Errorf("hook cwd %q: %w", start, err))
	}
	if !info.IsDir() {
		return contextFailure(sessionctx.Resolved{}, fmt.Errorf("hook cwd %q is not a directory", start))
	}
	store, err := sessionctx.Open(start)
	if err != nil {
		return contextFailure(sessionctx.Resolved{}, err)
	}
	// A binary older than the project would judge writes by rules the
	// project has outgrown, so it blocks in every mode instead of guessing.
	contract, err := projectContract(store.Root())
	if err != nil {
		fmt.Fprintf(os.Stderr, "mulix hook: warning: CLI contract not checked: %v\n", err)
	}
	if contract != nil {
		return hookOutcome{Resolved: sessionctx.Resolved{Root: store.Root()}, Cause: contractFailure(contract), Decision: hook.Decision{
			Reason: contractReason(contract),
			Next:   contractFix,
		}}
	}
	id := sessionctx.Identity{}
	if req.SessionID != nil {
		id = sessionctx.Identity{Value: *req.SessionID, Present: true}
	}
	r, err := store.Resolve(ctx, sessionctx.ResolveRequest{Identity: id, Access: sessionctx.Inspect})
	if err != nil {
		// Identity can fail before mode resolution. An unknown managed policy
		// must not silently downgrade; a confirmed legacy policy still opens.
		if r.Mode == "" {
			mode, hintErr := store.ModeHint()
			if hintErr == nil {
				r.Mode = mode
			} else {
				err = errors.Join(err, hintErr)
			}
		}
		return contextFailure(r, err)
	}
	if req.ToolName != "apply_patch" {
		return hookOutcome{Resolved: r, Decision: hook.DecideContext(store.Root(), r, req)}
	}
	// Codex resolves patch paths against the turn's working directory, and
	// every path must pass: one out-of-phase file blocks the whole patch.
	base := spellUnderRoot(store.Root(), start)
	for _, p := range paths {
		one := req
		one.ToolName = "Write"
		one.ToolInput = hook.ToolInput{FilePath: p}
		if !filepath.IsAbs(p) {
			one.ToolInput.FilePath = filepath.Join(base, p)
		}
		if d := hook.DecideContext(store.Root(), r, one); !d.Allow {
			d.Reason = fmt.Sprintf("apply_patch %s: %s", p, d.Reason)
			return hookOutcome{Resolved: r, Decision: d}
		}
	}
	return hookOutcome{Resolved: r, Decision: hook.Decision{Allow: true}}
}

// spellUnderRoot rewrites dir, when it lies inside root, with root's own
// spelling. The request cwd may reach the project through a symlink (macOS
// temp dirs live under /var -> /private/var); joined as is, every runtime
// path would look like an alias of the project root.
func spellUnderRoot(root, dir string) string {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return dir
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return dir
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return dir
	}
	return filepath.Join(root, rel)
}

func emitHook(out io.Writer, decision hook.Decision, strict bool, render func(hook.Decision) ([]byte, error), exitCode func(hook.Decision) int) int {
	data, err := render(decision)
	if err == nil && len(data) > 0 {
		_, err = fmt.Fprintln(out, string(data))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mulix hook output: %v\n", err)
		if strict {
			return 2
		}
		return 0
	}
	return exitCode(decision)
}
