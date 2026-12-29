# 041 实施任务与验收台账

状态：R0 已通过 PR #32 合入；P0 聚焦经济基础已实现并完成本地专用环境验收（PR #33）。P1 已实现并通过专项 PG/HTTP/前端与 race 验证，完整 029 与最终 PR 见[P1 验证记录](../../docs/verification/041-p1-k3-dynamic.md)；P2 分片实施，P3 开始验证直连计量，不授予真实供应商、正式支付、external commercial 或生产资格。

## R0：总体设计

- [x] 固定最新 main 基线，确认 032/033 已合入且 external commercial 仍被拒绝。
- [x] 将商业目标收敛为质量约束下的成本优化、客户节省与可审计贡献毛利。
- [x] 冻结 aigate/direct/New API/Sub2API 责任矩阵，允许永久混合，禁止执行器链式互连。
- [x] 定义五类商品、K3-Dynamic 披露、封闭任务分类和场景质量证据。
- [x] 区分保守准入、contract provisional 与账单确认贡献毛利，记录 COIN/CNY、消费退款和累计 attempt 成本缺口。
- [x] 冻结 FrozenExecution/ExecutionEvidence、inner pool、全局/局部重试和恢复边界。
- [x] 定义一个 SPA 的三个工作台、AdminConnector 单写者和未知结果状态机。
- [x] 独立语义复核通过，修正文档冲突/第二事实源/隐性重试/虚假资格；最终窄复核无 blocker/major，随后仅按用户要求澄清 USD/CNY 商业首发范围。
- [x] 集成人 reviewed architecture refresh/check 与 `make check` 通过；R0 仅文档变更，不声明业务/生产验收。
- [x] 用户审查后才创建提交/PR；R0 已通过 PR #32 合入，未自动合入。

## P0：聚焦子规格与经济基础（已实现）

2026-11-25 路由门禁先收口跨币种最低毛利：`dynamic-v2` 普通动态路由用已付 CNY 实付分摊下界与供应商 CNY 上限比较，赠送/开账记 0，未知来源与 USD 整笔失败关闭；承接 P0 EconomicsSnapshot 的商品请求继续以 Reserve 冻结快照为唯一付款基准权威。USD 交叉估值、场景质量证据和贡献毛利读模型仍未实施。

- [x] 冻结 ServiceOfferVersion/TaskPolicy/QualityEvidence/EconomicsSnapshot 的 SQL、HTTP、ACL、故障和恢复合同。
- [x] 在 Reserve 冻结束付款基准、经济版本和节省参照；单位错误、未知付款/成本或商业所需 USD/CNY 估值缺失失败关闭。
- [x] 实现请求级累计供应商成本门禁；利润敏感商品在实现前固定单 outer attempt。
- [x] USD/CNY 均为一等付款与成本货币：保存原币向量，商业首发前完成保守 FxPolicyVersion、USD↔CNY 交叉组合和费用/取整反例；test-only 单 CNY 夹具不构成最终限制。
- [x] 复用并扩展现有 034.5 reporting gross_margin：补消费退款净付款基准、退款币再次消费去重、inner 成本和商品/任务维度；不新建利润聚合权威。
- [x] 区分 contract provisional/as-of 与账单确认贡献毛利；成本更正和负值可见。
- [x] 冻结 fixed_full_reservation 和服务端 ExecutionPolicy；首片 max_outer_attempts=1 写入商品/route/decision/FrozenExecution。
- [x] 修正架构/032/033/038 历史状态，保留历史记录而不倒写证据。
- [x] 完成专用 PostgreSQL、全仓 race、真实 main/HTTP、桌面/390px、独立生命周期和完整默认 serial-v1 029；41/41 PASS。详见[验证记录](../../docs/verification/041-p0-economic-foundation.md)。

## P1：direct-only K3-Dynamic test-only（已实现，验收见验证记录）

聚焦合同：[p1-k3-dynamic.md](p1-k3-dynamic.md)。

- [x] 独立逻辑商品与不可变披露；fixed_full_reservation、ExecutionPolicy max_outer_attempts=1、max_relay_depth=0、cache_mode=disabled、coding_non_reasoning、无降档、严格 reasoning 拒绝。
- [x] 注册版本化场景质量证据；按 execution profile/deployment scope 绑定并校验公开阈值，缺证/过期/撤回或低于阈值不进入候选。
- [x] direct/external 都在 sending 事务复核商品与证据有效期/撤回（P0 `profit_offer_dispatch_guard` 复用）；外部生成前原子 pool fencing 不在本片，guard 以 direct-only 预留合同。
- [x] 首批 direct 候选具有已知 CNY 成本和同场景质量证据；DeepSeek 为首选 mock/fixture 代表（备选 `glm-4.7-air`，全部本地 deterministic mock，不授予真实供应商资格）。
- [x] 复用 033 cost_first/sticky/replay；成本、质量和利润硬过滤先于排序（专项单测与 PG 链路覆盖）。
- [x] 响应回显商品 ID，客户请求详情显示实际服务模型/tier_changed（无降档结构下 tier_changed 恒不出现；物理模型按 `expose_to_customer` 披露）。
- [x] 专库及本地真实主进程的非流式商品回显、桌面和 390px 披露与请求详情、完整 029，见[验证记录](../../docs/verification/041-p1-k3-dynamic.md)。
- [x] [商品路由保护](p1-offer-route-guard.md)覆盖普通写入和激活、历史管理标记、公开披露与存量错位预占，保留普通模型回退。
- [x] [K3 专项](p1-k3-verification.md)补充逐块逻辑名、重复用量、会话继承与落库回放、首派前备选、两类计量冲突、断流恢复和无交付释放的测试。修复已知空前序成本向量在序列化时丢失的问题。
  - 合并门槛为同一提交的 K3 专库与本地真实主进程、浏览器和完整 029 复验、GitHub 全量检查。结果附于 PR，专项说明见[验证记录](../../docs/verification/041-p1-k3-dynamic.md)。

## P2：薄执行接缝与统一控制台（分片实施）

- [x] 上游网关接入首片，支持 New API 与通用 OpenAI 兼容渠道的管理员连接、目录发现、独立试调和路由草稿。[子规格](p2-gateway-onboarding.md) · [验收](../../docs/verification/041-p2-gateway-onboarding.md)
- [x] 上游渠道可按版本分页查看原试调历史，包括待核对意图。[子规格](p2-gateway-probe-history.md)
- [x] 上游渠道可按版本和时间筛选客户请求尝试，并回查原请求。[子规格](p2-channel-request-history.md)
- [x] 上游渠道可对比当前与历史配置，查看仍引用旧配置的活动路由并打开对应版本的调用和试调历史。[子规格](p2-channel-version-impact.md)
- [x] New API 只读管理连接，按渠道版本保存内部渠道配置，比较两次成功快照并标记路由影响。[子规格](p2-new-api-readonly.md) · [配置与验收](../../docs/verification/041-p2-new-api-readonly.md)
- [x] 网关监控首片按文本请求入口查看实际覆盖、完整写出、拒绝、失败、取消、缓存及回退恢复。[子规格](p2-request-impact.md)
- [x] 上游质量监控按渠道版本、模型查看协议成功率、流式首内容延迟、确认 Token、分币采购成本及缺口，按相同条件打开调用记录。[子规格](p2-upstream-quality.md)
- [x] 上游质量告警按渠道版本与精确模型观察成功率、首内容延迟和用量缺口，支持阈值回滞、最小样本、确认与自动恢复。[子规格](p2-upstream-quality-alerts.md)
- [x] 从[质量告警](p2-upstream-quality-alerts.md)定位版本与模型，区分滚动规则窗口和首次触发窗口，调用记录继承原始边界。
- [x] 无可用渠道告警按平台观察路由前 503 的分钟计数，支持窗口、触发与恢复阈值；实例重启后重新累计，窗口未填满时保持原状态。[子规格](p2-no-channel-alert.md)
- [x] 平台只读值班角色可查看监控、告警、渠道、调用记录、查单与报表，不能执行平台写操作或进入财务域。[子规格](p2-platform-observer-role.md)
- [x] 管理台支持同渠道多上游模型的路由编辑，按活动版本保留高级策略，商品路由使用专用发布流程。已补客户地域授权、关联已有成员与财务制单按钮的权限展示。[维护合同](p2-gateway-onboarding.md#管理台维护) · [验收](../../docs/verification/041-p2-gateway-onboarding.md#管理台维护验收)
- [x] 在「运营与成本报表」按完整请求 ID 查看结果、结算、路由、逐次用量与成本。[子规格](p2-request-lookup.md)
- [x] 查单和收费核对可双向定位原业务记录，按既有角色与预占事实展示操作。[子规格](p2-request-reconciliation-links.md)
- [x] ExecutionAdapter 作为 provider.Client 外的薄接缝落地，`frozen==nil` 时纯透传；ExecutionEvidence 以 `:execution` 与 `:finalization` 两条追加原 attempt，不是终态权威。[子规格](p2-execution-evidence.md)
- [x] [请求与利润工作台](p2-request-profit-workbench.md)接入查单、报表和执行观察。
- [x] [商品与路由工作台](p2-offer-routing-workbench.md)核查当前合同、候选、策略与实际路由回放。
- [x] [供应与执行工作台](p2-supply-execution-workbench.md)只读聚合当前渠道供应状态、连接器快照和文本尝试证据。完整 029 和双端浏览器结果见对应 PR。
- [x] AdminConnector 只读层落地 `Capabilities/ReadSnapshot/BuildChangePlan`，按 `channel_kind` 注册适配器，New API 为首个实现；写能力恒为 false，未注册类型拒绝。[子规格](p2-admin-connector-readonly.md)
- [x] LiteLLM 作为第二种管理连接器接入统一管理面，按 deployment 读取 `/model/info`、比较配置并标出 `config.yaml` 与数据库来源；验证契约对不同资源模型的通用性。[子规格](p2-lite-llm-readonly.md)
- [x] Sub2API 只读管理连接接入统一管理面，按受限 `x-api-key` 读取账号、分组和代理白名单快照；OAuth/session、凭证、代理认证信息保持 `not_readable`，只保留追加观察和配置差异。[子规格](p2-sub2api-readonly.md)
- [x] 每资源一个写者，operation 持久化、基线摘要、read-back 和 unknown 原操作核查；本片只落状态机与持久化，不调用下游写接口。[子规格](p2-admin-operation-journal.md)
- [x] New API 与 LiteLLM 网关配置页使用 aigate 同源读取，管理快照与操作日志按白名单投影。合成标记回归覆盖 DTO、DOM、操作事件、日志、导出与截图前检查。[边界与验收范围](p2-admin-same-origin.md)

## P3：真实 direct 与外部扩展（分片验证）

- [x] [ZQ 直连计量合同](p3-zq-direct-usage.md)可在新建模型时显式选择。仅为指定直连渠道解析有界的缓存创建量、空多模态标志和流式进度，其他渠道维持原校验。
- [x] [供应商原单位逐笔核对](p3-supplier-credit-reconciliation.md)支持账单与尝试离线匹配、原单位估值差异和取消专项。修复中途写失败后未完成的协议无法留存终态的问题。实际费率资格及换汇不在该命令中确认。
- [x] [ZQ 原单位采购与取消核对](p3-zq-credit-statements.md)在请求与利润工作台按实际执行凭据读取唯一消费，分列实扣、按账单费率计算的金额、差额和客户结算。读取过真实高峰与非高峰价目及历史单据，未重放推理。
- [ ] 取得 ZQ 明示的最低计费、取整、半单位和零用量合同，以及 credits 的采购入账依据。待核对期间不自动确认规则或计算法币毛利。

- [x] [首个 DeepSeek direct 真实 profile 验证](p3-deepseek-direct-profile.md)已在用户授权的 ZQ 直连上完成 JSON、SSE、真实工具调用和首段后取消四场景，逐笔匹配原单位账单并在两个工作台回读；ZQ 最低计费、取整和 credits 到法币仍保持待核对。
- [ ] New API 固定池 test-only 纵切片（已加入脱敏固定池/inner dispatch 审计工具与专项单测）；当前仍缺可信 inner pool/dispatch 证据，保持不可证明。
- [ ] Sub2API 仅在专用账号/OAuth/session 增量和条款允许时试点；普通 Key 转发不部署。
- [ ] 订阅账号成本分摊冻结前 cost_status=unknown，不进入利润敏感商业池。
- [ ] external commercial 独立 SDD、追加迁移、服务端+DB 门禁和真实资格逐项通过后才开放。

## 后续另行立项

- generic auto、期望 CPST、置信阈值和离线策略回放；
- USD/CNY 之外的通用多币种/自动 FX、税费、支付手续费和营销补贴；
- 订阅/OAuth 成本分摊、自动扩池和租户 canary；
- 媒体/任务/Realtime 外部执行、Resolve/回调/制品和任何动态路由；
- HA、生产资格、选择性源码内收和逐 profile 退役。

## R0 非验收声明

R0 不运行完整 029 作为新功能通过证明，不修改生产/测试凭据，不创建真实供应商请求，不开放 New API/Sub2API commercial，不宣称 K3/DeepSeek 已授权、已合格或可售，也不把规划中的统一控制台写成已实现。
