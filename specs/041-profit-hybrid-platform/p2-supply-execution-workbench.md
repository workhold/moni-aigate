# 041-P2 供应与执行工作台首片

## 目标

在统一管理台提供供应与执行的只读工作台，把渠道、不可变渠道版本、凭据池状态、模型发现/试调历史、下游管理快照差异、已派发尝试和 ExecutionEvidence 放在同一条排障路径中。页面只访问 aigate 同源 API，不加载任何下游网关前端资源，也不执行下游写入。

本片完成 P1 三工作台中的供应与执行工作流。New API、LiteLLM 的管理连接器仍然只读，`admin_operations` 只作为状态和审计事实展示，不增加 dispatch 或 reconcile 写入口。

## 读取接口

- `GET /api/platform/supply-execution/channels`
- `GET /api/platform/supply-execution/channels/:id`

两个接口只允许 `admin` 和 `platform_observer`。响应使用单次 PostgreSQL `REPEATABLE READ` 快照，管理员不能通过查询参数扩大字段范围或跨越租户。平台视角允许看到平台级渠道与请求标识，但不返回凭据、密文、连接令牌、完整 Base URL、出站 CIDR、下游原始响应或内部证据快照。

列表最多返回 200 个渠道，按名称和 ID 稳定排序。每行至少包含渠道状态、渠道类型、当前版本、版本创建时间、凭据池可用状态、最近发现/试调状态、最近执行时间和待核对计数。

详情返回以下白名单字段。

- 渠道基本信息和最多 20 个最近渠道版本，明确 `current`、版本状态、协议和区域
- 当前版本凭据池计数，只显示 `total`、`active`、`revoked`，没有凭据值
- 最近一次模型发现和试调结果，保留 `status`、`created_at`、`model_count`、`usage_status`、`error_code`
- 下游连接器能力和最近成功快照摘要，保留 `kind`、`read_snapshot`、`build_change_plan`、`write=false`、`blocked_reason`、观察时间、资源数量和差异数量
- 最近 24 小时执行聚合，区分 `attempts`、`completed`、`failed`、`pending`、`unknown`、`conflicts`，没有尝试的渠道明确显示零
- 最多 50 条最近文本上游尝试，每条包含请求 ID、租户 ID、渠道版本、序号、上游模型、时间、交付状态、协议结果、供应商用量状态、成本状态、证据阶段数量、冲突标记和下钻 URL
- 缺失的 ExecutionEvidence 保持 `unknown`，不能把没有证据解释为成功或零成本。`downstream_request_id` 只显示布尔存在性，不能返回原值

详情不触发探测、模型发现、下游管理刷新、路由回放或任何上游生成请求。旧版本只读，不自动切换当前版本。

## UI

新增 `/platform/supply-execution` 导航入口。页面包含渠道选择、供应状态卡、版本与凭据池、发现/试调历史入口、管理连接器差异摘要、执行质量聚合和最近尝试表。请求 ID 链接到既有查单，渠道版本链接到既有调用记录，历史按钮打开既有试调/发现历史。管理员可从入口进入既有写页面，`platform_observer` 看不到任何写按钮。所有详情刷新是显式 GET。

同源边界必须覆盖 DTO、DOM、日志和截图检查。下游服务地址只显示安全 origin 或状态文本，凭据和 `base_url` 原始值不进入浏览器。

## 验收

- Go HTTP/PG 集成覆盖 admin、platform_observer、finance_operator 和普通客户的权限矩阵、空渠道、旧版本、跨租户尝试、缺失/冲突证据和秘密字段过滤
- 前端测试覆盖严格 DTO、版本选择、请求链接、只读角色和刷新不触发新探测
- 桌面与 390px 浏览器覆盖渠道选择、详情加载、旧版本入口、请求下钻和只读角色
- 专用 PostgreSQL，完整 029 `41/41/0/0`，浏览器两种宽度各 10 组
- 本地 fixture 只证明平台合同，不能宣称真实供应商或生产资格

## Task 1 Backend read-only projection

Implement the two read-only endpoints and their PostgreSQL/HTTP integration tests. Reuse existing channel, gateway history, admin connector and execution evidence facts. Use a repeatable-read snapshot, explicit DTO fields, bounded rows and safe status counts. Do not add a migration unless the current schema cannot support the projection.

## Task 2 Frontend workbench

Add the `/platform/supply-execution` route and navigation entry, strict parser and view. The view must select a channel, show the supply and execution sections, link to existing request lookup/call history, and expose only observer-readable actions. Refresh is GET-only and must not call probe, discovery, replay or downstream refresh endpoints.

## Task 3 Verification

Add browser selectors and desktop/390px coverage for channel selection, details, links, explicit refresh and observer read-only behavior. Run focused Go race/PG, frontend tests/build, architecture checks, complete 029 and both browser widths.
