# 041-P2 上游网关试调历史

## 范围

平台管理员从「上游渠道」的外部网关记录打开「试调历史」。默认选择渠道当前版本，允许切换渠道的旧版本。版本及试调记录分页读取。渠道停用、隔离、凭据撤销或环境关闭试调开关后，仍可以查历史。

## 读取合同

两个接口沿用平台管理员的只读会话权限和管理列表信封 `{data,request_id,next_cursor}`，按 `created_at DESC,id DESC` 游标分页，每页最多 50 条。渠道 ID、版本 ID 是规范的非零 UUID。重复或未知查询参数、无效 ID 或游标返回 400。渠道不存在、不是外部转发网关，或指定版本不属于该渠道时返回 404。

- `GET /api/platform/channels/:id/onboarding-probe-versions[?cursor=…]` 返回渠道的外部转发版本。每行返回 `id`、`channel_id`、`created_at`、`is_current`。当前版本和无试调的版本也可选，便于明确空结果。
- `GET /api/platform/channels/:id/onboarding-probes?version_id=…[&cursor=…]` 仅读该版本的已有试调。每行返回 `id`、`channel_id`、`channel_version_id`、`upstream_model`、`created_at`、`completed_at`、`status`、`protocol_success`、`usage_status`、`latency_ms`、`error_code`、`cost_status`。从持久试调意图关联发现的渠道与版本，再关联可空终态，所有列来自同一查询快照。
- 意图存在而终态尚未落库时，`status=pending`，终止时间、协议终态、用量状态、耗时与错误代码为空。界面显示「待核对」和「用量待确认」。存在终态时复用试调判定，成功为 `passed`，已记录的失败为 `failed`。终态的用量保留 `confirmed_final/provisional/missing/conflicting`。成功的错误代码为空。采购成本始终为 `unknown`。
- 查询只返回列出的诊断元数据。查看、刷新、切换版本及分页只访问 aigate 同源 GET，不解密凭据、不重放或新建试调、不写审计与客户账务。刷新重新读取选中版本的首屏，保留版本选择；重新打开入口可从已存历史找回待核对记录。切换渠道、版本、账号或关闭入口时，已失效的响应不能覆盖当前结果。

## 验收

专用 PostgreSQL 验证管理员权限、已记录通过与失败、纯意图待核对、旧版本隔离、空页与游标、禁用试调后依然可读。浏览器在桌面与 390px 验证入口、版本切换、刷新后找回待核对试调，并核对读取期间没有向模拟上游派发或增加试调意图。以同一提交运行完整 029。
