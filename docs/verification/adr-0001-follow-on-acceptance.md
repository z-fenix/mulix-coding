# ADR 0001 后续工单验收记录

> **历史记录。** 写于旧流程，记录当时的做法。现在的流程见 [ADR 0018](../adr/0018-one-flow-on-matts-skills.md)。

首次验收候选：`c65d07ab36bb81eb30e26f38a03d5502abd2bd79`，基线：`31e3283d0d5a20e19985b5dbebc2a101db4b3e4c`。首次验收时 [z-fenix/mulix-coding#9](https://github.com/z-fenix/mulix-coding/pull/9) 尚未合入。各段结果来自所注明版本的独立干净副本与临时项目，不包括共享工作区的未提交改动。

## 已验证

- **[工单 3：有界接手](https://github.com/z-fenix/mulix-coding/issues/3)。** 真实 Claude Code CLI 2.1.332 的新会话从磁盘读取已批准的短设计和规格，自查计划后进入 Build，选择 `inline`，无追加人工决定，执行 `TestCompactLabel` 并产生真实 CHECK 回执（`eedb43b6…`）。另一会话提出改变既有预期值时停在 Tasks，要求重新确认，既未写计划也未改状态。第三个会话把一行公开选项改名归为 `architectural`，未自批设计。CLI 对照拒绝无计划的 Tasks 退出。正常接手中三次未预授权的帮助或脚本探测被宿主拒绝；使用预授权的 Bash 调用已安装助手后取得回执，不算人工审批。
- **[工单 4：独立审阅](https://github.com/z-fenix/mulix-coding/issues/4)。** [CLI 对照](../../internal/cliutil/content_review_test.go)通过：内容变化后，新测试通过也不能用旧审阅放行；新审阅恢复正常验证。只换提交号且内容不变时保留审阅，但须更新测试回执。[口径绑定对照](../../internal/quality/review_test.go)还覆盖验收映射和设计变化。
- **[工单 6：原变更修订](https://github.com/z-fenix/mulix-coding/issues/6)。** [阶段与历史](../../internal/cliutil/amendment_migration_test.go)和[修订后重验](../../internal/cliutil/amendment_cmd_test.go)通过：保留变更 ID；拒绝非法回退和已归档修订；保留未受影响回执并令受影响证据失效。交付目标是否相同仍由批准修订的用户确认，不由 CLI 推断。
- **[工单 7：本地合入核对](https://github.com/z-fenix/mulix-coding/issues/7)。** [真实 Git 临时仓对照](../../internal/cliutil/integration_cmd_test.go)通过：快进可归档；非快进需要审阅和验证实际合并结果；缺合入或目标不匹配时拒绝。
- **[工单 8：待合入反馈](https://github.com/z-fenix/mulix-coding/issues/8)。** 已安装 Mulix CLI 与本地只读平台记录的完整试验通过：已链接而未合入时拒绝归档；反馈把同一变更退回 Build，原准备记录保留为历史；真实任务检查和最终套件重跑仍不能替代新审阅；重新准备后，只有目标与已验收候选匹配且平台报告实际 squash 合入才归档。试验未修改真实平台。**首次宿主验收未完成**：当时两次真实 Claude Code 试跑都在执行回退前触及单次预算，停在 Archive，不计通过。后续通过的复验见「主分支复验」。DSH 跳过。

## 工单 5：原候选的范围反例

[现有测试](../../internal/scaffold/runtime_artifacts_test.go)验证了未提交改动可展示，Git 索引和 HEAD 不被修改。额外对照在临时仓删除一个交付文件、新增一个未跟踪交付文件，同时修改一个不属于候选的已跟踪文件。已安装的 `review-package --worktree` 显示了正确的删除，只列出未跟踪文件的路径，且**把无关已跟踪文件的正文纳入同一个审阅包**。Git 状态未变。这是候选范围的缺口，不是提交问题。

完整审阅须让所展示内容与绑定的候选一致。不能只过滤审阅包、仍用全工作区的指纹批准未展示内容；工作区范围无法确认时也不应形成通过结论。上述反例来自未修复的原候选。

## 工单 5：本地修复复验

基于 `c65d07a` 的本地补丁，已安装的 `review-package --worktree` 必须在 `--` 后给出批准计划中的精确路径。相对交付基线或当前 HEAD 有额外改动时拒绝生成，只报告路径；不能完整核对的 Git 隐藏、归一化或忽略输入也拒绝。已提交区间原调用不变。

- **反例先失败。** 原助手会输出混合工作区，也会略过还原到基线、被 Git 归一化和被忽略的候选输入。初次重验还发现本次变更自己生成的状态和验收报告会误触发拒绝；最终版本只排除当前变更那两项本地记录，不豁免整个运行目录。
- **通过的工作候选。** 定向回归确认审阅包展示实际修改、删除和未跟踪新增的内容，不用索引中的中间版本替代当前文件。明确范围、已暂存范围外改动、保留旧审阅包、链接工作树元数据保护均有对照；生成过程不创建提交、不暂存、不切分支。
- **已安装 CLI 端到端。** 临时项目的混合范围被拒绝且旧包不变；只改同一未跟踪交付文件，套件重跑通过仍不能使用旧审阅。新包展示更新后的字节，新审阅恢复 `verify-pass`，两版审阅包分别保留。Git HEAD 和暂存内容未变。

- **最终精确补丁（Linux amd64）。** `cad9473742a4…` 通过本地原生资格检查：根和示例模块全量 Go 测试、vet、race、Python、脚本/资源检查、安装升级及 e2e、sessions、update smoke。根覆盖 `6434/7725`，比较基线 `31e3283` 为 `5040/6200`。这是未提交补丁的本地证据，不是新 GitHub CI、六平台发布资格或 Claude Code/DSH 模型宿主复验。

## 回归与交付状态

- 候选的根模块和示例模块全量 Go 测试、阶段 smoke、会话绑定 smoke 通过。17 项工单定向用例通过；工单 5 的独立反例不在原有测试覆盖内。
- [GitHub P1](https://github.com/z-fenix/mulix-coding/actions/runs/46160676340) 的六个原生平台、构建与 `P1 required` 通过。普通 PR 不运行扩展压力/模糊测试，该项跳过。
- 首次验收时工单仍开启。工单 5–7 依赖工单 4，工单 8 依赖工单 6、7；自动化对照通过不清除跟踪器依赖。

## 主分支复验：`c07c6ebe`

- **合入已核实。** [z-fenix/mulix-coding#9](https://github.com/z-fenix/mulix-coding/pull/9) 已合入 `main`（结果 `a021c73`）；[z-fenix/mulix-coding#11](https://github.com/z-fenix/mulix-coding/pull/11) 已合入，工单 5 的 `e7fe186` 及后续原生兼容修复 `ce31bca` 都是当前 `main` 的祖先。检查时工单 2–8 仍开启。
- **工单 6–8 的 CLI 复验通过。** 在确切的 `c07c6ebe64f556a0d7cb06f9cc1379874cec595e` 干净副本运行 14 项定向用例。安装该版本后，用临时仓和只读平台记录重跑工单 8：待合入时拒绝归档；反馈退回同一变更的 Build；新的测试回执不能替代失效审阅；只在匹配的 squash 合入记录出现后归档。
- **原预算的宿主试跑未通过。** 新会话实际调用已安装的 `mulix-archive`，`guard archive-feedback` 通过。回退命令已提出但未得到执行结果，进程报告 `error_max_budget_usd`；原变更仍停在 Archive，未登记新变更。该次不计为通过。
- **授权上限 `$0.80` 的真实宿主重验通过。** 使用同一 `c07c6ebe` 候选，在隔离项目的新会话中，已登录的 Claude Code CLI 2.1.332 实际调用安装后的 `mulix-archive` 并成功执行 `archive-feedback`。同一变更从 Archive 回到 Build，旧合入准备保留为历史，没有新建变更、改源文件或暂存。宿主正常退出（`0`，23 轮），CLI 估算用量约 `$0.46`。
- **宿主回退后的确定性对照通过。** 同一临时项目取得新的测试回执；仅重跑测试仍拒绝旧审阅，取得新审阅后恢复验证。待合入时仍拒绝归档，收到匹配的受控 squash 合入记录后才归档。无真实平台写入；DSH 保持跳过。
- **CI 与交付边界。** 读取[该提交的 P1 运行](https://github.com/z-fenix/mulix-coding/actions/runs/46265562382)时，六项原生检查三项通过、三项仍在运行，聚合结果尚未给出。没有把合入或本地回归当成发布资格。复验过程未修改产品代码、推送或关闭工单。
