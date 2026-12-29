# 041-P3 New API 固定池 test-only 纵切片

状态：**test-only 合同已落地，inner dispatch 仍未证明，不能进入 commercial**。

## 目标与边界

本片把 New API 固定池的最小可审计输入和裁决写成独立工具。它不向
New API 写配置，不改变 aigate 的生产路由，不创建迁移，也不把一个
`external_relay` 的上游 POST 当成 New API 内部账号派发证据。

固定池清单必须绑定不可变的 `pool_version`、规范 `pool_digest`、实际模型、
重试 generation 和成员 ID。成员清单只允许同一实际模型与受控映射。只读
`GET /api/channel/` 观察需要确认成员仍存在、启用并暴露相同模型/映射。

## 证据合同

`dispatch.json` 只能来自受信任的本地 New API 日志或调试接缝，且每条记录
同时包含以下安全投影：

- 外层请求 ID 与独立的内部请求 ID；
- 实际选中的 New API 渠道 ID；
- 实际模型和安全账号伪名；
- 相同的池版本、池摘要和重试 generation；
- 一个已结束的内部派发记录。

外层 `X-Request-Id`、aigate 的 `attempt_id`、New API 渠道列表或响应中的
`model` 字段都不能替代内部请求 ID、账号伪名和实际模型证据。缺少任一项时
工具输出 `unproven`，`commercial_eligible=false`，保持待核对。

同一个 outer request 出现多个 inner dispatch、池摘要不匹配、模型不匹配、
成员停用或映射漂移都会输出 `unproven`。只有池观察和内部派发证据都匹配时
才输出 `proven`。这个 `proven` 仅表示 test-only 证据合同完整，不授予真实
供应商、商业或生产资格。

## 工具与测试

`scripts/new-api-fixed-pool` 接受脱敏的固定池清单、`/api/channel/` 观察和
可选内部派发观察。它严格拒绝未知 JSON 字段、重复键、权限过宽的证据文件、
占位摘要、非法模型/请求/账号标识和摘要重算不一致。退出码分别为：

- `0`：池与 inner dispatch 证据匹配，test-only `proven`；
- `1`：输入合法但证据缺失或不一致，`unproven`；
- `2`：输入格式、权限或摘要非法。

专项测试覆盖缺少 inner dispatch、同 generation 的成功匹配、模型漂移、停用成员
和同一 outer request 的重复内部派发。当前仓库没有可核验的 New API 内部账号
伪名/请求 ID 接口，故默认结论仍为 `unproven`，不得勾选 P3 固定池任务或开放
New API commercial。
