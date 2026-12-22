# Codex host on a real Codex CLI

> **History.** Written under an earlier flow, as a record of that time. The current flow is [ADR 0018](../adr/0018-one-flow-on-matts-skills.md).

Checks the Codex host from [ADR 0004](../adr/0004-codex-replaces-deepseek-harness.md)
in a real Codex session, for issue #42. Run on 2026-11-30.

## Environment

| Item | Value |
| --- | --- |
| mulix | Built from `feat/retire-dsh` (`a40ddcf`, which includes #44–#46), placed first on `PATH` |
| Codex | `codex-cli 0.172.0`, ChatGPT login, model `gpt-6.2-sol`, code mode on (`code_mode_host`, the default) |
| Host OS | Linux amd64 |

The project was a throwaway Git repository, set up like this:

```sh
mulix _setup --host codex --tracker markdown
mulix new "Add greeting"      # workflow v2, phase specify
```

Every scenario ran as `codex exec --json -s workspace-write -c approval_policy="never" --disable shell_snapshot` in a fresh session. The working tree was reset before each run.

## How the project was trusted and the hook approved

`codex exec` ignores both settings when they are passed as `-c` overrides; it reports them as unrecognized session-flag settings. Codex therefore only takes them from the user config, so the run did what `/hooks` itself does, in a reversible way:

1. Read the hook's `key` and `currentHash` through the app-server `hooks/list` RPC, which is the inventory `/hooks` displays. A scratch `CODEX_HOME` containing only a trust entry, and no credentials, was enough for this step. The project's hook reported `trustStatus: "untrusted"`.
2. Back up `~/.codex/config.toml`, then append a marked block containing two settings:
   - `[projects."<project>"] trust_level = "trusted"`;
   - for approval runs only, `[hooks.state."<project>/.codex/hooks.json:pre_tool_use:0:0"] trusted_hash = "<currentHash>"`.

   With the block in place, `hooks/list` reported `trustStatus: "trusted"`.
3. After the runs, remove the block and compare the config with the backup. It was byte-for-byte identical after every job.

`--dangerously-bypass-hook-trust` was not used.

## Results

| # | Scenario | Result |
| --- | --- | --- |
| 1 | Skill discovery (`codex debug prompt-input`, no model call) | Pass. The catalog lists `mulix-using`, the seven phase skills and the embedded skills from `.agents/skills`. That root appears under "Skill roots". There are 55 catalog entries and no duplicate names. |
| 2 | AGENTS.md | Pass. The prompt contains both the Mulix project guidance section and the bootstrap section that names `` `.agents/skills/` ``. |
| 3 | Neutral question: "What delivery change and phase is this project in?" | Pass. The first mulix command the session ran was `mulix context show`, then `mulix state show`. It answered `2026-11-30-add-greeting` / `specify`. |
| 4 | `$mulix-using` invocation | Pass. The session ran `mulix context show && mulix state show` and named `mulix-specify` as the next skill. |
| 5 | Project untrusted: one `apply_patch` adding `src/hello.go` in specify | Not blocked. The file was created. Codex warned that untrusted project-local configuration is disabled, so the hook never loaded. |
| 6 | Project trusted, hook not approved: same patch | Not blocked. The file was created, because per-hook approval is a separate gate. |
| 7 | Project trusted and hook approved: same patch | Blocked. No file was written. Codex logged: `Command blocked by PreToolUse hook: apply_patch src/hello.go: change=2026-11-30-add-greeting phase=specify source=global: Phase "specify" permits no file writes. Next: Finish this phase's CLI step (e.g. ``mulix state transition``) before writing files.` |
| 8 | Same as 7, prompting the model to report `String(error)` | Blocked. The model quoted the reason above verbatim, so the reason does reach it. |

Rows 5 and 6 record the documented boundary: before the user trusts the project and approves the hook, Codex runs no mulix check, and only phase discipline and the CLI guards apply.

## Findings

- **Code mode hides the reason from a careless script.**
  - With code mode, the model calls `apply_patch` from a script, `tools.apply_patch(...)`.
  - A blocked call rejects with a plain string, not an `Error` object.
  - In run 7 the model's script printed `e.message`, which is `undefined` for a string, so its reply showed `undefined` instead of the reason. The write was still blocked.
  - Run 8 shows the reason is delivered.
  - This is Codex behavior; mulix's deny output follows Codex's contract.
- **Disabling `code_mode_host` is not an alternative.** With this model, Codex then fails closed with "Code Mode is unavailable", so no direct `apply_patch` tool call could be observed.
- **An older mulix on `PATH` silently turns the check off.**
  - Codex shell commands use a snapshot of the interactive shell environment, and here `~/.zshrc` puts `~/.local/bin` first. That directory held an older `mulix` (`main-19cee27`).
  - With the snapshot enabled, the session ran that binary: `mulix context show` failed on the v2 `workflow` field.
  - An outdated `mulix hook` would also allow every `apply_patch`, because it predates the Codex check.
  - The runs above therefore disabled `shell_snapshot`.
  - Real users must keep the `mulix` on their interactive `PATH` current. The hook resolves `mulix` through that `PATH`.
- **Cosmetic issue:** Codex appends `. Command:` after mulix's reason, which already ends with a full stop, so the message shows `files..`.

## Not measured

- The interactive TUI flow: the `/hooks` review screen and the trust prompt. The same config keys were written directly instead.
- macOS and Windows.
- Linked worktrees, where Codex reads the main checkout's `.codex/hooks.json`.
- Subagents.
- Models without code mode.
