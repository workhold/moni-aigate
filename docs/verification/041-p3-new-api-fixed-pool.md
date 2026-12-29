# 041-P3 New API 固定池 test-only 验证边界

本片只加入脱敏证据审计工具和纯本地单测。它没有启动 New API，也没有发送
真实推理请求，因此不构成 New API 固定池或供应商资格验收。

当前 aigate 的 New API 连接器只读 `/api/channel/`，可以观察内部渠道 ID、
启用状态、模型列表和映射。它没有取得可核验的内部账号安全伪名、实际模型
回读与独立 inner request ID。单次 aigate→New API 的 external relay POST 只
能证明外层派发，不足以证明池内选择。

`scripts/new-api-fixed-pool` 对合法的脱敏清单和渠道观察输出 `unproven`，
直到可信本地日志或调试接缝提供完整的 inner dispatch 记录。缺证不按成功、
零成本或唯一内部账号解释，也不改变现有 `release_external_commercial_unsupported`
门禁。
