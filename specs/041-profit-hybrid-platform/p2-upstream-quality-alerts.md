# 041-P2 上游质量告警

## 范围

在现有[经营告警](../../internal/alerts/evaluate.go)上增加三种上游质量规则。管理员为某个**渠道版本 + 精确上游模型**创建规则，评估器每 60 秒读取[上游质量](p2-upstream-quality.md)同源的最近 5、10 或 15 分钟已持久文本尝试，判断是否打开或恢复发生记录。沿用现有规则命令、发生记录、确认、事件历史、部署开关、恢复模式和数据库守卫。

本片只做站内告警，不含飞书或 Webhook 通知，不覆盖无可用渠道、流量突降或配置变化，也不评价答案语义质量。评估只读现有事实，不发起试调或生成，不改变路由、预算或结算。

## 规则与参数

| kind | 含义 | 触发 | 恢复 |
| --- | --- | --- | --- |
| `upstream_success_low` | 协议成功率偏低 | 成功率 **低于** `trigger_bp` | 成功率 **不低于** `recovery_bp` |
| `upstream_latency_high` | 流式首内容偏慢 | P95 毫秒 **大于** `trigger_bp` | P95 毫秒 **不大于** `recovery_bp` |
| `upstream_usage_gap_high` | 供应商用量缺口偏多 | 缺口率 **不低于** `trigger_bp` | 缺口率 **低于** `recovery_bp` |

成功率和缺口率的 `trigger_bp`、`recovery_bp` 使用万分比，规范十进制字符串范围为 `1..10000`，其中 10000 表示 100%。规则编辑器明示万分比单位，沿用整数录入，9500 表示 95%。延迟规则保留字段名以兼容既有规则，但值使用百分之一毫秒的整数传输，例如 95ms 传为 `9500`，500ms 传为 `50000`，上限为 `999999999999`。管理台输入和样本展示均使用毫秒，最多显示两位小数。`upstream_success_low` 与 `upstream_latency_high` 要求 `recovery_bp` 严格大于 `trigger_bp`，`upstream_usage_gap_high` 要求 `recovery_bp` 严格小于 `trigger_bp`，两者之间形成回滞带。

另有两个参数。`window_seconds` 固定可选 `300/600/900`，默认 900，创建后随规则快照冻结。`min_samples` 为 `20..10000`，默认 50，是本窗口内**已判定**尝试数（成功率）、**有效流式延迟**样本数（延迟）或**可能消费的已结束**尝试数（用量缺口）的最小值。

## 样本与决策

样本字段为 `kind,as_of,window_seconds,attempt_count,decided_count,evidence_count,gap_count,p95_bp,value_bp`，全部非负规范十进制字符串，`p95_bp` 在有效延迟样本少于 50 时为 `null`。字段口径与[上游质量统计合同](p2-upstream-quality.md)一致，差异只允许来自两次读取之间的新事实。

- `attempt_count` 为窗口内全部尝试。`decided_count` 为 completed 与 failed 之和。`evidence_count` 为参与对应指标的样本数。成功率取 `completed / decided_count`，缺口率取 `usage_gaps / evidence_count`，延迟取 `p95_ms`，均向下截断到万分比整数。
- `evidence_count < min_samples` 时既不打开也不恢复，决策为 `hold`。`p95_bp` 为 null 时延迟规则同样 `hold`。零分母不产生数值，不用 0 或 100% 代替。
- 规则无打开记录时，达到触发条件即 `breach`。已有记录时，达到恢复条件即 `clear`，否则 `hold`。触发与恢复分别使用严格比较，边界值不触发。
- 窗口按 `upstream_attempts.created_at` 落在 `[as_of - window_seconds, as_of)`，尝试归属、协议结果、首内容样本、用量缺口均复用上游质量 SQL 的同一判定。渠道版本或模型不再存在时记 `source_missing`。

## 持久化与兼容

追加 `current_027`，以 `CREATE OR REPLACE` 扩展 `alert_parameters`、`alert_snapshot`、`alert_sample` 和 `alert_decision` 四个校验函数，保留原有五种规则的逐字节语义。`alert_rule_runtime.last_error_code` 增加可选值 `source_query_limited`。规则作用域仍为 `channel`，`scope_id` 指向 `channel_versions.id`，精确上游模型保存在参数 `upstream_model` 中。新规则沿用 256 条规则、64 条启用、单资源单规则的唯一约束。

读取接口不变。前端新增规则种类、参数表单和样本展示，列表与详情按现有角色权限可见，写入仍仅管理员。监控页提供该版本与模型的告警规则入口，告警详情可回到同版本、同模型的上游质量页面。

## 验收

1. 纯 Go 与真实 PostgreSQL 核对三种规则的边界比较、回滞带、样本不足、零分母、P95 为 null、参数往返和数据库函数拒绝矩阵。原有五种规则的既有测试必须保持不变。
2. 专用库 HTTP 创建规则并推进评估：直连成功、首跳失败后回退、断流缺用量、真实本地 New API 转发至模拟供应商，分别验证打开、确认、恢复、规则变更结束记录、停用和退役。核对评估不增加上游请求、尝试或结算。
3. 桌面与 390px 验证规则创建、样本展示、从监控进入规则及从告警返回监控。
4. 同一提交完整 029 与 GitHub 检查通过后合并。

## 从告警定位到上游质量

质量告警的 `scope_id` 是渠道版本 ID。规则详情和发生详情仅向管理员、平台只读值班角色提供「查看上游质量」。打开 `/platform/gateway-monitor?version_id=…&model=…&window=…` 后直接显示上游质量。规则使用当前配置的模型与 5、10 或 15 分钟窗口，结束时间随刷新更新。发生记录使用冻结规则、首次触发样本的 `window_seconds` 和 `as_of`，把样本结束时刻作为 `to`，刷新或重新打开链接不得丢失。统计反映同一时间区间内当前可见的尝试事实，迟到的终态和成本可能改变统计。历史原值仍以告警样本为准。

- 上游质量 API 增加可选单值非零 UUID `version_id`。渠道 ID、版本、类型和精确模型共同限制汇总、两种排行和计量，条件冲突或无匹配时不得显示其他版本。显式版本命中但无尝试时可返回该版本的零样本行。未知版本返回空集。普通请求的默认范围、窗口选项和权限保持不变。
- 仅上游质量额外支持 `window=5m|10m`，`to` 支持 PostgreSQL 微秒精度。调用记录继续使用同一对绝对时间边界、真实渠道和版本以及模型。无效定位链接明确报错并允许重置，不能悄悄展示全量数据。解除定位后可重新选择其他范围。
- 专库下验证同一渠道的当前与旧版、其他渠道同名模型、无匹配、越权和畸形参数。前端验证首次进入、重新加载、重置、响应串版和权限。完整 029 用桌面与 390px 的实际告警入口检查导航与只读 GET。此操作不触发评估、试调、路由写入或结算。无需外部账号或真实供应商。
