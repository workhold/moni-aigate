# moni-aigate 文档

初次试用请从[项目首页](../README.md#快速启动)开始。下面按安装、排障和开发任务列出现行文档。冻结的方案和验证材料见[历史归档](archive/README.md)。

## 部署与恢复

- [本地开发](runbooks/development.md)涵盖工具版本、独立数据库、登录角色和源码启动。
- [Compose 部署手册](runbooks/deployment.md)涵盖首次安装、[可选网关](runbooks/deployment.md#可选网关)、[1Panel 部署](runbooks/deployment.md#在-1panel-中部署)、反向代理、升级和回滚。
- [备份与恢复](runbooks/backup-restore.md) · [平台账号恢复](runbooks/operator-account-recovery.md)

## 外部网关

管理文件路径必须在应用进程内可读。使用专用只读凭据，与推理转发使用的服务 Key 分开。快照可用于比较配置，不能证明实际选中的上游账号，也不授予商业发布资格。

| 网关 | 应用配置 | 配置与验证说明 |
| --- | --- | --- |
| New API | `NEW_API_ADMIN_CONNECTIONS_FILE` | [内部渠道、映射与只读权限](verification/041-p2-new-api-readonly.md) |
| LiteLLM | `LITELLM_ADMIN_CONNECTIONS_FILE` | [部署、同名模型及配置来源](verification/041-p2-lite-llm-readonly.md) |
| Sub2API | `SUB2API_ADMIN_CONNECTIONS_FILE` | [受限管理密钥与字段范围](../specs/041-profit-hybrid-platform/p2-sub2api-readonly.md) · [隔离测试与未验范围](verification/041-p2-sub2api-readonly.md) |

## 验证记录

- **本地回归**　[MVP 状态](verification/mvp-status.md) · [当前链路快速验证](runbooks/current-mvp-verification.md) · [完整浏览器与串行验收](verification/phase1-acceptance-runner.md)
- **真实直连**　[ZQ DeepSeek 四场景与账单核对](verification/041-p3-deepseek-direct.md) · [采购计价与取消处理](../specs/041-profit-hybrid-platform/p3-zq-credit-statements.md)
- **外部网关**　[接入与试调](verification/041-p2-gateway-onboarding.md) · [只读连接](#外部网关) · [New API 固定池缺失的证据](verification/041-p3-new-api-fixed-pool.md)
- **部署与性能**　[本地备份恢复演练](verification/backup-restore.md) · [固定资源基线运行手册](../scripts/phase2-baseline/README.md) · [性能验收范围](verification/phase2/032-implementation.md)

本地验收只覆盖记录中的环境和场景。真实供应商、正式收款和生产部署需分别取证。

## 系统设计

[统一架构与源码地图](architecture/README.md) · [概要设计](design/HLD.md) · [详细设计](design/LLD.md) · [功能规格](../specs/) · [贡献指南](../CONTRIBUTING.md)

## 当前任务

[商品、网关和盈利能力实施台账](../specs/041-profit-hybrid-platform/tasks.md) · [文本数据面与性能任务](../specs/032-phase2-text-data-plane/tasks.md) · [交付计划](design/delivery-plan.md)

## 来源与许可

[来源与复用策略](decisions/ADR-001-source-strategy.md) · [依赖来源清单](research/dependency-provenance.md) · [项目研究与参考资料](research/landscape.md)
