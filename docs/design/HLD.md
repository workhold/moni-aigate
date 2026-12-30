# HLD：moni-aigate 商业 API 网关

状态：r3 设计基线已获开发者同意，r5 实施对齐；目标版本：0.1.0-dev；基线日期：2026-10-30；最新修订：2026-11-17（新增 038 能力内收总合同、PR-2 门禁与 PR-3 deterministic Chat profile 切片）。实现与验收进度见[实施记录](../verification/implementation.md)，不代表生产发布验收通过。逐项迁移状态、供应商资格和退役门禁见[038](../../specs/038-new-api-capability-migration/spec.md)。

## 1. 目标、前提与边界

已确认用途：对外提供 API 的商业运营平台。推荐从可控试运营版本开始，保障客户调用、余额与账单闭环；New API 与 Sub2API 先作为可统一部署的外部上游，再按 profile 逐项内收，不要求一次覆盖它们的全部功能。

阶段顺序以[四阶段路线](phase-roadmap.md)为准：0 阶段先完成统一部署与 New API/Sub2API 外部 channel 接入，第一阶段完成固定版本 New API 核心业务闭环，第二阶段参考 Bifrost 补文本数据面，第三阶段在 aigate 内实现跨 direct/new_api/sub2api 的文本动态路由，第四阶段做真实供应商认证和生产验证。2026-11-23 起按 [041](../../specs/041-profit-hybrid-platform/spec.md) 选择性内收，合格长尾 external 永久共存，不以 New API/Sub2API 整体退役为完成条件。0 阶段不是当前施工项。真实供应商兼容不是 0/第一阶段的全部完成条件；deterministic mock 和外部 channel 证据必须分开标注。

前提：首版单地域、单活动应用实例；租户可为个人或企业；一个租户一个 CNY 预付费钱包；平台运营上游渠道，不允许客户上传供应商 Key；邀请开户和人工核款入账。对外正式扩大经营前，需要另行确定服务条款、支付与退款规则以及真实容量。

当前协议提供 `GET /v1/models`、`POST /v1/chat/completions`、`POST /v1/responses`、`POST /v1/messages`，支持文本、基础函数工具与 SSE；[009](../../specs/009-retrieval-protocols/spec.md)增加非流`POST /v1/embeddings`与Jina格式`POST /v1/rerank`；[010](../../specs/010-gemini-native/spec.md)增加`/v1beta/models/<model>:generateContent`和`:streamGenerateContent?alt=sse`无状态纯文本原生入口。每个公开模型绑定一个协议，保持原生事件与终态，不进行协议互转。Gemini本切片不含工具；所有协议拒绝未声明的图片/音频/文件、多候选、后台/有状态任务和供应商扩展。拒绝未知计费乘数，不能随意透传后再发现费用不可计算。

## 2. 利益相关者与业务域

| 角色 | 权责 |
|---|---|
| 平台管理员 | 平台账号角色、客户/渠道/模型授权、路由、价格、运行策略；敏感操作再认证 |
| 平台财务操作员/审批员 | 录入核款单、审批入账、核对异常/退款；申请与审批必须不同账号 |
| 租户 owner | 管理本租户成员与 Key、查看钱包/账单；不能改价或查看渠道密钥 |
| 租户 member | 使用受限 Key、查看自己权限范围的调用记录 |
| 租户 billing viewer | 只读本租户资金与消费记录 |

平台管理员不默认拥有财务审批权限；角色可赋给多个账号，但同一笔入账/退款不能自己申请自己批准。

## 3. 系统上下文

```mermaid
flowchart TB
    Dev[客户应用 / SDK] -->|HTTPS / Bearer或Messages x-api-key| Edge[TLS 反向代理]
    User[客户控制台] --> Edge
    Ops[运营 / 财务控制台] --> Edge
    Edge --> App[moni-aigate 模块化单体]
    App -->|受控出口| Direct[直接模型供应商]
    App -->|内部 OpenAI-compatible channel| NewAPI[New API]
    App -->|内部 OpenAI-compatible channel| Sub2API[Sub2API]
    NewAPI --> LocalDB[(独立 SQLite 卷)]
    Sub2API --> SubDB[(独立 PostgreSQL 与 Redis)]
    App --> PG[(PostgreSQL 16)]
    App --> Secret[外部挂载的主密钥]
    Panel[1Panel 等面板（可选）] -.->|可选编排 / TLS / 备份| Edge
    Panel -.-> App
    Panel -.-> NewAPI
    Panel -.-> Sub2API
    Panel -.-> PG
    App --> Obs[指标与结构化日志]
```

部署和运维入口是仓库自带的 Compose/部署脚本，moni-aigate 独立运行。1Panel 等面板只是可选的部署环境：不依赖其插件源码、SSO 或席位系统，也不把 Compose 兼容等同于已经进入任何官方应用商店。

根 Compose 默认只运行核心服务。可独立启用 [New API 和 Sub2API](../../specs/035-external-upstream-integration/spec.md#单机可选网关部署合同)，只在宿主机回环开放管理入口。生命周期和卷由部署者管理，应用不访问 Docker 控制接口。启用 profile 不登记渠道，也不改变结算或发布资格。

## 4. 应用结构与职责

```mermaid
flowchart LR
    HTTP[HTTP / 鉴权 / 参数校验] --> Gateway[Gateway 编排]
    HTTP --> Control[控制面服务]
    Gateway --> Identity[租户与模型授权]
    Gateway --> Pricing[版本化售价]
    Gateway --> Billing[余额 / 预占 / 账本]
    Gateway --> Routing[模型路由 / 健康 / 并发]
    Routing --> Adapter[协议适配器]
    Adapter --> Upstream[受控 HTTP Transport]
    Upstream --> Direct[直接供应商]
    Upstream --> NewAPI[New API channel]
    Upstream --> Sub2API[Sub2API channel]
    Gateway --> Usage[用量与尝试记录]
    Control --> Identity
    Control --> Pricing
    Control --> Routing
    Control --> Billing
    Worker[恢复 / 对账任务] --> Billing
    Worker --> Usage
    Billing --> DB[(PostgreSQL)]
    Usage --> DB
```

- Gateway 负责生命周期，不能在 handler 内嵌全部业务规则。
- Adapter 处理模型名转换、请求/响应/SSE/usage、上游错误分类；不直接访问钱包。
- Billing 是唯一资金写入口；余额变动必须与平衡流水同事务。
- Pricing 返回不可变客户价格快照；供应商成本规则另建版本，不与客户价格复用字段。
- Routing 从已获授权且能力兼容的渠道中选择，输出决策理由；不能通过 fallback 绕过授权/数据地域。
- Usage 保存请求与每次尝试；报表允许延迟，账本提交结果为资金权威。
- 计量事件、统计投影与可丢弃遥测分开：资金事务同时保存待投影事件，重放只重建报表，不触发再次扣款。
- 后台 Worker 与 API 同一进程，任务通过 PostgreSQL 持久化，不引入消息队列。

### 4.1 补充竞品研究后的融合边界

LiteLLM、Bifrost、Portkey 用于补充预算/调度/回退配置和可观测设计；Higress、APISIX 用于参考策略生命周期与流式用量观测；Open WebUI 作为可选外部聊天客户端。它们不成为运行时必需组件，也不自动进入本项目依赖。

首版把策略执行分成准入、路由、上游尝试、响应计量、结算五个阶段，各自保存版本与结果。Token/RPM 限流属于资源治理，**不能替代金额预占与持久资金账本**。上游实际尝试的成本和客户一次收费继续分开。

0/第一阶段先做文本的优先级、权重、健康、容量和成本优先路由，候选可以是直接供应商、New API 或 Sub2API channel；延迟/成功率评分、质量门槛和利润优化属于第三阶段，需有遥测与回放评估。响应缓存属于第二阶段，先定义缓存命中计费语义和租户作用域，避免跨租户内容复用。LiteLLM、Bifrost 等源码机制在第二阶段的落点见[四阶段路线 §5](phase-roadmap.md#5-第二阶段bifrost-风格文本数据面)。Higress/APISIX 的 Envoy/Istio/etcd/Wasm 等运行环境不引入首版单体。

Open WebUI 不纳入 moni 控制台源码；后续以公开 API 连接时须独立校验兼容性和租户 Key 归属，避免全站共享一把收费 Key 导致混账。它不替代本项目的渠道、客户或财务后台。具体研究来源与边界见竞品研究汇总。

### 4.2 GitHub / Chrome 扩展研究后的设计补强

新增项目提供的是边界设计，不是组件采购清单。TensorZero 的配置快照、Lago/OpenMeter 的事件身份与更正、Unkey 的 Key 判定、Helicone/Langfuse/Agent Router 的观测隔离，以及 OpenRouter 的硬约束/软偏好语义，合入首版既有模块；不新增 Redis、Kafka、ClickHouse、Envoy 或外部鉴权强依赖。

1. **配置可复现**：发布前校验候选、能力、引用和限额；策略与绑定形成不可变版本，原子切换活动指针，失败继续旧版。请求绑定实际版本，不能在一次调用中拼接新旧配置。
2. **约束先于排序**：权限、能力、地域、渠道状态等先做硬过滤，优先级/权重只对剩余候选生效。请求、模型别名、外部 header 不得放宽平台/租户/成员/Key 的限制；不静默丢弃不支持的参数。
3. **资金事件可追溯**：计量 event、上游 attempt、资金 operation 分别标识；账本和待投影项同事务提交。统计重放和通知重发不产生新扣款，退款/成本更正关联原始事实。
4. **观测不支配资金**：元数据白名单与统一脱敏覆盖 URL/错误；财务事实、结算证据和成功敏感变更审计完整持久化，不服从 trace 采样。拒绝类安全信号有界记录并暴露丢弃计数；遥测故障不阻塞推理，账本失败仍拒绝新收费调用。

动态路由在第三阶段实现，只覆盖文本，候选包含直接供应商、New API 和 Sub2API channel，分三类：同一逻辑模型下的供应商切换（现有018已覆盖优先级/权重/成本优先，缺评分输入与回放）；同一质量档位下的物理模型切换；跨质量档位的显式 `auto` 商品，需公布售价和质量门槛。跨模型切换不能只按最低价格选择，须同时考虑模型能力、质量门槛、上下文长度、工具能力、延迟、成功率、当前供应商成本、缓存与上下文重传成本、会话粘性、最低毛利以及租户和 Key 权限。Plano/RouteLLM 启发的上下文重送、缓存损失和额外路由器成本必须一起核算。每次路由决策须能记录和回放。具体待冻结合同见[四阶段路线 §6](phase-roadmap.md#6-第三阶段openrouter-风格文本动态路由)，证据与取舍见[扩展研究入口](../research/landscape.md#5-证据入口)。第一、二阶段不加入这些自适应策略。

OpenRouter 是商业托管产品，本项目只参考其公开文档描述的产品语义，不把它写成开源代码来源。New API/Sub2API 的开源源码可以在许可证、NOTICE、来源提交和修改记录完整的前提下直接纳入，但不因此共享下游数据库、客户钱包或最终路由权。

### 4.3 038-PR2 发布资格与证据门禁

发布资格使用独立的追加式 channel/profile 证据，不原地改写 channel version。现有路由和 HTTP 缺省发布保持 `test_only`；commercial route revision 必须显式冻结每个 binding 采用的证据 ID，并在发布与历史重激活时复核相同作用域、direct 拓扑、未撤回状态、已知成本、无未关闭问题和全部 live credential 覆盖。外部 New API/Sub2API 在本片保持 test-only，不用一次 probe 或外部 HTTP 200 推导资格。该门禁只扩展目录发布准入，不新建路由、钱包或结算事实。物理合同见[发布资格与证据门禁](../../specs/038-new-api-capability-migration/release-evidence-gate.md)。平台导航分组与移动可访问性见[侧栏子规格](../../specs/038-new-api-capability-migration/navigation-refinement.md)。

New API 固定池的下一片只提供脱敏 test-only 证据审计。固定池版本/摘要、渠道成员观察和可信 inner dispatch 必须同时匹配，外层 aigate 请求不能代替内部请求 ID、账号伪名或实际模型。当前缺少可信 inner dispatch 来源，审计保持 `unproven`，不改变 external commercial 拒绝门禁。

### 4.4 038-PR3 deterministic Chat profile 候选

首个内收切片固定一个 test-only OpenAI-compatible Chat profile，在 external New API channel 与 embedded direct channel 上运行同一工具/usage fixture。继续复用现有 provider 与统一商业链，只补 deterministic 双工具分片、Playground 终态展示和 admin-only route history/明确回退，不新增执行核心或资金事实。历史 revision 允许数值下降；激活仍由现有 CAS、live credential 和发布资格门禁裁决，未知结果只读核查且不自动重发。回退后的再次发布在同一模型锁下从历史 MAX+1 分配新号，CAS 仍比较 active，不复用不可变 revision。接口、安全差异与验收矩阵见[PR-3 切片合同](../../specs/038-new-api-capability-migration/openai-chat-profile.md)；mock 证据不授予真实供应商或生产资格。

### 4.5 周期预算目标选择入口

平台裸 `/platform/periodic-budget` 不再进入无目标错误页，而是读取现有客户与采购账户列表，让管理员明确选择后进入原规范深链。无效查询仍拒绝，不自动选择第一项，不改变预算权限、原操作 journal、资金状态或后端 API。具体状态与验收见[目标选择子规格](../../specs/038-new-api-capability-migration/periodic-target-selection.md)。

### 4.6 同次验收的 Go 证据复用

完整 029 的外层全包 race 与 current-MVP 之间使用同一次运行的严格 JSON 证据，避免对同一 current-only 测试再次付费执行。外层生成绑定干净 HEAD、专用数据库和日志 SHA-256 的 manifest；current-MVP 逐项验证 100 个必需测试恰好一次顶层 PASS，任何失败、缺失、必需 SKIP、重复或陈旧证据都失败。standalone current-MVP 仍执行原测试，Compose、自然 lease、真实 main、前端和浏览器证据不复用。合同见[039](../../specs/039-acceptance-evidence-reuse/spec.md)。

### 4.7 多独立 PostgreSQL 的验收并行化（默认串行）

029 默认使用 serial v1。[040 设计](../../specs/040-acceptance-parallelism/spec.md)只并行 Go race 阶段。每片独占 PostgreSQL 实例、卷、网络命名空间和工作树。server 包内 actual-main 及子进程留在该片内。独立 identity/mail real-main、Compose、支付、自然 lease、备份恢复和浏览器仍串行。

### 4.8 PR-A 共享分片器实现

[044 归档](../../specs/044-adr005-archive/spec.md)移除了离线采购候选的四片。CI 和本地共用 `scripts/acceptance-shard-plan`，现行 10 个逻辑分片包含 billing、server 各四片，identity 和 other 各一片。identity 顺序执行四个进程，因此本地 v2 共 13 个执行单元（part）。大包按 C 序轮转，新包自动进入 other。计划保留原始发现结果、精确 argv 和摘要，要求包与测试覆盖完整且无重复。

### 4.9 PR-B v2 证据合并器实现

`check-acceptance-evidence-v2.py` 核对同轮源码、镜像、计划、原始 JSONL、数据库身份和清理记录。矩阵的 77 个唯一测试展开为 82 个绑定，覆盖 41 项。current-MVP 的 100 个必需测试仍须各有一次顶层 PASS。

v2 要求实际测试 SKIP 与审查过的 22 项基线完全相符。LiteLLM 只读管理和 New API 转发两项真实网关测试默认缺少本地实例配置，各会产生一个基线外 SKIP，导致 v2 拒绝合并。串行通过不能证明当前 v2 可用。

### 4.10 PR-C 隔离容器 runner 与 workers=1 canary

`acceptance-parallel-runner.py` 在独立网络内保持 `127.0.0.1:55439/moni_test`，不发布宿主端口。镜像摘要固定，凭据仅写入本轮私有目录。单片或部分分片只供诊断，不生成可复用 manifest。[PR-C 原始记录](../verification/acceptance-container-runner.md)中的 `attempt-0` 已归档。

### 4.11 PR-D 双 worker 候选与历史实测

显式设置 `PHASE1_ACCEPTANCE_PARALLEL_WORKERS=2` 才启动双 worker 调度。首对数据库必须证明同名角色、默认 ACL 和 advisory lock 互不影响。各片隔离 Git 元数据，同轮只共享模块和编译缓存，`-count=1` 禁止复用测试结果。严格合并后才能复用本轮必需测试证据。

当时的整单串行基线为 2727.018 秒。旧版双 worker 使用 14 片、17 个执行单元，去重前为 3554.532 秒。提交 `d9b55f0025bcfe806e5e420128858975cfaa3be6` 去重后连续两轮 41/41，耗时 2668.525 和 2636.994 秒。详见[整单墙钟](../verification/acceptance-workers-2-performance.md)、[历史失败](../verification/acceptance-workers-2.md)和[VM 时钟分析](../verification/acceptance-workers-2-clock-analysis.md)。现行计划需重新核对同提交串并行结果和 SKIP，连续两轮完整通过后再独立复核是否切换默认模式。

### 4.12 盈利商品与永久混合执行（041 R0，设计候选）

[041](../../specs/041-profit-hybrid-platform/spec.md)将后续产品目标收敛为质量、隐私和可靠性约束下的成本优化、客户节省和可审计贡献毛利。aigate 独占公网、商品/售价、最终路由、钱包、预占、唯一结算、采购成本与审计；direct、New API、Sub2API 是三类叶子执行器，最多一层 external relay，允许永久混合。New API 承接通用长尾协议/渠道，Sub2API 仅在授权订阅账号、OAuth/session 或账号亲和具有增量价值时启用，普通 API Key 转发不部署。

商品采用不可变版本，支持固定模型、同模型多供应商、品牌动态、任务优化和通用 Auto。K3-Dynamic 等动态商品必须独立披露候选、任务、质量、数据政策和实际模型可见性，不得伪装为固定原厂模型。场景质量需要独立证据，现有 quality tier/HTTP 成功率不构成语义质量。

[K3-Dynamic 首版](../../specs/041-profit-hybrid-platform/p1-k3-verification.md)只使用直连测试渠道，每个请求最多派发一次。开启会话粘性后，后续请求优先继承仍合格的候选。若首选在派发前失去资格，只能从同一商品版本中选择合格的同档备选。已派发的请求即使断流也不换模型重发。回放依据当时的决策快照，保留已知无前序成本与缺少成本证据的区别。

[ZQ 直连计量](../../specs/041-profit-hybrid-platform/p3-zq-direct-usage.md)将响应兼容范围限定在新建的显式模型合同、指定直连渠道和上游模型。合同只解释输入用量明细和流式累计进度，采购成本与商业资格仍需独立证据。

[ZQ 实扣与取消核对](../../specs/041-profit-hybrid-platform/p3-zq-credit-statements.md)从请求与利润工作台显式发起。只读价目与同令牌消费，按执行证据匹配单次派发。供应商实扣是原单位事实，费率与时间窗口是独立校验，客户收费仍由零售终态和既有核对流程决定。取消时不以供应商输出量替代客户终量。尚未证实的最低计费、取整规则和法币成本均保留待核对。

[首个真实直连 profile 验证](../../specs/041-profit-hybrid-platform/p3-deepseek-direct-profile.md)已在用户授权的 ZQ `deepseek-flash` 直连上完成 JSON、SSE、真实函数调用和首段后取消四场景，并在请求与利润、供应与执行两个工作台完成桌面与 390px 回读。该证据只适用于当前 ZQ 账户、渠道和模型；最低计费、取整、credits 到法币及 DeepSeek 官方资格仍未确认。

[供应商逐笔核对](../../specs/041-profit-hybrid-platform/p3-supplier-credit-reconciliation.md)在平台外比对原单位账单和本地执行证据。客户终态、供应商扣费及估值独立呈现。未证实的采购金额不进入利润。流式输出写失败须持久化未完成状态，已发送内容且缺最终用量时保留预占待核对。

[商品路由保护](../../specs/041-profit-hybrid-platform/p1-offer-route-guard.md)按逻辑模型管理。发布过商品或执行策略的模型只允许通过商品专属流程更新。公开披露和新请求都要求活动路由与商品一致，指针错位时停止新预占，保留历史事实和已冻结请求。

现金经济是实施前置：当前 COIN 预占减 CNY 供应商成本不能宣称现金毛利，且逐候选检查不覆盖两次 attempt 累计成本。首片 test-only 采用 fixed_full_reservation、完整单 CNY 夹具和服务端 ExecutionPolicy 单 outer attempt；USD/CNY 是一等付款/成本货币，商业首发前必须支持原币向量、保守 FX 估值和交叉组合。贡献毛利复用 034.5 reporting，处理消费退款净基准、退款币再次消费去重及 contract provisional/账单确认时点，不新建财务读权威。统一控制台只经 aigate 同源 API，New API/Sub2API 原生后台仅私网 break-glass；external commercial 继续拒绝，041 不表示任何运行能力已实现。

### 4.13 041-P0 经济基础实现

[聚焦子规格](../../specs/041-profit-hybrid-platform/p0-economic-foundation.md)将 R0 拆为当前可实施合同：不可变 ServiceOfferVersion、TaskPolicy、QualityEvidence/QualityPolicy、ExecutionPolicy、EconomicsPolicy 与 FxPolicyVersion 由 `current_016` 追加；内部发布只支持 direct test-active，route/offer 在同一 CAS 事务出生，未开放商品配置 HTTP 或 external commercial。

新 offer 在 Reserve 从原 funding lot 冻结束付款基准、USD/CNY 原币向量、保守 FX 和任务/执行/质量引用；服务端固定单 outer attempt、禁缓存，RecordAttempt 与 PrepareDispatch 重算成本上界并执行请求累计门禁，PrepareDispatch 以 DB 时钟复核商品状态和证据撤回/有效期。收费裁决不变，只有原政策决定收费时才以 `fixed_full_reservation` 消费原预占；释放、唯一结算、unknown 不重放和恢复不生成保持。

贡献毛利继续使用 034.5 reporting：消费退款按原边净额冲减，退款币再消费不重复确认现金，inner 成本进入原采购读模型；contract provisional/as-of、invoice 账单确认、原币和 FX 快照折算分别标识。该能力不表示真实供应商、生产或净利润验收。

### 4.14 041-P2 上游网关接入首片

041-P2 的[上游网关接入首片](../../specs/041-profit-hybrid-platform/p2-gateway-onboarding.md)按渠道版本保存 New API 和通用 OpenAI-compatible 网关。平台管理端串起连接、只读目录发现与隔离试调。网关试调产出独立证据，客户路由和商业发布继续走目录与发布门禁。

平台管理员在上游渠道按渠道版本查看[试调历史](../../specs/041-profit-hybrid-platform/p2-gateway-probe-history.md)。历史由试调意图及已落库的终态构成，保留待核对意图与原版本，并独立于试调开关。

管理员也可从[渠道调用记录](../../specs/041-profit-hybrid-platform/p2-channel-request-history.md)按持久渠道版本查看客户文本请求的各次尝试，按上游模型和异常状态定位原请求。

[渠道版本对比](../../specs/041-profit-hybrid-platform/p2-channel-version-impact.md)把不可变配置差异与所有仍绑定旧配置的活动路由放在一起，支持按两侧版本查看既有调用及外部网关试调。

[New API 只读管理接入](../../specs/041-profit-hybrid-platform/p2-new-api-readonly.md)通过独立的服务端管理凭据读取内部渠道配置。管理员手动刷新后可以对比最近两次成功快照，查看可能受影响的已发布模型。

[LiteLLM 只读管理接入](../../specs/041-profit-hybrid-platform/p2-lite-llm-readonly.md)是第二种管理连接器，用来验证统一管理面对不同网关概念是否成立。LiteLLM 以 deployment 为资源、以 `model_name` 为公开模型名，同一个名字可以对应多个 deployment；控制台因此按 deployment 展示并比较，而不是套用 New API 的扁平渠道列表。`db_model` 直接标出条目来自数据库还是 `config.yaml`，后者在 aigate 内只读，修改仍需编辑文件并重启 LiteLLM。

[Sub2API 只读管理接入](../../specs/041-profit-hybrid-platform/p2-sub2api-readonly.md)继续复用同一连接器和同源管理页。它只接受固定格式的受限 `x-api-key`，以 account、group、proxy 资源保存当前与上一次成功快照；OAuth/session、凭证及代理认证字段显示为不可读并在服务端丢弃。此切片不做 Sub2API 写入、OAuth 交换、session 导入、额度刷新或商业资格认证。

[管理操作日志首片](../../specs/041-profit-hybrid-platform/p2-admin-operation-journal.md)为下游网关写建立可恢复的操作事实。下游写与本地事务不同：请求一旦发出就可能已生效，而 aigate 只看到超时，换 ID 重发会重复应用。因此任何下游写之前先持久化 operation ID、baseline 摘要、desired 与操作者，每资源同时只允许一个非终态操作，启动时把所有非终态锁为 `unknown` 并用原 ID 核查——本地 `prepared` 不能证明请求未发出。只有带 read-back 证据才能终结为 `rejected`，新 desired 必须等原事实明确。本片只落状态机与持久化，不调用下游写接口。

[管理面同源边界](../../specs/041-profit-hybrid-platform/p2-admin-same-origin.md)要求浏览器只连接 aigate。服务端读取外部管理数据后只投影允许展示的字段，操作日志只接收按资源定义的配置与固定核查原因。历史记录在读取时过滤，保持原事实不变。

[网关监控首片](../../specs/041-profit-hybrid-platform/p2-request-impact.md)按文本推理 HTTP 入口计数，包含准入前拒绝。单活动实例内按分钟聚合七天，重启重新累计，界面展示实际覆盖时间。上游协议完成、本地完整写出和账务结算分别取证，监控读取不访问供应商或改变路由。

[上游质量](../../specs/041-profit-hybrid-platform/p2-upstream-quality.md)从持久文本尝试读取渠道版本排行、模型协议成功率、流式首内容延迟、已确认 Token 和分币采购成本。首跳失败与回退后协议完成独立可见。按尝试创建窗口、实际版本、上游模型与异常状态打开调用记录，再进入原请求查单。

[上游质量告警](../../specs/041-profit-hybrid-platform/p2-upstream-quality-alerts.md)把同一统计口径接入站内告警，按渠道版本和精确模型配置成功率、首内容延迟与用量缺口规则。成功率和缺口率阈值使用万分比，延迟阈值保留兼容字段并以百分之一毫秒传输，管理台统一显示毫秒，所有规则带回滞带，样本不足时既不打开也不恢复。沿用既有规则命令、确认、事件历史与部署开关。

[告警详情](../../web/src/views/AlertsView.vue)将质量规则的作用域作为 `version_id` 传给[监控页](../../web/src/views/GatewayMonitorView.vue)。规则使用最近一个配置窗口，历史发生记录按冻结模型与首次触发样本的微秒边界定位。管理员和值班角色可重读该区间的已持久尝试，继续下钻到调用记录。首次样本保留原值，重算可能包含后到的证据。财务角色无监控入口。

[无可用渠道告警](../../specs/041-profit-hybrid-platform/p2-no-channel-alert.md)把「路由前没有可用渠道」的 503 纳入站内告警。该类失败不产生上游尝试，因此需要独立的持久计数：入口中间件按分钟聚合后异步落库，评估器只读当前实例在窗口内的完整分钟。实例重启后重新累计，窗口未填满时保持原状态。

[平台只读值班角色](../../specs/041-profit-hybrid-platform/p2-platform-observer-role.md)让运维无需 admin 即可查看监控、告警、渠道、调用记录与报表。所有平台写操作仍要求 admin，财务域权限不变。

### 4.15 041-P2 运营按请求查单

[查单入口](../../specs/041-profit-hybrid-platform/p2-request-lookup.md)把平台的请求结果、客户结算、已记录的路由和每次上游尝试串在一起。aigate 按已持久化的版本与证据解释直连和网关转发请求；网关内部分流仅在有对应采购事实时可见。客户收费按币展示，采购成本按原币逐次展示，未知用量或成本保留待核对状态。

[请求与利润](../../specs/041-profit-hybrid-platform/p2-request-profit-workbench.md)以请求、租户、来源为键，复用经营报表的净付款、逐次采购成本和贡献毛利。区分暂估和账单确认，执行证据仅用于排障。媒体请求按客户区分同号记录。多次尝试时，窗口只计入有结算依据的采购成本，其余保留未知，单笔工作台仅展示逐次明细。管理员、财务及只读值班人员可查，后者没有核对操作入口。

[商品与路由](../../specs/041-profit-hybrid-platform/p2-offer-routing-workbench.md)围绕逻辑模型和生效版本展示售价、受管归属、公开披露、候选资格、路由策略及实际请求。历史复算仅使用原始决策。普通模型复用原编辑器，受管商品仍受发布保护。

[供应与执行工作台](../../specs/041-profit-hybrid-platform/p2-supply-execution-workbench.md)把渠道版本、凭据池计数、模型发现与试调状态、New API/LiteLLM 只读快照、近 24 小时执行聚合和最近上游尝试放在同一只读视图。值班人员从旧版本进入该版调用记录，从请求 ID 回查同租户的请求与利润。页面读取平台持久事实和连接配置可用性，保留未知用量与证据冲突，不触发探测、发现、回放或下游刷新。连接器写入仍由 AdminConnector 操作日志和后续审批切片约束。

请求与利润工作台通过[查单与收费核对联动](../../specs/041-profit-hybrid-platform/p2-request-reconciliation-links.md)复用现有异常收费流程。请求明细可定位原核对单，核对单可回看原始路由、用量与采购事实。

## 5. 技术选型与理由

| 层 | 推荐选型 | 原因 / 约束 |
|---|---|---|
| 服务端 | Go + Gin，采用实施时仍受支持的稳定 Go 版本并锁定工具链 | 适合流式代理；可通过协议 adapter 或已审计源码模块吸收 New API/Sub2API 能力，不要求复刻其运行时边界 |
| 数据库访问 | pgx + 显式参数化 SQL（SQL 为事实源），版本化迁移 | 资金事务、唯一约束与锁顺序可明确审查；不做跨数据库兼容 |
| 前端 | Vue 3 + TypeScript + Element Plus | 适合治理/运营表单、表格；是 moni 的选型，并非声称 Gateway 使用相同技术 |
| 数据库 | PostgreSQL 16+，实施时锁定具体受支持版本 | 唯一资金事实源，事务/行锁/复合外键；首版不支持 SQLite/MySQL |
| 限流/并发 | 单实例内存令牌桶、分层信号量 | 降低首版运维成本；重启会重置速率窗口，不宣称跨重启严格 RPM |
| 分发 | 单应用镜像内嵌前端 + PostgreSQL，Compose/部署脚本 | 固定版本 tag/digest；1Panel 等面板可选导入同一编排 |
| 可观测 | 结构化日志、Prometheus 格式指标、request_id | 不以用户 ID/Key 为指标标签，避免高基数与泄漏 |

**首版不需要 Redis**：钱与持久化 Key 花费上限全部由 PostgreSQL 原子约束；运行时控制只支持一个实例。多活动实例之前再设计共享限流、健康状态与配置失效机制，不允许先开 replicas=2 再补正确性。

## 6. 核心商业闭环

### 6.1 充值与退款

v0.1 人工核款：运营记录真实收款凭证和外部业务号 → 不同财务账号审批 → 一个数据库事务入账+平衡流水+审计。平台不直接经手真实支付接口；界面不得显示为“自动支付完成”。重复审批/业务号不得重复入账。

客户消费退款：绑定原消费单、限制累计退款不超过原 settlement 的实际收费额，审批后做补偿流水。提现/原路现金退款是另一业务，v0.1 走线下财务流程并记录状态，不把“退回平台钱包”称为现金退款。

### 6.2 请求与结算

1. 校验 Key/租户/模型/请求参数与服务能力，固定售价和模型能力版本。
2. 获取运行时并发许可，计算保守最大客户费用；数据库原子冻结余额并预占 Key 花费上限。
3. 提交事务后才能向上游发请求；上游调用期间不持有数据库事务。
4. 仅在明确没有处理/消费的情形下安全重试，最多一次。
5. 保存白名单内的最终用量/协议/交付事实和恢复任务，再按固定收费政策原子结算、释放余款；上游成本独立记录。
6. 明确未消费，或在计费责任点前上游/平台失败且未写出有效内容：客户免收并释放，供应商成本可单独待核对。
7. 对仍可能收费但缺可信最终usage的部分输出/客户取消等情形，客户冻结待核对；不能按估算或最大预占扣款。

待核对项有明确截止：v0.1建议24小时内处理；截止判定时尚未结算则释放客户冻结，即使已有可信用量但处理延迟也不例外，之后不自动追扣。供应商待核对成本可以继续保留。此为本版实现采用的客户计费政策，不因Worker延迟无限冻结客户余额。

协议完成、网络交付、usage可靠性和收费状态分开：length/tool_calls可以正常结算，流内error不等于零消费；扣款与网络交付不能原子提交。非流响应完整有界校验后结算再写出；T2已提交后的写失败不自动重生成或冲正，争议走原消费退款。细分政策见[LLD §7.1](LLD.md#71-协议交付与收费矩阵)，本版按该基线实施。

### 6.3 价格与成本

客户按对外逻辑模型的售价计费。路由到哪个渠道不会改变已锁定售价。所有价格都有版本与生效时间；修改价格创建新版本，历史单据不可回写。首版输入/输出两种 Token 单价，输入缓存 Token 不重复累加，也不提供未实现的缓存折扣。

资金预占使用独立输入/输出硬界：缺少供应商独立输入限额时，输入界取完整上下文；不能从上下文减最大输出推断。两个独立最大值可以保守过预占，最终只按可信实际量收费。边界校正与真实PG验收见[004](../../specs/004-conservative-bounds/spec.md)，既有profile不自动改写。

固定客户售价与严格预占是moni主动选择的合同：New API某些最终分组倍率会变化，其他Key/Token预算产品也不都提供余额硬预占，不能概括成直接继承上游保证。每个售卖profile需核实参数/工具边界、计费维度、usage终态与输出限制；只转发客户端函数工具，不执行工具或透传额外收费的托管工具。

上游成本分为“合同价格计算”“供应商账单确认”“未知”三类；利润报表标注口径，未知成本不按零元处理。首版不提供外汇折算、多币种采购账单和税务账单；客户付款基准可按币种分列，但跨币种不计算毛利，业务流水不宣称法定会计总账。

2026-11-10：已确认方向为对外只暴露平台币（[034](../../specs/034-virtual-coin/spec.md)）：客户钱包、售价、Key 额度以币计，法币只出现在付款记录和报表中；充值时记录法币基准，请求路径中没有汇率；前期手动充值与手动现金退款，支付接入后置。同一充值单内付费来源先于赠送来源消耗，其他来源继续按严格 FIFO。现金退款需要在来源本金上新增 `refund_held` 与 `retired` 两个桶，并增加 `REFUND_HELD` 账户，这是对 027 与 028-U guard 的受控修订。现金退款采用先冻结、线下转账确认后才退出的状态机，避免转账失败时币已丢失。退款额保留“按当前币价核算”与“按原付款比例核算”取较小值的 B 规则；MVP 只记录创世/买入币价并暂不开放调价，后续调价必须追加版本、审批、预览且不得回溯，以堵住“退款再充值”的套利；赠送币不可现金退款。单人运营由管理员界面开关控制，默认开启，启用或修改需二次确认/近期重新认证，单据保存开关快照并记录例外审计。034 已于 2026-11-14 冻结（见[方向审查记录](direction-review-2026-11-14.md)）；实现按 034 §17 分片进行；034.1 的COIN边界、034.2的角色/独立申请/付款基准/成对来源、034.3的静态五桶会计guard、034.3b的币价版本/付费receipt冻结引用、034.4的现金退款状态机/HTTP/控制台/待处理告警及034.5的余额构成/客户回执/分币种付款基准与现金退款报表及034.6的独立显示名/约合展示已进入当前实现；展示比例不参与会计或请求，真实外部汇率与生产验收仍需独立验证，不能以设计冻结替代实现验收。

## 7. 多租户与数据边界

从首版就有真实租户隔离，不能只给表预留 `tenant_id`。租户身份来自会话/Key；所有查改、明细、导出与幂等键绑定租户；关联表采用复合外键。平台渠道是显式平台域资源，通过 model_bindings 共享，不使用空 tenant_id 泛化越权。

有效模型授权为平台模型状态、租户授权、成员权限和 Key scope 的交集。空白授权默认拒绝；“全部模型”必须明确配置。客户不能查看渠道地址、凭据、其他租户账单或完整平台路由原因。

租户身份只来自服务端验证的会话/Key，不信任客户端提供的 tenant header。首版不开放任意供应商后缀、部署选择或路由表达式；逻辑模型名必须先按目录解析，不能绕过租户、能力或地域策略。

## 8. 安全与可观测

- 网关 Key 一次性展示，仅存摘要；上游凭据需要转发，使用带版本的认证加密，主密钥与数据库分开保存。
- 管理面采用独立会话；密码安全散列，敏感操作再认证。MFA默认可选、不自动启用，未绑定账号可密码登录；`MFA_ENFORCE_PLATFORM=true`时平台管理员/财务账号必须先绑定。主动启用后始终验证第二因子，关闭强制策略不解除已有绑定。绑定支持本地生成二维码与手动密钥。此默认值按2026-10-30开发者测试联调偏好调整，覆盖原先平台/财务一律强制的设计，见[ADR-003](../decisions/ADR-003-optional-mfa.md)。
- 自定义上游 URL 仅平台管理员可设置；默认 HTTPS、限制出口，逐次解析验证实际目标、禁止重定向和云元数据地址；私网渠道须显式允许 CIDR。
- 默认记录元数据，不记录请求/回答正文和 Authorization。首版不做全量内容审计和“语义合规”承诺。
- 观测字段采用白名单；日志、错误和后续 trace 共用脱敏出口，禁止完整 URL/query/userinfo、Cookie、原始供应商错误正文进入观测。遥测丢弃有计数，资金与审计不能走可丢弃队列。
- 关键事件串联 `request_id`、`attempt_id`、`price_version_id`、`reservation_id` 和 `journal_id`。
- 管理员修改渠道、价格、权限、入账、退款、人工核对都写审计；应用角色禁止更新/删除资金历史。

## 9. 部署、恢复与容量

首版只允许一个活动 app，启动取得 PostgreSQL advisory lock 的专用连接；失去锁连接即停止新请求并退出。升级执行停止接单→排空→停止旧实例→迁移→启动新实例。该约束用于防误部署，不对分区场景下上游请求执行提供分布式 exactly-once 保证。

反向代理需关闭 SSE 缓冲、配置大于应用流式上限的读取超时。应用区分 `/health/live` 与 `/health/ready`。数据库不可用时拒绝新转发；已有流结算失败进入恢复/待核对，不声称一定能恢复丢失的最终 usage。

数据库卷、外部主密钥、配置必须分别备份并在新环境演练恢复。建议数据库持续归档+每日基础备份；试运营目标 RPO≤15 分钟、RTO≤60 分钟，需实际部署验证。只有每日备份时不能宣称满足该 RPO。

从备份恢复必须进入 **recovery mode**：关闭新付费调用、核款审批和退款写入口，只允许运维读取与受控恢复核对。用独立于该数据库恢复点的财务凭证/入账回执归档、备份检查点和供应商记录核对丢失区间；恢复旧库自身无法知道恢复点后发生过哪些交易。无法证明的客户费用由平台按政策承担，禁止盲目重播入账/扣款。完成余额与流水校验、业务号去重核对和双人确认后才解除门禁。

容量是待测目标：固定 4 vCPU/8GB、PostgreSQL 同地域独立容器、模拟上游、100 个并发文本流时，代理额外首字节耗时 p95≤50ms，内存保持有界。测试需分别记录非流/流式、请求体大小与实际吞吐；不包含供应商生成耗时，不是已达到的性能承诺。首版单实例存在升级中断与故障停机，没有高可用 SLA。

容量报告还需列出资金事务/账户行锁等待、断连后的真实上游资源清理，以及首次事件与最终结算的各自延迟。所有层合计最多两次生成派发，SDK/HTTP客户端/反向代理不得额外重放；健康隔离不授予重试权。日志和trace不得旁路累积正文。详见[源码校准记录](../research/design-calibration.md)。

2026-10-30新增性能约束：接近Rust LiteLLM native gateway与Go版Bifrost。固定源码、客户端TTFB/首有效内容TTFC、同配额比较和完整商业链路门禁见 [SDD性能迭代](../../specs/002-performance-parity/spec.md)；[HLD/LLD补充设计](../../specs/002-performance-parity/plan.md)规定观测与优化顺序。当前未运行竞品，不能将微基准或首byte直接当作模型首token达标。

005/006在单活动实例内，按认证Key有界调度短准入和完成阶段，让同Key请求在借数据库连接前交接，保留原运行许可与数据库资金保护。票据不覆盖上游或客户端I/O，最终量仍先持久提交再独立结算；成功终态依然等待收费完成。清理排队使用原独立5s上下文，超时不造量、不自动重放。首次优化首byte的同时曾增加完成耗时，完整控制及后续处理见[Key调度记录](../verification/key-scheduling.md)，不把局部收益冒称持续吞吐或50ms达标。

[007](../../specs/007-dispatch-read-batches/spec.md)继续在原事务内部按顺序批量发送派发读取与账户初始化/锁读取，减少应用等待数据库的边界。所有SQL仍独立执行，保留等锁后的新快照、原错误顺序与全部COMMIT；不以同语句JOIN/CTE合并同步锁与授权/余额读取。实际验证与保留决定见[007记录](../verification/dispatch-read-batches.md)。

同日新增New API能力对齐要求，后续协议、渠道运营与自助经营的差距和顺序见[能力路线图](new-api-roadmap.md)。003已实现Responses与Anthropic Messages文本/基础工具、平台probe与客户Playground，沿用001资金与恢复政策。原生成功终态在最终量持久化和结算后发出；Messages缓存创建/读取合入统一输入计费量，尚无缓存折扣。完整客户端产品兼容、真实供应商认证与后续协议另行验收。

## 10. 版本路线与不做项

2026-11-10 起，阶段路线以[四阶段路线](phase-roadmap.md)为唯一事实源：

| 阶段 | 交付能力 | 出口条件 |
|---|---|---|
| 0 阶段 | Compose/部署脚本统一编排 aigate、New API、Sub2API（1Panel 等面板可选导入）；外部 channel、probe、usage/成本/错误合同；唯一客户结算 | 独立数据库、内部网络、下游重试不越权、外部 channel 可回退；见 [035](../../specs/035-external-upstream-integration/spec.md) |
| 第一阶段 | 固定版本 New API 核心业务闭环；文本基础渠道路由；共享钱包与结算；协议、媒体、任务、Realtime 用 deterministic mock 验收 | 验收清单逐项有专用 PostgreSQL、mock 和至少一个外部 channel 证据；不要求所有真实供应商认证 |
| 第二阶段 | Bifrost 风格文本数据面：低延迟、失败分类与故障切换、预算治理、缓存设计、压测；逐项内收下游实现 | 合同、实现与同条件压测记录 |
| 第三阶段 | 在 aigate 内实现 OpenRouter 风格文本动态路由，候选包含 direct/new_api/sub2api；物理模型、质量档位、评分、最低毛利、会话粘性、路由回放 | 三类切换逐类验收，决策可回放；下游账号路由保持局部 |
| 第四阶段 | 真实供应商逐一认证、真实 usage 与成本、正式支付、生产部署和性能；按 041 选择性内收，合格长尾 external 永久共存。1Panel 等面板适配为可选项 | 每个可售 profile 有真实账号证据；生产门禁通过；只有已选择下线的单项能力完成切流 |
| 扩容 | 多活动实例、共享限流、日志分库等 | 容量实测证明有需要且故障语义补全；不在四阶段内承诺 |

2026-11-14 实现边界：0 阶段已落地 current-only 的 channel kind/integration mode、OpenAI-compatible external relay、统一 usage/错误/成本/safe-to-retry、channel probe 证据和 route revision 回退，并以 direct/new_api/sub2api deterministic fixture 验证唯一结算与不重放。真实本地 New API（`e449cc7`）与 Sub2API（`10ba8f9`）三服务三库 Compose 拓扑也已通过 JSON/SSE、唯一结算、receipt 和 revision 回退验收；供应商出口仍为 deterministic mock。1Panel、真实凭据、真实 usage/成本与逐 profile 认证尚未完成，不能记作生产或供应商验收。详见[验证记录](../verification/phase0-external-upstream.md)。

下表为 2026-10-30 首版的原始里程碑，保留历史语境。其中 M2 的“真实渠道合同与 usage 能力核实”已移到第四阶段，不再是第一阶段出口：

| 历史阶段 | 交付能力 | 原出口条件 |
|---|---|---|
| M0 基础与契约 | 租户鉴权、Key、模型/渠道、迁移、Mock 上游 | 租户隔离和契约检查通过 |
| M1 商业调用闭环 | 人工核款、钱包账本、价格、Chat/Responses/Messages、流、异常恢复 | 资金并发/崩溃/重复结算测试通过 |
| M2 可控试运营 v0.1 | 控制台、运营指标、退款/审计、部署恢复 | 验收矩阵通过；真实渠道核实现属第四阶段 |

不设无依据工期或成本节省比例。核心账务与客户边界由 aigate 统一；New API/Sub2API 的外部 channel 和已许可源码模块按 profile 逐项纳入，新增竞品不改变该方向，也不把竞品的全部能力纳入首版任务。

2026-10-31优先级校准（历史记录，阶段顺序现以[四阶段路线](phase-roadmap.md)为准）：先完善[能力路线图](new-api-roadmap.md)中的A/B/C功能，再推进002性能与008写批次专项。保留005–007已验证改动与资金不变量，本轮不继续压测。009复用已有授权→硬预占→不可变路由→最终证据→结算链路，新增输入独立计费类型；检索响应只在可信最终量并成功结算后交付，缺量保留预占待核对。输入硬界必须覆盖整个batch/query+documents的聚合供应商计费量，不能沿用单文档context当总量保证。供应商认证仍单列。

010沿相同商业链路实现Gemini原生文本。公开模型来自安全路径，上游模型使用不可变映射，供应商秘密只发x-goog-api-key；`/v1beta/`共用原300s/Guard/恢复门禁。Gemini可见与thinking计入同一输出价格，cache为输入子集。SSE先给文本、保留finish，等合法EOF和尾部最终usage后持久化并结算再发成功终态；未知量保留预占。maxOutputTokens对全部收费输出的聚合硬保证仍是正式供应商门禁，不由schema或mock替代，详见[合同研究](../research/gemini-contract-notes.md)和[验收](../verification/gemini-native.md)。

011在渠道管理面增加OpenAI/Anthropic/Gemini目录发现与差异预览。发现固定当前渠道/凭据版本与已发布绑定快照，受控GET读取供应商目录，开始与唯一终态分别追加审计；HTTP不持数据库事务，不调用生成或变更客户资金/路由。历史能看未绑定和目录缺失模型，渠道/凭据/绑定变化时动态标记stale；缺失只是人工核查提示，不自动下架。它为后续凭据池/批量运营提供渠道版本和接入参考，不能代替profile/计量认证或完整revision发布，见[011规格](../../specs/011-model-discovery/spec.md)与[验收](../verification/model-discovery.md)。

## 11. 关联文档

- [LLD](LLD.md)：具体契约与不变量。
- [需求规格](../../specs/001-commercial-mvp/spec.md)、[计划](../../specs/001-commercial-mvp/plan.md)、[验收](../../specs/001-commercial-mvp/acceptance.md)。
- [ADR-001](../decisions/ADR-001-source-strategy.md)：代码复用边界与发布方式。
- [上游接入路线](upstream-integration-plan.md)与[035 接入合同](../../specs/035-external-upstream-integration/spec.md)：New API/Sub2API 的部署、路由和逐步内收。

## 19. 012 不可变渠道凭据池

一个渠道版本固定1..32个供应商凭据，每个成员有名称、权重和并发上限，第一项保留为primary。管理员提交完整池并比较`expected_version`，成功创建新渠道版本，不能覆盖原版本；完整路由以`expected_revision`重新发布后，新客户准入才使用该版本。普通渠道元数据修改保留全部成员及原凭据身份。池及其历史只向管理员开放，实际调用身份仅在平台接口显示；浏览器和接口历史不返回供应商秘密。

```mermaid
flowchart LR
  Frozen[已授权的固定路由与版本] --> Filter[地域 / 状态 / 健康 / 两层容量过滤]
  Filter --> Channel[按渠道优先级与权重选择]
  Channel --> Credential[按可用成员权重选择凭据]
  Credential --> Barrier[固定成员校验 / 撤销派发屏障]
  Barrier --> Provider[一次供应商尝试]
```

池大小不增加渠道选中概率。渠道总并发与按持久credential ID跨模型/版本共享的成员并发，在同一把运行时锁内取得，真实上游退出后归还；渠道级熔断按`channel:model`记录，凭据级冷却按`channel:model:credential`区分（[043修正案](../../specs/043-circuit-health-attribution/spec.md)）。请求最多两次尝试，已尝试集合按渠道记录：同渠道失败后不换另一把Key继续生成，消费未知或下游已提交不重放。裸5xx在窗口内被同渠道同上游模型的第二个凭据以相同失败类+状态码复现、且该渠道近5分钟有成功时，判定为请求的错并撤回熔断计数，不把整池计入熔断；429冷却只歇被限流的凭据成员；上游529过载固定短休、不计爬梯。健康动作不授予重试权，重试资格仍只由`Consumption`决定。客户售价、模型授权、硬预占、最终证据、一次收费、待核对与恢复合同保持原样。每渠道仍只有一条安全路由解释，实际credential ID独立保存在attempt中。

移出成员只改变新版本，旧发布路由与在途请求仍保留原成员；紧急停止某身份使用永久撤销，覆盖全部历史版本。派发先锁渠道及实际凭据，再检查当前撤销状态；已发上游无法撤回。撤销不可恢复，重新录入历史同一秘密不能生成新身份绕过撤销。同一供应商Key若曾跨渠道保存为不同身份，撤销其中一个身份不等于供应商侧全局吊销。

008迁移将成员集与渠道版本在同一数据库事务内封口：版本创建事务stamp由数据库生成，成员只允许在该事务追加，提交后也不能由owner晚追加、更新或删除；primary必须是本版本成员。attempt、平台probe和模型发现均用version/channel/credential复合外键约束实际身份。完整备份恢复保留这些关系，恢复到已建schema的数据导入须满足同事务及版本先于成员的顺序，详见[备份恢复手册](../runbooks/backup-restore.md)。

平台probe从完整已发布池按同一Routing机制选一个成员，使用相同两层容量及原平台/全局预算，先保存实际身份与审计再访问上游；成功只表示该成员本次协议和用量校验。模型发现按position选当前池首个未撤销成员，仍只读目录GET并保存实际身份，二者均不动客户钱包。012没有后台自动轮换、定时探测、全池认证、跨渠道批量经营、供应商余额或全局账号额度；这些和正式供应商/SDK认证继续独立规格。合同见[012](../../specs/012-credential-pools/spec.md)。

## 20. 013 跨渠道批量启停与回执

管理员在渠道列表选择当前页，先预检再批量启用/停用。API每批1..100个渠道，控制台限当前页最多50项；一次操作要么全部应用，要么整批拒绝。预检展示当前版本、管理revision、可用凭据数和已发布/旧版本绑定数，只读取数据库，不访问供应商。预检不会锁住配置，提交时必须重新比较每个渠道的版本和管理revision。

启停直接改变`channels.enabled`实时门禁，覆盖该渠道的全部历史发布绑定；启用可能恢复旧路由，停用阻止后续准入和尚未派发尝试，不能撤回已发上游。它不创建渠道版本、不修改凭据池/撤销/隔离，不发布路由或修改客户资金。新池仍须按012显式发布；启用也不保证旧绑定成员、模型授权、健康或容量可用。

```mermaid
flowchart LR
  Select[当前页选择与固定目标] --> Preview[无网络预检]
  Preview --> Confirm[查看影响并确认]
  Confirm --> Apply[同ID串行 / 全部锁定 / 重新校验]
  Apply --> Decision[整批应用或整批拒绝]
  Decision --> Receipt[状态与不可变回执 / 审计同事务]
  Confirm -. 结果不明 .-> Query[保留原ID / 只读查询]
  Query --> Receipt
```

009迁移增加数据库维护的单调`management_revision`，所有渠道UPDATE均递增，检测状态恢复原值的ABA和原有单渠道写入口产生的变化；它不代表所有原有编辑接口都实现了CAS。每次批量提交以UUID标识，规范输入摘要及actor固定身份；同ID同内容永久返回原回执，异内容或actor冲突。回执单行保存完整安全元数据快照，提交后禁止追加、更新和删除，成功/拒绝都各有唯一同事务审计。

HTTP200仅表示收到持久决定，界面按`applied/rejected`展示实际结果。网络失败、5xx或非法响应会保留原操作ID，关闭或切页不丢失查询入口；不自动换ID重发。恢复后备份点以外的回执可能丢失，必须维持恢复门禁并核对，不凭404判断操作从未发生。详见[013规格](../../specs/013-channel-batch-operations/spec.md)、[LLD §20](LLD.md#20-013-跨渠道批量启停与回执)和[验证记录](../verification/channel-operations.md)。

## 21. 014 MVP 验证收口与首次接入修正

通过隔离的本机QA运行器启动真实main、正式迁移/最小角色和受控供应商mock，在真实浏览器操作完整Chat经营闭环及011–013代表功能。供应商认证、容器、异地灾备和性能分别保留自己的验收证据。QA身份/密钥/数据和评审数据库隔离，不增加生产调试API或跳过权限/账务的路径；运行器退出按先应用后数据库顺序清理本次资源。

渠道表单默认地域统一为既有租户/Key默认授权的精确`global`标签，保留未授权地域硬拒绝；global不表示任意地域或数据驻留保证。反向代理新增显式`TRUSTED_PROXY_CIDRS`，默认不信任转发头；边缘覆盖单一X-Real-IP，受信peer才据此区分登录限流客户端。metrics始终按真实传输peer判断且由边缘403屏蔽，不因转发头授予本机运维权限。

真实main的正常业务排空单独验证：SIGTERM停止新连接，在途SSE等待最终量并唯一结算后退出；同数据库重启不重发、不重复扣款。它补充已有SIGKILL事实恢复验证，不替代容器升级和数据库网络分区。范围与清单见[014规格](../../specs/014-mvp-release-qualification/spec.md)。

## 22. 015 Key 来源访问策略

客户可以为每个Key配置来源IPv4/IPv6或CIDR白名单，空列表保持旧Key不限来源；它与现有模型/成员/地域/预算约束共同生效。owner管理本租户，member仅自己的Key，billing_viewer只读；来源编辑只替换完整列表，带独立字符串revision做CAS，不更换秘密或改变累计额度/权限。资金spent/held更新不影响策略revision，配置与安全审计同事务。

来源在API Key鉴权时按014可信代理规则由服务端捕获一次，不接受客户端自报字段。所有API Key端点含模型目录都初筛；Reserve、attempt及PrepareDispatch在原Key锁屏障后按最新策略复查，防止排队或安全跨渠道尝试使用旧白名单。请求只在内部保存不可变来源快照，未知来源在非空策略下拒绝，历史NULL请求也不能借旧身份继续派发。

派发`sending`提交为本轮授权同步点，之后获准发送的请求不能撤回。策略收紧不停止已发流，不阻断可信量结算、释放、退款或恢复；完成路径不依赖新的来源许可。控制台按当前身份与编辑epoch隔离响应，CAS失败要求重新读取审核，未知写结果只核查当前配置，不自动重放。GET单条策略供核查，不是持久命令回执。范围见[015规格](../../specs/015-key-access-policy/spec.md)，动态速率/并发及周期预算独立后续。


## 23. 016 Key 动态运行限额

Key来源和运行限额独立版本、权限与审计；新增RPM/突发容量/并发三元组，默认60/20/16。配置可降低或在固定安全上限内提高，平台/租户/渠道限制仍共同生效。令牌补充速率不是固定分钟窗口或账务额度。

合法请求和候选准备后、Reserve前，在数据库Key共享锁保护下读取最新配置，并原子取得本机Key令牌与并发许可。配置UPDATE与这个运行准入同步；已获许可的排队/在途继续，限额不替代撤销/来源和sending派发屏障。配置失败不产生资金事实，已消耗速率令牌不退款。

一个Key保留一个桶和在途计数：新revision在下次运行检查被观察时切换，先按旧速率补充到观察时刻，容量提高不赠令牌，降低只截断桶余额而不清并发。独立4096 Key状态不在运行中TTL重建，满时新Key503；单活动实例重启满桶，持久限额不丢。该边界不等于分布式限流或新性能认证。

控制台分别展示/编辑来源与限额，冲突和未知结果只读核查后显式新编辑，epoch与单调版本防晚回。完整合同见[016规格](../../specs/016-key-runtime-limits/spec.md)。


## 24. 017 Key 基本配置编辑

名称、模型范围、地域、累计上限和有效期共享独立configuration_revision，来源与运行限额各自版本保持。GET仅安全九字段，完整PUT在tenant→actor membership→actor user→Key UPDATE锁下校验当前权限、CAS和最新spent+held下限；变更和before/after审计同事务。过期可明确续期/移除期限，撤销不可恢复，历史未改字段保留。012仅添加版本触发器，不以新CHECK阻断旧行财务收尾。

运行侧保留原锁序，Reserve读取当前预算/范围；RecordAttempt在已有锁之后单独复查Key范围/地域/到期，不能在共用收尾锁helper拒绝新策略。PrepareDispatch取得最后锁后使用新数据库时钟校验到期与deadline，sending提交后在途和资金收尾继续。三种编辑器独立CAS/unknown与版本合并，金额用精确字符串、日期保留原微秒，禁止自动重放未知写。完整合同见[017规格](../../specs/017-key-configuration/spec.md)。

## 25. 018 成本感知路由与架构持续同步

2026-11-01，018实现完成并通过限定本地验收，详见[执行证据](../verification/cost-aware-routing.md)及[验收清单](../../specs/018-cost-aware-routing/acceptance.md)。同一逻辑模型可采购自供应商或另一聚合平台，每个渠道＋精确上游模型单独登记成本版本；客户售价继续按请求冻结。完整路由版本新增manual/cost_first与未知成本策略，binding可设输入、输出两维采购单价上限。成本管控时未知报价排除，不能视为免费。

```mermaid
flowchart LR
  Snapshot[已发布路由与当前采购报价] --> Hard[授权 / 地域 / 健康 / 双层容量 / 采购单价门禁]
  Hard --> Priority[最高优先级层]
  Priority --> Mode{路由模式}
  Mode -->|manual| Weight[渠道权重]
  Mode -->|cost_first| Score[最小保守成本分数]
  Score -->|同分| Weight
  Weight --> Pool[凭据成员权重]
  Pool --> Attempt[原锁序内匹配候选报价 / 冻结attempt]
  Attempt --> Dispatch[取得全部派发锁后重新取时钟与报价]
  Dispatch -->|一致| Send[授权sending并发送]
  Dispatch -->|报价变化| Reject[不发上游 / 不自动重规划 / 释放冻结]
```

比较分数为输入硬上界×输入采购价＋输出上限×输出采购价，以大整数计算，不承诺实际最低账单。最高优先级仍是经营者的首要偏好；需要全池比价时显式统一priority。每次安全尝试记录自己的采购成本，客户只冻结一次，已发流和财务收尾不受后续调价阻断。库中单价上限不等于供应商可用余额或累计采购预算。

成本INSERT与请求的channel SHARE共用数据库行锁；新成本发布带渠道management_revision CAS，直接SQL由触发器兜底。候选到attempt再到sending前检查报价身份、费率和依据；定时生效也按锁后的新数据库时钟复核。该同步只覆盖登记合同，不能强制供应商外部真实收费。详细合同见[018规格](../../specs/018-cost-aware-routing/spec.md)。

统一架构入口为[系统架构](../architecture/README.md)，包含模块源码映射、请求/资金/成本/恢复链路、数据关系与部署边界。源码、规格、迁移与构建配置的内容快照由只读检查检测增删改；每轮需先复核正文，再显式刷新并追加变更理由，Make/CI执行检查。哈希检查只能发现未复核变更，不能代替语义审查。

后续采购账户、多个渠道/凭据共享采购额度、本地预算预占和供应商余额观察已拆成[019冻结合同](../../specs/019-procurement-accounts/contract.md)。必须逐attempt保留未知消费占用，客户退款/24小时释放不自动恢复采购预算；018不宣称已实现这些能力。能力完善继续优先于002性能优化。

## 26. 采购共享账户与双边资金（019已实现，限定本地验收）

[019冻结合同](../../specs/019-procurement-accounts/contract.md)明确永久credential→采购账户归属。客户request冻结一次客户资金，每个供应商attempt独立冻结共享采购预算；未知上游消费与客户24小时释放分开。绑定后所有渠道版本强制已知报价与硬界，不能借旧版本关闭采购控制。采购证据、双人更正、独立恢复只处理采购事实，不触发模型重发或追加客户扣费。累计预算与人工余额观察分离，周期及正式供应商余额适配尚待独立实现。

019实现与限定本地验收见[采购账户记录](../verification/procurement-accounts.md)。020公开目录也已完成限定本地验收；021注册/邮箱恢复已完成限定本地验收，022-A已完成限定本地验收；B0-P/M/Q及B2第三来源已实现并通过各自专项，B3已接线、真实主进程/浏览器整链通过限定本地验收、真实在途SIGTERM与Guard失权补验已通过，C仍后续，后续依赖见[交付计划](delivery-plan.md)。

## 27. 公开目录（020已实现，限定本地验收）

[020冻结合同](../../specs/020-public-catalog/contracts.md)已落实独立`/pricing`页面、匿名模型列表/详情及管理员公开配置。旧/新模型默认私有，只有显式公开且启用时展示六协议的真实能力、产品限制和当前客户售价。公开目录与租户/Key授权目录分开，不输出原始profile、渠道、采购或客户资料，不授予模型调用权限，也不承诺供应商实时可用。

公开标记采用独立字符串revision及管理员CAS；停用模型可预设公开，重新启用后恢复展示。匿名限流/4在途许可先于可能访问数据库的Guard取得，单SQL数据库时刻、50+1与C排序游标控制观察边界；公开读取、既有模型页和Reserve采用相同确定选价规则，实际请求仍独立冻结价格。目录观察不是报价锁定，也不改变已预占请求、资金或采购收尾。

020当期schema为001–015。156项前端测试及strict构建、最终catalog/server真实PG专项race、隔离真实main桌面/390px浏览器、冲突核查和015受限角色预览升级已通过限定本地验收；全Go race通过记录早于最后SQL安全修订，最终改动由相关专项覆盖，未冒称再次全量。完整范围见[020验收](../verification/public-catalog.md)，原始证据为[运行器与清理](../verification/public-catalog-020-harness.json)、[浏览器与零调用/零资金事实](../verification/public-catalog-020-browser.json)、[015预览与35资源一致性](../verification/public-catalog-020-preview.json)。正式供应商、生产部署及性能门禁保持独立。

## 28. 自助身份与邮件（021）

[021冻结合同](../../specs/021-self-service-identity/contract.md)已实现：默认关闭注册与邮件，Bootstrap持久标志、邮箱证明后最小权限开户、当前MFA下密码恢复、所有session family原子撤销及加密outbox。公开四条路由不依赖私有session，fragment在Router之前移除；成功不自动登录，API Key独立管理。注册不送资金或模型权限。

reset按user→subject→challenge→MFA→全部family ID序，全部锁后取DB时钟校验TTL；password_revision由DB按实际hash变更递增。SMTP独立worker只按2个空闲槽claim，60秒lease、25秒发送余量、20秒网络上限和5次有限重试，generation CAS防旧ACK；SMTP接受与ACK不原子，可能重复邮件但证明只消费一次。关闭/恢复只暂停，有效Guard下继续失效秘密清理；正常退出取消邮件IO，已开始Guard独立最长1秒完成，不误伤HTTP排空。维护密文重包仅owner、projector无身份读取。

详细DDL、锁图、权限、故障语义及源码入口见[设计](self-service-identity.md)和[统一架构](../architecture/README.md#自助身份与邮件链路021)。真实PG race、186项前端/strict、真实main+本地SMTP/浏览器及016预览升级完成限定本地验收，见[证据](../verification/self-service-identity.md)。正式SMTP收件与生产反滥用、022支付、023订阅、024媒体和025 HA继续独立验收。


## 29. 共同入账与双审兑换券（022-A）

022-A0已追加017九表、严格历史预检与人工receipt回填，共同ApplyFundingTx唯一拥有source到journal/receipt/credited的资金写入；manual与voucher赠额分开清算，不增加重复投影事件。VerifyFunding/VerifyLedger/Rebuild逐来源与精确分录核验，app列级写权限/projector无新增source读权。原钱包六字段保持，累计入账读取全部receipts。

A1独立HMAC keyring、六命令/当前授权、父锁后savepoint、未知COMMIT不重试与一次codes、严格HTTP/有界准入、控制台安全journal/来源摘要均已实现。全Go真实PG race、209项前端/strict、隔离真实main生命周期/浏览器及017默认off预览完成限定本地验收。B0-P标准库纯协议已实现并通过race/vet/fuzz，独立PG模拟器/接收器已按M/Q合同实现并通过真实进程短程，旧版本20代长程已完成，最新补丁/精确故障另验；B1核心设计/SQL与B2第三来源已冻结并实施相应切片，B3运行接线和C来源lot/原路退款继续独立收口。023-A按018精确接口/DDL与锁图已实现并通过[限定本地验收](../verification/tenant-pricing.md)，B核心/HTTP/UI、隔离浏览器和020预览已完成限定验收，独立只读核验器专项已通过，C商品/订阅继续；024-A0站内告警精确合同已冻结019；隔离DDL/权限/行为/源查询EXPLAIN原型通过，生产领域/worker/HTTP/UI已接通，真实进程/浏览器/全量race与019预览均通过，架构只读检查和make check通过；025已补独立草案，媒体/异步/长连接/外部身份、共享许可/HA和真实生产条件均不得标为已完成。源码入口、数据图和阶段证据见[统一架构](../architecture/README.md#共同入账022-a0)与[A验证](../verification/funding-vouchers.md)。


## 30. 客户价格域与请求事实（023-A）

价格组独立于tenant隔离、授权、预算与采购账户。组内缺价不回落默认。Reserve依tenant→membership→user→Key→model→group SHARE选精确域，单SQL DB时刻在钱包等待前冻结version/两维费率/组/归属revision/观察时刻。旧请求新增证据全NULL为legacy。后续派发及历史收尾不锁当前组或重算零售价。

组编辑NO KEY UPDATE；调组tenant NO KEY UPDATE→actor SHARE→目标group SHARE，兼容登录session FK KEY SHARE。pricing_operations保存不可变原result；018以NULLS NOT DISTINCT保护同域同effective唯一，app无历史/快照UPDATE，projector无新表权限。客户报价/历史仅当前域与当前授权，匿名和旧admin价入口固定默认。完整接口、锁图、DDL与权限见[合同](../../specs/023-periodic-products/a-contract.md)，运行证据见[023-A验证](../verification/tenant-pricing.md)。


## 31. 站内经营告警（024-A，限定本地验收通过）

迁移019与`internal/alerts`、独立双槽worker、平台HTTP及`/platform/alerts`已接通；真实PG/HTTP/主进程故障、最终bundle浏览器、全量race/vet和019预览均通过，架构只读检查和make check通过。原有四种固定来源与 034.4 的现金退款待处理第五来源均只做MVCC观察，逻辑scope无业务FK，不锁商业根、不发模型/邮件/资金动作。admin管理、三平台角色读取/第一ACK；当前角色在领域事务复验，规则与原命令/事件/审计同事务。部署默认false暂停观察，历史与配置仍可用；恢复只读。

规则配置revision、episode行动revision、runtime内部写revision独立。完整事件链、唯一未结束发生记录、不可变快照、原命令关联及失败双CAS由019保护。双槽使用专用双连接，Guard与取消join后关闭pool；单评估2秒、源1.5秒、正常60秒/失败30秒、180秒stale。HTTP读写独立有界准入，严格嵌套JSON、字符串金额/计数/版本、UTC六位微秒、50+1/null游标及256KiB整次响应边界。

详细锁图、源码/观察时序及数据权限见[统一架构](../architecture/README.md#站内经营告警024-a)、[冻结合同](../../specs/024-extension-platform/a-contract.md)与[验证记录](../verification/operations-alerts.md)。023-B已新增[精确合同工作稿](../../specs/023-periodic-products/b-contract.md)，核心/命令/权限SQL及真实PG原型已形成，独立审查修正初占与派发时刻边界，现已冻结020核心接线；024-B–F、025与最后性能继续各自门禁。

022-B0-M/Q已按冻结合同实现独立模拟器/接收器、公共运行证明、自有SQL/inventory、独立CLI与离线QA装配。三schema/七角色/OID/实际LOGIN、私密manifest和各自ownership限定边界；命令/查询不可变回执、typed故障、双槽持久回调、验签inbox/receipt已通过专项真实PG/race。真实进程短程及旧版本20代长程已通过，最新补丁/精确故障验收继续按[记录](../verification/payment-sandbox.md)推进；021与Go第三来源已实施，普通网关main/订单/worker已由B3接线，真实主进程/浏览器整链通过限定本地验收，真实在途SIGTERM与Guard失权补验已通过，lot/退款仍待独立冻结。协议P保持不变，详细合同见[运行设计](../../specs/022-self-service-payments/b-runtime-contract.md)。

023-B纯DTO/cursor、Tx helper、Reader/Commander已按各自精确合同实施；020按[核心接线](../../specs/023-periodic-products/b-integration-contract.md)追加预算表、source/派发guard与固定namespace，从billing接入客户R、逐attempt采购U、原窗口收尾及同At派发，operations/main验证有效APP/projector角色。HTTP/UI专项与隔离真实main浏览器已通过，最终020相关回归与预览升级通过，独立三态只读核验器和CLI专项通过，交叉回归继续，见[023-B记录](../verification/periodic-budgets.md)。022-B1[核心合同](../../specs/022-self-service-payments/b1-contract.md)与SQL隔离LOGIN原型已冻结，通过双向资金/身份/代次验证；[B2第三来源合同](../../specs/022-self-service-payments/b2-funding-contract.md)已冻结，已追加021、实现Go第三来源与三角色核验，真实PG专项通过；领域/worker/HTTP已由B3接线，真实主进程验收另见[应用支付记录](../verification/payment-application.md)。离线历史fixture使用显式001–019前缀，普通服务始终要求最新迁移。

023-B管理HTTP按已冻结[接口合同](../../specs/023-periodic-products/b-http-contract.md)接入Reader/Commander，main在listener前初始化，独立32总读/8核查/8写与actor4/1/1及5/10秒工作期限。控制台从四类资源进入独立预算页，以IndexedDB单readwrite事务complete原子持久pending后才发命令；未知结果只核查原operation，原回执与当前预算分开展示。核心已通过全Go真实PG race，新增HTTP专项、270项前端/strict、真实多tab和隔离main浏览器已通过；020最终相关回归与预览升级通过，独立三态只读核验器和CLI专项通过；当前源码交叉回归继续；不将代码接线等同商品/订阅交付。

## 32. 独立预算核验与支付资金接缝

周期预算已完成020版本最终相关PG race与预览升级。新增离线Verifier从真实来源双向核对19类异常与3类历史缺证，在一个RR只读快照完成owner/迁移/来源检查；balanced、mismatch、indeterminate明确区分，CLI退出0/2/3，执行失败退出1且不返回部分结果。旧终态成员、legacy采购事件边界和动态operation快照缺见证时保留不可判定，不以总额相等伪证完整历史。此工具独立于在线Reader/helper，零业务行锁、无修复或网络动作，详见[冻结合同](../../specs/023-periodic-products/b-verifier-contract.md)。

022-B2已追加021并实现第三资金来源、十方向核验和APP/worker/projector最小角色，专项真实PG通过。sandbox capture经不可变身份与首份selection、原件与处理代次、effect、receipt、journal、credited、audit和终态CAS完整证明才成立；原A和reports-v1保持。六字段摘要/三来源严格前端同步，模拟入账明确无真实收款。订单Service、通知、Processor/Runner和支付页面已由B3接线，真实主进程/浏览器已完成限定本地整链验收，真实在途SIGTERM与Guard失权补验已通过，仍不称正式在线收款已通；来源lot及退款/拒付先经022-C。统一模块、资金关系和权限图见[架构入口](../architecture/README.md)。


022-B3已按[运行合同§10](../../specs/022-self-service-payments/b3-runtime-contract.md#10-根冻结与精确追加ddl2026-11-01)冻结同进程独立worker、双manifest与typed OID/双nonce/canonical proof。追加022仅建不可变默认空attestation，APP/worker只读、projector零权；23表权限与原43函数/worker31 EXECUTE并行保留。普通public schema把内建pg_database_owner解析为当前数据库实际owner来核迁移对象，仍拒无关owner。Processor已冻结exact QueryWork与order-first mutation expiry、共享两网络槽/四证据槽及Recovery只query；领域/runtime/Processor已进入正式internal/payments，普通main/支付HTTP及UI已装配；真实PG完整包race通过，真实主进程和浏览器已按[分层证据](../verification/payment-application.md)完成限定本地整链验收，真实在途SIGTERM与Guard失权补验已通过。详细当前状态和数据关系见[统一架构](../architecture/README.md#支付资金第三来源022-b2)。C0来源lot候选已审全部钱包路径，新增lot等待必须先于request INSERT固定周期源时刻；FIFO跨lot历史prefix证明、正式SQL/权限和维护切换尚未冻结，不注册原路退款/拒付。

## 33. 应用支付执行（022-B3）

支付Service、通知与普通HTTP共用APP身份；Processor/Runner使用同serve内独立真实worker身份和连接池，共用当前单活Guard。两个共享网络槽承载原checkout/cancel/query，四个证据槽提交唯一capture/effect及资金图，网络期间不持业务事务。默认off无秘密、无支付worker或通知；已有支付历史须保留原环境证明才能启动，off仍收尾历史授权，Recovery只读query/通知durable入箱而不执行mutation或入账。

双私密manifest、双nonce、固定完整keyset和022不可变canonical证明将DB/schema/角色OID及callback/listener绑定；APP/projector/worker三条连接在首次连接前限制专用literal目标。页面始终标注本地模拟，以独立IndexedDB保留原操作，不提供真实付款或模拟到账按钮。实现/分层证据见[应用支付](../verification/payment-application.md)，完整模块、时序、资金数据关系和权限见[统一架构](../architecture/README.md#应用订单支付执行与通知022-b3)。来源lot、原路退款/拒付、正式支付和后续阶段继续独立验收。

两轮真实普通main/mock及最终浏览器整链已完成限定本地验收，含原命令HTTP丢回包恢复、重复通知唯一资金、Recovery/off、IDB实际刷新与完整资源清理；真实Guard失权和在途SIGTERM独立补验已通过，数据库COMMIT回包丢失仍SKIP。

## 34. 现行计量、支付与隔离验收

交付CI为隔离测试拓扑：两个大包各按动态完整顶层名单分四组，连同identity/other共十个独立runner/PG；这不改变生产单活、金融期限或实际角色权限。第二轮失败、原始支付Open时区复现与环境修订见[验证](../verification/github-ci-second-run.md)及[合同](../verification/ci-profile-contract.md)。

计量由 [internal/metering](../../internal/metering) 承担，金额计算和协议适配沿用[计量合同](../../specs/024-extension-platform/b0-pure-contract.md)。

迁移核验保留 `VerifySnapshotTx`。该检查仅验证调用方事务中可见的迁移记录，不授予维护权限。

025-A1-M[邮件真实进程恢复](../verification/mail-lifecycle-025.md)已通过两个SIGKILL窗口：保留原60秒lease与同proof，自然恢复至generation2；SMTP全程上界小于9秒，FinishMail物理屏障放行至进程退出/零连接小于4.5秒。变更仅在隔离QA运行器，产品邮件语义、权限和单活模型保持原合同。

[退款协议](../../internal/paymentrefundproto)仍供模拟支付服务使用。支付运行时与沙箱共用[独立样本](../../internal/testsupport/testdata/predecessor_v1.json)和摘要，覆盖原始字节、字段形状和语义边界。

[025-A1-G合同](../../specs/025-production-ha/a1-model-process-contract.md)补齐真实main模型sending/最终证据两种崩溃运行器；独立loopback模型fixture与PG物理等待负责精确定位窗口，生产代码不加入测试暂停。保留原request deadline+5秒排空、未知不重放和采购独立留置。运行器实现、纯fixture测试、真实专库/制品执行按不同证据范围记录；当前无显式数据库和制品配置，实际模型SIGKILL恢复、目标容器/1Panel、多活与外部供应商仍待独立验收。

## 35. 已归档的离线候选

[044 清理范围](../../specs/044-adr005-archive/spec.md)涵盖旧资金证明、离线维护、前缀重放、商品价值试验与采购候选执行器。历史源码、原设计和验证记录保存在[归档标签](https://github.com/workhold/moni-aigate/tree/archive/adr-005-frozen-candidates)。现行资金来源见 027，正式安装只执行 `migrations/current_mvp.sql` 及其依序追加的 `current_NNN_*.sql`。

## MVP 之前的单一架构路径

2026-11-04用户明确以架构完整、设计合理和能力交付优先，避免兼容包袱。按[ADR-005](../decisions/ADR-005-pre-mvp-single-path.md)，当前在线模型与正式迁移是新功能唯一基线；MVP前可显式重建开发数据库，不增加旧格式reader、双写、自动版本探测或失败fallback。隔离历史证明候选按标签保留，未完成的全域profile、历史兼容和恢复证明不再作为自助经营/控制台/部署能力的前置条件。后续正式替换某模块时先统一模型和入口，再删除替代路径；资金原子性、租户隔离、不可变报价、未知消费不重发仍是设计不变量。当前未启用候选不因本决策自动上线。

## 经营报表与对账导出（026）

按[026规格](../../specs/026-operating-reports/spec.md)新增平台只读经营报表，已接现行HTTP与控制台。以请求创建时间窗口选取最多31天、5000请求，读取同一RR只读快照中的唯一结算、累计消费退款与全部上游attempt成本；请求收入只计一次，渠道仅汇总采购成本。金额为CNY微元字符串，未知成本不当零，范围内仍有未结算请求或未知attempt成本时毛利为null。该口径表达消费经营结果，排除充值、平台探测、手续费、税费及现金收款。

新`internal/reporting`直接读取现行六张业务表，不依赖累计钱包reports-v1异步投影、不写账本或触发模型调用；APP现有SELECT权限即可。平台三角色可筛选模型/租户、查看模型与渠道汇总和请求下钻、下载请求级安全CSV；客户报表继续表达其累计钱包口径。模块/读链/权限与实际验收分别见[架构](../architecture/operating-reports.md)和[验证](../verification/operating-reports.md)，不增加历史兼容或离线proof前置。

## 027现行来源闭环与028媒体统一设计

[整体设计](integrated-wallet-media.md)把来源、计量、同步媒体、任务/会话和经营报表放在同一链路；[027规格](../../specs/027-wallet-sources/spec.md)与[现行架构](../architecture/wallet-sources.md)给出已实现来源合同，[028规格](../../specs/028-unified-metering-media/spec.md)保留后续精确设计与验收要求。

027追加023正式迁移，四资金写入口直接维护六表来源和五桶余额，按全部账户ID→lot_id锁序；数据库核对FIFO、事件/分配/钱包/原journal，消费退款逆原收费边。离线开账必须停服、维护模式、真实owner与既有服务锁；只对未使用空钱包导入非现金初值。同业务引用重读原件，未知COMMIT不自动重试。APP仅修改余额允许列，来源/事件/边不可变，开账原件只读；worker只获capture入账所需来源三表和七个安全函数，projector无来源权限。客户/平台API与控制台可读来源、请求分配及只读核对。

MVP尚未发布，不实现旧内部金融历史自动转换：023遇既有金融历史/非零余额拒绝并回滚，保留原库，使用独立新当前库。此方案替代旧C0尚未接入服务的生产计划；历史重放/catalog/profile/proof候选冻结，不作为新能力依赖。

028使用同一当前schema/quantity/rates/quote与结算路径，先完整替换六文本内部Token专用计量，再接同步图片/语音、异步视频与Realtime逐轮预占；零售与采购各自完整确认，未知成本不填0。媒体资源许可先于大body读取，异步queued不落入同步无交付释放分支，实时首收费帧先预占并禁止自动生成旁路。外部已声明文本协议保持；不保留token/vector双运行或第二个目录。具体共享DDL/接口及首供应商profile尚须D0冻结，本段不表示媒体已实现。

026按原request创建窗口统计唯一收入/退款和全部attempt成本；opening不算销售收入。媒体/任务/实时将复用同一事实，不另开收入总账。供应商与部署验收独立记录；性能在完整能力后进行。

2026-11-09 当前媒体 MVP 的运行事实落在媒体链路，与文本共享钱包、journal 与 funding lot，但请求、预占、attempt、观察和结算使用独立的 `media_*` 表族（见下文“文本与媒体的结构边界”）。异步制品正文写入 `media_task_artifacts.body` 后由新 Store 和短期 grant 读取；Realtime 的 provider session ID、turn handle、dispatch unknown 和 cancel 状态写入当前 024 的 session/turn 表。进程内状态只保留队列和响应缓存，重启恢复依赖稳定 provider identity，不重新派发模型请求。当前证据是 55439 专库 race 和本机 Compose QA，真实供应商、对象存储、1Panel、浏览器业务调用仍单独验收。

027的入账摘要与回执过滤在034.2扩展为六类来源，`manual_bonus_amount`、`manual_unknown_amount`与`wallet_opening_amount`均为必填精确金额；开账只计钱包入账，不计模型销售收入。独立`wallet_requests`与追加式`wallet_operator_settings`进入同一HTTP/权限边界，成对人工来源保持同单付费优先FIFO。通用查询时间统一UTC并保留精度和分页instant；来源/分配UI保持严格校验。实际受限APP/worker/projector、HTTP、浏览器与经营CSV验证见[027记录](../verification/wallet-sources.md)及[034.2验证记录](../verification/034-2-paired-wallet-sources.md)。

## 028-U共同纯域与生产替换边界

2026-11-08 028-S/A/R 纯域候选第一片：新增同步图片结果边界、异步任务提交/观察/制品状态机以及实时 session/turn/ticket/event 纯模块，并通过各自 race/vet。随后已接入当前数据库 writer、HTTP/WS、mock provider 和共享 media billing。正式供应商、浏览器和目标部署仍单独验收。

2026-11-08 媒体商业入口续片：024 追加 media profile、request/attempt/observation、reservation/settlement 和 funding-lot edge，`billing/media.go` 复用当前 wallet journal 与 FIFO 来源图。图片/TTS HTTP、异步 video task 和有数据库的单 turn Realtime 均接入该入口，未知提交终止且不重发；媒体正文和 session/turn/event 已持久化。正式供应商、浏览器、1Panel 和目标环境仍未验收。

2026-11-05完整候选报价在线续片已将[routecost](../../internal/routecost/quote.go)按[存储4.2.2](../../specs/028-unified-metering-media/u-storage-contract.md)接入catalog/routing/普通billing：不可变原schema/default/channel/upstream/version/basis与supplier Rates、同schema精确有理cap、规范原件/摘要与完整相等性。删除routing.CostQuote/CostScore及内部两价cap；最高priority层内共用CompareExactCost，采购初筛共用ReservationAmount。原attempt/采购account与PB等待/派发复验一起切换，派发复用原最后锁后DB时刻，坏原件不降级成unknown，不变更原客户价/U或未就绪门禁。6a–6d 已继续切换发布operation、读端、独立金额/结构guard、route complete 和非零route边界，并在55439完成catalog/billing/server/operations/migrations回归；受限SET ROLE APP六协议链、默认/组价组合、退款来源和过期恢复不重生成仍是局部验收，不等同于完整六文本商业出口、浏览器或生产部署验收。不新增资金事实、报价身份、金额算法或fallback，U生产项仍未勾。

[共同域合同](../../specs/028-unified-metering-media/u-domain-contract.md)冻结并实施`inference`：opaque Profile/BoundPlan/QuoteSnapshot/Observation/FinalQuantities，provider独占六文本parser，底层数量/费率/数学只有metering一套，两包共用strictjson。文本stream选择json/events；retrieval明确0输出价/界/量。known/unknown报价区分缺版本与显式unknown原版本，unknown不生成零金额。Observation分侧确认，人工客户核对绝不据此确认供应商成本。

2026-11-05采购报价域隔离续片：发布显式指定schema/digest/default；route冻结唯一profile，候选与请求/attempt的报价读取沿原schema/variant，不以其他schema的最新价补缺或改价。跨channel/upstream/schema快照（包括unknown与无计划）由DB独立拒绝。资金/结算与权限主干未新增，完整向量DTO、发布operation/指纹及商业出口仍待收口。

2026-11-05实际金额续片：结算、attempt成本与采购实际消费直接使用原完整Rates和对应侧finalization Quantities，不经每百万两价反算；financialRequest删除两价。数值原件错绑定/非规范/摘要错失败回滚，计划未就绪沿原版本但不补快照；零价、未知成本及人工核对仅客户侧的边界不变。028-U人工核对提交进一步只接受绑定原请求schema的完整retail QuantitiesWire，保存canonical/digest，批准不确认supplier。未新增资金事实、角色或结算器，采购准入与发布完整向量合同仍待实施。
2026-11-08账务与路由结构续片：024 route complete 在每个 binding 上验证 supplier cap 必须为零条或完整两维，不能跨 binding 拼成半套。Reserve/finish 的 funding-lot allocation/event/balance 写入先完成本地投影，再沿原顺序批量发送；独立事务边界、027来源分配和退款单行路径保持不变。该片不改变媒体接线或生产验收状态。

2026-11-08超界与商业回滚续片：超预占后的 profile block 和审计写入与结算尾部共享一个 PostgreSQL batch；任一写点失败时周期预算、钱包来源、结算和审计整体回滚，重试沿原请求只产生唯一终态。六文本受限 APP 的 unknown 恢复和幂等收费扩展到六协议本地矩阵，正式供应商和生产出口仍单独验收。

2026-11-05客户预占续片：价格组与当前唯一capability/schema/default完整限定选价，同语句取得完整Schema/Rates及新DB时刻，坏原件拒绝而非回落。Selection与Reservation删除两价镜像，预占直接调用ReservationAmount，金额只做一次ceil；原Key/PB/来源锁序、钱包等待前冻价、全部等待后重验期限及失败原子性保持。新增受限APP预占限定专项不替代六文本完整商业链，采购准入DTO与发布operation/向量指纹等后续项仍未收口。

2026-11-05采购U续片：受管采购数值沿原attempt supplier界和同域原成本完整率调用ReservationAmount，DB独立核U等于原向量单次ceil；原锁后报价复验、客户资金隔离与无计划快照政策不变。采购路由/预期报价仍未去标量，商业出口不得勾选。

2026-11-05采购列表续片：先冻结存储合同7.2，管理HTTP与TS/UI同步只读原attempt供应商界向量/原profile/schema/default，不再返回两界标量，修复024旧列503。缺原件整页失败，保留账户/游标及平台财务权限，不回填未就绪快照、不重算采购金额。只读meter函数沿现有APP权限闭包，PUBLIC/投影/支付worker不获权；原资金时序、来源与报表金额不变。局部受限APP验证不等于完整六文本或浏览器验收。

候选024已部分接入当前文本报价/预占/结算：请求与尝试保存共同计划、原报价和纯核快照，观察采用inference canonical，计划未就绪时相关canonical/digest同空。6c 已增加客户R、结算金额、capability完整性、route complete、route/binding出生及非零route_revision检查；6d 已有受限APP六协议局部链和HTTP读端证据。[存储合同](../../specs/028-unified-metering-media/u-storage-contract.md)与[消费者清单](../../specs/028-unified-metering-media/u-consumer-inventory.md)仍约束未完成的九组完整guard与商业出口矩阵。U仍每模型唯一capability；026元数据已从原请求快照接线，金额口径保持唯一收入/全部attempt成本。完整商业链及后续媒体未验收，出口见[阶段任务](../../specs/028-unified-metering-media/tasks.md)。
### 2026-11-08 当前媒体 MVP 接线状态

当前图片、TTS 和 video task 复用同一媒体预占、attempt、观察和结算入口。Realtime 的数据库路径保存 session、turn、event，结果交付的 inline MVP 保存不可变媒体 artifact 并按原租户/用户/Key授权读取。异步任务的原 profile、reservation、attempt 和 funding source 从 owner-scoped 请求/资金读端取得后提交，服务端再次核对原 request 绑定。异步制品正文写入现有任务 artifact 表，新的 Store 可在重启后读取而不重复下载 provider。Realtime turn 的 request/reservation/attempt 必须来自同一事实集合，文本集合与 media 集合不能跨接。报告只读媒体请求和唯一结算，媒体供应商成本缺失时保持 unknown。真实供应商和目标部署仍需独立验收。

## 文本与媒体的结构边界和路由范围（2026-11-10）

文本与媒体共享钱包、journal 和 funding lot：`internal/billing/media.go` 经与文本相同的记账函数写 journal，并写同一套 `funding_lot_balances`/`funding_lot_events`。请求、预占、attempt、观察和结算则按能力分为两族表：

| 事实 | 文本 | 媒体、任务、Realtime |
|---|---|---|
| 请求 | `request_records` | `media_requests` |
| 预占 | `reservations` | `media_reservations` |
| 尝试 | `upstream_attempts` | `media_attempts` |
| 观察与终结 | `finalization_records`、`metering_events` | `media_observations` |
| 结算 | `settlements` | `media_settlements` |

两族都遵守 `Profile → Plan → Reserve → Attempt → Observe → Settle` 的阶段顺序与资金不变量，但不是同一组物理业务表。文档不得宣称所有能力共用同一组 request/attempt/settlement 表。

媒体当前没有渠道路由：`media_requests`、`media_reservations`、`media_attempts` 与 `media_model_profiles` 都没有 channel 或 binding 列；`media.Registry` 按 `ProfileSelector` 解析到单个 adapter，不经过 `routing.Plan`，不写 `route_decisions`。文本则经过路由计划、binding、channel/credential 再到 attempt。

```mermaid
flowchart LR
  subgraph 文本
    TP[Profile] --> TR[routing.Plan] --> TB[binding / channel / credential] --> TA[upstream_attempts]
  end
  subgraph 媒体任务Realtime
    MP[ProfileSelector] --> MR[media.Registry] --> MA[单个 adapter] --> MM[media_attempts]
  end
  TA --> W[(共享 wallet / journal / funding lot)]
  MM --> W
```

决策：第一至第三阶段的渠道路由与动态路由只覆盖文本。媒体、异步任务和 Realtime 保持单 profile、单 adapter，共享钱包与账务，不参与动态模型或供应商路由。将来需要媒体动态路由时另立 SDD，统一执行核心与迁移，补齐 channel/binding、多候选、provider identity、route decision、供应商成本快照、失败切换和对应 guard。在此之前不合并两族表，也不为媒体另建路由路径。

执行接口不合并成一个。第三阶段新增的 `RouteSelector` 和统一候选、路由决策模型只服务文本；文本继续用 `provider.Client`，同步媒体、异步任务与 Realtime 继续用各自的 adapter。`RouteSelector` 只提出候选与排序，授权、预占、采购预算和报价同步保留最终否决权。详见[四阶段路线 §2](phase-roadmap.md#2-不变量)和[上游接入路线](upstream-integration-plan.md)。

## 四阶段后续能力的设计方向（2026-11-10）

下列规格是草案，待开发者评审冻结。冻结前不改动现有路由、计量或资金代码；冻结后按 SDD 分片实施，每片完成后更新本节和统一架构。

| 阶段 | 规格 | 设计要点 |
|---|---|---|
| 一 | [029 验收清单](../../specs/029-phase1-acceptance/spec.md) | 把“固定版本 New API 核心业务能力对齐”拆成逐项可判定清单；每项有验收方式、证据路径、状态；清单全部通过才算第一阶段完成 |
| 一 | [030 模型别名与分组倍率](../../specs/030-model-aliases-group-multipliers/spec.md) | 别名只解析到已发布逻辑模型，不带权限；倍率只是录入便利，发布时编译为不可变绝对价格版本，运行时仍读冻结快照 |
| 一 | [031 确定性多协议多候选 mock 上游](../../specs/031-deterministic-mock-upstream/spec.md) | 一个进程承载多个候选、六种文本协议、故障注入与接收记录，用于验证选路、故障切换和“未知消费不重放”；替换只处理 Chat 的旧 mock |
| 二 | [032 文本数据面](../../specs/032-phase2-text-data-plane/spec.md) | 先建测量基线；失败分类按作用域落健康动作，重试资格仍只由 `Consumption` 决定；预算只做准入过滤；缓存先决定计费语义再实现；路由、计量、结算、钱包不可插件化 |
| 三 | [033 文本动态路由](../../specs/033-text-dynamic-routing/spec.md) | 物理模型与质量档位；每次选择决策一行不可变记录（候选集合放在有界 JSONB，包括被硬约束排除的候选）；先硬约束过滤，后排序；统计量来自真实数据；会话粘性；跨档位 auto 单一售价加最低毛利保护；回放只读 |

### 设计取舍与未决问题

- **统一执行核心不在前三阶段。** 文本动态路由要改两条现有规则：“同一路由池内 channel 只出现一次”（实际在 `catalog.PublishWithCostPolicy` 的 Go 校验里，SQL 唯一键已允许同 channel 不同 `upstream_model`，所以改的是去重键，不是 SQL 约束）；以及 attempt 的供应商侧界从“路由版本唯一 profile”改为“所选物理模型的能力”（这是对 028 attempt 快照 guard 的受控修订）。路由版本的 profile 仍由 `meter_route_profile` 强制等于逻辑模型的 profile，客户预占界仍由该 profile 决定，不随路由结果变化。033 §2.3.1 列出每一项并把 028 guard 修订作为 3.1 的前置。
- **auto 只用一个售价。** 按选中档位分别定价需要放宽 `price_versions` 只允许 `variant_key='default'` 的约束，属于计价扩展；第三阶段用单一 auto 售价加最低毛利硬过滤保护经营者（033 D-033-1）。
- **缓存语义与结算已冻结。** 032 D-032-1 采用命中与未命中同价，D-032-2 允许同租户跨 Key 在完整授权后共享；cache-hit 复用唯一 request/reservation/finalization/settlement，不创建 attempt，供应商量与成本为已知零。精确键、TTL、隐私、无 attempt guard、清理与故障边界见 [032 实施设计](../../specs/032-phase2-text-data-plane/design.md) 和 [028-U cache-hit 扩展](../../specs/028-unified-metering-media/u-storage-contract.md)。这些是实施合同，不代表缓存或固定资源性能已经验收。
- **路由决策记录取代现有 `upstream_attempts.route_decisions`。** 按 ADR-005 一次性替换，不保留双格式；每次决策一行，候选集合放在有界 JSONB（沿用现有数组的 1000 项、256KiB 上限），包括被硬约束排除的候选，从而补上“完整失败池解释”；每请求一次 INSERT，不随候选数增长，避免与第二阶段延迟目标冲突。
- **回放只读。** 重放使用持久化的输入，不重新读取当前配置或统计，不写决策、不派发、不触碰资金。

**2026-11-20 033 实施接缝**：`current_015_phase3_dynamic_routing.sql` 追加不可变物理能力、route session/stats 和每次选择一行的决策表；`internal/routing` 的同一 `Plan/Engine` 先执行授权、能力、质量、状态、采购和价格/毛利硬过滤，再在剩余 binding 中执行粘性、priority、order/cost/sort 与可回放抽签。`internal/catalog` 的完整版本 CAS 发布同时写入物理 binding 与策略；`internal/billing` 将决策与 attempt 或 no-candidate Release 放在原事务。Chat `route` 只在 `POST /v1/chat/completions` 剥离，其他协议信封不变。attempt 供应商界使用原物理能力，零售 profile、预占和唯一结算不变。032 的熔断/cache 字段与 033 策略已合并到同一不可变发布；cache hit 不创建动态路由决策。032 的测量报告、完整组合回归、真实供应商和生产资格仍需独立验收。实施细节见[033 设计](../../specs/033-text-dynamic-routing/design.md)。

这些规格的决策点以各自实施冻结记录为准；合同冻结与局部实现均不等于对应阶段已完成验收。

## 030-A 模型别名外围实现（2026-11-10）

030-A 的外围实现已在独立 `catalog`、`server` 和 Vue 控制台接入，但正式 SQL 迁移仍由集成人追加。`catalog.AuthorizedModel` 在同一授权条件内按公开名或活跃别名解析，解析结果始终是逻辑模型 ID；server 另保留 `RequestedName`，让 provider 响应回显客户提交的别名。`/v1/models`、客户模型页和公开目录只投影活跃别名，平台 admin API 可查看含 retired 的完整别名行并执行 active→retired。

别名表不存在时，旧目录和旧请求路径保持可用，管理写入明确返回未安装能力；这使外围代码可以先合入而不把未安装的本地数据库或 fixture 当作验收。请求出生时的 `request_records.requested_model_name` 以及正式迁移、触发器、角色列权限仍按 [030-A 外围合同](../../specs/030-model-aliases-group-multipliers/a-alias-periphery-contract.md)交给集成人；本片没有修改 billing、统一计量、分组倍率或公共钱包。
