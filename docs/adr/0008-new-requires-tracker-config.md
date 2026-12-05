# mulix new 要求跟踪器配置，单文件任务布局只留给已有变更

[ADR 0007](0007-retire-workflow-v1.md) 退役 v1 时保留了**单文件任务布局**，因为没有 `.mulix/tracker.json` 的项目仍用它登记 v2 变更。但能写这种布局的只剩 `mulix new`：它在这类项目里登记的变更 `spec_path` 和 `tasks_dir` 都为空，而 specify 技能把规格写到固定的 `spec_path`，tasks 技能把任务卡写进固定的 `tasks_dir`，合并计划用的 `tasks-template.md` 也已删除。这样登记的变更没有任何技能能推进。`setup-mulix` 总会记录一个跟踪器（markdown、github 或 gitlab），只有跟踪器配置出现之前就安装的项目会走到这里。决定：没有跟踪器配置时 `mulix new` 拒绝登记，提示先运行 `setup-mulix`；单文件任务布局不再新建，已有变更照常可读，能走完的继续走完。

## 约定

- **拒绝，不默认。** 没有 `.mulix/tracker.json` 时，`mulix new` 在分配变更标识之前就失败，提示运行 `setup-mulix` 选择跟踪器：markdown 只在本地，不需要网络。mulix 不替项目隐式选定跟踪器。
- **已有变更照常可读。** 单文件任务布局的状态校验、`state set` 的 `spec_path`、`tasks_path` 和 `report_path`，以及合并计划的解析器、复选框进度和守卫都保留，已过 tasks 阶段的变更按原计划走完。
- **未过 tasks 的重新登记。** 仍在 specify、design 或 tasks 的单文件变更没有计划模板。specify 技能遇到空的 `spec_path`、tasks 技能遇到空的 `tasks_dir` 时停下，请人运行 `setup-mulix` 并用 `mulix new` 重新登记，已确认的内容照搬过去。例外：`tasks_path` 指向的合并计划已经写好时，tasks 阶段照常过门禁，之后按原计划走完。
- **新变更不碰 docs 目录。** `mulix new` 只建 `.mulix/.runtime/<change>/`，不再创建 `docs/specs/<change>/` 或 `docs/changes/<change>/`；分配标识时仍避开已有单文件变更占用的名字。

## Considered Options

- **保留单文件任务布局作为未配置项目的默认（ADR 0007 的约定）。** 登记出来的变更没有技能能写它的规格和计划，要恢复合并计划模板和每个阶段技能的单文件分支。
- **把单文件项目迁移到 markdown 跟踪器布局。** 回执绑定规格和计划的路径与摘要，搬动文件会让证据失效；状态本身禁止改换布局；把合并计划拆成任务卡要人判断。项目层面的迁移就是运行一次 setup。
- **没有跟踪器配置时也固定原生路径。** 要么新增一种没有跟踪器的布局，带自己的校验、守卫和技能分支；要么隐式绑定 markdown，替项目选了一个用户没在 setup 里选过的跟踪器。

## Consequences

- 跟踪器配置出现之前安装的项目，要先运行一次 `setup-mulix` 才能登记新变更；它们已有的单文件变更不受影响。
- 单文件任务布局只剩读取和收尾。等这类变更都已归档，再另行决定是否删除它的解析器。

术语见 [Mulix 术语表](../GLOSSARY.md)。
