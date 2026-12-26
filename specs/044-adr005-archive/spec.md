# 044 归档未接线的历史验证候选

依据 [ADR-005](../../docs/decisions/ADR-005-pre-mvp-single-path.md)。可回查的基准为 [archive/adr-005-frozen-candidates](https://github.com/workhold/moni-aigate/tree/archive/adr-005-frozen-candidates)，指向 PR #62 的 f7fd085。以该标签的源文件、测试、设计与验证记录为完整历史材料。

## 范围

- 从现行工作树移除离线资金证明与维护扫描、旧采购候选执行器、前缀试验及其专用脚本、夹具和测试。以默认和 historical 两张导入图、文件路径引用、构建与验收配置为准。保留生产命令、支付沙箱、现行服务和测试实际依赖，特别是 paymentrefundproto 与采购错误分类。不得按目录名移除仍在运行的预算、采购或资金来源逻辑。
- 对外 HTTP、业务事务、预占、结算、已有错误码、正式迁移及 Web 界面不变。删除未接线的实验入口，不用新实现替代。现行 SQL 基线及已应用迁移保持原样，后续结构变更只追加迁移。
- 现行文档与历史研究入口分层。保留涉及现行业务的 022–025 资料，历史源链接指向归档，并注明当前支持范围。
