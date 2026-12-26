# 041-P2 上游质量监控

## 操作与边界

平台管理员在「运营与审计 → 网关监控」切换「请求入口」和「上游质量」。保留[入口统计](p2-request-impact.md)和原有操作。上游质量根据 PostgreSQL 已记录的文本上游尝试计算，独立于本进程启动时间。按渠道实际版本和精确上游模型定位异常，点模型收窄渠道榜，点尝试、失败或待核对进入该版本的调用记录，再按请求 ID 查全单。阅读仅访问 aigate 同源接口，不发试调、生成或管理请求，不影响资金、重试和路由。

每个外部转发只统计 aigate 到已登记网关的一跳。配置映射不能证明实际内部出口。没有尝试的入口拒绝、纯缓存命中、试调和媒体请求不纳入。渠道历史版本和现行版本分别显示，默认保留无流量的当前版本。指定模型时仅列出有该模型流量的版本。页面标注尝试时间、时区、观察时间。经营报表按请求入窗，跨边界时两者可不同。

## 统计合同

按 `upstream_attempts.created_at` 左闭右开截取。关联同租户、同尝试的最新终态。先归一为每个尝试一行，再聚合。所有维度独立计算去重、分位数和比率。未注明的计数为非负 JSON 整数。

- `attempts` 全部尝试，`requests` 为其中去重的请求数。`completed` 和 `failed` 分别为明确协议完成和失败（`delivery_state=failed` 或终态 `failed/incomplete`），失败优先。`client_cancelled` 和 `not_sent` 优先分入 `cancelled` 和 `not_sent`。其余未判定含进行中记 `unknown`。五类互斥。成功率为 `completed / (completed + failed)`，同时显示分子、分母。零分母为 `—`。尝试结果表示协议层情况，客户交付另看入口，超时等也可来自平台。
- `fallback_requests` 按失败尝试所属请求去重，须有更高序号的已完成尝试且整单状态 `succeeded`。检查后续尝试时不限当前渠道、模型或窗口。该数表示回退后协议成功。
- `pending` 为收费待核对、派发结果未知、已结束外层成本未知、已记录内层最新组件成本未知的并集，按尝试计一次，允许和失败重叠。调用记录保留原 `failed` 条件，新增 `quality_failed` 对应本页失败。`pending` 含内层缺口。相同条件下两个接口须选出相同尝试，迟到终态可能改变下一次读取。
- `streams` 为流式尝试数。仅已结束、流式、确有内容写出、`first_content_at >= created_at` 的尝试纳入 `latency_samples`。`p95_ms` 为这些尝试从创建到首次向本地写出有效内容的 `percentile_cont(0.95)` 毫秒数，少于 50 条返回 null，真实 0 保留。非流式完成时补的时间、心跳和纯用量帧不作样本。
- `usage_samples` 为具有 `confirmed_final` 且含可比文本 Token 数量的尝试数。`input_tokens`、`output_tokens` 只加总已确认供应商 `text_input_token`、`text_output_token` 的 token 单位数量，以十进制整数字符串返回，某维无样本返回 null。缓存与推理细项不叠加。`usage_gaps` 为已结束、可能有消费且缺少已确认可比用量的尝试数，明确未发出或拒绝未消费除外。
- `costs` 是币种到微法币非负整数字符串的映射，按[经营报表](../../internal/reporting/report.go)的 `contract` 和 `invoice` 口径，累加外层与每个内层组件的最新修订，含失败和重试。`unknown_costs` 单独数未知成本项。全未知用空映射，界面显示 `—`，已知零显示 0，不跨币种相加，不将暂估解释成已确认账单。

## 读取接口

管理员与平台只读值班角色同源 `GET /api/platform/gateway-monitor/upstream`，鉴权沿用入口 API。参数 `window=5m|10m|15m|1h|24h|7d`（缺省 24h）、可选 RFC3339 `to`、`channel_id`、`version_id`、`channel_kind`、精确 `model`。`to` 默认使用数据库当前观察时间，固定边界用于继续筛选。`channel_kind` 为 `direct/new_api/sub2api/openai_compatible_gateway/litellm`。非法、未知、重复字段返回 400，无会话 401、无读取权限 403。读取限时，达到保护上限或超时整次失败，提示缩小范围，禁止展示截断排行。

沿用 `data,request_id` 信封。`data` 返回 `window,observed_at,from,to,summary,channels,models`。`summary` 为上述统计字段。`channels` 每项包含 `channel_id,channel_name,channel_kind,current_version,version_id,version_created_at,stats`。`models` 每项包含 `upstream_model,stats`。`stats` 与摘要同形。日期为 UTC RFC3339，默认窗口边界对齐毫秒，显式时间可精确到微秒。按[告警定位](p2-upstream-quality-alerts.md)时，版本与其他条件按交集限定全部结果，调用记录继承原始时间边界。每类排行最多 1000 行，页面按 50 行分页，可按失败、尝试、成功率、延迟、待核对排序，缺值置后，平局按稳定身份排序。切换条件重置分页，丢弃迟到响应，退出或切换身份清空。读取新窗口失败不沿用旧数字。

## 验收

专库 HTTP 核对直连、真实本地 New API 转发至模拟供应商、首跳失败后回退成功、断流缺用量。验证旧版本和空版本、时间边界、精确模型、权限、49/50 样本、已知零、未知、双币种、组件修订与尝试不膨胀。桌面和 390px 验证排序、筛选、调用记录下钻及查单。完整 029 与 GitHub 检查使用同一提交。
