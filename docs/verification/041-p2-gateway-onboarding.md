# 041-P2 上游网关接入验收

## 环境与范围

2026-12-07，主线基线 `a475347` 上的接入切片。后端使用一次性 PostgreSQL 16.15；浏览器访问独立的 aigate 实例。New API `v1.0.0-rc.52` 和 LiteLLM `v1.110.1` 均运行真实本地网关进程，供应商出口连接确定性 mock，无真实供应商请求、费用或客户扣费。

## 证据

- 专用 PG 的 `-race` 专项覆盖网关试调、目录发现、已发布路由的外部转发、商业资格门禁和 K3-Dynamic 回归。探测回执幂等，撤销或漂移、断流、用量缺失及未知结果分别验证。
- Chrome 桌面 1440px（New API 预设）与 390px（LiteLLM 走通用网关）通过端到端验收。管理员输入渠道信息、读取 `qa-compose-chat`、确认一次 Chat SSE 试调，取得真实网关返回的终态与最终用量，最后将绑定带入路由编辑器。两次均核对目标模型的 active revision、启用状态、公开状态和绑定在草稿前后相同，以及试调对话框未超出视口。
- LiteLLM 样本带有冗余的 `completion_tokens_details.text_tokens`。该字段只在试调中按细分和总量一致性检查，标准 Chat 客户计费解析继续拒绝未知非零维度。
- 前端测试 405 项通过，类型检查、生产构建与 Compose 配置渲染通过。

```sh
TEST_DATABASE_URL='postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable' \
  go test -race -p 1 -count=1 -run 'GatewayOnboarding|ExternalRelay|DiscoveryHTTP|ReleaseEvidence|K3Dynamic' \
  ./internal/config ./internal/provider ./internal/operations ./internal/catalog ./internal/server ./internal/billing
```

网关镜像摘要分别为 `sha256:3015ce453f9a0cc1b4f332e145b5006a813f0b9a03e7c7573fde9a6ae528f015` 与 `sha256:a59d746be84b1bbf6afd665ea5a86bbe382460d2670c4bc16fa80c64d5b264e3`。本记录不授予真实供应商、商业发布或生产资格，041-P1 的完整 029 验收单独记录。

## 管理台维护验收

2026-12-08，专用 PostgreSQL 16 和实际应用进程的 Chrome 专项通过。桌面与 390px 都保留同渠道两个上游模型的绑定，仅修改所选模型的权重并回读原熔断与缓存配置。该用例也纳入 029 的平台浏览器流程。

管理员通过表单更新地域并保留原模型授权。管理员和租户所有者分别关联已有账号并回读成员列表。人工核款和消费退款的制单按钮反映实际单人运营设置，Asia/Shanghai 环境下服务端返回 UTC 时间，前端可正常读取开关。

PostgreSQL/HTTP 专项覆盖高级策略与物理模型保留、预期渠道版本、商品路由拒绝、商用资格与不可精确编辑的采购上限。钱包单人运营专项还检查拒绝路径、操作回执与时间格式。
