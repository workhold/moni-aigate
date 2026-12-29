# 041-P2 Sub2API 只读管理接入验证

状态：实现与隔离验收已完成。该记录验证 aigate 的受限管理面投影和同源控制台，不代表 Sub2API 生产资格、供应商资格或真实账号池/OAuth 合同。

## 实现边界

- 固定参考源码为 `Wei-Shaw/sub2api@10ba8f9b4dc2e6023d4a9879ab77b21841babd10`。本仓库只接入服务端 `x-api-key` 的只读 GET 适配器。
- 连接配置使用 `SUB2API_ADMIN_CONNECTIONS_FILE`，每项只允许 `name`、`service_url`、`admin_url`、`token`。token 不进入响应、历史快照、日志、导出或浏览器 DOM。
- 只读取账号、分组和代理的分页集合。OAuth/session、凭证、代理认证信息、系统 settings、额度刷新和任何写接口均不读取。
- 读取结果经过 provider 白名单投影，并在 catalog 读取历史时再次检查资源类型、规范数字 ID、字段集合、重复资源和模型白名单。异常或不完整响应整次失败并保留 `incomplete`/`access_denied`。

## 已运行检查

- Provider HTTP 伪服务测试覆盖安全投影、OAuth/session `not_readable`、分页不一致、重复 ID、权限拒绝和非受限 Key 预拒绝。
- PostgreSQL/HTTP 集成测试覆盖渠道版本绑定、只读历史、失败保留前一成功快照、管理员刷新、财务角色拒绝、通用 AdminConnector 不发起下游请求和敏感字段脱敏。
- 前端严格 DTO 测试覆盖资源白名单、规范 ID、重复字段/模型、跨连接基线和 OAuth/session 不可读提示。生产构建通过。
- 浏览器脚本在桌面和 390px 视口覆盖账号、分组、代理、配置差异、同源 GET 和无敏感字段 DOM。
- 同一提交的完整 serial 029 与双端浏览器结果由 PR 验收记录补充。

## 未宣称的内容

当前环境没有专用 Sub2API 实例和 scoped admin key，未进行真实 Sub2API HTTP 回读。既有外部上游 Compose 记录的 deterministic relay 仍是独立证据，不能替代本管理面或真实 OAuth/session 资格。镜像与源码的 provenance 也不在本切片内重新认证。
