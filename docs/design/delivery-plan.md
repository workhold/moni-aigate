# 业务能力与并行交付计划

**现行路线（2026-11-12）**：阶段顺序、范围和完成定义以[四阶段路线](phase-roadmap.md)为唯一事实源；New API/Sub2API 的部署、channel、路由和源码内收以[上游接入路线](upstream-integration-plan.md)与 [035 接入合同](../../specs/035-external-upstream-integration/spec.md)为准。本节优先于下文全部历史排期，包括 2026-11-04 的“当前执行顺序”表。

| 顺序 | 工作 | 完成出口 |
| --- | --- | --- |
| 0 | 统一部署与外部上游接入 | Compose/部署脚本编排 aigate、New API、Sub2API（1Panel 等面板可选导入同一编排）；独立数据库、内部网络、channel probe、唯一结算和可回退的 external relay |
| 1 | 修正文档路线与验收矩阵 | 四阶段路线、HLD/LLD、路线图、README、034 合同一致 |
| 2 | 建立第一阶段验收清单 | New API 固定版本核心能力逐项有验收方式与证据路径，并至少包含一个外部 channel |
| 3 | 多协议、多候选部署 mock 上游 | 六种文本协议、同一逻辑模型多候选；替代只处理 Chat 的 `scripts/deployment-qa-provider.py` |
| 4 | 专用 PostgreSQL 完整验收 | 按清单重跑并记录；跳过的数据库测试不算完成 |
| 5 | 第一阶段剩余能力 | 模型别名、分组倍率录入编译和首个 `external_relay → embedded_adapter` 切片 |
| 6 | 第二阶段：Bifrost 风格文本数据面 | 低延迟、失败分类、预算治理、缓存设计、同条件压测；逐项内收下游实现 |
| 7 | 第三阶段：OpenRouter 风格文本动态路由 | 在 direct/new_api/sub2api channel 间按物理模型、质量档位、评分、最低毛利、会话粘性路由 |
| 8 | 第四阶段：真实供应商与生产 | 逐供应商认证、真实 usage 与成本、正式支付、生产性能；按 041 选择性内收，合格长尾 external 永久共存。1Panel 等面板适配为可选项，不阻塞收口 |

渠道路由与动态路由在 0 至第三阶段只覆盖文本；媒体、异步任务与 Realtime 保持单 profile、单 adapter，共享钱包与账务，不参与路由，也不在此期间合并文本与媒体表族（[路线 §2.1](phase-roadmap.md#21-文本与媒体的当前结构)）。订阅/套餐后置；签到、邀请分佣不属于目标。真实供应商认证从下文旧表的第 3 优先级移到第四阶段；内测资格探测不计入任何阶段完成条件。

各项实现进度见 [041 任务](../../specs/041-profit-hybrid-platform/tasks.md) 和[统一架构](../architecture/README.md)。[2026 年 11 月初的历史排期](../archive/docs/design/delivery-plan.md)保留当时的依赖和验证记录。
