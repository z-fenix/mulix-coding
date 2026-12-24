# 审阅阻断退回 build，由全新的 implementer 一次修完，只重审增量

整体审阅放在 verify 里只做一次，但原来没有规定审阅发现怎么处理。当时是先审后测：套件失败后的修复会让刚做完的审阅失效；verify 阶段只能写报告，审阅记录又只接受 approved，所以套件全绿、审阅阻断时没有退回路径。**双轴审阅**的判断类发现每次重跑都会冒出新的，要求整体重审到干净为止不会收敛，Matt Pocock 的 `code-review` 使用说明也这样提醒。决定：verify 先跑附加门禁，再做双轴审阅，审阅通过后跑一次全量（见 [ADR 0013](0013-verify-named-run-then-review.md) 和 [ADR 0017](0017-owed-suites.md)）；有**阻断发现**时记录 blocked 结论并退回 build，由一个全新的 implementer 一次修完；回到 verify 后只审增量，最多自动重审三次，仍有阻断时交给人决定。

## 约定

- **先审阅，再跑一次全量。** 逐任务的测试已经在 build 通过，审阅前不再跑测试，见 [ADR 0017](0017-owed-suites.md)。验收回执里的报告摘要跳过 `mulix-review` 块；审阅结论另由审阅对象（源码、测试、契约、设计）绑定。
- **只有阻断发现阻断。** 每个轴一个全新子代理，指令里禁止它继续派生代理。Spec 轴以**验收映射**为输入，逐条打开映射的测试，只审机器查不到的语义。主代理核对每条发现引用的规范条目或规格原文后，才把它定为阻断发现。阻断的只有三类：规格要求缺失或实现错误；影响行为、数据、安全、性能或架构边界的规范违反；宪法要求的门禁没有完成。说某种输入会出错的发现还要有依据，见 [ADR 0019](0019-stop-less-review-earlier.md)。其他规范违反和判断类发现记入 `deferred`：这一轮有阻断发现时，其中的规范违反跟着那一批一起修；没有时本次不改，因为一改就得重审。同一条规则第二次记入 `deferred` 时，提议项目把它做成静态检查。`deferred` 在 PR 的 Evidence 里列出，归档时汇总进一个 `needs-triage` 的 Issue，见 [ADR 0009](0009-matt-shaped-issues-and-acceptance-mapping.md)。超出规格的行为由人决定删除，或者走**变更修订**；提交里写成**暂定裁决**的，留到合入时由人决定，见 [ADR 0019](0019-stop-less-review-earlier.md)。
- **退回 build。** blocked 结论同样用 `mulix review` 绑定当前审阅对象，`verify-fail` 接受它作为失败依据。修复照 `tdd` 进行：Spec 轴的发现先在已确认的**测试接缝**上写出会失败的测试，再改实现；Standards 轴的发现改完后重跑受影响的测试。需要新的 AC 或测试接缝时，改走变更修订。
- **增量重审，最多自动三次。** 一个全新的 Spec 轴子代理拿到上一轮的全部阻断发现（包括 Standards 轴的）和自上次审阅以来的 diff，逐条确认是否已解决，只在增量里找新的硬性发现，见 [ADR 0018](0018-one-flow-on-matts-skills.md)。仍有阻断发现就再退回 build 修一批；第三次重审仍然阻断时停下来，由人选择继续修一轮、写明理由豁免，或者走修订。轮次由 mulix 计数，见 [ADR 0015](0015-honest-verification-evidence.md) 和 [ADR 0019](0019-stop-less-review-earlier.md)。

## Considered Options

- **审阅前先跑全量（本决定原来的做法）。** 它想避免套件失败后的修复让审阅作废，但阻断发现比套件失败更常见，每条都要多跑一次全量，见 [ADR 0013](0013-verify-named-run-then-review.md)。
- **在 verify 里修。** 要放开 verify 的源码写入，修的人和审的人混在一起。
- **新增 `review-fail` 事件，或手动设 `verify_result=fail`。** 前者多一个事件，却不多信息；后者让 `verify_result` 和实际套件结果不符。
- **审阅通过后重跑全量套件，或把审阅记录另存一个文件。** 前者正常路径要跑两遍套件；后者要改报告布局和 PR 证据的引用。
- **任何发现都阻断，并整体重审到干净。** 判断类发现每次都会出新，不收敛。
- **每条发现都交给人裁定。** 连机器能核对的引用也要人来看。

## Consequences

- `mulix-review` 块新增 `result: blocked` 和 `deferred`。旧版 mulix 严格解析时会拒绝这些字段，算出的报告摘要也对不上，因此项目记录的 **CLI 契约**升到 3。
- 豁免记录在 `deferred` 里并写明理由；和其他本地确认一样，记录不认证人的身份。

术语见 [Mulix 术语表](../GLOSSARY.md)。
