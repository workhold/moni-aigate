# 041-P2 无可用渠道告警

## 目标

客户请求因为路由前没有可用渠道而收到 503 时，平台管理员能在站内告警里看到并确认。这类失败不产生上游尝试，因此[上游质量告警](p2-upstream-quality-alerts.md)看不到它。

沿用现有告警域的规则命令、确认、自动恢复、事件历史和部署开关，不新增通知渠道。

## 为什么需要持久化

[入口统计](p2-request-impact.md)目前把包括 `no_channel` 在内的结果计数保存在单活动进程的分钟环里，进程重启后清空。告警需要跨重启读取最近若干分钟的事实，所以要把「无可用渠道」的计数单独落库。

只持久化聚合数字：每个实例、每个自然分钟一行，存该分钟内以 `no_channel` 结束的请求数。不保存租户、Key、模型、请求 ID、URL 或正文。实例标识使用启动时生成的随机 UUID，重启后是新实例，不拼接旧实例的历史。

## 规则

`kind=no_channel_burst`，`scope_type=platform`，`scope_id` 为固定全零 UUID 的规范替代——使用 `00000000-0000-0000-0000-000000000001` 表示整个平台，避免与真实资源 ID 冲突。全局同时只允许一条该规则的活记录（沿用 `alert_rules_live_scope` 唯一索引）。

参数：

- `window_seconds`：观察窗口，固定可选 `60/300/900`。
- `trigger_count`：窗口内无可用渠道请求数达到或超过该值时打开，范围 `1..1000000`。
- `recovery_count`：窗口内数量低于或等于该值时恢复，范围 `0..999999`，且必须严格小于 `trigger_count`。

样本字段为 `kind,as_of,window_seconds,observed_count,instance_started_at,coverage_seconds`。`observed_count` 是当前实例在窗口内的无可用渠道请求数。`coverage_seconds` 是本实例已运行的秒数，上限为 `window_seconds`；不足一个完整窗口时 `count_is_partial=true`。

## 决策

- `coverage_seconds < window_seconds` 时（实例刚启动，窗口未填满）返回 `hold`，既不打开也不恢复。这样避免重启后把「没有历史」误判成「没有问题」或「问题已恢复」。
- 窗口填满后，无打开记录且 `observed_count >= trigger_count` 时 `breach`。
- 有打开记录且 `observed_count <= recovery_count` 时 `clear`，否则 `hold`。

## 写入路径

在入口中间件收尾处，当结果为 `no_channel` 时，异步累加当前分钟的计数器。累加器按实例生命周期在内存中聚合，由独立写入器每 5 秒把增量 upsert 到 `gateway_no_channel_minutes`，进程退出时尽量刷出。写入失败只记录安全错误码和丢弃计数，不影响请求响应，也不写业务事实。

表结构：`(instance_id,minute)` 为主键，`count` 为非负整数，`updated_at` 为最后写入时间。APP 角色只有 INSERT ... ON CONFLICT DO UPDATE 和 SELECT 权限，无 DELETE、UPDATE 其他列或 TRUNCATE。保留 7 天，清理由现有维护任务负责。

## 读取路径

评估器在同一事务里读取当前实例 `window_seconds` 内的分钟行求和，并用 `date_trunc('minute', now())` 作为窗口上界，避免把正在累积的当前分钟算成完整分钟。`instance_started_at` 取自进程启动时间。

## 验收

1. 专用 PostgreSQL 验证 upsert 幂等、跨实例隔离、分钟边界、角色权限和清理保留。
2. 真实 HTTP 制造无可用渠道请求，验证计数落库、规则触发、确认、恢复、停用和退役。
3. 验证重启后新实例 `coverage_seconds` 不足时为 `hold`，不误触发也不误恢复。
4. 验证写入失败不影响请求响应，且不产生上游尝试或结算。
5. 桌面与 390px 验证规则创建、样本展示和入口统计联动。
6. 同一提交完整 029 与 GitHub 检查通过后合并。
