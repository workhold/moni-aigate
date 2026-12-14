# 041-P2 文本请求入口与客户影响

## 范围

平台管理员在「运营与审计 → 网关监控」查看文本请求入口。一次匹配的 HTTP POST 算一次请求，包括被拒绝的重复提交。Chat、Responses、Messages、Embeddings、Rerank 和 Gemini 的已注册路由在实例准入和 API Key 验证前计入。模型目录、媒体、任务、Realtime、试调、探测、未匹配路径及管理台读取排除在外。一次请求内的回退仍只算一次入口。

本片回答客户请求在 aigate 本机处理到哪一步。按尝试时间的渠道质量、用量成本、实际下游出口、告警和历史查单各有独立口径。入口没有生成业务记录时，不构造查单数据。观测不参与授权、重试、收费、结算或路由评分。

## 结果与计数

所有计数为非负整数，按到达分钟归属。`total = in_progress + completed + rejected + failed + cancelled + unknown`。请求进入时增加总数与进行中数，处理结束时在同一分钟将进行中移到唯一结果，跨桶完成也如此。本地完整写出率为 `completed / (completed + rejected + failed)`，同时展示分母，分母为零显示 `—`。该比例包含入口拒绝，不能代表供应商可用率或客户端已收妥。

| 结果 | 证据 |
| --- | --- |
| `completed` | 普通响应或缓存正文完整写出，或流式终帧写入及本地 flush 成功。仅有 HTTP 200、协议完成或已结算均不充分 |
| `cancelled` | 未完成写出且请求上下文被取消。正常退出时中间件自身释放 context 不算取消 |
| `rejected` | 入口拒绝，细分 `auth_rejected`（401/403）、`limited`（429）、`budget_rejected`（402）、`invalid_request`（其余本地 4xx） |
| `failed` | 按唯一主要原因分为 `no_channel`、`timeout`、`write_failed`、`stream_failed`、`billing_pending`、`upstream_failed`、`platform_failed`。上游调用报错与入口 4xx 分开。已写出部分 SSE 仍可能失败 |
| `unknown` | 已结束但没有明确结果证据，禁止用 HTTP 2xx 推断成功 |

成功写完优先，其后依次判断取消、超时、本地写失败、流错误、收费待核对中断、无渠道、上游调用失败、其余 HTTP 错误与未知。异常恢复归平台失败。收费待核对计数反映响应当时的中断原因，后续核款不改写入口结果。超时指请求 deadline 或明确的超时错误。

以下辅助计数按结束请求各最多计一次，可以与主结果重叠。

- `without_attempt` 没有建立上游尝试且未使用缓存，包括实例拒绝、鉴权、限流、无可用路由等。
- `not_sent` 已有尝试，所有尝试均可确认未发出。调用状态不明不能推断未发出。
- `cache_hits` 使用缓存完成本地结算的请求，写失败仍保留缓存命中。
- `fallback_completed` 至少第二次上游调用后完整写出，原失败尝试仍归原渠道。
- `protocol_completed` 最终上游协议完成，包括后续计费或写出失败，排除缓存。

## 读取与故障

管理员同源 `GET /api/platform/gateway-monitor/requests?window=24h`，沿用会话、MFA、平台和 admin 校验。仅允许单一 `window`，省略默认 `24h`。`15m/1h/24h/7d` 分别返回 1/5/60/360 分钟粒度。非法或重复参数 400，无会话 401，越权 403。返回现有 `data,request_id` 信封，`data` 为 `window,observed_at,started_at,from,bucket_seconds,summary,series`，时间为 UTC RFC3339。`summary` 平铺上述全部计数。`series` 按时间升序，每项为 `from,to` 与平铺的 `total,in_progress,completed,rejected,failed,cancelled,unknown`。服务端不给百分比取整。

沿用单活动进程。实例内使用有界分钟环，仅聚合固定维度整数，不收集标识、模型、正文、URL 或凭据。按当前分钟及其之前的 N−1 个分钟选窗，从选窗起点依次切桶，首桶起点截到实例开始观测时间，末桶截止本次观察时间。仅在实际覆盖内补零。`from` 是实际覆盖起点，`started_at` 是实例开始观测时间，`observed_at` 是观察时间。重启清空，明确显示覆盖范围，禁止拼接旧历史或回填。读取与计数并发安全，不为每个请求写数据库或启动协程。管理员切换窗口、退出或身份改变时不串用旧结果，失败时支持重试。仅在打开、切换窗口和手动刷新时读取。

## 验收

1. 用确定时间验证跨分钟结束、过期槽位、当前部分桶、分母为零及并发读写。90 次无渠道、10 次本地完整写出必须显示 100 次入口、10% 写出率。
2. 专用 PostgreSQL 与 HTTP 验证鉴权、限流、无渠道、回退、缓存、缺用量、断流、取消、写出异常和查询权限。检查读取不增加模型调用、尝试或收费。
3. 桌面和 390px 验证管理台、窗口及重试，核对摘要与趋势，验证身份切换隔离。在相同提交上跑完整 029 及 GitHub 检查。
