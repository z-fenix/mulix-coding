# 交付流程 v2：先问后写，按影响分级，证据链不变

Mulix 的门禁让交付证据可追溯，但 v1 七阶段的固定停顿、重复的设计文件和逐次跟踪器授权，把等待成本压在了方向已经明确的工作上。决定：保留 Mulix 的阶段名和完整证据链；specify 改为先追问、后成文；**有界变更**以获批规格作短设计，跳过 design；同一份内容上的人工确认合并为一次；对话、设计与审阅方法改用内嵌的 Matt Pocock 叶子技能。**交付变更**登记时固定为**流程版本** v2；v1 已经退役，见 [ADR 0007](0007-retire-workflow-v1.md)。

## 流程约定

阶段顺序为 `specify → design → tasks → build → verify → archive`，有界变更不经过 design。

- **探索与晋升。** **探索**不登记为交付变更。决定交付时再登记，可复用原型的结论和代码，但不继承它的验收结论。代码任务先在正式交付基线上观察真实的行为 RED，再应用实现、验证 GREEN 并审阅；非代码任务，以及变更登记前已经交付的行为，使用有理由的实际 CHECK，见 [ADR 0011](0011-slice-evidence.md)。
- **先问后写。** specify 先把影响范围或验收的决定逐轮问完，问的过程中随时更新术语表和 ADR，然后写规格；问答不另记，决定写进规格各节，长期有效的写进术语表或 ADR，见 [ADR 0009](0009-matt-shaped-issues-and-acceptance-mapping.md)。规格写明实现决策和经用户确认的**测试接缝**。
- **按影响分级。** 分级在 specify 结尾完成，依据影响而非改动行数。有界变更的获批规格就是可恢复的短设计，直接进入 tasks。**架构型变更**进入 design，保留完整设计、builder check 和人工审阅。中途发现隐藏的复杂度只能升级为架构型，不能降级。
- **一份内容，一次确认。** 用户确认的规格或任务拆分，就是将要发布的那份正文，这一次确认同时授权发布。追问结束不再单独确认「已达成共识」，对成文规格的确认就是这次确认。在本变更的分支上按任务做本地提交的授权只取一次：有任务确认时随任务确认一并取得，没有时（有界的本地变更）在进入 build 时取得。相关 Issue 随 PR 合入关闭，归档时一次授权补关其余 Issue 并发总结，见 [ADR 0009](0009-matt-shaped-issues-and-acceptance-mapping.md)。推送和开 PR 合为一次授权，合入和编辑已绑定 Issue 仍分别授权，见 [ADR 0010](0010-lighter-delivery-flow.md)。跟踪器项目的**自主变更**不再单独授权 Issue 写入和本地提交，见 [ADR 0005](0005-autonomous-tracker-delivery.md)。
- **同一变更内修订。** 交付目标不变且尚未归档时，退回最早受影响的阶段（specify、design 或 tasks），重新确认和验证受影响的内容。旧证据保留为历史，不用于放行。交付目标改变或原变更已归档时，新开变更。
- **测试与审阅分开。** 测试回执必须对应实际运行的版本。整体审阅只在 verify 做一次，即**双轴审阅**，审阅通过后再跑一次全量，见 [ADR 0013](0013-verify-named-run-then-review.md) 和 [ADR 0017](0017-owed-suites.md)；结论绑定实际审过的交付内容和验收口径，任一变化都要重审，不能以重跑测试代替。仅提交号变化、内容和口径不变时，可以复用审阅结论。有**阻断发现**时退回 build 修复，回到 verify 后只审增量，至多一轮，见 [ADR 0006](0006-verify-test-then-review.md)。
- **合入与归档分开。** PR 待合入时保留原变更，不标记已归档；反馈回到同一变更处理。实际合入后，须通过 Git 或 PR 平台记录核对该变更已进入目标分支，再归档。人工确认不是**合入记录**，归档也不表示已发布或已部署。

## Considered Options

- **v1 七阶段全部必经（原 ADR 0001）。** 证据链相同，但有界变更多停两次，还要多写一份与规格重复的设计文件。
- **整体照搬 Matt Pocock 的流程（grill-with-docs → to-spec → to-tickets → implement）。** 摩擦最低，但其编排技能会自行发布、提交和关闭工单，也没有回执、**门禁快照**或合入记录，不满足 [ADR 0002](0002-tracker-and-acceptance-evidence.md)。因此只内嵌不带副作用的叶子技能，编排技能只吸收做法。其中自行发布、提交和关闭工单后来由 [ADR 0005](0005-autonomous-tracker-delivery.md) 在跟踪器项目中采纳，Issue 的格式和 timeline 由 [ADR 0009](0009-matt-shaped-issues-and-acceptance-mapping.md) 采纳；回执和证据要求不变。
- **另设共识确认，提交授权一律在进入 build 时取得。** #27 的配对试点显示，这两次单独确认让 v2 的确认次数多于 v1，因此并入已有的确认（#51）。
- **依赖外部插件而不内嵌。** 版本不固定，DeepSeek Harness 也无法使用。

## Consequences

- 精简的是交互和重复文档，不是证据链：任何变更都不能跳过 tasks 的验收标准覆盖、build 的回执、verify 的全量验收、**验收映射**与审阅，以及 archive 的合入记录。`--force` 仍然只用于恢复。
- 内嵌的 Matt 技能以包装方式适配，不改原文；只在与宿主内置技能重名时改名。被替代的 superpowers 技能已随 v1 一起移除，见 [ADR 0007](0007-retire-workflow-v1.md)；build 和 archive 借用的执行与收尾技能由 Matt 式执行器和 `pr` 技能替代，见 [ADR 0010](0010-lighter-delivery-flow.md)；其余 superpowers 技能已完全退役，`verification-before-completion` 的核心纪律直接内嵌进共享规则，见 [ADR 0014](0014-retire-superpowers.md)。

术语见 [Mulix 术语表](../GLOSSARY.md)。
