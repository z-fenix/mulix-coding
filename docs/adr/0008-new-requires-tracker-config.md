# mulix new 要求跟踪器配置

`setup-mulix` 总会记录一个跟踪器（markdown、github 或 gitlab），只有跟踪器配置出现之前就安装的项目没有 `.mulix/tracker.json`。在这类项目里，`mulix new` 曾登记一种没有任何技能能推进的变更：规格和任务没有固定的路径，合并计划的模板也已删除。决定：没有跟踪器配置时 `mulix new` 拒绝登记，提示先运行 `setup-mulix`。

## 约定

- **拒绝，不默认。** 没有 `.mulix/tracker.json` 时，`mulix new` 在分配变更标识之前就失败，提示运行 `setup-mulix` 选择跟踪器：markdown 只在本地，不需要网络。mulix 不替项目隐式选定跟踪器。
- **新变更不碰 docs 目录。** `mulix new` 只建 `.mulix/.runtime/<change>/`；分配标识时仍避开 `docs/specs/` 和 `docs/changes/` 里旧变更占用的名字。

## Considered Options

- **没有跟踪器配置时用单文件布局（原做法）。** 规格在 `docs/specs/<change>/`，全部任务合在一份 `tasks.md`。登记出来的变更没有技能能写它的规格和计划。这种布局只属于 v2 及更早的变更，[ADR 0018](0018-one-flow-on-matts-skills.md) 之后 mulix 不再读取它。
- **没有跟踪器配置时也固定原生路径。** 要么新增一种没有跟踪器的布局，带自己的校验、守卫和技能分支；要么隐式绑定 markdown，替项目选了一个用户没在 setup 里选过的跟踪器。

## Consequences

- 跟踪器配置出现之前安装的项目，要先运行一次 `setup-mulix` 才能登记新变更。

术语见 [Mulix 术语表](../GLOSSARY.md)。
