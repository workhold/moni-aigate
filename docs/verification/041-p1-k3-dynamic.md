# 041-P1 K3-Dynamic 验证记录

2026-11-27；实现合同见[聚焦子规格](../../specs/041-profit-hybrid-platform/p1-k3-dynamic.md)。基线为 main `bfa42434a41b0b46e79e18010341ed293380bc4c`。本记录区分纯函数、专用 PostgreSQL、真实 HTTP/主进程、前端和完整 029，不授予真实供应商、正式支付、external commercial 或生产资格。

## 环境与边界

- 专用 `colima-moni-acceptance-041`：PostgreSQL 16.15 容器 `moni-041-pg`，仅本机 `127.0.0.1:55439/moni_test`；测试按随机 schema/租户隔离。
- 供应商均为本地 deterministic mock（`deepseek-chat`/`glm-4.7-air` 为披露候选名，全部 fixture 凭据），不产生真实供应商请求或费用；不授予任何真实资格。
- 不修改 032/033/040/043 环境、默认 serial-v1/workers=2 决策或既有验收断言来规避失败。
- P1 无管理写 HTTP：管理面 offer 配置继续冻结（P0 §7.3）；真实 main 环境中的 K3 商品为数据库 fixture（与 Go 侧 `PublishServiceOffer` 同一 SQL 事实），不是管理 API 或商业资格证据。

## 已实现专项

| 范围 | 测试/结果 | 当前状态 |
| --- | --- | --- |
| 披露合同发布校验 | `internal/catalog` `TestK3DynamicDisclosureValidatesAgainstRoute`、`TestK3DynamicPublishRejectsDisclosureMismatch`（17 类披露/路由不一致逐项拒绝且不落任何行、不动 active_revision）、`TestK3DynamicPublishRejectsDegradingShapes`（auto/降档/单候选/external 候选）、`TestK3DynamicPublicDisclosureFollowsOfferState`（公开读取与 offer 状态同步、撤回后字段消失） | PASS，专用 PG，双跑 |
| 严格 reasoning 拒绝 | `internal/billing` `TestK3DynamicStrictReasoningRejectedBeforeFacts`：`reasoning_not_supported`、request/reservation/snapshot 全零事实；同请求去 reasoning 可正常 Reserve 且 task_class=coding_non_reasoning | PASS，专用 PG |
| K3 双候选链路 | `internal/billing` `TestK3DynamicFixedFullChainOnPrimaryCandidate`：候选暴露、PrepareDispatch、fixed_full 唯一结算、备选证据撤回后 dispatch 拒绝、原请求释放不变 | PASS，专用 PG |
| 未知成本拒绝 | `internal/billing` `TestK3DynamicUnknownCostRejected`：DB 时点生效的 unknown 报价使备选 `cost_unknown` 且零 attempt；首选仍完成 dispatch | PASS，专用 PG |
| 硬过滤先于排序 | `internal/routing` `TestDynamicScenarioEvidenceExclusionPrecedesCost`：更便宜但低于公开质量下限的候选被排除，成本排序不越过硬过滤 | PASS |
| 真实 HTTP 回显与拒绝 | `internal/server` `TestK3DynamicGatewayEchoAndStrictReasoning`：真实 Server/HTTP/mock 上游，`model=="k3-dynamic"` 回显、cost_first 选中更便宜首选、reasoning 参数 HTTP 400 零事实、degradation 恒 none、候选 expose_to_customer | PASS |
| 前端 | 402 项 web 测试（新增 dynamic_offer 严格解析与私有字段拒绝）、TypeScript typecheck、production build；PricingView 规则行渲染 | PASS |

早期失败及修复保留在会话工具记录：fixture 模型 profile 身份、channels 延迟 FK、任务候选排序、billing 夹具披露 product 与 public_name 不一致、候选凭据成员、成本上界超付款基准、unknown 报价时点、路由 priority 语义（数值大者胜）、浏览器 API 响应 data 包裹。任何中间失败都不是最终通过证据。

基线差异记录：`colima-moni-acceptance-041` 专用库上，billing 四个 lost-commit 故障注入测试（cash_refund/tenant_pricing/voucher/wallet_opening 的 commit-unknown 类）在本分支与干净 main `bfa42434` 上同样失败（如 `wallet_opening_failed: wallet opening unavailable`），属既有环境敏感类，与本片变更无关；完整 029 的 go-race 在其标准环境单独取证。

## 汇总回归与完整验收

[PR #60](https://github.com/workhold/moni-aigate/pull/60) 的限定本地 029 使用提交 `7463c110b68c2169e595d18f9899813c80166703`，运行 `3c18140a562540378374b449a8805241`。41 项通过，失败与跳过均为 0。该提交的浏览器记录覆盖桌面及 390px 商品页披露、非流式响应回显商品名和请求详情实际模型与档位。

该次结果不覆盖后续[路由保护](../../specs/041-profit-hybrid-platform/p1-offer-route-guard.md)改动。K3 专项仍需验证流式各块、会话继承和回放、首派前备选、计量冲突与未知消费不重放。

## 路由保护后的补验

[补验规格](../../specs/041-profit-hybrid-platform/p1-k3-verification.md)的第一轮专库回放发现，已知空成本向量在序列化后丢失，导致按落库快照复算返回 `invalid_route_policy`。保留空向量后，经济准入和路由单测通过，PostgreSQL 16 的 `internal/server` 与 `internal/billing` 共 11 个顶层 K3 测试通过（`go test -race -p 1 -count=1`）。包含同会话与无会话对照、首派前撤回证据、备选单派、流内重复与冲突、不同终态证据冲突、断流和实际恢复认领。

浏览器从联调页发起一对非流式和流式请求，两个视口分别核验两条请求的详情。流式固定夹具用 5 输入、8 输出检验计量事件，用 108 微元检验固定足额结算。合并以本次 PR 的同一提交、双端证据和完整 029 报告为准。以上历史报告不替代本轮验收。

## 资格结论

即使所有本地测试通过，P1 仅表示 direct test-only 的 K3-Dynamic 商品与披露读取。`margin_admission_status=pass` 不是 realized margin；contract 成本只产生暂估贡献毛利；披露页可见性不是商业上架；数据库 fixture 与 mock 部署不是管理 API 或资格证据。没有真实供应商、生产、external inner fencing、自动换汇或 external commercial 开放声明。
