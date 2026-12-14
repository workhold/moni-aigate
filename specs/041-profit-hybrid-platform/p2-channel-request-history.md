# 041-P2 按渠道版本查看调用记录

「上游渠道」的「调用记录」默认查当前版本最近 24 小时的已持久化文本上游尝试。可以切换该渠道历史版本、调整记录时间、按上游模型精确筛选，并选择失败或待核对。每条记录是一条尝试；同一请求回退到其他渠道时，各渠道只展示自己持有的尝试。点击完整请求 ID 打开 `/platform/reports?request_id=…&tenant_id=…&source=text`。

## 读取合同

平台管理员通过现有同源管理会话读取。接口使用现有分页信封 `{data,request_id,next_cursor}`，每页最多 50 条；渠道和版本 ID 必须为规范非零 UUID。参数无效、重复或未知返回 400，渠道不存在或版本不属于该渠道返回 404。

- `GET /api/platform/channels/:id/request-versions[?cursor=…]` 读该渠道所有版本，每行固定 `id,channel_id,created_at,is_current`。包含无调用的版本、停用渠道的历史和直连版本。按创建时间及 ID 倒序分页。
- `GET /api/platform/channels/:id/request-attempts?version_id=…[&from=…&to=…][&model=…][&status=failed|pending][&cursor=…]` 读选定版本内的尝试。窗口按尝试建立时刻，左闭右开；默认最近 24 小时。显式起止时间必须成对提供，为带时区的 RFC3339，窗口最长 31 天；翻页需要显式窗口，控制台在一次翻页链内固定窗口和筛选。模型精确匹配已记录的上游模型，保留安全的历史模型标识。按尝试创建时间和 ID 倒序分页。
- 逐行返回 `id,request_id,tenant_id,channel_id,channel_version_id,sequence,model_name,upstream_model,created_at,delivery_state,protocol_outcome,supplier_usage_status,request_status,billing_status,cost_status`。协议与供应商用量使用与单请求查单相同的最近尝试级收尾，无证据时为 null。采购依据和客户收费状态分别显示。
- 失败按尝试判断：派发状态为 failed 或协议终局为 failed/incomplete；后续尝试成功不改变首条失败记录。待核对包括客户收费 pending_reconciliation、尝试派发状态 unknown，或已结束的尝试仍无已知采购成本。进行中的普通尝试在没有其他异常时不会被待核对筛选纳入。两个筛选的结果可以重叠。
- 查询只使用单条语句读取当前事实，不暴露凭据、请求内容或原始上游响应，不访问上游、不发起试调、不触碰账务。控制台关闭、切渠道、切版本、切筛选、退出或切换身份后旧结果不覆盖新范围。试调历史继续独立读取。

从[上游质量](p2-upstream-quality.md)进入时传入固定起止时间、精确模型及所选版本。`status=quality_failed` 排除客户取消及明确未发出，原 `failed` 保留。`pending` 另含内层最新成本组件的缺口。监控内的查单链接在新标签页打开以保留原始排行和调用记录。

## 验收

在专用 PostgreSQL 核对客户尝试、时间边界、空页、分页、版本/渠道隔离与角色。桌面与 390px 验证直连成功、真实本地 New API 转发成功及断流缺用量，核对失败与待核对筛选、回退后逐次归属、旧版本切换及直接查单。New API 使用隔离模拟供应商。以同一提交运行完整 029。
