# ADR 0003 实施规格：交付流程 v2（结合 Matt Pocock skills）

> **历史记录。** 写于旧流程，记录当时的做法。现在的流程见 [ADR 0018](../adr/0018-one-flow-on-matts-skills.md)。

## Problem Statement

方向已经明确的小改动，在 Mulix 里仍要经过七个固定阶段：

- 写完规格后再单独澄清一轮。
- 有界变更要另写一份与规格重复的短设计，再批准一次。
- 远程跟踪器的每次发布、编辑、关闭，都要先展示 dry-run 再单独授权。
- build 结束时执行器做一次整体审阅，verify 又要再取一次审阅。
- 阶段技能正文很长（`mulix-using` 约 13KB），边缘规则和主路径混在一起。

结果是从需求到第一个真实 RED 之间停顿多、往返多，但这些停顿大多没有增加证据。Matt Pocock 的 skills 提供了更轻的对话方法（先追问再成文、竖切工单、双轴审阅），但缺少 Mulix 的回执、门禁快照和合入记录。

## Solution

保留 Mulix 的阶段名和完整证据链，新登记的交付变更固定为**流程版本 v2**：

- **specify 先问后写。** 先用追问问完未决问题，同时更新术语表和 ADR，再写包含实现决策、已确认**测试接缝**和唯一验收映射的规格；结尾完成分级。
- **有界变更跳过 design。** 获批规格就是短设计，直接进入 tasks；架构型变更照常进入 design。
- **确认次数合并。** 同一份内容只确认一次，这次确认同时算发布授权；build 一次授权本地提交；归档后一次授权批量关闭 Issue。
- **整体审阅只做一次。** 在 verify 中做**双轴审阅**。
- **方法来源。** 内嵌 Matt 的 9 个叶子技能，吸收其编排技能的做法，被替代的 superpowers 技能只供 v1 使用。
- **技能写法。** 阶段技能只写主路径，边缘路径按需加载。

已有变更继续按 v1 走完。

## User Stories

1. 作为开发者，我希望在写规格之前把影响范围和验收的问题问完，以便规格写成后不必再单独澄清一轮。
2. 作为开发者，我希望追问中定下来的术语和决策当场写进术语表和 ADR，以便不在阶段结束后补记、遗漏。
3. 作为开发者，我希望有界变更的获批规格直接作为短设计，以便不再写一份重复文件、多批准一次。
4. 作为项目负责人，我希望架构型变更仍有完整设计和人工审阅，并且分级只能升级，以便跨边界影响在实施前被看见。
5. 作为用户，我希望我确认的规格或任务拆分就是将要发布的那份正文，并且这次确认同时授权发布，以便同一内容不必确认两次。
6. 作为维护者，我希望任务 Issue 挂在 spec Issue 下，依赖关系用平台原生阻塞关系表达，以便在跟踪器上直接看到完整的任务图。
7. 作为开发者，我希望进入 build 时一次授权按任务本地提交，以便执行中不被逐次授权打断；推送和合入仍要单独授权。
8. 作为审阅者，我希望整体审阅只在 verify 做一次，并按项目规范和规格两轴分别给出结论，以便不重复审阅，也不漏掉规格偏差。
9. 作为验收负责人，我希望 v2 的证据要求与 v1 完全相同，以便减少确认不会降低交付可信度。
10. 作为进行中变更的负责人，我希望已有变更按原流程走完，以便升级工具不打断在途工作。
11. 作为 DeepSeek Harness 用户，我希望 v2 在没有子代理时也能走通，以便两种宿主都能使用新流程。
12. 作为技能维护者，我希望阶段技能只写主路径、边缘规则按需加载，以便模型读到的正文更短、更准。

## Requirements

- **FR-001** 新登记的交付变更固定为流程版本 v2；没有版本记录的已有变更按 v1 处理，行为不变。
- **FR-002** v2 的 specify 在规格确认和分级都已记录后才能离开。
- **FR-003** v2 有界变更在规格确认后直接进入 tasks；架构型变更进入 design；有界变更退回 design 时必须升级为架构型，不能降级。
- **FR-004** v2 不经过 clarify，修订只能退回 specify、design 或 tasks。
- **FR-005** 远程跟踪器上，任务 Issue 作为 spec Issue 的子 Issue 发布，并带原生阻塞关系；归档后可以凭一次授权批量关闭本变更的全部 Issue。
- **FR-006** 本地提交授权不能免除推送、开 PR、合入各自的预览和授权。
- **FR-007** v2 的 verify 只有在双轴审阅两轴都通过时才放行；build 不要求整体审阅。
- **FR-008** v2 的 specify 和 design 阶段可以写入已登记的术语表和 ADR 路径；其他路径的写入规则不变。
- **FR-009** 安装包含固定版本的 Matt 叶子技能，与宿主内置技能重名的会被改名；被替代的 superpowers 技能保留，但只供 v1 使用。
- **FR-010** v2 阶段技能的主路径精简，边缘路径放在按需加载的参考文件中。
- **FR-011** v2 与 v1 的证据要求相同：AC→TC 映射、实际执行的回执、全量验收、绑定内容的审阅、有合入记录才能归档。
- **FR-012** 在同一宿主和模型上，使用远程跟踪器的 v2 有界变更从提出需求到第一个真实 RED 之间的人工确认次数少于 v1 基线。

## Acceptance

**Baseline & Scope：** 以本仓库合入本变更前的 `main`（`19cee27`）为 v1 基线。验收覆盖 Claude Code；DeepSeek Harness 能实跑就实跑，不能实跑的标为未测量并写明原因。不包括真实跟踪器写入、推送和合并。

```mulix-acceptance
criteria:
  - id: AC-001
    requirement: FR-001
    expected: 新登记的变更在状态中显示流程版本 v2；没有版本记录的已有变更显示 v1，并且 v1 事件序列（含 clarify）仍能从 specify 走到 archived。
  - id: AC-002
    requirement: FR-002
    expected: v2 变更缺少规格确认或分级记录时，离开 specify 的两个事件都被拒绝，拒绝信息说明下一步。
  - id: AC-003
    requirement: FR-003
    expected: 有界并已确认的 v2 变更由 design-skipped 进入 tasks；架构型变更的 design-skipped 被拒，spec-complete 进入 design；有界变更修订回 design 时被记为架构型，反向降级被拒。
  - id: AC-004
    requirement: FR-004
    expected: v2 变更没有 clarify 相关事件可用，修订目标为 clarify 时被拒，specify、design、tasks 可用。
  - id: AC-005
    requirement: FR-005
    expected: 用可控跟踪器替身发布任务时，建立子 Issue 和阻塞关系；批量关闭在归档前被拒，归档后凭一个令牌关闭全部任务和 spec Issue；令牌对应的内容变化后被拒。
  - id: AC-006
    requirement: FR-006
    expected: 记录本地提交授权后，集成目标、准备与链接操作仍要求各自的预览和令牌。
  - id: AC-007
    requirement: FR-007
    expected: v2 审阅记录缺任一轴或任一轴未通过时 verify-pass 被拒；两轴都通过且内容未变时放行；内容变化后原结论失效；v2 的 build-complete 不要求整体审阅记录。
  - id: AC-008
    requirement: FR-008
    expected: v2 变更在 specify 和 design 阶段写入已登记的术语表和 ADR 路径被放行，写入未登记路径和源码仍被拒；v1 变更不放行这些路径。
  - id: AC-009
    requirement: FR-009
    expected: 为两种宿主全新安装后，包含 9 个 Matt 叶子技能，code-review 以 two-axis-review 安装，除名字外与固定版本逐字一致；5 个被替代的 superpowers 技能仍在，description 限定 v1；从旧版本更新时不会删除它们。
  - id: AC-010
    requirement: FR-010
    expected: 每个 v2 阶段技能的 SKILL.md 不超过 80 行，引用的参考文件都存在。
  - id: AC-011
    requirement: FR-011
    expected: v2 有界变更端到端时，没有真实 RED/GREEN 回执不能 build-complete，没有全量验收回执不能 verify-pass，没有合入记录不能 archived。
  - id: AC-012
    requirement: FR-012
    expected: 配对试点中，使用远程跟踪器的 v2 有界变更从提出需求到第一个真实 RED 回执的人工确认次数少于同条件的 v1 基线；本地模式只记录，不设目标；未实跑的宿主标为未测量。
```

## Implementation Decisions

模块层面的细节见设计文档 `docs/superpowers/specs/2026-11-30-mattpocock-integration-design.md`。

- **状态与状态机：**
  - 变更状态新增钉住的流程版本，以及 v2 的规格确认和提交授权字段。
  - 状态机按流程版本选择转移表，v1 表不变。
  - v2 新增 `design-skipped`（specify → tasks）；`spec-complete` 在 v2 中进入 design。
- **审阅记录：** v2 的审阅记录增加两轴结论，内容绑定与复用规则不变。
- **跟踪器：** 发布任务时建立子 Issue 和原生阻塞关系；新增归档后的批量关闭。预览令牌机制不变，技能把预览内容作为待确认的正文。
- **写入 hook：** 根据安装时登记的领域路径，在 v2 的 specify 和 design 阶段放行写入。
- **技能资产：**
  - 新增固定版本的 Matt 叶子技能包和同步脚本，只做重名改名，不改原文。
  - superpowers 补丁层把被替代的技能限定为 v1，执行器按流程版本决定是否做最终整体审阅。
  - v2 模板按合成章节编写，v1 模板另存一份。
  - 阶段技能按主路径加参考文件重写，包装覆盖统一写"产物位置、授权和交接以本技能为准"。

## Testing Decisions

- **主测试接缝：已安装的 `mulix` CLI 在临时项目中的命令组合。** 用来验收 AC-001 至 AC-008、AC-011。断言用户可见的状态、拒绝原因和保留的历史，不断言内部调用顺序。沿用 ADR 0001 实施时的端到端 smoke 和可控跟踪器替身。
- **安装产物接缝：** 对全新安装和更新后的技能目录、模板目录做文件清单和内容比对（AC-009、AC-010），沿用现有安装资产测试。
- **真实宿主配对试点：** 验收技能行为和人工确认次数（AC-012），沿用第三批试点方法：同一宿主、同一模型、全新会话、一次性项目，只保留计数、时间和通过/失败原因。这里同时检查包装覆盖是否生效（例如原型不建仓库分支），以及首个 RED 之前的失败重试次数。

## Out of Scope

- 照搬 Matt 的编排技能（`to-spec`、`to-tickets`、`implement`、`implement-spec`、`triage`），以及多 worktree 合并执行。
- `wayfinder`、`retro`、`improve-codebase-architecture`。
- 移除仅供 v1 的 superpowers 技能（下一个大版本再做）、迁移进行中的 v1 变更。
- 为 DeepSeek Harness 增加写入 hook；认证审阅者或授权者的身份。
- 真实跟踪器写入、推送、合并，以及发布资格矩阵的扩展。

## Assumptions

- Matt skills 固定在 1.3.2 发布对应的提交上（调研时 main 为 `4bf7591`），实施时核对标签。许可为 MIT。
- 目前只有 `code-review` 与受支持宿主的内置技能重名。
- GitHub 提供 sub-issue 和 blocked-by 的 API；GitLab 用 linked issues 表达阻塞关系。
- 领域路径由 `setup-mulix` 写入 `.mulix/domain.json`；文件缺失时不额外放行。

## Clarifications

### Session 2026-11-30

- Q: 主要目标？ → A: 以降摩擦为主；Matt 的能力只在能替代现有步骤或降低摩擦时引入。
- Q: 哪些不能动？ → A: 验收内核不动；阶段的走法和确认方式可以调整；阶段名沿用 Mulix。
- Q: 改动范围？ → A: 可以改 CLI 状态机和 guard，但必须兼容已有变更。
- Q: 宿主？ → A: Claude Code 一等；DeepSeek Harness 必须能走通，可以降级。
- Q: 怎么集成 Matt skills？ → A: 内嵌叶子技能，编排技能只吸收做法；不依赖外部插件。
- Q: specify 与 clarify？ → A: v2 先问后写，clarify 只保留给 v1 变更。
- Q: 规格内容？ → A: 合成 Matt 的 to-spec 与 Mulix 的验收章节，SC 指标可选，允许写实现决策。
- Q: 术语表和 ADR 何时写？ → A: specify 和 design 期间随时写，属于该变更的交付内容。
- Q: ADR 格式？ → A: 采用 Matt 格式；ADR 0003 取代并删除 ADR 0001。
- Q: 有界变更的 design？ → A: 获批规格即短设计，跳过 design；分级只升不降。
- Q: 任务卡粒度？ → A: 写到模块和接口层面，不附分步代码；测试用例落在已确认的测试接缝上。
- Q: 整体审阅次数？ → A: 只在 verify 做一次双轴审阅；保留 SDD 逐个任务的审阅。
- Q: 提交策略？ → A: build 开始时一次授权本地按任务提交；推送、PR、合入各自授权。
- Q: 怎么适配 Matt 的技能？ → A: 包装为主，不改原文，只在重名时改名。
- Q: 第一版要不要额外加 Matt 的其他能力？ → A: 不加；`retro` 列为后续候选。
- Q: 进行中的变更？ → A: 钉住流程版本，已有变更按 v1 走完，不迁移。
- Q: 怎么验收本变更？ → A: 同一宿主、同一模型的配对试点，主要指标是首个真实 RED 之前的人工确认次数，完整证据链必须保留。
- Q: 新旧技能重复触发？ → A: 被替代的 superpowers 技能的 description 限定为只供 v1 使用。
- Q: 重名改名？ → A: `code-review` 安装为 `two-axis-review`。
