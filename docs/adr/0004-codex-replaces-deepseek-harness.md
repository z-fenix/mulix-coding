# 第二宿主由 DeepSeek Harness 改为 Codex

Mulix 曾把 DeepSeek Harness（dsh）作为 Claude Code 之外的第二**宿主**：只装技能和 `AGENTS.md` 引导，没有写入拦截。决定：取消 dsh 支持，改为支持 OpenAI Codex CLI。

- **Codex 的接入方式：**
  - 技能装到 `.agents/skills/`；
  - `AGENTS.md` 写入项目约定段和 mulix 引导段；
  - `.codex/hooks.json` 中的 PreToolUse hook 按阶段白名单检查 `apply_patch` 的全部目标路径。
- **hook 生效与拦截边界：** hook 要等用户信任项目、并在 `/hooks` 中批准后才生效，Mulix 不代办这两步。Bash 写入不拦，这与 Claude Code 上只拦 Write/Edit 的边界相同；两者都是流程控制，不是安全沙箱。
- **已装 dsh 的项目：** 在 `mulix update` 中退役。
  - 只删除能证明没改动过的文件，其余保留并报告；
  - 不自动安装 Codex；
  - 只装了 dsh 的项目拒绝更新，先由用户选择新宿主。

## Considered Options

- **保留 dsh，并行新增 Codex。** 要维护三套安装和文字，而 dsh 没有写入拦截，维护成本最高，收益最低。
- **给 dsh 一个弃用期。** 用户已经明确要取消 dsh，弃用期只会延长双轨维护。
- **把 dsh 自动迁移成 Codex。** 这等于替用户装上一个没选过的宿主，违背「宿主没有证据就不安装」的既有规则。
- **Codex 只做到 dsh 的程度（技能加引导，没有 hook）。** Codex 0.172.0 已有稳定、能阻断的 PreToolUse，不用它就放弃了与 Claude Code 同级的拦截。
- **用 Codex 的 permission profiles 做阶段白名单。** 它连 Bash 也能拦，但属于会话级配置，无法按阶段切换，目前也是 Beta。

## Consequences

- 受支持宿主只有 `claude` 和 `codex`。`--host dsh` 会报错，旧项目由 update 退役。
- Codex 上的拦截依赖用户先信任项目、批准 hook；批准之前只有 guard 和纪律。hook 出错时 Codex 一律放行。
- hook 的命令字符串必须保持为 `mulix hook`：Codex 的批准哈希绑定这个字符串，改动会让用户重新批准。
- 在 linked worktree 中，Codex 读取的是主 checkout 的 `.codex/hooks.json`。
