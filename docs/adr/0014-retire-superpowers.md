# 彻底退役内嵌 superpowers，将完成前验证纪律直接内嵌进共享规则

[ADR 0007](0007-retire-workflow-v1.md) 与 [ADR 0010](0010-lighter-delivery-flow.md) 已移除 8 个 superpowers 技能，内嵌包中只剩 7 个技能。其中只有 `verification-before-completion` 仍被 `mulix-verify` 显式引用；其余 6 个（`using-superpowers`、`diagnosing-superpowers`、`writing-skills`、`using-git-worktrees`、`dispatching-parallel-agents`、`receiving-code-review`）已不再被任何 `mulix-*` 阶段技能调用，且多与 `mulix-using`、`mulix-build` 和内嵌的 Matt Pocock 技能（`writing-for-agents`、`retro` 等）重复。继续为单个技能保留整套 superpowers 同步脚本、内嵌资源和 `diagnosing-superpowers/` scratch 例外带来不必要的维护面和触发竞争。决定：把 `verification-before-completion` 的核心验证纪律直接内嵌到 mulix 共享规则中，彻底移除内嵌 superpowers 包和 `diagnosing-superpowers/` scratch 白名单。

## 约定

- **内嵌完成前验证纪律。** 将「无新鲜完整验证证据不做完成/通过/修复宣称」的规则写入 `mulix-using/references/shared-rules.md` 的 `## Evidence before claims` 一节，`mulix-verify` 直接链接该节，不再依赖外部子技能。
- **移除内嵌 superpowers 资源与同步脚本。** 删除 `assets/superpowers/`、`scripts/sync-superpowers.sh` 及 `assets.Superpowers` 嵌入；新初始化的项目只安装 `mulix-*` 阶段技能和内嵌的 Matt Pocock 叶子技能，不再写入 `.mulix/superpowers/`。
- **移除 `diagnosing-superpowers/` scratch 白名单。** `internal/hook/scratch.go` 不再对所有阶段无条件放行 `diagnosing-superpowers/`；没有 scratch 子目录的阶段（`specify`、`tasks`、`archive`）一律拒绝写入 scratch。
- **update 平滑清理已有项目。** 保留 `.mulix/superpowers/` 在托管前缀与属主目录中，沿用 [ADR 0010](0010-lighter-delivery-flow.md) 的退役方式：`mulix update` 备份并删除未修改的 7 个退役技能及 `.mulix/superpowers/{LICENSE,VERSION}`；本地修改过或未校验基线的文件保留为项目自有、解除托管并报告，不阻断升级。

## Considered Options

- **仅退役未引用的 6 个技能，保留 `verification-before-completion` 作为 superpowers 独苗。** 仍需保留 `assets/superpowers/`、`scripts/sync-superpowers.sh`、`.mulix/superpowers/` 和同步测试，为 1 个规则文件背负整套上游打包链路。
- **继续保留 `diagnosing-superpowers/` 作为通用 scratch 诊断目录。** 该目录专为已退役的 `diagnosing-superpowers` 技能开设，留着等于给所有阶段（含本不应写 scratch 的 `specify`/`tasks`/`archive`）开了一个无消费者的写入例外。

## Consequences

- `mulix` 不再打包或同步任何 `obra/superpowers` 上游文件；阶段技能的 `description` 竞争面减少（不再安装与 `mulix-using` 冲突的 `using-superpowers`）。
- 已有项目升级时运行 `mulix update` 会自动清理未改动的退役 superpowers 文件和 `.mulix/superpowers/`。
- 历史遗留 `.mulix/.runtime/_shared/` 忽略规则与 `fingerprint.go` 中忽略外部 `.superpowers/` 目录的保护保持不变。

术语见 [Mulix 术语表](../GLOSSARY.md)。
