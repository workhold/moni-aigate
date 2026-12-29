# P2 Sub2API 只读管理连接

状态：实施切片。基于固定参考 `Wei-Shaw/sub2api@10ba8f9b4dc2e6023d4a9879ab77b21841babd10` 审计，接入只读 AdminConnector，不开放下游写入、OAuth 交换、session 导入、余额刷新或探测。

## 目标

- 使用服务端专用 `x-api-key` 受限管理员密钥读取 Sub2API 的账号、分组和代理候选。
- 在 aigate 同源管理台展示当前与前一次成功快照，并生成只读差异草稿。
- 明确展示账号类型、调度状态，以及 OAuth/session 信息当前不可读的边界。凭证内容、`extra`、代理用户名/密码、OAuth/session token 永远不进入快照、日志或 DOM。
- 保留渠道版本、连接名、观察时间和错误状态。停用、换版、连接失效时只读历史，不自动刷新。

## 读取合同

连接文件使用 `SUB2API_ADMIN_CONNECTIONS_FILE`，每项仅允许 `name`、`service_url`、`admin_url`、`token` 四个字段。`admin_url` 必须是 origin，token 只在服务端进程内使用。连接器只请求以下 GET，并为每个集合使用 `page=1..N&page_size=100` 的有界分页。

- `/api/v1/admin/accounts`，需要 `accounts.read`。只保留 ID、名称、平台、类型、状态、调度、优先级、代理 ID 和到期/限流状态。没有 `accounts.identity.read` 时不显示邮箱、套餐和订阅信息。没有安全的 OAuth/session 读取接口时状态为 `not_readable`，不能推断 token 或 session 是否存在。
- `/api/v1/admin/groups`，需要 `groups.list.read`。只保留 ID、名称、平台和状态。受限 key 不保证返回倍率或模型白名单，因此缺失时保持 unknown。
- `/api/v1/admin/proxies`，需要 `proxies.read`。只保留 ID、名称、协议、主机、端口、状态和到期时间，丢弃用户名和密码。

`/channels`、通用 `/settings`、OAuth/session POST、额度刷新和任何写方法不属于本片。连接器 `Write=false`。Sub2API 的 full-access key 不接受为安全凭据，缺少受限权限时整次读取失败并留存 `access_denied`。

## 安全和故障边界

- 下游响应只经过白名单投影，任意 `credentials`、`extra`、API key、cookie、refresh token、private key 和未知嵌套对象被丢弃。
- 不访问 `force=true` 用量端点，不触发 OAuth 交换、刷新、session 导入或供应商请求。
- 分页不完整、重复 ID、响应 envelope/类型不符、重定向或 token 回显均丢弃整次快照。
- 观察写入 append-only 表，按渠道版本和连接保存最近两个成功快照，失败也保存错误记录。历史记录不可更新或删除。
- 快照只说明 Sub2API 管理面可读，不授予账号、OAuth、供应商、成本或 commercial 资格。镜像与源码 provenance 未确认时保持 `unknown`。

## 验收

- Provider HTTP 测试覆盖分页、权限拒绝、重复/畸形响应、敏感字段丢弃和无下游写方法。
- PostgreSQL/HTTP 测试覆盖渠道版本绑定、观察历史、权限矩阵、换版冲突和同源 DTO。
- 管理台桌面与 390px 能看到账号、分组、代理、会话不可读提示和配置差异，刷新只发 GET，不出现下游 token。
- 同一提交完成 `make check`、完整 serial 029 `41/41/0/0`、桌面与 390px 浏览器 10/10 后方可合并。
