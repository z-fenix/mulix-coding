# 跟踪器项目的交付变更自主发布、提交和关闭 Issue

[ADR 0003](0003-delivery-flow-v2.md) 把同一份内容上的确认合并为一次，但仍要求每个外部动作分别授权，并因为 Matt Pocock 的编排技能会自行发布、提交和关闭工单而否决照搬他的流程。#51 之后的远程重跑显示，v2 剩下的确认里，内容确认之外的授权（提交授权、归档后关闭 Issue、修订时编辑已绑定 Issue）只是在重复已经确认过的内容。决定：setup 选用 GitHub 或 GitLab 跟踪器时，项目默认开启自主；此后登记的**交付变更**固定为**自主变更**，agent 自行发布、同步和关闭它的 Issue，并在变更分支上按任务本地提交。推送、开 PR 和合入仍分别授权。

## 约定

- **内容仍要确认。** 规格确认一次，任务拆分确认一次粒度和阻塞关系；修订后的规格或任务正文也要确认。自主去掉的是这些确认之外的单独授权：确认之后直接发布或同步，令牌照旧绑定内容；只在有人看预览时分 dry-run 和 expect 两步，见 [ADR 0010](0010-lighter-delivery-flow.md)。
- **提交。** 自主变更登记时即具备提交授权，build 按任务在变更分支上提交，不再询问；人可以用 `mulix state set commit_authorized false` 收回。
- **关闭。** 绑定 Issue 随 PR 合入由平台关闭；归档成功后直接补关其余 Issue、发总结评论，有遗留事项时建汇总 Issue，见 [ADR 0009](0009-matt-shaped-issues-and-acceptance-mapping.md)。Issue 关闭仍不证明验收或合入（[ADR 0002](0002-tracker-and-acceptance-evidence.md)）。
- **固定在变更上。** 设置记在 `.mulix/tracker.json`，`mulix new` 把它固定进变更，与**流程版本**的做法相同；之后改项目设置只影响新变更。setup 对同一目标的重跑保留已记录的选择，`--autonomy off` 关闭。Markdown 跟踪器没有 Issue，不开启自主。
- **证据链不变。** 回执、**门禁快照**、**双轴审阅**和**合入记录**的要求不变，`--force` 仍只用于恢复。

## Considered Options

- **保持 ADR 0003 的逐项授权。** 每个外部动作都有人把关，但这些授权确认的是已经确认过的内容，增加等待而不增加信息。
- **连推送、开 PR 一起自主（Matt 的 `implement-spec` 会推送并开草稿 PR）。** 推送和 PR 让工作对他人可见，影响超出本地和本变更的 Issue，维护者决定仍由人确认。
- **所有项目默认开启。** 本地 Markdown 项目没有 Issue 可发布，也没有远程协作的等待成本；只在选用 GitHub 或 GitLab 时开启。

## Consequences

- 项目记录的 **CLI 契约**升到 2：旧版 mulix 会把新字段当作未知字段拒绝，契约让它给出明确原因。
- 自主变更在 Issue 上的写入不再有逐次的人工授权记录，追溯依赖确认的内容、令牌和跟踪器自身的历史。

术语见 [Mulix 术语表](../GLOSSARY.md)。
