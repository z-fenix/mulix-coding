# Issue 按 Matt Pocock 的格式和 timeline 发布，验收用例在 verify 映射

mulix 发布的 Issue 是机器产物：标题形如 `Mulix task-3: 2026-10-14-add-login`，正文原样带着 HTML 注释、模板说明、`mulix-acceptance` 与 `mulix-tests` 两个 YAML 块和本地路径；从创建到归档时一次性关闭，中间没有任何事件。每张任务卡还要在 tasks 阶段预先设计测试用例（given/when/then、测试名、文件），实现之前就得定下测试身份，和 `tdd` 在实现时确定测试的做法重复。决定：规格和任务的 Issue 按 Matt Pocock `to-spec`、`to-tickets` 的命名、分节和 timeline 发布，本地文件就是 Issue 的标题和正文；tasks 不再设计用例，build 的回执在运行时登记测试，verify 把每条验收标准对应到实际运行的测试，形成**验收映射**。**门禁快照**、回执和**双轴审阅**不变。

## 约定

- **所见即所发。** 本地文件第一行 H1 是 Issue 标题，其余是正文；mulix 只在正文前加绑定标记，任务再加生成的 `## Parent`。模板说明写在技能里，不进文件。门禁快照同时核对标题和正文，远程改了标题也算漂移，用 `tracker preview` 和 `apply` 同步回本地。
- **标题。** 规格写 `Spec: <结果的名词短语>`；任务写 `<领域>: <落地后成立的行为>`，用陈述句，不带任务编号或变更标识。**任务标识**取自文件名和绑定标记。分节标题用 Matt 的英文原文，内容用项目语言和术语表的词。
- **规格分节。** 依次为 `Problem Statement`、`Solution`、`User Stories`、`Acceptance criteria`、`Implementation Decisions`、`Testing Decisions`、`Out of Scope`、`Further Notes`（其下 `### Assumptions` 记分级依据和记账决定），正文首行写变更标识和分级。不再有 FR：每条验收标准写成 `- **AC-001** (US 2) …`，挂到用户故事上，每条用户故事至少一条。不再有 Baseline & Scope 块和 Clarifications：交付边界和排除项写进 Out of Scope，阻断门禁写进 Further Notes，长期有效的决定写进术语表或 ADR。
- **任务分节。** 依次为 `## Parent`（规格标题和 Issue 号，由 mulix 生成）、`## What to build`（用户视角的端到端行为，需要时写**测试接缝**、模块级接口和要协调的共享资源）、`## Acceptance criteria`（`- [ ] AC-002 <规格原文>`）、`## Blocked by`（阻塞任务的标题，没有时写 `None (can start immediately)`）。mulix 校验：验收标准编号存在、原文与规格一致、每条至少被一个现行任务覆盖；阻塞标题与某个现行任务的 H1 完全一致且不重名，并据此建原生阻塞关系。任务不写测试用例、文件路径或分层步骤。
- **Timeline。** 发布时规格和任务都打 `ready-for-agent`（setup 在项目缺这个标签时创建），任务挂成规格的 sub-issue（GitLab 用关联链接）并建 blocked-by。中途不发评论，修订直接改正文。**退役任务**在修订确认后以 not planned 关闭，留一句由哪个任务取代。PR 正文为规格和每个现行任务写 `Closes #N`，合入时由平台关闭；归档核对**合入记录**后补关仍开着的 Issue，各附 `Landed in <sha> (PR #X)`，再在规格 Issue 上发一条总结评论：每个任务由哪里合入，遗留事项在哪里。有判断类发现或豁免时，另建一个 `needs-triage` 的 Issue 汇总，正文用文字写 `## Parent`，不挂 sub-issue。非自主变更的这些写入由归档时的一次授权覆盖。Markdown 跟踪器没有这些事件。
- **验收用例在 verify 映射。** tasks 不设计用例。build 按**切片**取 RED 再取 GREEN（非代码任务和登记前已交付的行为取 CHECK），测试身份在 `mulix test run` 时传入并记进回执，见 [ADR 0011](0011-slice-evidence.md)。verify 在报告里写验收映射，可以引用任何套件实际执行的测试，不要求经任务登记，见 [ADR 0015](0015-honest-verification-evidence.md)；`mulix verify` 跑完套件后逐条判定，任一验收标准没有通过的映射测试即失败，退回 build 补测试。Spec 轴审映射到的测试是否真的断言了对应的验收标准。verify 仍不写源码。
- **轻量变更不发布 Issue。** 它的规格只写四节，验收标准不挂用户故事，也不建规格或任务 Issue，见 [ADR 0016](0016-light-changes.md)。验收映射照旧。
- **固定在新布局上。** 新变更固定为 `runtime-issues-v2` 布局；**流程版本**仍是 v2，阶段和事件不变。mulix 拒绝 `runtime-issues-v1` 布局上的变更：未归档的提示用旧版 mulix 走完或用 `mulix new` 重新登记，已归档的只能用旧版读取，和 [ADR 0007](0007-retire-workflow-v1.md) 退役 v1 的做法一致。

## Considered Options

- **渲染发布：本地保留 YAML 等机器数据，发布时渲染出干净正文。** 远程改动没法无损写回本地，`tracker apply` 要重做，也和 [ADR 0002](0002-tracker-and-acceptance-evidence.md) 中 Issue 正文是权威来源相冲突。
- **保留 FR→AC。** FR 大多在复述用户故事，多写一层；把覆盖校验挂到用户故事上，同样由机器完成。
- **任务自由写验收标准，只引用编号。** 会出现两套验收口径，verify 不知道以哪套为准。
- **正文不写 Blocked by，只靠原生关系（Matt 1.3.2 的做法）。** 阻塞关系要另记在状态里，Markdown 跟踪器另用一套格式；草稿阶段也不知道兄弟任务的 Issue 号，发布令牌又绑定草稿，没法事后补号。
- **只是不发布用例，本地照旧在 tasks 预先设计。** 实现之前确定测试身份的成本还在，只是换了地方。
- **在 verify 里补写验收测试。** 要放开 verify 的源码写入，写测试的和审阅的混在一起，见 [ADR 0006](0006-verify-test-then-review.md)。
- **归档时统一关闭，不留评论（原做法）。** Issue 的关闭者不是合入它的 PR，timeline 看不出工作在哪里落地。
- **遗留事项只列在 PR 的 Evidence 里（ADR 0006 原约定）。** 合入之后就沉在 PR 里，没有可跟踪的去处。
- **新旧布局并存，或提供迁移。** 两套模板、解析和快照规则要并行维护；迁移要把没人确认过的正文当作已确认。

## Consequences

- 项目记录的 **CLI 契约**升级：旧版 mulix 读不懂新布局，契约让它说明原因。
- Issue 关闭仍不证明验收或合入；总结评论和 `Landed in` 只是记录，验收看回执和审阅。
- 跟踪器客户端要新增评论、加标签、建 Issue 和以 not planned 关闭的写入。
- 验收标准的原文在规格和任务里各有一份，靠校验保持一致；修订时两处一起改。

术语见 [Mulix 术语表](../GLOSSARY.md)。
