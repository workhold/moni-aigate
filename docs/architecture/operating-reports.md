# 经营报表与对账导出（026）

2026-11-15（034.5）。平台报表页已接入当前业务事实的只读经营报表：按请求创建时间筛选，分别展示 COIN 消费/退回/净额、分币种付款基准、独立现金退款、可空的同币种毛利、模型汇总、渠道采购成本和请求明细，并导出CSV。[026规格](../../specs/026-operating-reports/spec.md)保留窗口与权限边界，[034规格](../../specs/034-virtual-coin/spec.md)固定付款基准和现金退款口径，[034.5验证记录](../verification/034-5-reporting-wallet-composition.md)说明实际执行范围。

## 模块与读取链

```mermaid
flowchart LR
    Web[平台报表页\n筛选、汇总、明细、CSV]
    HTTP[server\n平台授权、参数、错误映射]
    Reader[reporting.Read\n一次 RR READ ONLY / 最多5秒]
    DB[(当前文本与媒体业务事实表)]
    Aggregate[精确聚合\nCOIN一次 / 全部尝试成本\n分配边法币 / 独立现金退款]
    Output[安全 JSON / CSV]
    Web -->|同源会话 GET| HTTP
    HTTP --> Reader
    Reader -->|请求队列后读取其 attempts| DB
    DB --> Aggregate
    Aggregate -->|完成回滚与清理后返回| Output
    Output --> Web
```

[读取器](../../internal/reporting/read.go)以必填`from/to`和可选tenant/model ID建立请求队列，窗口为`[from,to)`、不超过31天。先限量读取5001条，超过5000请求返回422而非截断总额；随后只读队列内全部attempt（文本每请求至多两次）、原结算分配边及其lot/receipt，现金退款按同一时间窗和可选tenant独立汇总。查询与`as_of`共享新RR只读事务、同一最多5秒工作context；rows排流后ROLLBACK，连接健康idle才Release，必要销毁共用独立5秒清理预算。任何读取、校验或清理失败都没有部分报表。报表不发模型请求、不修改资金、不影响准入。

## 数据与口径

| 现有数据 | 关联与用途 |
| --- | --- |
| request_records | 创建时间窗口及tenant/model筛选；请求ID是收入计数单位 |
| settlements | 按request+tenant关联唯一结算；已收费及截至快照的累计消费退款；缺失则未结算 |
| upstream_attempts | 按request读取全部尝试；仅contract/invoice且非NULL金额为已知成本，其余计未知 |
| tenants、models、channels | 当前可见名称；稳定ID保留准确关联身份 |
| media_requests、media_settlements | 媒体请求创建窗口及唯一媒体结算；`charged_amount`只在媒体request侧计一次，released或未结算请求不伪造收入 |
| media_attempts | 按租户与尝试 ID 去重。仅租户、请求、尝试三者均匹配的媒体结算提供该次成本，其他尝试保留未知，不能把 `raw_amount` 当供应商成本 |
| funding_settlement_lots、media_settlement_lots | 文本/媒体唯一结算到原lot的charged分配边；按入选请求关联，媒体需同时匹配租户和请求 ID，窗口外同号分配边不参与汇总 |
| funding_lots、funding_receipts | 提供分配边的issued_amount、basis_kind、fiat_currency/fiat_amount及冻结buy_rate_version_id；不进入请求写路径 |
| cash_refund_orders | 仅completed状态的实际paid_fiat_amount，按approved_at窗口和可选tenant汇总；独立展示，不按请求重复分摊 |

[聚合器](../../internal/reporting/report.go)在请求侧只计算一次结算，再累加每次尝试成本，避免重试造成消费翻倍。`charged/refunded/net_revenue`是COIN微币，`net_revenue=charged-refunded`仅表示净消费币数。每条分配边用`big.Int`计算`floor(charged×fiat/issued)`得到整数微法币并按币种进入`payment_basis`；grant/opening计零，unknown、缺买入版本/法币字段、缺失或charged合计不完整的分配边都使毛利为null。只有未结算和未知成本均为零、分配完整且付款基准仅含CNY时，才提供`gross_margin=payment_basis.CNY-known_provider_cost`，多币种不隐式换算。采购成本继续是CNY微元，金额均用十进制字符串和`big.Int`，毛利允许负数。渠道只汇总成本，不分摊客户付款基准。

`cash_refunded`按币种汇总completed现金退款，不冲减付款基准，只填充summary；model/request映射及请求级CSV现金退款列为空。探测、钱包充值/赠额、手续费及税费不纳入消费或采购成本，报表不宣称法定会计收入、现金流或平台净利润。

原[累计钱包报表](../../internal/server/reports.go)读取reports-v1异步投影，表达入账、消费、退款与释放累计并显示待投影数量；026直接读取当前请求/结算/成本事实。两者服务不同口径，经营报表不依赖投影刷新，也不替代钱包权威账本或离线重建。

## 权限、输出与控制台状态

`GET /api/platform/reports/operations`与`.csv`沿现有会话、MFA策略、单活Guard和平台中间件，仅admin/finance_operator/finance_approver/platform_observer可读；客户owner/billing_viewer/member均403。034.5复用APP对现有请求、结算、分配、来源、回执和现金退款表的SELECT，不新增表、迁移、角色或运行时写权限。响应不包含凭据、prompt、模型正文或供应商凭据。

[HTTP](../../internal/server/operating_reports.go)拒绝重复/未知参数，非法筛选400、请求上限422、数据库/超时503；所有响应no-store，错误不输出SQL/cause。CSV先在内存完整生成再发送，固定文件名、UTF-8与nosniff；[CSV编码](../../internal/reporting/csv.go)保留COIN与法币整数微单位、分币种付款基准列，未知毛利留空，对文本前导空白/control后的公式前缀转义。每次导出独立新快照，可能与旧屏幕的`as_of`不同。

[OperatingReport](../../web/src/components/OperatingReport.vue)嵌入[ReportsView](../../web/src/views/ReportsView.vue)，默认最近7天，请求明细按同一返回快照本地分页，携带客户、来源与请求 ID 进入[请求与利润](../../specs/041-profit-hybrid-platform/p2-request-profit-workbench.md)。多次媒体尝试在窗口内保留已知部分和未知项，单笔工作台只显示逐次事实。[状态模块](../../web/src/operating-report.ts)只接受`currency=COIN`、`amount_unit=micro_coin`及严格的CNY/USD字符串映射，消费用COIN格式化，付款基准/采购成本/现金退款/毛利用法币格式化；筛选、路由、身份变化和卸载时废弃旧结果，只接受当前generation/sequence的响应。下载验证CSV类型与认证事件，失败不保存错误文件，object URL使用后回收。启用034.6约合时仅在COIN格式化结果上附加展示版本与“仅供参考”，付款基准、采购成本、现金退款和毛利不套用该展示比例。请求行计量元数据按042封闭三态联合解析——完整文本快照、媒体空`schema_id/schema_digest/variant_key`三元组（`profile_version`为`media_requests`的非零UUID）、防御性无快照文本（四元组同时为空）；`protocol/execution_kind`各自独立允许`''`缺失标记或既有闭集值，任何部分三元组、伪造媒体快照、半快照或未知非空枚举仍整表拒绝，不跳行、不补造`default`或从当前模型推断schema（[042规格](../../specs/042-operations-report-metadata-states/spec.md)）。

模块已接入默认平台HTTP/控制台；原始026结果见[历史验证记录](../verification/operating-reports.md)，034.5当前结果见[本片验证记录](../verification/034-5-reporting-wallet-composition.md)。正式供应商账单同步、法定会计收入、现金流、异步报表、生产容量及性能不属于本片。

## 027来源与028统一计量的衔接

027及034.2的六类来源入账与非现金opening都不直接进入settlement消费币数；034.5只把原结算分配边join到共享lot/receipt以计算付款基准，请求charged仍只从唯一settlement读取，因此多lot不会重复计消费。实际023后来源/CSV及四来源305入账但经营消费0的历史证据见[来源验证](../verification/wallet-sources.md)；034.5的真实付费、赠送、unknown、USD、现金退款及跨租户负控见[本片验证](../verification/034-5-reporting-wallet-composition.md)。

028已经从原request不可变快照读取protocol/execution_kind/profile/schema/variant，筛选、JSON、CSV及前端沿同一合同工作；不能从当前model profile推断历史。当前媒体接缝继续使用同一只读RR快照，把media_requests与media_settlements映射为请求事实，把media_attempts映射为全部attempt事实；媒体操作可通过protocol筛选，video_generation使用asynchronous执行类型。金额继续读原settlement和全部attempt投影，不从向量或`media.raw_amount`重算，也不因人工客户量确认而把上游未知成本改成0。任务生成归原提交request，实时按收费轮次request；poll/下载/heartbeat不增加收入或生成attempt。媒体 supplier cost 只从结算时冻结的 known/unknown 快照读取，失败、取消、缺失或未知消费仍进入未知成本并使毛利为null。跨维度数量若另行汇总须按schema/dimension/unit/side分组，不把Token、图片、字符和时长相加。实施范围见[028消费者清单](../../specs/028-unified-metering-media/u-consumer-inventory.md)与[阶段出口](../../specs/028-unified-metering-media/tasks.md)。

## 041-P0 净付款、成本时点与原币向量

2026-11-24 起，同一 `reporting.Read` 管线扩展 041-P0，不新增利润数据库或第二读权威。文本/媒体分配边同时读取 lot ID 和累计 `funding_consumption_refund_lots`，以 `floor((charged-cumulative_refunded)×fiat/issued)` 计算净付款基准；按边重算而不是从 gross 逐笔减去向下取整退款。退款币回到原 lot 后再次消费形成新请求的正常边，原请求已被冲减；每 lot 净消费超过 issued 或净基准超过原 receipt 付款时整份报表失败，不截断坏事实。独立现金退款仍只进入 `cash_refunded`。

outer 继续读取 `upstream_attempts` 的当前成本指针；`attempt_cost_components` 的每 component 最高 revision 作为 inner 成本加入原采购报表，但不增加 outer attempt 数或客户收费。`provider_cost` 和 `payment_basis` 分别保存 CNY/USD 原币向量，兼容 `known_provider_cost` 只保留 CNY 标量。任何 outer/inner 未知、未结算或付款分配不完整均使贡献毛利为空。

contract 成本产生 `provisional_gross_margin`，全部相关成本为 invoice 才产生 `bill_confirmed_gross_margin`；`cost_as_of/cost_revision` 跟随最新观察/更正，负值保留。同币种标 `original_currency`；交叉币种仅使用新 offer 的请求冻结 FX，标 `fx_snapshot` 并列出政策 ID，不能称实收现金毛利。请求增加 offer/task 字段，`offer_reports` 复用同一聚合器；CSV 在原25列后追加新字段，前端以暂估/账单确认/FX折算标签显示，绝不称净利润。

权限、31天/5000请求、5秒只读事务与现有平台角色不变。数据库配置写入、external commercial、真实供应商账单同步和生产资格仍由各自 SDD 门禁控制。
