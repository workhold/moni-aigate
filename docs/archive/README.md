# 冻结研究与验证记录

日常开发请从[现行文档](../README.md)开始。这里按归档前的相对路径收录 [ADR-005](../decisions/ADR-005-pre-mvp-single-path.md) 涉及的研究。文中的命令、权限、迁移步骤和结果仅适用于当时的代码及环境。

| 回查内容 | 历史材料 |
| --- | --- |
| 历史排期 | [早期交付记录](docs/design/delivery-plan.md) |
| 资金证明与维护扫描 | [022 离线候选](specs/022-self-service-payments/) · [只读框架](docs/architecture/runtime-read-profile.md) |
| 周期预算前缀与采购写入试验 | [023 历史设计](specs/023-periodic-products/) · [采购回放](docs/architecture/procurement-replay.md) |
| 模块图与专项证据 | [架构专题](docs/architecture/) · [原验证记录](docs/verification/) · [早期兼容性盘点](docs/compatibility-inventory.md) |

[清理前完整快照](https://github.com/workhold/moni-aigate/tree/archive/pre-cleanup-f7fd085)保留原始路径、源代码、试验工具和验证材料。需要复现实验时在独立工作树检出该标签。这里保留静态文件，归档内链接指向同一份历史材料或当时的源文件。

现行 [022 支付](../../specs/022-self-service-payments/)与 [023 预算](../../specs/023-periodic-products/)继续维护。采购规则和身份编码的 SQL 样本由[现行差分测试](../../internal/billing/procurement_attempt_rules_postgres_test.go)读取。归档中的 SQL 只供回查，正式迁移见[当前安装手册](../runbooks/deployment.md)。

架构检查保留本索引，历史正文不进入现行快照。归档仅接受不可执行的 Markdown、JSON、SQL 与 PNG 常规文件。
