# ZQ 逐笔 credits 核对

本地离线比较同一供应商账户、同一模型、同一计价区间的两份脱敏导出。仅支持消费记录中 `quota` 一单位等于一 credit 的账户。先确认这项换算与导出范围，再核对。命令不连数据库或供应商，不读凭据，不改客户收费或采购成本。详见[核对合同](../../specs/041-profit-hybrid-platform/p3-supplier-credit-reconciliation.md)。

## 准备两份私有文件

在仓库外受限目录中使用 `umask 077` 创建文件。每份为普通 JSON 文件，权限建议 0600，不接受符号链接、组或其他用户可访问的文件。每份上限 2 MiB、1–5000 行。禁止带出明文请求标识、令牌、请求正文或响应原文。下例金额和摘要均为合成数据。

`statement.json` 来自逐笔消费和同区间目录。费率为每个 token 或每次请求的 credits，使用非负十进制字符串，整数最多 18 位，小数最多 6 位。扣费、用量均为非负 64 位有符号整数。不能用汇总余额或估值填补缺失的 `quota`。

```json
{
  "supplier": "ZQ",
  "model": "demo-model",
  "unit": "credits",
  "pricing": {
    "prompt": "0.001", "completion": "0.003",
    "input_cache_read": "0.00003", "input_cache_write": "0.002", "request": "0"
  },
  "records": [{
    "downstream_id_hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "quota": 1, "prompt_tokens": 110, "completion_tokens": 9,
    "cache_read_tokens": 10, "cache_write_tokens": 90, "reasoning_tokens": 5
  }]
}
```

`attempts.json` 来自同一范围的本地执行和资金事实。

```json
{
  "supplier": "ZQ",
  "model": "demo-model",
  "records": [{
    "downstream_id_hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "end": "client_cancelled", "usage_state": "conflicting", "input": null, "output": null,
    "billing": "pending_reconciliation", "settlements": 0, "charged_micro": null
  }]
}
```

- 两侧分别对原始下游请求 ID 的 UTF-8 字节取 SHA-256 小写十六进制。ZQ 取消费日志的请求 ID。aigate 按 `upstream_attempts.id = execution_evidence.outer_attempt_id` 找 `source=execution` 的 `evidence.downstream_request_id`。排除已知未发出或明确未消费的请求。若消费可能发生但 ID 缺失、执行证据冲突或来源不唯一，应停止该批核对，不能通过删行取得通过。命令拒绝空值、全零串与空字串、`missing`、`unknown` 的摘要。它无法验证上游导出是否完整、是否来自正确账户，或发现两边都漏掉的行。
- 按同一尝试的原终态填 `end`（结束原因）和 `usage_state`（零售用量状态）。`confirmed_final` 时将 `input`、`output` 填为已确认的非负整数，明确的零如实填写。`missing`、`conflicting`、`provisional`、`estimated` 时两项均填 `null`，即使原始记录存在流式进度或估值。状态与数量不符会拒绝整批输入。禁止从供应商扣费推断客户用量。
- 按所属请求填 `billing`、结算行数和客户实扣微单位。`pending_reconciliation` 对应 0 行和 `null`，`released` 对应 1 行和 0，`settled` 对应 1 行和非负整数。客户实扣仅用于判定是否存在扣款，不与 credits 比价。
- 此片用于单次派发的直连样本。若存在多次尝试，不可将整笔客户扣费分别归因给各次上游尝试。重放旧的已关联报告时只投影上述字段，明确标记为重放，不能据此声称独立查证源日志。

## 可选计价规则

有明确计费依据时，可向 `statement.json` 顶层添加 `rule` 对象，例如以下合成配置。缺证请省略整个字段。

```json
{"rounding": "nearest", "minimum": 1, "evidence_sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
```

每笔线性值按固定请求费、普通输入（总输入减缓存读写）、缓存读、缓存写和总输出分别计价。推理已包含在输出中。账单缓存写入量不可替换成响应中的缓存创建量。全程使用整数微 credits。仅对正金额逐笔向下取整（`floor`）、向上取整（`ceil`）或取最近整数（`nearest`），再应用显式最低额 `minimum`。

规则摘要标识独立保存的依据。最近整数遇到正好半个 credit 时，需要额外提供与主依据不同的 `half_up_evidence_sha256` 说明半值进位。没有独立依据时标为 `tie_unverified`。精确零标为 `zero_unverified`，无规则为 `unknown`。命令不验证文档真实性或将拟合结果认定为合同。

## 运行与解释

在仓库根目录构建。将 `AUDIT_DIR` 指向仓库外已准备好的私有目录。使用编译产物以保留退出码。

```sh
umask 077
go build -o "$AUDIT_DIR/supplier-credit-audit" ./scripts/supplier-credit-audit
"$AUDIT_DIR/supplier-credit-audit" --statement "$AUDIT_DIR/statement.json" --attempts "$AUDIT_DIR/attempts.json"
```

报告只按账单行号定位，保留原始用量状态、舍入方式、最低额和半值进位是否有独立依据。金额均为十进制字符串，差额方向为实际减估算。缺证的规则估算及对应差额为 `null`，汇总也保留未知。示例应返回 `hold`，目录线性值 0.2173 credits，逐笔实扣 1 credit，规则估算为空。

| 退出码 | 含义 | 处理 |
|---|---|---|
| 0 | `matched`，各笔估算和用量均与输入相符 | 保留来源和规则版本，仅证明当前输入相符 |
| 1 | `hold`，存在差异、缺证、待核对或供应商已扣而客户未扣 | 复查对应行的计量、取消与结算状态，按原财务流程处理 |
| 2 | 输入、范围或一一匹配错误，或输出失败 | 停止使用结果，检查权限、字段、范围与重复记录 |

取消表明客户端断开，供应商可能已完成或收费。不得自动重试、修改客户账务、补扣逾期费用，或将此报告当作法币发票、毛利确认或生产资格。
