# 041-P2 ExecutionAdapter 与 ExecutionEvidence 首片

## 目标

在现有 `provider.Client` 外建立一次执行的薄接缝，并把每次 outer attempt 的执行事实追加为 `ExecutionEvidence`。本片**不改变**任何选择、首事件、取消、重试、结算或成本结果，只增加可审计证据。

## 接缝

```go
// internal/execution
type Adapter interface {
    // Do 执行一次上游调用。它接收已冻结的执行身份，返回 provider 的原始
    // Response 与本次执行证据。Response 的流式语义、取消传播和错误分类
    // 与直接调用 provider.Client.Do 完全一致。
    Do(ctx context.Context, frozen *routing.FrozenExecution, endpoint provider.Endpoint, request provider.Request) (*provider.Response, Evidence, error)
}
```

- `frozen == nil` 表示该模型尚未发布 ExecutionPolicy。适配器退化为纯透传，仍产出一条 `policy_unbound` 证据，但字段保持缺失，不做任何强制。当前主线所有普通模型都走这条路径，因此接缝对现有流量零行为变化。
- `frozen != nil` 时适配器校验 `MaxOuterAttempts=1`、`InnerMaxAttempts=1`、`MaxRelayDepth=0`、`SettlementMode=fixed_full_reservation`、`CacheMode=disabled`，失配返回错误且不发起上游调用。这是服务端强制，不依赖客户端声明。
- 适配器不持有钱包写权限，不改变商品、物理模型、客户售价或 route revision。

## Evidence

每条证据含：

| 字段 | 来源 | 缺失时 |
| --- | --- | --- |
| `adapter_kind` / `adapter_version` | 常量 `passthrough` / `v1` | 不缺失 |
| `outer_request_id` / `outer_attempt_id` | FrozenExecution | 不缺失 |
| `channel_id` / `channel_version_id` / `binding_id` | FrozenExecution | 不缺失 |
| `physical_model_id` / `upstream_model` | FrozenExecution / candidate | 不缺失 |
| `execution_policy_id` | FrozenExecution | `policy_unbound` |
| `inner_pool_version` / `inner_pool_digest` | FrozenExecution | `unknown` |
| `downstream_request_id` | 仅从单值 `X-Request-Id` / `X-Oneapi-Request-Id` 读取，排除渠道凭据回显和已知凭据格式 | 执行观察 `missing`，终态观察 `unknown` |
| `final_account_alias` | 当前无来源 | `unknown` |
| `actual_model` | 响应 `model` 字段 | `unknown` |
| `protocol_outcome` / `transport_end_reason` | 现有 finalization 同源判定 | 不缺失 |
| `first_content_at` / `committed` | 现有流式观察 | `missing` |
| `usage_status` / `cost_status` | 现有计量与采购事实 | `unknown` |
| `child_dispatch_count` | 当前恒为 0（max_relay_depth=0） | 不缺失 |
| `observed_at` / `evidence_digest` | 服务端时钟 / canonical SHA-256 | 不缺失 |

**ExecutionEvidence 不是终态权威。** 客户交付仍读 `finalization_records`，用量仍读 `metering_events`，成本仍读 `upstream_attempts`。证据只追加，不覆盖任何权威状态，不参与结算判定。

每个 attempt 产生两条独立证据：`:execution` 记录适配器调用观察（在 `Provider.Do` 返回后立即追加），`:finalization` 记录终态观察（在现有 finalization 落库后追加）。两条用不同 `source_event_id`，互不覆盖；`Committed` 对非流式表示协议达到完整终态（内容在 finalization 之后才写出），对流式表示已成功写出内容。

## 持久化

- `current_030` 追加 `execution_evidence` 表，`UNIQUE(outer_attempt_id, source, source_event_id)` 与 `evidence_digest` 判重。
- 同键同摘要幂等忽略；同键异摘要写入 `execution_evidence_conflicts` 并保留两条，不自动裁决。
- APP 仅 `SELECT/INSERT`，`PUBLIC` 无权限。表不可变，追加触发器拒绝 `UPDATE/DELETE`。
- 证据写入与业务 finalization 分离：写入失败只记录安全错误码，不改变请求结果。恢复不用新证据覆盖旧证据。

## 验收

1. 单元测试：`frozen == nil` 透传不改变 Response；policy 失配在上游调用前拒绝；证据摘要稳定且字段白名单完整。
2. PostgreSQL：同键同摘要幂等、同键异摘要入冲突表、不可变触发器生效、APP 无 UPDATE/DELETE 权限。
3. 端到端：直连成功、New API 转发成功、断流缺用量三种场景各产出一条证据，且 `metering_events`、`finalization_records`、`upstream_attempts` 与改动前完全一致。
4. 端到端补充：流式成功记 `Committed=true`，断流记 `Committed=false` 且带 `transport_end_reason`；两者都不改变 finalization/metering/attempt 计数。
5. 同一提交完整 029 与 GitHub 检查通过后合并。
