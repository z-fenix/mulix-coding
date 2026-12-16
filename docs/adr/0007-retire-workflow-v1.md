# 退役流程 v1：拒绝 v1 变更，移除 clarify 和 v1 专用技能

[ADR 0003](0003-delivery-flow-v2.md) 让新登记的**交付变更**固定为**流程版本** v2，已有变更按 v1 走完，v1 专用的 superpowers 技能计划下一个大版本移除。保留 v1 的代价一直在累积：两张转移表、clarify 阶段及其守卫、先审后测的单轴审阅、`templates/v1/`、每个阶段技能的 `references/v1.md`，以及五个只供 v1 使用的 superpowers 技能和同步脚本里对应的补丁。[ADR 0005](0005-autonomous-tracker-delivery.md) 和 [ADR 0006](0006-verify-test-then-review.md) 的每处改动都要另外说明 v1 怎么办。决定：现在就退役 v1，不再等大版本。mulix 拒绝加载 v1 变更；clarify 阶段、v1 模板和参考文档、v1 审阅语义一并删除；`brainstorming`、`requesting-code-review`、`systematic-debugging`、`test-driven-development` 和 `writing-plans` 不再内嵌，由 Matt Pocock 的叶子技能替代。

## 约定

- **拒绝，不迁移。** 状态文件的 `workflow` 为 v1 或缺省时，mulix 在加载时拒绝，提示用较早的 mulix 版本走完该变更，或用 `mulix new` 重新登记。v1 没有规格确认，审阅也是单轴，自动迁移会把没人确认过的内容当成已确认。
- **保留流程版本字段。** 状态文件仍记录 `workflow`，只接受 v2。以后再有不兼容的流程修订，仍按登记时固定版本的方式处理。
- **只有双轴审阅。** `mulix-review` 块必须带 standards 和 spec 两轴；verify 一律先有测试把关再审阅（见 [ADR 0013](0013-verify-named-run-then-review.md)），验收回执的报告摘要跳过审阅块。
- **保留单文件任务布局的读取。** 已有的单文件 v2 变更仍用 `docs/changes/<change>/tasks.md` 及其解析器走完；`mulix new` 不再新建这种布局，见 [ADR 0008](0008-new-requires-tracker-config.md)。只删除仅被 v1 文档引用的 `tasks-template.md`。
- **update 清理退役文件。** `mulix update` 删除没改动过的退役技能和模板；本地改过的文件保留，列为受阻，由项目自己处理。superpowers 同步脚本在生成时删除这五个技能；上游不再提供其中某个技能，或保留的技能仍引用它们时，同步失败。

## Considered Options

- **保留 v1 到下一个大版本（ADR 0003 原计划）。** 两套流程要一直并行维护，v2 的每次修订都要为 v1 另开分支。
- **把 v1 状态自动迁移为 v2。** v1 缺少 v2 要求的规格确认和双轴审阅，迁移只能补上未经确认的值。
- **连同单文件任务布局一起退役。** 已有的单文件 v2 变更还要靠它的解析器走完；新变更怎么登记由 [ADR 0008](0008-new-requires-tracker-config.md) 另行决定。

## Consequences

- 还在 v1 上推进的变更，要在升级前用旧版 mulix 走完，或者重新登记；升级后的 mulix 对它们的命令一律拒绝。
- 精简的是流程分支，不是证据链：v2 的规格确认、任务回执、全量验收、双轴审阅和合入记录都不变。

术语见 [Mulix 术语表](../GLOSSARY.md)。
