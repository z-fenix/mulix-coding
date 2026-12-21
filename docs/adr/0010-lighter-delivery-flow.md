# 流程减负：去掉重复的调用、产物、文本和停顿，质量底线不变

2026-12 对一个有界、自主的 GitHub 变更做的盘点显示：约 30+3T 次 CLI 调用（T 为任务数），其中每次转换前的 `mulix guard` 与 `state transition` 重复；回执存了四份，审阅结论存了两份，几类 sdd 文件没有任何守卫读取；mulix 技能共 987 行，同一条规则在阶段技能里重复 4 到 9 次，build 和 archive 借用的 superpowers 文本是 mulix 自身的 2 到 4 倍；固定停顿 5 到 8 次，其中只有规格和任务两次在确认内容。决定：只减调用、产物、文本和不确认内容的停顿。质量底线不变，对所有变更是四条：验收标准有真实通过的测试、**双轴审阅**、归档前全量通过（按影响选测的项目靠**全量兜底**，见 [ADR 0015](0015-honest-verification-evidence.md)）、人决定合入，见 [ADR 0016](0016-light-changes.md)。有界和架构型变更另外保留逐任务 RED→GREEN 回执（按**切片**记录，见 [ADR 0011](0011-slice-evidence.md)）和**门禁快照**与 Issue 一致；**合入记录**照旧。

## 约定

- **CLI。** 技能不再在转换前单独运行 `mulix guard`：`state transition` 本来就执行同样的守卫和远程核对，`mulix guard` 只作只读诊断。被其他守卫包含的检查合并：`verify-result-pass` 和 `verification-report-present` 并入 `verification-evidence-current`，产物存在检查并入对应的解析检查；`state set verify_result` 删除。有界变更自动用 inline 执行；`design_track` 由 `spec-complete` 或 `design-skipped` 写入。dry-run 和 expect 两步只留在有人看预览的地方（规格发布、多任务发布、集成目标），其他地方一条命令在内部完成同样的内容绑定。逐任务的 `mulix test receipt` 删除；ledger 的完成行写 `- Task N: complete`，守卫从状态取最新回执。
- **产物。** 回执只存在状态里；ledger 只记完成，报告只留 verify 摘要和**验收映射**。审阅结论只存在报告的审阅块里，状态只存它的绑定。没有守卫读取的 brief、任务报告、测试日志和审阅 diff 写到上下文范围的 scratch，不留在 runtime。
- **远程核对只在阶段转换时做。** review 和 integration prepare 不再各自拉取；中途改过的 Issue 在下一次转换时被发现，仍满足 [ADR 0002](0002-tracker-and-acceptance-evidence.md)。
- **技能。** 跨阶段的规则（守卫在转换里执行、推送和 PR 与合入要人、自主豁免、令牌过期重新预览、漂移不用 `--force`、scratch 规则、接缝确认）只在 `mulix-using` 的共享参考里写一次，阶段技能引用它。build 改用 Matt 式的薄执行器：每个任务一个全新上下文，依次 `tdd`、回执、提交；并行执行器保留为 mulix 自己的参考。archive 用内嵌的 `pr` 技能写 PR。`executing-plans`、`subagent-driven-development` 和 `finishing-a-development-branch` 不再内嵌。
- **停顿。** 只留确认内容和让工作对外可见的停顿：规格确认、多任务时的任务确认、一次「推送并开 PR」、人合入。例外路径另有两种：豁免基线上已有的失败，以及第二次审阅阻断，见 [ADR 0015](0015-honest-verification-evidence.md)。**轻量变更**没有产品疑问时不确认规格，只剩「推送并开 PR」和人合入两处，见 [ADR 0016](0016-light-changes.md)。`mulix new` 建立并切到变更分支，登记即同意在该分支上工作；build 前的 `/clear` 改为上下文过大时的建议；跟踪器项目默认走 PR，不再出路线菜单；平台已证实 PR 合入后不再单独确认归档，本地合入和保留分支的路线照旧确认；constitution 为空或只有占位时视为没有附加门禁，不再询问。
- **有界单任务变更。** 不发独立的任务 Issue，规格 Issue 就是工单：tasks 阶段由 CLI 生成唯一的任务并完成转换，不写任务文件。拆分时不出只做检查的任务。

## Considered Options

- **再减内容确认。** 剩下的规格和任务确认确认的是实质内容，#27 的配对试点里追问确实拦下了歧义，见 [ADR 0003](0003-delivery-flow-v2.md)。
- **保留 superpowers 执行器，只精简包装。** 最重的文本和隐藏的主分支同意停顿都还在；记录在案的真实缺陷来自整个分支的独立审阅，这一步由 verify 的双轴审阅保留。
- **所有变更都取消逐任务回执，证据集中到 verify。** 断开 TDD 证据链，失去「RED 先于 GREEN、两次之间源码有变化」的检查。只有**轻量变更**取消，见 [ADR 0016](0016-light-changes.md)。
- **另开不写规格的快速通道。** 没有验收标准，verify 没有东西可映射。[ADR 0016](0016-light-changes.md) 的轻量变更仍写验收标准。
- **每次读写都核对远程（原做法）。** 每个变更约十次拉取，至今没有记录到一次漂移命中。

## Consequences

- **CLI 契约**随 [ADR 0009](0009-matt-shaped-issues-and-acceptance-mapping.md) 一起升级；推送、开 PR 和合入仍由人决定，[ADR 0005](0005-autonomous-tracker-delivery.md) 的边界不变。
- 质量底线中的几项至今没有命中记录，但试点只测到第一次 RED 和 GREEN，没有覆盖 verify 和 archive，这不说明它们没用，所以保留。

术语见 [Mulix 术语表](../GLOSSARY.md)。
