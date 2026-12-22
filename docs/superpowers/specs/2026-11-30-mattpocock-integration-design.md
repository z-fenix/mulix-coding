# 交付流程 v2：结合 Matt Pocock skills 的设计

> **历史记录。** 写于旧流程，记录当时的做法。现在的流程见 [ADR 0018](../../adr/0018-one-flow-on-matts-skills.md)。

**日期：2026-11-30 · 决策见 [ADR 0003](../../adr/0003-delivery-flow-v2.md)，规格草稿见 [`docs/specs/adr-0003-delivery-flow-v2.md`](../../specs/adr-0003-delivery-flow-v2.md)。**

本文把 2026-11-30 的 grilling 共识落到模块层面，作为拆分任务的输入。上游调研基于 `mattpocock/skills` 的 1.3.2（调研时 main 为 `4bf7591`）和本地缓存 `49dd158`。

## 1. 目标与不变量

**目标：** 减少从需求到第一个真实 RED 之间的人工确认和停顿，并缩短技能正文。Matt 的能力只在能替代现有步骤或降低摩擦时引入。

**不变的验收内核：**

- FR→AC（`mulix-acceptance`）、AC→TC（`mulix-tests`）。
- 由 CLI 实际执行产生的 RED/GREEN/CHECK 回执。
- verify 跑全部必跑套件，生成最终回执。
- 审阅通过绑定实际审阅的内容和验收口径。
- 有合入记录才能归档。
- 探索与晋升规则，ADR 0002 的门禁快照。

阶段名沿用 mulix 的；v2 只改变阶段怎么走和在哪里停。

## 2. 技能来源对照

### Matt Pocock skills

| 技能 | 处理 | 在 mulix 中的落点 |
|---|---|---|
| `grilling` | 内嵌 | specify 追问；架构型 design 的未决问题 |
| `domain-modeling` | 内嵌 | specify、design 期间更新术语表和 ADR |
| `codebase-design` | 内嵌 | 架构型 design：深模块、接缝 |
| `tdd` | 内嵌 | build：只在已确认的测试接缝上写测试 |
| `code-review` | 内嵌，改名 `two-axis-review` | verify：Standards + Spec 双轴审阅 |
| `diagnosing-bugs` | 内嵌 | verify-fail 和调试 |
| `prototype` | 内嵌 | 探索（放在 scratch，不建仓库分支） |
| `research` | 内嵌 | 探索、specify 查事实（笔记放在 scratch） |
| `pr` | 内嵌 | archive：PR 正文 |
| `grill-with-docs` | 吸收 | `mulix-specify` 依次调用 `grilling` 和 `domain-modeling` |
| `to-spec` | 吸收 | `mulix-specify`：先问后写、确认测试接缝、写作时不再追问 |
| `to-tickets` | 吸收 | `mulix-tasks`：完整竖切、单个全新上下文可完成、先 prefactor、`Blocked by`、拆分确认 |
| `implement` | 吸收 | `mulix-build`：每个任务用全新上下文（inline 时 `/clear` 后再 `mulix handoff`） |
| `ask-matt` | 吸收 | `mulix-using`：阶段边界规则 |
| `triage`、`setup-matt-pocock-skills` | 已吸收 | intake 和 `setup-mulix`（`docs/agents/*`） |
| `handoff` | 不内嵌 | 由 `mulix handoff` 承担 |
| `implement-spec` | 不采用 | 多 worktree 合并与单检出的 hook 上下文冲突 |
| `wayfinder`、`retro`、`improve-codebase-architecture` | 第一版不采用 | `retro` 列为后续候选 |

### 内嵌的 superpowers

- **保留：** `verification-before-completion`、`subagent-driven-development`、`executing-plans`、`finishing-a-development-branch`、`using-git-worktrees`、`dispatching-parallel-agents`、`receiving-code-review`、`writing-skills`、`diagnosing-superpowers`。
- **仅供 v1：** `brainstorming`、`writing-plans`、`test-driven-development`、`requesting-code-review`、`systematic-debugging`。description 改为只在 v1 阶段技能点名时使用，下一个大版本移除。
- **执行器按流程版本区分：** v2 下 `executing-plans` 不做最终整体审阅；SDD 保留逐个任务的审阅，去掉最终整体审阅。TDD 使用阶段技能点名的那个技能。这两处通过现有 superpowers 补丁层实现。

## 3. v2 阶段流程

| 阶段 | 做法 | 人工确认 | 出口事件 |
|---|---|---|---|
| specify | `grilling` + `domain-modeling` 问完 → 分级 → 按 v2 模板写规格 → 远程模式下以 dry-run 内容呈现 | 确认规格一次，同时算发布授权；有界变更同时算设计批准 | 架构型：`spec-complete` → design；有界：`design-skipped` → tasks |
| design | 仅架构型：`grilling` + `codebase-design` → `.runtime/<change>/specs/` 下的完整设计 → builder check | 审阅设计文件 | `design-approved` |
| tasks | 按 to-tickets 规则切片，使用 v2 任务卡；远程模式下发布为 spec Issue 的子 Issue，并设置原生阻塞关系 | 有界：自查后确认发布一次；架构型：确认拆分，同时算发布授权 | `tasks-complete` |
| build | `/clear` 后 `mulix handoff`；`tdd` + SDD 或 inline；台账与回执照常 | 一次性授权在变更分支上按任务本地提交 | `build-complete` |
| verify | `mulix verify` 跑全量；`two-axis-review` 审 `<base>...HEAD`，只有存在未提交内容时才用 `review-package --worktree` | 审阅结论（每轴一个全新子代理） | `verify-pass` / `verify-fail` |
| archive | finishing 菜单；`pr` 正文的 Evidence 引用回执和报告；核对合入记录；归档后批量关闭 Issue | 合入方式与目标、归档确认、批量关闭授权 | `archived` |

**上下文边界**（写入 `mulix-using`）：specify 到 tasks 尽量留在同一个上下文里。build 开始时 `/clear`，再用 `mulix handoff` 恢复。审阅一律交给全新子代理。按 Matt 的顺序选择处理方式：继续 → `/clear` → handoff → 子代理 → compact。

## 4. CLI 变更

### 4.1 状态

- 新字段 `workflow`：`mulix new` 写入 `v2`；缺少该字段的已有 state 按 `v1` 处理。和 `artifact_layout` 一样钉住，不可修改。
- v2 新字段：`spec_approved`（规格确认）和 `commit_authorized`（build 的一次性提交授权）。v2 的 `design_track` 在 specify 内记录。
- 本地记录不认证人的身份，这一点与现有审批字段相同。

### 4.2 状态机

- 增加 `flow.TableFor(workflow)`，v1 表保持不变。
- v2 表：
  - `spec-complete`：specify → design。guard 要求 `spec_approved`、`design_track=architectural`，以及现有的规格产物、验收和修订检查。
  - `design-skipped`：specify → tasks。guard 同上，但要求 `design_track=bounded`。命名沿用 v1 的 `clarify-skipped`。
  - `design-approved`、`tasks-complete`、`build-complete`、`verify-*`、`archive-feedback`、`archived`：沿用原 guard。
- v2 的 `mulix amend` 目标只有 `specify`、`design`、`tasks`。有界变更退回 design 时必须同时升级为架构型；拒绝降级。

### 4.3 审阅记录

- v2 的 `mulix-review` 块增加 `axes`：

  ```mulix-review
  reviewer: <两轴审阅会话引用>
  result: approved
  axes:
    standards: approved
    spec: approved
  blocking: []
  ```

- v2 的 `review-approval-current` 要求两轴都为 approved，并与 `result` 一致。v1 的记录格式不变。
- 内容绑定与复用规则不变。

### 4.4 跟踪器

- `tracker publish tasks` 把任务 Issue 建为 spec Issue 的子 Issue，并用原生阻塞关系表达 `Blocked by`：GitHub 用 sub-issue 和 blocked-by，GitLab 用 linked issues。不打 triage 标签。
- 新增 `mulix tracker close --all --change ID`，仅在 `archived` 之后可用：dry-run 列出全部任务和 spec Issue，一个令牌批量关闭。v2 技能不再在 build 中逐个关闭任务。
- dry-run 和 `--expect` 令牌机制不变。技能把 dry-run 内容当作待确认的正文呈现，人的一次确认同时作为发布授权。

### 4.5 写入 hook

- `setup-mulix` 写入 `.mulix/domain.json`，例如 `{"glossary": ["docs/GLOSSARY.md"], "adr_dirs": ["docs/adr"]}`，路径取自 `docs/agents/domain.md` 指向的位置。
- v2 变更在 specify 和 design 阶段放行对这些路径的 Write/Edit。文件缺失时不额外放行；v1 变更行为不变。
- hook 仍然不是安全沙箱，Bash 等写入方式不受拦截。

## 5. 资产与安装

- **`assets/mattpocock/`**：`LICENSE`（MIT）、`VERSION`（标签和提交），以及 `skills/` 下的 9 个叶子技能。
- **`scripts/sync-mattpocock.sh`**：
  - 在暂存目录取固定提交，复制 9 个技能目录。
  - 只把 `code-review` 的目录名和 frontmatter `name` 改成 `two-axis-review`，其余内容逐字保留。
  - 对指向未内嵌技能的引用（例如 `/handoff`、`/to-spec`）只做报告，不改文本；这些交接由阶段技能覆盖。
  - 重复生成必须得到相同的文件清单。失败时不动已有资产。
- **安装：** 与 superpowers 一样以不带前缀的名字装到 Claude Code 和 DeepSeek Harness 的技能目录，并纳入受管资源和安全更新。`mulix update` 不删除仅供 v1 的 superpowers 技能。
- **模板：**
  - v2 的 `spec-template.md` 按合成章节编写：Problem、Solution、User Stories、Requirements、Acceptance、Implementation Decisions、Testing Decisions、Out of Scope、Assumptions、Clarifications；SC 指标可选。
  - v2 的 `issue-task-template.md`：Files and interfaces 只写到模块和接口层面，不附分步代码。
  - v1 模板移到 `.mulix/templates/v1/`，供进行中的 v1 变更使用。
  - guard 只检查 `mulix-acceptance` 和 `mulix-tests` 块，因此模板改动不影响 guard。
- **阶段技能重写：**
  - 每个 SKILL.md 只写 v2 主路径，目标 60 行，上限 80 行。
  - v1 流程、远程同步、变更修订、晋升、legacy 布局下沉到 `references/`。
  - `mulix-clarify` 的 description 改为只用于 v1 变更。
  - 包装覆盖统一写为"产物位置、授权和交接以本技能为准"。

## 6. 人工确认点估算

以有界、远程跟踪器的变更为例，统计从提出需求到第一个真实 RED 之间的人工确认，不计追问的问答。实际数字由配对试点测得。

| | v1 | v2 |
|---|---|---|
| 规格 | 发布授权 1 | 确认即发布 1 |
| 澄清 | 远程正文编辑授权 + 快照确认 2（或同意跳过 1） | 0（已并入 specify） |
| 设计 | 设计批准 1 | 0（规格即短设计） |
| 任务 | 发布授权 1 | 确认发布 1 |
| 构建 | 执行方式 0（有界默认） | 提交授权 1 |
| **合计** | **4–5** | **3** |

本地 Markdown 模式下，v1 约为 1–2 次（跳过同意、设计批准），v2 为 2 次（规格确认、提交授权）。v2 在这里不一定更少，节省主要体现在少了一个阶段、少了重复的设计文件，以及 build 中不再逐次授权提交。试点需要分别记录两种模式。

## 7. 宿主

- **Claude Code：** 双轴审阅、SDD 和 builder check 使用全新子代理。
- **DeepSeek Harness：** 没有子代理时在当前会话中按顺序执行两轴审阅；没有写入 hook，依靠技能纪律，CLI guard 照常生效。不因 DSH 的限制改变设计。

## 8. 兼容

- 已有变更按 v1 完整走完：clarify、有界设计文件、v1 模板和 superpowers 技能都保留，不迁移、不改 ID。
- preset 覆盖按模板名生效；v1 模板换目录后，需要核对已有 preset 的解析结果（见第 10 节）。

## 9. 建议实施切片

正式拆分在 tasks 阶段按 to-tickets 规则进行。下面是依赖顺序上的建议：

1. **流程版本与 v2 状态机**（prefactor）：`workflow` 字段、`TableFor`、`design-skipped`、修订目标、v1 回归。
2. **v2 双轴审阅记录**：`axes` 字段与 guard。
3. **领域路径写入**：`.mulix/domain.json`、setup 写入、hook 放行。
4. **跟踪器**：子 Issue、阻塞关系、`close --all`。
5. **内嵌 Matt 叶子技能**：同步脚本、改名、安装与更新兼容。
6. **superpowers 补丁**：5 个技能仅供 v1、执行器按版本区分。
7. **v2 模板与阶段技能重写**：依赖 1–6。
8. **配对试点与 README**。

## 10. 风险

- **包装覆盖失效：** 模型可能照子技能原文行事，例如 `prototype` 去建分支。试点要专门检查。
- **任务卡变粗后的执行质量：** 较弱模型（以往试点用 DeepSeek Flash）在只有模块级任务卡时可能更难执行。试点需记录首个 RED 之前的失败重试次数。
- **上游变化：** Matt 上游改动频繁。固定版本、只改名不改文本，可以降低像 superpowers 7.0.2 那样补丁失配的概率。
- **v1/v2 并存：** 技能文本和测试矩阵翻倍，下一个大版本移除 v1 时一并收回。
- **preset：** v1 模板换目录后，已有 preset 的覆盖解析可能受影响，需要回归测试。
