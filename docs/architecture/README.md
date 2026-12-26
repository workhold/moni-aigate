# moni-aigate 统一系统架构

本文件是当前系统的架构入口，面向开发、平台运营、财务和部署人员。正文描述已经实现的行为；规划在能力表中明确标记。详细约束以关联 SDD 合同和代码为准，实际验收范围以验证记录为准。历史设计中的“未来支持”条目不能覆盖此处的当前状态。

moni-aigate 是对外提供 API 的商业运营平台。它借鉴 New API/One API 的模型接入、渠道经营和客户控制台；核心账务和客户边界由 aigate 统一定义，同时允许在许可证和来源记录完整的前提下纳入上游组件。部署由仓库自带的 Compose/脚本完成，1Panel 等面板只是可选的运行环境，不构成产品定位或验收前提。当前以业务与资金正确性优先，先完善能力，再推进性能专项；竞品全功能、生产发布或性能对标均需独立验收。

建议先看系统上下文、请求时序和部署图，再按模块表进入源码。设计入口：[HLD](../design/HLD.md)、[LLD](../design/LLD.md)、[四阶段路线](../design/phase-roadmap.md)、[上游接入路线](../design/upstream-integration-plan.md)、[能力路线图](../design/new-api-roadmap.md)、[038 能力内收总合同与台账](../../specs/038-new-api-capability-migration/spec.md)、[PR-3 Chat profile](../../specs/038-new-api-capability-migration/openai-chat-profile.md)、[商业 MVP 合同](../../specs/001-commercial-mvp/spec.md)、[035 接入合同](../../specs/035-external-upstream-integration/spec.md)。当前验收入口：[MVP 状态](../verification/mvp-status.md)、[逐项验收边界](../verification/acceptance-execution.md)与[001–028整体盘点](../verification/overall-delivery-inventory.md)。

**当前研发原则**：[ADR-005](../decisions/ADR-005-pre-mvp-single-path.md)采用单一现行模型，MVP 前优先架构完整与业务能力，不新增旧版本兼容、双写或自动回退。下面的隔离历史证明候选保留其事实与验证边界，暂不扩展，也不作为经营功能的前置依赖；它们没有接入默认服务。现行资金与租户正确性继续保持。

**默认运行时路径审计（2026-11-10）**：构建入口统一为 `./cmd/moni-aigate`；Compose 按 `migrate → provision → app/worker` 启动，默认应用命令为 `serve`。当前默认迁移与服务校验分别使用 current-only 的 `migrations.ApplyCurrent` 和 `migrations.VerifyCurrent`；`ApplyThrough`、`VerifyThrough`、original22 快照和 descriptor CLI 只在测试、维护/Runtime 组合或离线专用数据库路径中显式出现，没有默认服务调用方。详见[当前 MVP 验收与路径审计](../verification/current-mvp.md)和[整体盘点](../verification/overall-delivery-inventory.md)。

当前 HTTP/WS 等价内测还提供只读 sidecar [`scripts/browser-qa/current-mvp-smoke.sh`](../../scripts/browser-qa/current-mvp-smoke.sh)，只消费已有部署的 API Key、模型和 Realtime URL，不调用 provisioning、不连接数据库；它与 55439 专库的 HTTP/WS smoke 一起证明 disposable/mock 内测边界，仍不等同真实浏览器或供应商验收。

当前服务迁移和启动入口使用 `migrations.ApplyCurrent`/`VerifyCurrent`。安装器在空库执行 `migrations/current_mvp.sql` 和 `migrations/current_*.sql` 当前追加迁移，在已有合法当前 baseline 上只追加缺失的 current-only 文件，并在业务 DDL 前拒绝历史 `schema_migrations`、未知记录、错误 checksum 或其他用户关系。旧库不升级、不转换，`ApplyThrough` 只供隔离历史 fixture 使用。`serve`/`worker` 的只读 `VerifyCurrent` 接受完整当前计划，不把首次 baseline 当作永久版本上限。

2026-11-10 当前空库基线已重建为从已验证当前 schema 导出的单文件快照。`current_mvp.sql` 不再执行 001–023 的历史迁移片段，保留当前服务需要的关系、函数、触发器、默认控制行、约束、索引和当前 ACL，并在安装前继续执行 PostgreSQL 版本、schema owner 与空库门禁。001–023 原文件和历史 fixture 仍只属于隔离研究路径，当前服务不会调用它们。

2026-11-10 P1-6 追加路径收口：`current_001_append_path.sql` 是首个 current-only 追加迁移，只建立迁移扩展标记，不写入钱包、billing、settlement 或供应商业务事实。历史计划会排除全部 `current_*.sql`，而当前 installer 会在已记录且 checksum 正确的 `current_mvp.sql` 之后执行缺失追加文件；恢复、serve 和 worker 通过完整当前计划校验。旧金融事实和旧库转换仍被拒绝。

2026-11-13 phase0 分支迁移 030-A/030-B 当前能力：`current_002_phase1_aliases.sql` 建立 `model_aliases`、`requested_model_name`、共享名字空间锁与触发器，billing 在请求出生时保存原始模型名；`internal/catalog` 和 `internal/server` 提供别名 CRUD、授权解析、目录投影和响应名回显。分组倍率编译使用精确有理数与 `big.Int` 向上取整，批量生成现有价格组的不可变绝对价格版本。两片均保留现有价格、预占、计量和结算路径。55439 专库的迁移、operation、授权、生命周期、编译、预览、回放和 guard 专项已通过，浏览器和完整 029 清单仍按独立验收记录。

2026-11-13 phase0 确定性文本 mock：`internal/testsupport/mockupstream` 与 `scripts/mock-upstream` 共同提供六种文本协议、多候选、usage、SSE、故障注入和上游接收记录；Compose `business-qa` 已切换到该 Go mock，旧 Python 单协议 sidecar 已删除。该 mock 只用于开发环境和路由/计量/账务工作流验收，不能替代真实供应商资格认证。

2026-11-15 029 终验执行入口：`scripts/phase1-acceptance.py` 与固定矩阵登记全部 41 个唯一验收 ID，复用 current-only PostgreSQL/Compose、全包 race、前端、real-main、支付沙箱与 031 部署 mock，并要求同一提交的隔离桌面及 390px 浏览器证据。JSON 测试事件用于拒绝缺失、FAIL 或必需 SKIP；采购 attempt 原始规则差异测试由执行器显式注入已核验的 `PROCUREMENT_ATTEMPT_RULES_DATABASE_URL=TEST_DATABASE_URL`，不得因缺变量跳过。任何全局套件失败均阻止通过结论，修复后整单重跑。全部原始日志在套件完成前暂存仓库外，结束后才发布到最终证据目录并映射日志路径与日志正文中的暂存路径，避免运行中新增文件使只读架构清单失效。实际 main 告警生命周期测试的观察会话断言限定到当前临时数据库，不会把同一 PostgreSQL 实例内隔离预览的合法会话误判为默认关闭路径创建的连接。该入口只增加验证与证据边界，不新增生产模块、资金写路径、迁移或第二事实源；2026-11-16 已在提交 `2634329bb3befd52749a2c8afb08b3260b6180d1` 上达到 41/41、零必需 SKIP，第一阶段本地 MVP 正式验收完成并具备内测条件；仍不是供应商或生产认证，详见[终验执行手册](../verification/phase1-acceptance-runner.md)。

当前 admin 与租户 `/api/prices` 列表通过分页层与 `pricing_time()` 输出固定六位微秒；游标继续以 `timestamptz` 比较，HTTP 时间格式化在游标生成后进行。毫秒精度的有效时间输入会规范化为当前读取合同，不放宽前端严格校验，也不改变 CNY canonical normalization、计费向量或资金写路径。请求详情与列表在 `confirmed_final` 时为每条数量行补充同一状态，数组形状、顺序、quantity 与原始 canonical 不变；缺失/冲突用量仍不伪造数量。三项边界分别由 `TestPricingHTTPBusinessAndCurrentDomainIsolation`、`TestAdminAndTenantPricesPreserveCursorPagination` 和 `TestCustomerRequestDetailExposesTaskReferenceFacts` 在专用 PostgreSQL 上验证。

券批次、撤销、兑换、回执与资金汇总使用统一 `voucherTime` 只读格式输出六位微秒，游标仍使用原始 `time.Time` 比较，数量、审批状态和业务时间不变；该边界由 `TestVoucherTimeRoundTripUsesSixMicroseconds` 与真实 PostgreSQL 券工作流回归共同验证。

隔离浏览器/部署预览由 `scripts/phase1-browser-preview.sh` 要求干净工作树，并从 HEAD 的私有 `git archive` 快照执行迁移、provision、bootstrap 和镜像构建；它在 55439 专库创建随机 `phase1qa_*` schema，经 current-only 迁移和显式 `operations.ProvisionFor(schema)` 授权后启动 app/worker，退出只清理自己的容器、网络、schema 与私有归档，不使用或授权 public 业务事实。终验主动停止并恢复同一组容器时启动器保持存活，只有明确 NotFound 或操作者退出才清理，Docker daemon/context 临时故障保留资源。Dockerfile/Compose 新增可选 `GOPROXY` 构建参数，默认代理和运行拓扑不变，本地验收可显式选择公共镜像且仍受 `go.sum` 校验；预览可用 `PHASE1_BUILD_HTTPS_PROXY`、Compose 构建可用独立的 `MONI_BUILD_HTTPS_PROXY` 仅向构建阶段注入可选代理，默认空且不改变运行配置或宿主机测试网络；可选 npm/Alpine registry 只改变构建下载源，锁文件版本与 integrity 校验不变；预览与 Compose 镜像构建标签记录 source commit、source tree 和干净归档构建状态，最终浏览器与终验均核对 app/worker/UI mock 的实际镜像 ID，部署重启后再次核对 app/worker，mock 只使用已核验的不可变 ID。预览凭据只写入仓库外的私有缓存，不进入源码或日志。`scripts/phase1_browser_qa.py` 使用独立 Chrome/CDP 执行真实页面与业务操作，保存清除秘密后的桌面/390px 截图、DOM 断言和 CSV 哈希；重复步骤使用递增编号，不覆盖早期证据。预检统一标记 PREVIEW；最终模式在全部操作与清理成功前只写 PARTIAL/未完成证据，完成后才原子发布 PASS，缺任一步骤、镜像不一致或视口缺失都不能计入 029。

2026-11-14 phase0 外部上游合同落地：`current_003_external_channels.sql` 为不可变 `channel_versions` 增加 `channel_kind`（`direct`/`new_api`/`sub2api`）与 `integration_mode`（`external_relay`/`embedded_adapter`/`migrated_capability`）。外部 New API/Sub2API channel 通过同一 OpenAI-compatible `provider.Client` relay 路径接入，模型绑定负责下游模型名映射，usage、错误分类、成本未知、`provider.SafeToRetry` 与最多两次 attempt 全部复用现有商业链；下游账号池不会新建客户 reservation、wallet 或 settlement。`catalog.CandidateSnapshot` 只提供 channel 候选，`POST /api/platform/models/:id/route-revisions/:revision/activate` 以 expected revision CAS 激活已发布版本并审计，支持外部 relay 与内置 adapter 间回退，在途请求继续使用冻结 revision。平台 probe 分别报告 channel kind、integration mode、协议成功、usage、成本 basis、错误类别和消费分类，不把下游 HTTP 200 当作可售认证。当前证据包括 55439 专库上的 deterministic relay、Compose mock，以及真实本地 New API/Sub2API 三服务三库拓扑的 JSON/SSE、唯一结算、receipt 和 revision 回退验收；真实凭据、真实 usage/成本和逐 profile 供应商认证仍未验收，详见[0 阶段外部上游验证记录](../verification/phase0-external-upstream.md)。

2026-11-14 当前安装器连接卫生：`ApplyCurrent` 在 DDL 提交后恢复连接启动时的 `search_path`，避免冻结基线中的会话级 pg_dump 路径随连接池泄漏到后续业务或 fixture 会话。历史 `Apply`/`ApplyThrough` fixture 继续隔离；current-MVP 的 operations、periodic-budget billing/verifier fixture 使用 `ApplyCurrent`/`VerifyCurrent`，不增加缺表或旧计量兼容分支。

2026-11-10 provider 契约收口：Responses 可售 profile 的 `reasoning_output` 只允许空值或 `none`，未冻结 reasoning 输出模型在 profile/catalog 入口拒绝；未知 reasoning 事件不会被降级为普通文本或零 usage。provider 的 connect/header/first-event/idle/progress 阶段限制由 `PROVIDER_*_TIMEOUT` 部署配置注入，并在启动和 client 边界执行安全上下限校验；该配置不改变统一计量或未知消费不重放边界。

2026-11-10 媒体 provider 安全边界收口：`MEDIA_PROVIDER_PROFILE` 默认是 `inner-test`，`MEDIA_DETERMINISTIC_MOCK=true` 只在 `development` 或显式 `business-qa` 配置下启用 deterministic mock；app 和 worker 使用同一组配置，生产默认不会自动启动 mock。inner-test 没有真实 adapter 时，图片、TTS、`video_generation` 和单 turn Realtime 在预占前返回 `provider_unavailable`，不产生 reservation、attempt、observation、settlement、钱包或供应商成本事实。mock 成功只写标记为 mock 的工作流事实，usage/supplier cost 保持 missing/unknown，客户收费为零；failed、timeout、sent/unknown 均不重试。该边界已由 55439 专库的受限 HTTP/WS 与配置测试覆盖，不代表真实供应商认证。

2026-11-10 baiyang 供应商资格探测：通过 CC Switch 保存的 baiyang 配置发现 137 个模型，使用低成本 `gpt-4o-mini` 经 `scripts/provider-qualification` 完成一次 HTTPS OpenAI-compatible Chat 请求，确认 `stop` 终态和 final usage。qualification 只输出脱敏协议摘要和响应摘要，不写平台模型、路由、价格、钱包、预占或结算事实，完整供应商和生产资格仍按逐 profile 合同验收。

2026-11-10 当前 MVP 集成复核：统一 current-only migration、provider 契约、028-U 十类 guard、wallet/billing/settlement、六种文本、图片、TTS、异步 `video_generation`、单 turn Realtime、备份恢复、Compose 单机部署和 mock provider 安全边界已在 `codex/initial-mvp` 汇合。55439 专库定向 race、前端342项、Go build/vet、空库安装/拒迁/权限、恢复锁/钱包/账本/关键业务事实和 `DEPLOY_QA_BUSINESS=true scripts/deployment-qa.sh` 均通过；Compose 实际覆盖迁移、provision/bootstrap、文本/图片/TTS/task/Realtime 以及 app/worker/PostgreSQL 重启。真实供应商、浏览器、1Panel、正式支付、HA 和性能属于后续 Release Qualification。

当前 HTTP/WS 等价内测只读 sidecar 为 `scripts/browser-qa/current-mvp-smoke.sh`：它消费已有部署的当前 API Key、模型和 Realtime URL，强制本机 `TEST_DATABASE_URL` 为 55439 的 `moni_test`，并复用现行 `deployment-business-qa.sh` 的文本 HTTP 与 Realtime WebSocket 断言。它不属于默认运行时、不执行 provisioning、不连接数据库，也不复用 Go `browser-qa` 的 identity/model lifecycle fixture；该入口仍只证明当前 disposable/mock 内测边界。

只服务历史维护扫描的 billing raw reader、显式 `ProspectiveStore`、`internal/maintenancescan` 与 maintenance QA 使用 `historical` build tag。默认 `cmd/moni-aigate` 构建图、当前 billing 包和默认全包编译不包含这些 reader，历史专项通过显式 tag 保留。它们不进入当前 migrate、provision、serve、worker、wallet、billing、provider 或媒体运行路径。

**2026-11-09 当前状态校正**：下方 2026-11-08 的媒体开发记录按当时提交顺序保留，但其中“尚未接入”的描述已被后续纵向接线覆盖。当前 `POST /v1/images/generations`、TTS、`/v1/tasks`、独立 worker 和 `/v1/realtime` 已进入当前 server/worker 入口；图片/TTS、video task 和 Realtime 使用当前媒体 Reserve/Attempt/Observe/Settle，异步制品正文与 Realtime provider identity 已持久化。已通过的范围是 55439 专库与 mock provider 的定向 race，以及本机临时 Compose 的迁移/provision/bootstrap/live/ready/重启验收。真实供应商、对象存储、浏览器业务调用、1Panel 和完整 028-U guard/商业出口仍未完成。

Realtime turn 的当前数据库绑定还通过来源类型闭合检查。文本 turn 必须使用文本 request/reservation/attempt 三表，media-backed turn 必须使用 media 三表，不能因为 request ID 相同而交叉组合。该边界已有 55439 反例测试，仍不等同完整 U guard matrix。

当前 U guard 专项已补齐十类 55439 PostgreSQL 证据：全局 schema/capability/route/retail/supplier 事实按合同标记跨租户 N/A，并验证共享原件、完整性、绑定、canonical/digest、不可变性、并发和回滚；request/attempt/observation/finalization/procurement 事实验证跨租户、跨 request/attempt、错误绑定和权限边界。closure 还覆盖 deferred 聚合回滚、source identity 并发冲突和实际 LOGIN 计量表/函数 ACL。历史金融拒迁与当前迁移权限仍由独立矩阵验证。

2026-11-10 权限定义收口：024 与 `current_mvp.sql` 在所有 `meter_%` 函数创建完成后统一设置 `SECURITY INVOKER`、固定到当前 schema 加 `pg_catalog, pg_temp` 的搜索路径并撤销 PUBLIC 执行权。`internal/operations` 的角色核验逐函数确认 APP 可执行、projector/PUBLIC 不可执行，且不接受 SECURITY DEFINER 或未固定搜索路径。55439 实际 LOGIN、迁移 guard 与回归专项通过。该片只收紧函数定义与检查，不扩大计量表写权限，也不关闭完整九组 guard 和旧金融拒迁矩阵。

2026-11-10 wallet 身份收口：当前 `ApplyCurrent` 基线在 024 片段创建 `payment_funding_journal_valid`，替换 `funding_journal_valid` 的当前调用并删除旧函数；021–023 原文件仍保留 `payment_legacy_funding_journal_valid` 供隔离历史 fixture 使用。角色静态基线、实际 LOGIN 的 APP/PROJECTOR/PAYMENT_WORKER 权限检查和 current MVP 安装均已同步通过。该片只收口当前函数身份，不改变 manual credit、voucher、sandbox capture 或 wallet opening 的资金事实。

2026-11-10 Compose owner 修复：`deploy/init-roles.sh` 在空库初始化时先将 `public` schema owner 设置为 `moni_owner`，与 024/current MVP 的迁移身份门禁一致。它只影响新 PostgreSQL 卷的初始化，不放宽迁移 owner/ACL 检查；已有卷仍按迁移拒绝和角色配置合同处理。

2026-11-10 实际主进程 fixture 对齐：真实 alert-main 与 shutdown/restart PostgreSQL 测试在创建临时数据库后显式复现同一 `public` owner 初始化边界，继续验证 SIGTERM、SIGKILL 回滚、SSE drain、恢复和不重放。该测试修正不改变服务模块图或迁移拒绝语义。

2026-11-10 拒绝矩阵扩展：新增 55439 PostgreSQL race 专项覆盖金额与结算、schema/capability、跨请求终态、重复观察、并发唯一性、失败回滚、标量投影撤除和函数权限，并扩展 024 拒迁负控到 41 类旧金融或采购事实。拒绝后 schema 与原事实保持不变。变更023表 owner/ACL 形状的主动拒迁和完整九组 checker 正反闭包仍未完成。

异步 task 的公开准备链现在可以从 owner-scoped request detail 读取原 profile、reservation、attempt 身份，资金页读取原 funding lot/source 身份，再按 task 合同提交。服务端仍校验这些引用属于同一租户和原 request，不把缺失引用转换成新的商业事实。

当前 task 集成证据也经公开 HTTP 入口取得这些引用，再进入 `/v1/tasks` 和 worker 状态机。测试 fixture 不再用 owner SQL 直接拼接 task 请求，避免把内部数据库读取误当成用户可用能力。

2026-11-08 028-U续片：人工核对收费提交已切为绑定原请求 schema 的完整 `retail_quantities` 向量，proposal 保存 canonical/digest，批准继续沿 approved_reconciliation 观察和原结算链且 supplier 保持 missing；HTTP/UI删除 `input_tokens/output_tokens` 输入，并新增旧标量、未知字段、重复键负控。此前受限APP六协议默认价/组价组合、退款来源一致性和过期未知用量恢复不重生成已在55439专库通过，验证包含唯一结算、原组价快照、退款边、钱包来源核对和单次上游POST。该证据仍是本地fixture的局部验收；完整guard、超界、浏览器、正式供应商和部署/HA/性能仍未完成。

2026-11-08 008/028-U续片：024 的 route complete guard 现在要求每个 binding 的 supplier cap 为零条或完整两条文本 token 维度，单 cap 和跨 binding 半套在提交时回滚；Reserve/finish 的 funding-lot 写集先做纯余额投影，再按原 allocation 顺序一次批量发送。迁移 route-cap 矩阵和 billing 回滚/生命周期专项在55439通过；008剩余全链路故障、028-U完整guard/商业出口、浏览器、正式供应商和部署仍未验收。

2026-11-08 008/028-U商业续片：超预占 profile block 与 audit 已与结算尾写组成同一 PostgreSQL batch，周期预算超界失败、回滚和重试唯一性通过55439；受限 APP 六协议补齐过期 unknown 恢复不重生成、重复恢复和幂等一次收费矩阵。它们仍是本地 fixture/受限角色证据，008完整验收、028-U完整guard、真实供应商、浏览器和部署/HA/性能仍未完成。

2026-11-08 008/028-U结构续片：现行周期预算 024 fixture 的额外渠道改由完整 route publication 和 catalog cost operation 建立，`internal/periodicbudget` 整包 race 在 55439 通过；冻结历史/prefix fixture 保持原身份。024 成本来源 guard 还拒绝已有 correction 被 late finalization 覆盖。上述只补当前结构和失败边界，008完整验收、028-U完整guard、真实供应商、浏览器和部署/HA/性能仍未完成。

2026-11-08 008/028-U验证续片：`scripts/financial-write-batch-qa` 已用不同 SHA-256 的 before/after binary 串行跑完三对固定样本，六次均通过 100 请求、100 结算、账本平衡和资源归零。024 新增请求报价身份 guard，冻结 request HMAC、streaming 与 route revision 等字段；人工核对 HTTP 的 `settle` 动作也已明确映射到账务层 `propose`。固定 binary 证据、当前 guard 和 HTTP 修复均已记录，008 独立评审/最终预览与 028-U 完整存储、商业出口、浏览器、正式供应商和部署仍未收口。

2026-11-08 028-S/A/R 纯域候选第一片：`internal/media`、`internal/tasks`、`internal/realtime` 已分别冻结并通过纯 Go race/vet；它们只验证输入、状态、幂等和资源边界，不含数据库、HTTP/WS、provider、账务、wallet 或报表接线。对应复选框继续未勾，生产能力仍以后续纵向验收为准。

2026-11-08 图片 HTTP MVP：`POST /v1/images/generations` 与受原 API Key 保护的结果读取入口已接入 `internal/media` 和 `provider.MockMediaAdapter`。严格输入、同 Key 幂等、同键异体冲突、结果所有权和已发送未知消费不重发已在 server 专项测试覆盖。请求记录与结果只存在内存，尚未接入 request/attempt、统一计量、billing/wallet/settlement、持久化、真实供应商或生产发布，028-S 仍未完成。

2026-11-08 028-S/A/R 开发续片：S/A/R 已补可复用的 provider adapter、service、持久化接口、任务 lease、实时 ticket/session/turn/event 和单次收费引用边界；024 新增当前媒体任务/实时关系及状态/绑定 guard，ProvisionFor 收紧 APP 与 projector/payment worker 权限。当前仍缺 HTTP/WS、真实 PostgreSQL writer、mock provider 运行器和现有 billing/wallet/settlement 的纵向接线，不能标记媒体扩展完成。

2026-11-08 异步任务入口续片：新增 API Key 保护的 `video_generation` 任务 HTTP 入口，创建、状态、提交、取消和结果授权均进入当前任务 Store/状态机，提交使用当前 mock adapter 并保留未知提交不可重发边界。该入口尚未接 worker 重启恢复、对象正文持久化或统一 billing/wallet/settlement，因此不标记异步能力完成。

2026-11-08 异步 worker 续片：`media_tasks` 的持久 lease 支持 claim、续租和释放，`internal/tasks.Worker` 沿当前任务状态机执行一次 submit/observe/cancel/expire。该实现仍需接入实际 worker 运行入口、统一账务收尾和重启端到端验收。

2026-11-08 worker 部署续片：`cmd/moni-aigate worker` 和 Compose 独立 worker 服务已接入当前 task lease。worker 使用当前 mock task adapter，独立进程权限不扩大到计量、wallet 或 payment worker；Compose 静态配置通过，真实容器运行和重启验收仍未完成。

2026-11-08 媒体商业入口续片：024 追加 `media_model_profiles`、media request/attempt/observation/reservation/settlement 与 funding-lot edge。图片/TTS HTTP 在有数据库的 Server 上复用 `internal/billing/media.go` 的当前 wallet journal，Realtime 单 turn 在有数据库时也使用 `realtime_turn` media profile，纯协议 fixture 仍保留 pending 边界。异步 video task 尚未接统一账务，媒体正文持久化、数据库 realtime writer、真实供应商和容器运行验收仍未完成。

<!-- architecture:context -->
## 当前上游接入边界（2026-11-12）

New API 与 Sub2API 现在按[上游接入路线](../design/upstream-integration-plan.md)登记为可统一部署的外部 channel。aigate 是唯一公网入口，负责客户身份、模型目录、公开售价、最终路由、钱包预占、客户结算和审计；下游网关保留自己的供应商账号池和协议适配，只做固定池内账号选择。按 041 目标，inner generation retry 默认关闭，现有 outer receipt 计数不能证明内部每次生成安全；未来开放须另冻逐 child 无消费、usage/成本、次数和累计成本合同。三个服务可以放在同一 Compose 编排（或等效部署脚本）中，1Panel 等面板可选导入同一编排，但数据库、管理端口和客户账单事实保持独立。动态路由在 `internal/routing` 选择 channel，下游账号选择不改变 aigate 的 route revision 或结算身份。外部模型列表、单次 HTTP 200 和连通性 probe 不能替代逐 profile 资格认证。

0 阶段验收合同见[035](../../specs/035-external-upstream-integration/spec.md)，七项本地验收已逐项勾选并附证据路径。当前 New API/Sub2API 仍以外部 relay 运行，未 vendor 修改版源码；`third_party/` 保存固定提交的 LICENSE/NOTICE 与 SOURCE 记录，`upstream-provenance-check` 在 `make check` 和 `make verify-mvp` 中校验来源、许可证、修改记录和固定镜像，详见[来源验收](../verification/phase0-upstream-provenance.md)。真实生产部署、供应商认证和完整发布 SBOM 仍需独立验收。

2026-11-17 新增[038 能力内收总合同与能力台账](../../specs/038-new-api-capability-migration/spec.md)作为后续迁移的规划与证据索引：实现位置、mock/外部流程验证、真实供应商资格和生产资格分别记录；切换与回退继续使用不可变 channel/version 和 route revision，完整动态决策仍归 033。PR-1 只增加设计和台账，没有新增运行模块、API、数据表、迁移、依赖、部署拓扑或供应商资格，也没有改变现有五图、权限边界和商业链。

038-PR2 的[发布资格与证据门禁](../../specs/038-new-api-capability-migration/release-evidence-gate.md)随后落地 `current_011_release_qualification.sql`：insert-only evidence/credential coverage/withdrawal 表绑定精确 channel/version/model/profile/upstream/variant；route policy 缺省 `test_only`，commercial binding 冻结证据 ID。现有 Publish 与 HTTP 缺省路径不变，显式 direct commercial 发布和历史重激活共用资格、撤回、成本、open issue 与全 live credential 覆盖校验，deferred INSERT/UPDATE guard 防止直接 SQL 绕过。admin API 提供严格登记/撤回和分页读取，channels/catalog 的 `ReleaseQualification` 对话框只读展示安全元数据；外部 channel 保持 test-only，证据登记不授予真实供应商或生产资格。`third_party/provenance.json` 与可测试 checker 校验固定组件、SOURCE/许可证一致性、组件目录及 vendored 文件闭集；third_party 和依赖来源记录进入架构清单，CI/current-MVP/029 静态门实际执行 checker。

038-PR3 按[deterministic Chat profile 合同](../../specs/038-new-api-capability-migration/openai-chat-profile.md)复用现有 provider 和统一商业链，增加 Chat 双工具 JSON/SSE fixture、按 index 的 Web 工具增量重组与真实 finish reason 展示；浏览器接收完成不再被文案等同为已结算。[`catalog.ListRouteRevisions`](../../internal/catalog/route_revisions.go) 与 admin-only `GET /api/platform/models/:id/route-revisions` 只读投影安全历史元数据，[路由历史对话框](../../web/src/components/RouteRevisions.vue) 通过既有 activation CAS 明确切换/回退；active revision 可下降，冲突/未知结果只读核查，不自动重发 POST；回退后再次发布在模型锁内按历史 MAX+1 分配新号，不复用不可变 route/binding。没有新增 SQL、钱包、计量、路由执行或供应商资格事实，所有 fixture 仍 test-only；专项和整单边界见[PR-3 验证记录](../verification/openai-chat-profile.md)。后续[周期预算目标选择修复](../../specs/038-new-api-capability-migration/periodic-target-selection.md)只扩展控制台入口：平台裸路径展示客户/采购账户选择器，使用既有只读列表和权限，明确选择后进入原深链；没有新增预算、支付、后端 API 或资金事实。[039 验收证据复用](../../specs/039-acceptance-evidence-reuse/spec.md)只优化测试编排：current-MVP 在同次 029 中核验并复用外层 race 的精确 Go PASS 事件，manifest 绑定干净 HEAD、专用数据库和日志摘要，100 个必需测试不重复执行；standalone 仍执行原测试，业务与验收覆盖不变。[040 多独立 PostgreSQL 验收并行化](../../specs/040-acceptance-parallelism/spec.md)总体仍处于分阶段实施：复用 CI 14 个逻辑分片和每片独立 cluster/netns，本机最多两个 worker，v2 保留原始证据索引；尚未改变默认 runner，也不影响产品数据库、独立 identity/mail、支付、Compose 或浏览器串行边界。PR-A 已落地共享 [`acceptance-shard-plan`](../../scripts/acceptance-shard-plan/main.go) CLI 和 legacy artifact 兼容层，CI 通过同一 CLI 获取分片，精确 argv/digest、干净 detached worktree 和 14/14 等价测试已验证；PR-A 本身不启动多库 runner。PR-B 的 [`check-acceptance-evidence-v2`](../../scripts/check-acceptance-evidence-v2.py) 已提供 v2 索引合并器：重新发现当前 HEAD 的完整计划和 other 测试，验证 14 个逻辑 shard、17 个 part、原始日志 run_id/时间/终态框架、精确 argv、数据库身份、compile 终态、清理和 211 项版本化 SKIP baseline；029 显式 v2 路径合并 77 个唯一测试到 82 个绑定，current-MVP 仅在显式 v2 opt-in 时复用 100 项，v1/standalone 不变。验证边界见[PR-B 记录](../verification/acceptance-evidence-v2.md)，CI other 通过 `phase1-acceptance.test.sh` 执行 v1/v2/矩阵测试。PR-C 的 [`acceptance-parallel-runner`](../../scripts/acceptance-parallel-runner.py) 已实现 workers=1 的一次性 PostgreSQL+Go 容器、独立 cluster/volume/netns、detached worktree、私有凭据、固定镜像 digest、完整 run_id/cidfile/label 所有权和实际 SandboxKey 清理检查；真实 `attempt-0` canary 验证了 PR-A argv、PR-B 原始日志、零新增宿主监听和完整清理，但单片不生成 v2 manifest，PR-D 的 workers=2 候选已接入双活动 cluster 互见证明、独立 bare Git common、同 attempt 构建材料复用、严格调度/资源/清理验证和 029 显式集成。此前多轮完整运行出现不同业务断言失败；严格候选 `d9b55f0025bcfe806e5e420128858975cfaa3be6` 已连续两轮完整 029 达到 41/41、0 FAIL、0 必需 SKIP、100/100 current-MVP 复用，整单 2668.525/2636.994 秒，均低于 2727.018 秒 serial 基线，默认继续 serial v1。workers=1 完整控制同样在 other 失败；直接采样已证明 VM realtime 多次回拨约 1 秒，统一解释重试、审批、报价和告警边界，详见[PR-C 记录](../verification/acceptance-container-runner.md)、[PR-D 候选及未通过验收记录](../verification/acceptance-workers-2.md)与[VM 时钟根因分析](../verification/acceptance-workers-2-clock-analysis.md)。经授权已禁用重复 NTP 源，初始 545 个数据库样本 0 回拨且清理完成；新隔离验收 VM 另有 558 个样本 0 回拨，严格候选随后完成连续两轮完整 029。为消除重复源码发现，runner 内部合并可复用预检时的内存 `source_override=(plan,other_tests)` 并显式绑定本次 run ID；phase1 不再单独执行矩阵合并，current-MVP 启动时通过 [`verify_current_mvp_attested.py`](../../scripts/verify_current_mvp_attested.py) 对 100 个 current-MVP 与 77 个矩阵唯一测试执行一次完整严格 v2 校验和一次 fresh source，成功后才允许同一 shell 内各组按实际 spec 数复用。phase1 从绑定 run_id/commit/完整计数的原子批处理输出展开矩阵，并向 `go-race` suite 追加真实批处理 command/log，空命令列表不得显示 PASS；可变 report/proof 不能替代原始日志、freshness、干净源码或指定 spec 校验，CLI 输入/输出符号链接在解引用前拒绝，也没有跨 attempt 的可信 discovery 缓存。standalone v2、外部无 report 的 workers=1 manifest 与 serial v1 不变。去重前完整 029 为 41/41 PASS 但 3554.532 秒；严格候选连续两轮整单已降为 2668.525/2636.994 秒，逐片、合并、串行尾部与资源曲线详见[去重优化与整单墙钟](../verification/acceptance-workers-2-performance.md)。这些能力只改变测试编排，不改变产品数据库、独立 identity/mail、支付、Compose 或浏览器串行边界。架构清单只排除本地会话 `.claude/settings.local.json`，项目级 `.claude/settings.json` 与既有源码/设计覆盖不变。

PR-2 侧栏收口按[导航子规格](../../specs/038-new-api-capability-migration/navigation-refinement.md)只重组现有管理入口：`web/src/navigation.ts` 固定四组路径闭集，App.vue 继续使用原角色过滤和路由守卫，空组消失，当前组展开并定位当前项。品牌/底部状态固定，导航区独立滚动；移动抽屉有焦点圈定/返回、Escape、关闭按钮、inert 和背景滚动恢复，并在 200ms 打开动画完成后再次定位当前项。会话偏好不是权限事实，周期预算仅获得现有页面的真实导航入口。该变化不新增业务路由、API、迁移或供应商能力。

029 运行时还修正了任务 HTTP/worker 同身份提交竞争：`tasks.Service.Submit` 对已非 prepared 的任务使用原持久化幂等身份返回同一任务，不新增 adapter 调用、attempt 或生成请求；真实 PostgreSQL 竞争测试验证唯一 submission_accepted/attempt。HTTP `POST /v1/tasks/:id/submit` 走 `SubmitAs`，只有任务所属主体可以触发供应商提交；其他 API Key 得到不存在，后台 worker 仍使用无客户会话的 `Submit`。`GET /v1/tasks/:id` 同样只对任务所属主体返回状态，同租户的其他 Key 不能读取。不存在的任务和无权访问的任务返回同一条不存在响应；已请求取消的任务也不会把状态交给其他 Key。支付主进程的初始化失败仅附加 `payments.SafeErrorCode` 封闭分类，原始错误、DSN、凭据和供应商正文不进入日志；context、SQLSTATE 与网络错误也只映射为固定诊断类别。详细合同见[038 运行时修正](../../specs/038-new-api-capability-migration/release-evidence-gate.md#10-029-发现的运行时修正)。

2026-11-20 第三阶段文本动态路由已进入当前代码路径：[`current_015_phase3_dynamic_routing.sql`](../../migrations/current_015_phase3_dynamic_routing.sql) 追加物理模型、不可变策略扩展、route session、可重建统计窗口和每次选择一行的不可变决策；旧 attempt 五字段数组回填后删除。[`internal/routing`](../../internal/routing) 使用同一 Plan/Engine 完成硬过滤、sticky/priority/order/成本/延迟/吞吐排序和可记录抽签；[`internal/catalog`](../../internal/catalog) 保持完整版本 CAS，[`internal/billing`](../../internal/billing) 保持原预占、采购报价和唯一结算事务。仅 `POST /v1/chat/completions` 接受严格 `route` 偏好，其他文本协议只使用已发布默认值，媒体/任务/Realtime 不参与。[`route-replay`](../../cmd/moni-aigate/route_replay.go) 以只读事务回放固化快照。032 的熔断/cache 字段与 033 策略已合并到同一不可变发布，cache hit 不创建动态路由决策；032 的性能基线、完整 029、真实供应商或生产验收不因本段而完成，具体证据与失败边界见[033 验证记录](../verification/phase3-dynamic-routing.md)。

2026-11-25 路线表不再把 0 阶段标成当前施工项。第四阶段和上游接入步骤改为按 041 选择性内收；单项能力可以下线，New API/Sub2API 整体退役不是完成条件。同一天的 `dynamic-v2` 用已付 CNY 收据的实付分摊下界比较供应商 CNY 上限。赠送记 0，未知来源或 USD 整笔失败关闭。已证明无消费的尝试不把报价上限带入下一次。`quality_score` 不能抬高质量档。USD 交叉估值、场景质量证据和账单确认贡献毛利仍未实施，external commercial 继续拒绝。

2026-11-23 [041 盈利商品与混合执行平台 R0](../../specs/041-profit-hybrid-platform/spec.md)为**设计候选，未实施**：后续目标从 New API 全量内收改为核心自研、长尾复用、选择性内收和永久混合。aigate 计划独占商品、质量、现金经济、最终路由与商业事实，direct/New API/Sub2API 为最多一层 relay 的叶子执行器；一个 aigate SPA 计划统一供应与执行、商品与路由、请求与利润管理，下游原生后台仅私网 break-glass。当前 COIN/CNY 最低毛利不能称现金利润，场景质量证据和请求级累计成本仍缺失；首片目标为 direct-only、coding_non_reasoning、单 attempt 的 K3-Dynamic test-only。New API/Sub2API external commercial 继续由现有门禁拒绝。R0 本身不新增商品、FX 或贡献毛利实现；跨币种最低毛利的失败关闭见上一段。

2026-11-24 [041-P0 经济基础](../../specs/041-profit-hybrid-platform/p0-economic-foundation.md)进入当前实现：[`current_016_profit_economics.sql`](../../migrations/current_016_profit_economics.sql)追加不可变 offer/task/quality/execution/economics/FX 版本、生命周期和请求经济快照；[`internal/economics`](../../internal/economics)提供微法币原币向量、精确保守 FX 与请求累计成本核。内部 `PublishServiceOffer` 只发布 direct test-active 商品，未注册商品/质量/FX 管理 HTTP；新请求在 Reserve 冻结束付款基准，在 RecordAttempt/PrepareDispatch 重算候选成本并复核累计门禁，发送前按 DB 时钟复核 offer/证据，收费分支可固定全额消费原 reservation。034.5 报表扩展净消费退款、退款币再消费、inner 成本和 provisional/账单确认/FX 折算标签。external commercial、真实供应商、正式支付、生产资格和通用多币种仍未开放。

2026-11-27 [041-P1 direct-only K3-Dynamic](../../specs/041-profit-hybrid-platform/p1-k3-dynamic.md)进入当前实现：`internal/catalog` 以 `k3_dynamic_rules_v1` 规范披露校验 `branded_dynamic` 发布（候选集/primary/规则行/质量下限/执行政策与真实路由精确一致，无 auto、无降档、≥2 个 direct 候选），公开目录对 `test_active` offer 追加只读 `dynamic_offer` 披露并复用同一校验；Reserve 在写入任何快照/资金事实前按解析任务类拒绝 reasoning 参数（`reasoning_not_supported`），chat 协议白名单在解析层先行拒绝未收录参数。运行链路复用 033 cost_first/粘性/回放与 P0 经济快照、`profit_offer_dispatch_guard` sending 复核与 fixed_full 结算，硬过滤（质量证据/成本/毛利）先于排序。首批候选（`deepseek-chat` 首选、`glm-4.7-air` 备选）全部为本地 deterministic mock，不授予真实供应商资格；external commercial 继续拒绝，配置管理 HTTP 仍冻结到 P2。

```mermaid
flowchart LR
    Customer[客户应用] --> Gateway[moni-aigate\n唯一公网入口]
    Gateway --> Direct[直接供应商]
    Gateway --> NewAPI[New API\n内部 channel]
    Gateway --> Sub2API[Sub2API\n内部 channel]
    Gateway --> DB[(aigate PostgreSQL)]
    NewAPI --> NewDB[(New API DB)]
    Sub2API --> SubDB[(Sub2API DB)]
```

## 系统上下文与边界

041-P2 的[管理员网关接入](../../specs/041-profit-hybrid-platform/p2-gateway-onboarding.md)在“上游渠道”复用渠道创建和模型发现，支持 New API 预设及通用 `openai_compatible_gateway`。管理员可从已发现的模型发起隔离 Chat SSE 试调，再将绑定带入私有测试模型的路由编辑器。试调功能须由部署者显式开启，状态和结果保存在独立只追加表；目录与试调通过均不改变客户目录、资金、运行时健康或商业资格。

上游渠道的[试调历史](../../specs/041-profit-hybrid-platform/p2-gateway-probe-history.md)按原发现绑定的渠道版本分页读取已有意图与可空终态。没有终态的意图在刷新和重开后仍可找到，显示待核对。管理员可查看停用或隔离渠道的历史；历史查询独立于试调开关，通过同源只读 API 访问。

```mermaid
flowchart LR
    Admin[管理员 Vue 向导] -->|同源会话与再认证| Onboarding[渠道创建、目录发现、隔离试调]
    Onboarding -->|授权服务 Key / 目录与一次 Chat SSE| External[New API / OpenAI-compatible 网关]
    Onboarding -->|渠道版本、发现快照、探测意图与结果| PG[(aigate PostgreSQL)]
    Admin -->|同源 GET| ProbeHistory[按版本查看试调历史]
    ProbeHistory -->|读取意图与终态| PG
    Admin -->|同源 GET| ChannelRequests[按版本查看渠道调用记录]
    ChannelRequests -->|读取客户请求及对应尝试| PG
    Admin -->|同源 GET| VersionImpact[渠道版本对比与路由影响]
    VersionImpact -->|渠道配置、池成员及活动路由| PG
    VersionImpact -->|指定版本| ChannelRequests
    VersionImpact -->|外部渠道指定版本| ProbeHistory
    Admin -->|手动刷新| NewAPIReader[New API 只读管理连接]
    NewAPIReader -->|独立令牌 GET 渠道列表| External
    NewAPIReader -->|保存脱敏观察与审计| PG
    Admin -->|读取最近成功快照及活动绑定| NewAPIView[网关配置、差异与路由影响]
    NewAPIView --> PG
    Text[六种文本推理 POST] -->|鉴权前到达、结束时分类| Impact[本实例七天分钟计数]
    Admin -->|同源只读 GET| Impact
    Admin -->|同源只读 GET| Quality[上游质量与版本、模型排行]
    Quality -->|尝试、终态、采购成本及修订| PG
    Quality -->|固定窗口和版本、模型、异常状态| ChannelRequests
    Admin -->|预填草稿| Editor[既有路由编辑器]
```

[网关监控](../../web/src/views/GatewayMonitorView.vue)按[入口统计合同](../../specs/041-profit-hybrid-platform/p2-request-impact.md)展示本实例覆盖时间内的请求结果。[中间件](../../internal/server/server.go)在实例准入前计入到达，收尾时结合[文本处理链](../../internal/server/gateway.go)的协议、缓存与写出证据[确定唯一结果](../../internal/server/request_observation.go)。回退仍属同一入口，SSE 仅在本地终帧完整写出并刷新成功时算完成。[只读接口和分钟环](../../internal/server/request_impact.go)仅向平台管理员提供计数，进程重启清空，不保存身份、URL 或正文，无新数据库关系或写权限。调用记录、收费与上游成本沿用各自的持久事实。

上游渠道的[调用记录](../../specs/041-profit-hybrid-platform/p2-channel-request-history.md)按渠道和版本读取文本请求的上游尝试，默认查看最近 24 小时。每行展示所属请求与该次尝试的结果、用量和采购成本状态，可按失败或待核对筛选。请求 ID 与租户 ID 组成查单链接，查询沿用平台管理员权限。 [调用记录 API](../../internal/server/channel_request_history.go) · [控制台](../../web/src/components/ChannelRequestHistory.vue) · [渠道尝试时间索引](../../migrations/current_024_channel_request_history_index.sql)。

管理员可从[版本对比面板](../../web/src/components/ChannelVersionImpact.vue)选择同渠道任意历史版本与当前版本对照。[只读接口](../../internal/server/channel_version_impact.go)在同一快照中[比较配置并列出活动路由的旧版绑定](../../internal/catalog/channel_version_impact.go)，凭据只展示轮换和池配置变化。两侧都能打开对应版本的调用记录，外部转发渠道还可查看试调历史。[更新凭据池](../../internal/catalog/credential_pool.go)时新版本继承渠道类型和执行方式。详见[版本对比合同](../../specs/041-profit-hybrid-platform/p2-channel-version-impact.md)。

New API 与 LiteLLM 外部转发渠道共用[网关配置](../../web/src/components/GatewayConfig.vue)。管理员从[服务端登记的 New API 连接](../../internal/server/new_api_admin.go)或 [LiteLLM 连接](../../internal/server/litellm_admin.go)中选择与该渠道匹配的管理站点。[New API 连接器](../../internal/provider/new_api_admin.go)只 GET 渠道列表，[LiteLLM 连接器](../../internal/provider/litellm_admin.go)只 GET `/model/info`。每次刷新将完整白名单快照或失败码和审计一起写入各自的观察表（[New API](../../migrations/current_025_new_api_observations.sql)、[LiteLLM](../../migrations/current_031_lite_llm_observations.sql)）。[New API 读取接口](../../internal/catalog/new_api_observations.go)与 [LiteLLM 读取接口](../../internal/catalog/litellm_observations.go)都按渠道版本、连接和站点选取最近两次成功结果，控制台比较配置并用活动绑定评估可能受影响的模型。LiteLLM 以 deployment 为资源，并直接展示 `db_model` 来源，因为 `config.yaml` 条目在 aigate 内只读。[New API 配置与验收](../verification/041-p2-new-api-readonly.md) · [LiteLLM 合同](../../specs/041-profit-hybrid-platform/p2-lite-llm-readonly.md)

[管理面同源边界](../../specs/041-profit-hybrid-platform/p2-admin-same-origin.md)由[服务端响应策略](../../internal/server/server.go)、[管理元数据校验](../../internal/provider/admin_projection.go)与[操作日志的读写投影](../../internal/catalog/admin_operations.go)共同约束。LiteLLM 的部署地址只返回站点，旧快照在差异计算前过滤。操作记录只接受已定义的数字或布尔配置和固定核查原因，历史不合规字段隐藏，原记录保持不变。管理员登记核查摘要仍需人工取证。执行端在[读取关联头](../../internal/provider/client.go)时排除本次渠道凭据回显。

[上游质量面板](../../web/src/components/UpstreamQuality.vue)通过[管理员只读接口](../../internal/server/upstream_quality.go)在同一[查询](../../internal/server/upstream_quality_queries.go)中聚合已持久化的文本尝试。以实际渠道版本和精确上游模型分组，首内容延迟只用有内容写出证据的流式样本，金额按最新组件修订和原币累计。复用查单终态及调用记录的筛选条件。新增[尝试时间索引](../../migrations/current_026_upstream_quality_index.sql)，沿用现有 APP 读取权限。参见[统计合同](../../specs/041-profit-hybrid-platform/p2-upstream-quality.md)。

源码入口为[管理 API](../../internal/server/gateway_onboarding.go)、[探测事实](../../internal/catalog/gateway_onboarding.go)、[追加迁移](../../migrations/current_018_gateway_onboarding.sql)、[向导](../../web/src/components/GatewayOnboarding.vue)与[试调历史面板](../../web/src/components/GatewayProbeHistory.vue)。客户请求和结算沿用原有链路。

```mermaid
flowchart LR
    Visitor[匿名访客]
    Customer[客户开发者 / 客户应用]
    Operator[平台管理员 / 财务制单与审批]
    Browser[Vue 控制台 / Playground]
    Console[控制平面\n身份、目录、经营、财务审批]
    Gateway[数据平面\n鉴权、限额、路由、协议、计量]
    DB[(PostgreSQL\n唯一持久事实源)]
    Workers[恢复 / Outbox 投影]
    MailWorker[独立邮件 worker\n2 SMTP 槽 / 租约与代际]
    AlertWorker[独立站内告警 worker\n双槽 / 只读观察业务来源]
    PaymentWorker[独立支付 LOGIN / worker\n2 网络槽 / 4 证据槽 / 本地沙箱]
    LocalPSP[隔离本地 mock PSP\n无真实收款]
    SMTP[部署者配置的 SMTP / 客户邮箱]
    Official[模型原厂 API]
    NewAPI[New API
内部 channel]
    Sub2API[Sub2API
内部 channel]
    Aggregator[其他聚合平台 API]
    Visitor -->|公开价格 / 注册 / 邮件恢复| Browser
    Browser -->|匿名 GET /api/public/models| Console
    Customer -->|Cookie / CSRF| Browser
    Operator -->|Cookie / CSRF / 重新认证| Browser
    Browser -->|/api| Console
    Browser -->|客户 API Key 联调| Gateway
    Customer -->|API Key / 六种协议| Gateway
    Console --> DB
    Gateway --> DB
    Workers --> DB
    AlertWorker -->|源快照 / 告警状态与历史| DB
    PaymentWorker -->|租约 / 原命令 / 唯一模拟入账| DB
    PaymentWorker -->|受证明的 literal loopback| LocalPSP
    LocalPSP -->|签名通知 / durable ACK| Console
    Console -->|证明与加密 outbox 同事务| DB
    MailWorker --> DB
    MailWorker -->|有界 SMTP IO| SMTP
    SMTP -->|fragment 证明 / 显式提交| Browser
    Gateway -->|受控网络 / 供应商凭据| Official
    Gateway -->|受控网络 / 供应商凭据| Aggregator
    Gateway -->|内部 channel / 下游账号池| NewAPI
    Gateway -->|内部 channel / 下游账号池| Sub2API
```

控制平面与数据平面是同一个 Go 进程内的职责边界，当前没有拆成独立微服务。客户钱包和供应商采购独立：客户按平台售价消费；上游可以是模型原厂或收费聚合平台。渠道＋精确上游模型成本版本固定每次attempt的报价，永久凭据归属把多个渠道和Key接到同一采购账户。019已实现累计采购预算和逐attempt预占，通过限定本地验收；外部余额只保存显式人工证据，不代表供应商认证余额或自动账单同步。

目标供应商为OpenAI/Codex相关API模型、Claude、DeepSeek、Gemini、GLM，以及硅基流动等第三方平台。每个平台分别认证协议profile、硬计量边界、采购报价和账户，不按模型同名继承认证；当前实现与正式认证之间的差别见[逐渠道接入计划](../design/provider-qualification-plan.md)。

技术栈为 Go/Gin、pgx/PostgreSQL、Vue 3/TypeScript/Element Plus；前端构建嵌入单个 Go 可执行文件。无需 Redis/Kafka。PostgreSQL 同时承担事务事实源、恢复任务与 outbox；累计钱包统计通过独立角色投影，026经营报表经APP读取同一业务快照，两者不直接参与模型响应的网络过程。

<!-- architecture:modules -->
## 模块、依赖与源码地图

当前 `serve` 和普通领域入口的主干如下。来源分配直接参与原账务事务，026经营报表只读同一份文本与媒体业务事实；媒体报表接缝只读，不改变媒体写链或任务/实时状态机。

```mermaid
flowchart TD
    Main[主程序 / 单实例保护] --> Server[HTTP 与生命周期编排]
    Web[Vue 控制台] --> Server
    Server --> Identity[身份 / 租户 / Key]
    Server --> Catalog[模型 / 渠道 / 不可变价格与路由]
    Server --> Route[选路 / 健康 / 容量]
    Server --> Provider[六种协议 / 受控网络]
    Server --> Billing[唯一账务事务 / 客户与采购]
    Billing --> Pricing[分组售价 / 原报价快照]
    Catalog --> Offers[041-P0 不可变商品 / 任务 / 质量 / 执行版本]
    Billing --> Economics[经济快照 / 微法币向量 / 保守FX与累计成本]
    Offers --> DB
    Economics --> DB
    Billing --> PB[客户与采购周期预算]
    Billing --> TextCache[032 同租户精确响应缓存\nTTL 正文与 cache-hit finalization]
    TextCache --> DB
    Billing --> Sources[027 来源 / FIFO / 结算与逆序退款]
    Server --> Report[026 经营报表 / 对账 CSV]
    Server --> Display[034.6 展示配置]
    Display --> DB
    Sources -->|原结算分配边与 receipt 付款基准| Report
    Billing -->|completed 现金退款事实| Report
    Maintenance[离线开账 / 只读来源核对] --> Billing
    Main --> Workers[恢复 / 投影 / 邮件 / 告警 / 支付沙箱]
    Identity --> DB[(PostgreSQL)]
    Catalog --> DB
    Billing --> DB
    Report -->|有界只读快照| DB
    Workers --> DB
    Provider --> Upstream[官方模型 / 第三方收费平台]
```

现行来源链路详见[资金来源与开账](wallet-sources.md)，整体下一阶段设计见[资金、媒体与经营一体化设计](../design/integrated-wallet-media.md)。以下完整源码关系图同时保留隔离研究模块，默认折叠；它们有明确身份和边界，不能作为经营功能的依赖清单。

<details>
<summary>展开完整源码与隔离研究关系图</summary>

```mermaid
flowchart TD
    CLI[cmd/moni-aigate\n装配、CLI、启动与排空]
    Web[web\n控制台与内嵌静态资源]
    HTTP[internal/server\nHTTP 编排与准入]
    Identity[identity\n会话、租户、Key]
    Catalog[catalog\n模型、渠道、版本、发现、公开投影与分组售价]
    Pricing[pricing\n既有Tx内精确价格域选择]
    ProductValue[productvalue\n纯本金价值分摊 / UTC锚点月\n无生产调用方]
    PaymentProto[paymentproto\n纯协议/签名与查询绑定]
    PaymentApp[payments\n订单 / 通知 / 双manifest证明 / Processor / Runner]
    PeriodicBudget[periodicbudget\n既有事务内客户与采购周期预算]
    PeriodicVerifier[periodicbudget.Verifier\n离线只读快照 / 三态报告]
    SandboxCLI[cmd/moni-payment-sandbox\n独立本地QA进程]
    MockPSP[mockpsp\n命令/查询/双槽回调]
    PaymentReceiver[paymentreceiver\n验签/持久回执]
    PaymentRuntime[paymentruntime\nmanifest/角色/ownership证明]
    SandboxQA[paymentsandboxqa\n仅离线装配与验证]
    SandboxSchema[paymentsandboxschema\n自有SQL与静态inventory]
    SandboxPG[(专用测试PG\n三schema；B0七/B3八角色)]
    DescriptorCLI[scripts/funding-lot-descriptor\n离线元数据候选导出 / 隔离安装与清理]
    DescriptorPG[(同一专用测试PG\n每profile独立随机schema / 四角色)]
    DescriptorFiles[未审阅descriptor候选\n结构与权限分开 / 固定来源摘要]
    CatalogRR[调用方持有的RR\n静态库接口，尚无main装配]
    LotCatalog[fundinglotcatalog\n全对象/权限与事务opaque证明]
    CatalogExpected[固定expected / PG16.15 profile\nordinary五变体 / 完整sandbox]
    WalletReadProfile[显式WalletReadV2\n固定base加四列ACL delta / 新完整root\n仅catalog权限版本 / 不授资金写权]
    RuntimeCaller[库级actual APP调用方\n独占caller-owned RR READ ONLY / 无main装配]
    FundingLotRuntime[fundinglotruntime\n显式旧84表 / V3新87表组合与strict原件\n最多30秒发行原事务RuntimeProof]
    PrefixProfile[显式PeriodicPrefixV3\nsource71 / wallet87 / basis112 / catalog128\n固定original22候选 / 无main接线]
    PrefixCompatibility[fundinglotprefixcompat\n12条静态历史与fresh映射\nobserver与runtime共用 / 无authority]
    PrefixReaders[fundinglotscan显式prefix读取\n71/635来源与87/804钱包\n同session共享预算 / generated逐值核验]
    PrefixProjections[三个prefix无查询投影\n同raw重算资格 / 深拷贝普通原件]
    ApplicationState[fundinglotruntime.ApplicationState\nAPP私有文件严格加载 / 独立5秒\n仅owned V1与APP nonce摘要]
    RuntimeProof[RuntimeProof.VerifyTx\n原wrapper-Conn-PgConn-top xid\n新ctx最多5秒 / 无跨事务资金许可]
    MaintenanceGate[maintenancetrust\nGate / 私有Snapshot / Attest / Permit]
    FundingLotsPhase[maintenancetrust私有开账phase\n第八once / pre与basis / 自持draft\n固定writer / strict v2与实际post / 唯一提交]
    FundingLotsObserver[maintenancetrust显式旧/V3 observer\n新双锁 / RR只读 / strict原件与当前图\nRO终结及cleanup后返回普通结果]
    MaintenanceLease[maintenancetrust.ReadLease\n同rawTx / 单生命周期busy / 封闭codec]
    MaintenanceProof[ScanProof\n仅原Permit绑定的固定kind完成凭据]
    MaintenanceScan[maintenancescan\n独立维护集成 / Require core Finish\n私有结果绑定真实ScanProof]
    MaintenanceManifest[migrations\n固定embed22项 / 完整history helper]
    MaintenanceCaller[库级调用方\nGate成功只表示持锁]
    Routing[routing\n候选、采购比价与容量租约]
    Provider[provider\n协议、usage、SSE、网络]
    Billing[billing\n预占、结算、成本、双审券、统一入账与投影]
    Procurement[procurement\n共享采购账户、永久绑定、命令回执]
    Reporting[reporting\n当前请求窗口 / 精确经营汇总与CSV]
    Operations[operations\n实例保护、角色配置、恢复闸门]
    Mail[mailworker / maildeliver\n独立生命周期、SMTP与清理]
    AlertWorker[alertworker\n双槽 / 专用双连接 / Guard]
    Alerts[alerts\n四种观察 / 规则 / 发生与历史]
    Security[security / telemetry / config]
    PG[(PostgreSQL)]
    LedgerReader[billing ledger reader\n原RR入口 / 无权威raw facts core\n三表完整EOF]
    FundingSourceReader[billing source-link reader\n人工核款 / voucher / receipt raw facts\n三表完整C序分页与EOF]
    FinancialReader[billing funding financial reader\n21表同session owned图 / 四项局部摘要]
    CompleteReader[fundinglotscan.Read\n原68表一次读取 / 共享预算与私有EOF\n原七项算法 / native资格与ordinary排除]
    SeedProjection[fundinglotscan.ProjectLegacySeed\n原68完整一致资格 / 新ctx与深复制\n九组普通原件 / 无Query]
    SourceWalletReader[fundinglotscan.ReadWallet\n84表同session一次读取 / 共享资源\n原七来源算法 + 实际钱包lot重放]
    EpochProjection[fundinglotscan.ProjectEpochProof\n同次完整原行 / 新ctx与深复制\n普通epoch及attestation / 无Query]
    ApplicationProjection[fundinglotscan.ProjectApplicationPaymentProof\n同次84raw / APP marker与v1原件\nordinary双空 / sandbox双单例 / 无Query]
    SourceChecks[fundinglotscan共享检查设施\n同raw投影 / 原七来源算法]
    BasisReader[fundinglotbasis\n固定旧109/976或新112/1004\n唯一metadata分页hash / 同RR basis v1]
    BasisMaterials[受审静态descriptor / manifest / send profile\n固定原字节与SHA / 不接受live expected]
    SandboxCaptureReader[billing sandbox-capture direct-link reader\nfunding_receipts + payment_captures\n两表完整C序分页与EOF]
    ProcurementReader[billing procurement history reader\n19 relations / shared budget / complete C-order EOF]
    subgraph PureModules[纯算法/核验基础层：不接入在线资金写入或媒体运行链]
      ProcurementRelations[procurementprefixschema\n固定关系SQL / 32新表与原件扩列\n隔离候选，无业务安装或权限]
      ProcurementPrefixFoundation[procurementprefix\n40原件+32前缀DTO / 共享资源预检\n旧Base无损投影 / 未导出Check]
      ProcurementAccountWriter[procurementaccountwriter\n账户命令20函数29触发器隔离候选\nactual LOGIN限定专项通过 / 无在线接线]
      ProcurementIdentity[procurementidentity\n六函数固定SQL身份材料 / 原Go ABI\n不安装、不授权、无默认业务调用方]
      ProofCodec[fundinglotproof\n严格V1与V2 canonical / owned bytes\n纯格式 / 不授数据库或启动权限]
      InitPlanner[fundinglotinit.Build\n旧业务与账本独立核对 / 确定开账写集\n纯描述性计划 / 无stamp与权限]
      LotPlanner[billing lot_plan\nFIFO / 原收费分配 / 逆原来源退回]
      Metering[metering\n八维完整向量 / 精确费率 / 上界与摘要]
      Inference[inference\n不可变计划 / 原报价 / 分侧观察\n028-U纯域，尚无serve接线]
      StrictJSON[strictjson\n唯一有界JSON语法层 / 无损Unicode]
      RefundProto[paymentrefundproto\n退款v2封闭协议 / v1只读桥 / 三用途签名]
      LedgerRows[fundinglotverify\n大整数账本检查 + 人工/券/沙箱直接关联\n局部raw facts算法 / 无authority]
      ProcurementBudgetCore[fundinglotverify\n采购账户 / reservations / budget event投影核验\nbig.Int局部算法 / 无authority]
      ProcurementAttemptCore[fundinglotverify\n凭据绑定 / attempt / quote / upper-bound图核验\nbig.Int局部算法 / 无authority]
      ProcurementApprovalCore[fundinglotverify\n双审proposal / correction / event双向核验\n历史身份 / 无authority]
      ProcurementCommandCore[fundinglotverify\ncommand / binding / observation / audit双向核验\n历史快照 / 无authority]
      ProcurementJournalCore[fundinglotverify\ncost proposal / correction / audit / outbox双向核验\n成本消息 / 无authority]
      FundingGraphCore[fundinglotverify\n人工券来源图 / CustomerKey资金图\n21表reader已接线]
      ProcurementEvidenceCore[fundinglotverify\n23组采购证据与事件三态\n完整reader已接线]
      PeriodicGraphCore[fundinglotverify\n18组PB独立重放与历史缺证\n完整reader已接线]
      PeriodicPrefixCore[periodicbudgetprefix\n命令精确前缀 / 窗口出生顺序\n显式V3完整reader已接线 / 候选]
      SandboxGraphCore[fundinglotverify\n33组支付stored-verified来源图\n完整reader已接线]
      WalletSequenceCore[fundinglotverify.CheckWalletSequenceRows\n七投影全序 / journal与事件声明\n纯前置检查]
      WalletLotsCore[fundinglotverify.CheckWalletLotsRows\n25组原行 / FIFO与三桶 / 逆序退款\n纯核验 / 84表维护reader已接线]
    end
    Inference --> Metering
    Inference --> StrictJSON
    Metering --> StrictJSON
    WalletLotsCore -->|内部原行投影 / 结构计数| WalletSequenceCore
    RefundProto -->|仅已验证capture值的只读桥| PaymentProto
    LedgerReader -->|读取后整份独立核算| LedgerRows
    FundingSourceReader -->|原始来源facts后双向关联核对| LedgerRows
    SandboxCaptureReader -->|capture↔sandbox receipt直接引用检查| LedgerRows
    ProcurementReader -->|账户缓存与reservation/event delta独立比较| ProcurementBudgetCore
    ProcurementReader -->|binding / attempt / quote / reservation关联核验| ProcurementAttemptCore
    ProcurementReader -->|approved proposal ↔ managed correction / event| ProcurementApprovalCore
    ProcurementReader -->|command snapshots ↔ binding / observation / audit| ProcurementCommandCore
    ProcurementReader -->|cost sources ↔ audit / cost_corrected outbox| ProcurementJournalCore
    FinancialReader -->|共用账本原始行| LedgerRows
    FinancialReader -->|来源与Key独立关系| FundingGraphCore
    FinancialReader -->|21表完整EOF / 原lease共用预算| PG
    MaintenanceScan -->|第六kind / authenticated SourceMode / 唯一Finish| CompleteReader
    CompleteReader -->|固定68表列并集 / 同rawTx| PG
    CompleteReader --> SourceChecks
    CompleteReader -->|完成的一致Facts / 无新增SQL| SeedProjection
    SeedProjection -->|普通LegacySeedRows| InitPlanner
    InitPlanner -->|纯类型定义 / 无维护依赖| LedgerRows
    SourceChecks --> LedgerRows
    SourceChecks --> FundingGraphCore
    SourceChecks --> ProcurementEvidenceCore
    SourceChecks --> PeriodicGraphCore
    PeriodicPrefixCore -->|内部重跑原算法 / 保留Base缺证| PeriodicGraphCore
    PrefixProfile -->|唯一Begin固定 / Init首读前锁128表| MaintenanceGate
    PrefixProfile -->|封闭选择固定读集| PrefixReaders
    MaintenanceScan -->|原kind6/7 / 显式wrapper| PrefixReaders
    FundingLotsPhase -->|新profile的pre71/post87| PrefixReaders
    FundingLotsObserver -->|新profile完整来源及原件| PrefixReaders
    FundingLotRuntime -->|新profile实际APP读取| PrefixReaders
    PrefixReaders -->|同次raw / 重跑原全部算法| SourceChecks
    PrefixReaders -->|新scope / 原Base保留| PeriodicPrefixCore
    PrefixReaders -->|新wallet同raw重放| WalletLotsCore
    PrefixReaders -->|完整EOF / 单次物理预算| PG
    PrefixReaders --> PrefixProjections
    PrefixProjections -->|合格seed| InitPlanner
    PrefixProjections -->|普通epoch及APP原件| FundingLotRuntime
    PrefixProjections -->|普通epoch原件| FundingLotsObserver
    PrefixProfile -->|封闭选择新固定descriptor| BasisReader
    PrefixProfile -->|三个专用API / 共用发行核心| LotCatalog
    PrefixProfile -->|显式V3普通与sandbox入口| FundingLotRuntime
    PrefixCompatibility -->|严格历史原件映射| FundingLotRuntime
    PrefixCompatibility -->|严格历史原件映射| FundingLotsObserver
    SourceChecks --> SandboxGraphCore
    MaintenanceScan -->|第七kind / 原模式与Permit / 唯一Finish| SourceWalletReader
    SourceWalletReader -->|68业务 + 16 C0固定原列 / 同rawTx| PG
    SourceWalletReader -->|同raw实际重跑原七来源算法| SourceChecks
    SourceWalletReader -->|同raw25组投影 / 实际执行| WalletLotsCore
    BasisReader -->|安全metadata后 / 固定ONLY分页 / 全EOF| PG
    BasisReader -->|静态比较与hash帧| BasisMaterials
    MaintenanceGate -->|PlanFundingLots / InitializeFundingLots| FundingLotsPhase
    FundingLotsPhase -->|旧profile自己读取pre68| CompleteReader
    FundingLotsPhase -->|自己的seed与纯规划| InitPlanner
    FundingLotsPhase -->|同RR pre及post / owned固定选择| BasisReader
    FundingLotsPhase -->|真实owned证据发行并严格复核| ProofCodec
    FundingLotsPhase -->|旧profile实际写后84表| SourceWalletReader
    FundingLotsPhase -->|固定14组INSERT / 16C0 allowlist| PG
    MaintenanceGate -->|独占唯一Begin / 不发行Permit| FundingLotsObserver
    FundingLotsObserver -->|自己读取当前84表| SourceWalletReader
    SourceWalletReader -->|完整一致Facts / 无新增SQL| EpochProjection
    SourceWalletReader -->|同次完整一致Facts / 无新增SQL| ApplicationProjection
    RuntimeCaller --> FundingLotRuntime
    ApplicationState -->|仅sandbox / 本机材料快照| FundingLotRuntime
    ApplicationState -->|纯格式资格| ProofCodec
    ApplicationState -->|仅旧keyring资格 / 不保留秘密| PaymentProto
    FundingLotRuntime -->|入口出口 / actual APP / WalletReadV2| LotCatalog
    FundingLotRuntime -->|固定有界guard / 完整22项原helper| MaintenanceManifest
    FundingLotRuntime -->|原tx私有adapter / 固定mode| SourceWalletReader
    FundingLotRuntime -->|同raw投影并绑定实际epoch-v2| EpochProjection
    FundingLotRuntime -->|同raw自有APP原件 / 三方V1相等| ApplicationProjection
    FundingLotRuntime -->|strict原件 / 六条静态历史兼容| ProofCodec
    FundingLotRuntime -->|全阶段成功后发行| RuntimeProof
    RuntimeProof -->|仅原活跃RR身份 / 不重扫资金| LotCatalog
    FundingLotsObserver -->|严格绑定实际pins与历史原件| ProofCodec
    FundingLotsObserver -->|只读原件投影| EpochProjection
    ProcurementEvidenceCore -->|同raw固定重跑五项局部关系| ProcurementBudgetCore
    ProcurementEvidenceCore --> ProcurementAttemptCore
    ProcurementEvidenceCore --> ProcurementApprovalCore
    ProcurementEvidenceCore --> ProcurementCommandCore
    ProcurementEvidenceCore --> ProcurementJournalCore
    LedgerReader -->|三表显式读取 / 原RR入口前置保持| PG
    SandboxCaptureReader -->|两表无过滤完整读取 / 同一原快照| PG
    ProcurementReader -->|十九表无过滤完整读取 / 同一原快照| PG
    MaintenanceScan -->|真实ReadLease / 私有adapter| MaintenanceLease
    MaintenanceScan -->|固定账本算法 / 不可信raw facts| LedgerReader
    MaintenanceScan -->|固定PB算法及19表资源guard| PeriodicBudget
    MaintenanceScan -->|单向领域依赖| Billing
    CLI --> HTTP
    CLI --> Operations
    CLI --> Billing
    CLI -->|独立实际worker LOGIN和连接池| PaymentApp
    HTTP -->|支付领域 / 精确DTO / 独立准入| PaymentApp
    PaymentApp --> PaymentProto
    PaymentApp -->|唯一capture资金事务| Billing
    PaymentApp --> PG
    PaymentApp -->|固定受控本地PSP出口| MockPSP
    CLI -->|verify-periodic-budgets| PeriodicVerifier
    PeriodicVerifier -->|RR READ ONLY / 无业务行锁| PG
    CLI --> Mail
    CLI --> AlertWorker
    SandboxCLI --> MockPSP
    SandboxCLI --> PaymentReceiver
    MockPSP --> PaymentProto
    PaymentReceiver --> PaymentProto
    MockPSP --> PaymentRuntime
    PaymentReceiver --> PaymentRuntime
    PaymentRuntime --> SandboxSchema
    PaymentRuntime --> SandboxPG
    SandboxQA -->|离线DDL/非空资金基线| SandboxPG
    SandboxQA --> SandboxSchema
    DescriptorCLI -->|固定001–022与候选DDL / 原provision| DescriptorPG
    DescriptorCLI --> DescriptorFiles
    CatalogRR --> LotCatalog
    CatalogExpected --> LotCatalog
    WalletReadProfile -->|显式profile / 所选类别界与完整比较| LotCatalog
    LotCatalog -->|只读catalog / Installation发行时空集| PG
    MaintenanceCaller --> MaintenanceGate
    MaintenanceGate -->|双锁 / ONLY125 / 真实身份与前驱 / accounts锁及清理| PG
    MaintenanceGate -->|固定内置stage / 同rawTx安装证明| LotCatalog
    MaintenanceGate -->|固定manifest与原history核验| MaintenanceManifest
    MaintenanceGate -->|原v1 SQL版本与摘要叶子| SandboxSchema
    MaintenanceGate -->|Permit.BeginScan / 入口出口完整重核| MaintenanceLease
    MaintenanceCaller -->|库级五个维护reader| MaintenanceScan
    MaintenanceLease -->|原快照内固定SELECT / EOF Err Close| PG
    MaintenanceLease -->|正常Finish / 无悬挂查询| MaintenanceProof
    MaintenanceScan -->|ScanFunding / 固定reader| FundingSourceReader
    MaintenanceScan -->|ScanFunding / 与三表入口二选一| FinancialReader
    MaintenanceScan -->|ScanSandboxSources / 固定reader| SandboxCaptureReader
    MaintenanceScan -->|ScanProcurement / 固定reader| ProcurementReader
    AlertWorker --> Alerts
    Mail --> Identity
    CLI --> Web
    Web -->|同源 HTTP| HTTP
    HTTP --> Identity
    HTTP --> Catalog
    HTTP --> Routing
    HTTP --> Provider
    HTTP --> Billing
    HTTP --> Procurement
    HTTP --> Reporting
    HTTP --> Operations
    HTTP --> Alerts
    HTTP -->|周期预算Reader / Commander| PeriodicBudget
    Alerts --> PG
    Identity --> PG
    Catalog --> Pricing
    Billing --> Pricing
    Billing -->|既有事务内预算helper| PeriodicBudget
    PeriodicBudget --> PG
    Pricing --> PG
    Catalog --> PG
    Billing --> PG
    Procurement --> PG
    Reporting -->|同一有界RR只读快照| PG
    Operations --> PG
    Routing -->|端点与协议类型| Provider
    HTTP -. 公共支撑 .-> Security
```

</details>

图中实线表示主要装配、调用或存储关系，不代表每一条Go import。`productvalue`是独立数学模块，无生产调用方，详见[C-V合同](../../specs/023-periodic-products/c-value-contract.md)。维护集成的单向依赖由[合同§7](../../specs/022-self-service-payments/c0-read-lease-contract.md#7-ci-启动回归后的维护集成隔离根冻结)和可执行依赖门禁另外约束：普通业务与领域测试不得反向导入维护/catalog。`provider`不写财务状态、不自动重试生成请求；`routing`管理内存健康与容量，不替代数据库最新准入；`server`将各阶段串联，网络调用始终在数据库事务之外。

此前GitHub入口交付将README、首次启动和部署路径统一到当时001–022；当前027采用001–023与新钱包历史，旧记录不作为升级承诺。首次远端CI发现SCRAM与旧无密码LOGIN fixture、Docker bridge与固定SQL loopback endpoint不符，以及时间内部表示/远端退出观察竞态；原四组修订保留[历史证据](../verification/github-ci-profile.md)。第二轮身份组通过，billing/server仍耗尽累计600秒，支付模拟器另因UTC反解析文本与固定Shanghai库存不符被严格拒绝。按[CI合同](../verification/ci-profile-contract.md)将两个大包各按实际完整顶层名单分四组，加identity/other共十个独立runner/数据库；临时PG显式Asia/Shanghai及真实loopback，就绪SQL核验，全部子测、race、各进程10分钟及业务期限保留。相同临时fixture原始Open在UTC拒绝、Shanghai两组件均成功，证据和新远端边界见[第二轮记录](../verification/github-ci-second-run.md)。前端、架构、vet、嵌入构建仍执行，不把配置修订视作新远端通过。最终本地make check及指定专库make verify-mvp均通过，286项前端/全默认Go race/vet/build见[集成记录](../verification/maintenance-snapshot-integration.md)。B0回调测试按[冻结oracle](../../specs/022-self-service-payments/b-runtime-contract.md#103-根冻结双网络槽与prepare竞争的独立测试oracle)区分双HTTP槽与合法保守lease：网络槽测试仅在fixture使用同实际LOGIN单连接pool，另以标准多连接真实gate竞争证明Prepare deferred不改原租约/attempt或制造IO证据。生产pool、两槽调度、Guard和全部预算保持原合同；整仓结果与原失败见[本轮集成记录](../verification/github-initial-delivery.md)。

2026-11-16 identity单进程累计10分钟门禁再次触发时，最后测试仅16秒，证据不支持单个测试死锁。CI在同一`contracts (identity)` runner/数据库内复用完整顶层名单发现、互斥穷尽校验和精确`-run`锚定，将身份测试分四次独立进程执行；每次仍限10分钟，全部测试、race、业务期限及结果上传不变，不删除测试、不增加SKIP、不延长金融或锁预算。

独立纯基础层没有连接到当前请求链；LotPlanner只处理候选快照，Metering只处理完整已知向量，RefundProto只验证封闭退款协议及原capture绑定，LedgerRows只核调用方传入的三类账本行。它们不证明数据库已读全、来源、授权、真实外部退款或供应商计量，不授资金写入能力。C0生产来源、C1原路退款、023-C商品和024-B0-I媒体接线仍须各自完成SQL/权限、全路径与真实验收。

LedgerReader保留原caller-owned RR入口；billing的[LedgerFactQuery/Rows与ReadLedgerFacts](../../internal/billing/funding_ledger_facts.go)、人工/券来源固定reader、sandbox capture直接关联reader、采购预算与attempt reader及PB的[VerificationQuery/Rows/Row](../../internal/periodicbudget/verifier.go)提供无维护依赖的窄raw-facts接缝，复用各自唯一固定算法。LedgerFacts与source-link facts只描述局部结果；普通ledger入口的actual LOGIN、owner、history、RRRO与事务规则保持。独立maintenancescan单向依赖领域包与maintenancetrust→fundinglotcatalog，通过私有adapter消费真实ReadLease，执行Require→固定算法→Finish，才构造保存本次事实与ScanProof的私有结果。manual/voucher source-link reader完整读取credit_orders、voucher_redemptions、funding_receipts，只双向核对manual_credit与voucher_grant；sandbox_capture仍在该局部summary中计为未覆盖。新的ScanSandboxSources独立reader完整读取funding_receipts和payment_captures，仅检查直接receipt↔capture引用，不验证订单、identity/evidence/processing/review/effect、journal、ledger、outbox、audit或PSP真实性。ScanProcurement完整读取十九张固定关系表，同批原始行分别核预算投影、永久binding/attempt/request/凭据池/报价/上界、成本双审、command/binding/observation及命令审计、成本审计/outbox五类局部关系。audit只读一次并共享给后两个core；两者仅解释精确action/kind，保留全表反向查漏。evidence/metering、完整事件重放和周期预算交叉关系仍未覆盖，不证明采购全域或供应商真实账单。各reader相互独立，均不减少full-source coverage债务。纯关联算法不发行authority，伪造query至多得到不可信局部数据；没有外部provider、FromFacts或结果转proof的构造器。五个已连接维护reader仍无普通main、HTTP或生产维护CLI装配，局部结果不证明完整资金来源。

`fundinglotcatalog`是另一个只读叶子模块：固定expected先作SHA/封闭解析，原三个公开API固定LegacyV1，在同一RR核完整schema、角色和ACL并发行同事务证明。ordinary真实无worker，sandbox完整三schema八角色；Installation只额外证明发行时十六表全空。R1-A新增两项显式profile API与WalletReadV2，APP只增加完整资金图所缺四列SELECT，保持原5秒、所有对象与ACL核验及同事务寿命；新旧API不会隐式互换矩阵。T2维护授权仍使用原owned installation。当前没有普通main或资金调用边，CatalogProof不是完整RuntimeProof。详见[原细化架构](funding-lot-catalog.md)与[读取版本细图](runtime-read-profile.md)。

`fundinglotruntime`提供独立 APP 完整组合库：原入口在 actual APP 原 RR READ ONLY 中核 WalletReadV2 catalog、完整 history、84 表八算法与严格 epoch/v2；新增显式 V3 入口核128表catalog、exact original22及87表九算法，observer/runtime共用12条固定历史映射。sandbox再核本地APP文件及DB V1/内嵌V1三方原件。全部成功才发行原事务RuntimeProof，累计30秒与原事务寿命保留，未接普通main/HTTP/资金写入。旧路径的PB缺口和历史验收见[原流程](runtime-composer.md)与[原记录](../verification/runtime-composer.md)，新路径见[完整组合架构](periodic-budget-prefix-profile.md)与[本片记录](../verification/periodic-budget-prefix-profile.md)。

`maintenancetrust`在T0双锁基础上提供T1私有单次Snapshot及T2真实维护授权。T3新增真实ReadLease：单次扫描全程持原busy，入口/出口重核原authority，固定至多30秒并受原Snapshot和caller更早期限约束；封闭参数/Scan目标、完整EOF/Err/Close和CPU取消共同控制读取生命周期。当前依赖方向是maintenancescan→billing/periodicbudget/procurement与maintenancescan→maintenancetrust→fundinglotcatalog；普通billing/PB/main及领域测试不得反向依赖维护集成或catalog，避免无关eager初始化。五个已连接reader分别消费ScanLedger、ScanPeriodicBudget、ScanFunding、ScanSandboxSources与ScanProcurement，每个Permit对每kind仅允许尝试一次；它们均为局部扫描，不可拼装成全来源proof。T1历史真实PG/race115.412秒、124终态PASS保持原范围；T2/T3历史与各独立reader验收分别记录，尚无普通main维护API、完整全来源或资金接线，详见[细化架构](maintenance-gate.md)。

| 模块 | 负责什么 | 源码与合同 |
| --- | --- | --- |
| 进程入口 | 配置、迁移校验、单活保护、worker、SIGTERM 排空 | [main.go](../../cmd/moni-aigate/main.go)、[运行手册](../runbooks/deployment.md) |
| HTTP 编排 | Console API、匿名公开目录、六协议入口、请求/完成短阶段队列、独立限额 | [server.go](../../internal/server/server.go)、[gateway.go](../../internal/server/gateway.go)、[admission_queue.go](../../internal/server/admission_queue.go)、[Key 桶](../../internal/server/key_runtime_limiter.go) |
| 身份与授权 | Session、MFA、平台/租户角色、模型授权、Key 三条配置版本线 | [identity](../../internal/identity)、[身份合同](../../specs/001-commercial-mvp/contracts/identity.md)、[017](../../specs/017-key-configuration/spec.md) |
| 模型与渠道 | 能力 profile、渠道/凭据版本、模型映射、目录发现、批量启停、模型别名 CRUD/授权解析/目录投影 | [catalog](../../internal/catalog)、[别名实现](../../internal/catalog/model_alias.go)、[别名 HTTP](../../internal/server/model_alias_handlers.go)、[别名合同](../../specs/030-model-aliases-group-multipliers/a-alias-periphery-contract.md)、[012 凭据池](../../specs/012-credential-pools/spec.md)、[013 批量操作](../../specs/013-channel-batch-operations/spec.md) |
| 公开目录 | 默认私有、六协议安全DTO、单SQL时钟/公共默认域售价、公开CAS与匿名有界准入 | [public_catalog.go](../../internal/catalog/public_catalog.go)、[HTTP](../../internal/server/public_catalog.go)、[准入](../../internal/server/public_catalog_admission.go)、[020合同](../../specs/020-public-catalog/contracts.md)、[价格页](../../web/src/views/PricingView.vue) |
| 路由 | 优先级/权重、健康隔离与043归因（配对撤回/凭据级429冷却/529固定短休）、采购比价与单价上限、渠道与成员双容量、候选解释 | [routing](../../internal/routing)、[归因单元验证](../../internal/routing/attribution_test.go)、[成本策略](../../internal/routing/cost.go)、[018 合同](../../specs/018-cost-aware-routing/spec.md)、[043 修正案](../../specs/043-circuit-health-attribution/spec.md)、[路由决策集成验证](../../internal/server/route_decisions_integration_test.go) |
| 协议与出口 | 请求约束、响应/usage 校验、SSE、SSRF/DNS/重定向限制 | [provider](../../internal/provider)、[协议合同](../../specs/001-commercial-mvp/contracts/provider.md) |
| 媒体/任务/Realtime MVP（028-S/A/R） | 图片与 TTS 受限 inline 结果、统一 media Reserve/Attempt/Observe/Settle、持久任务与 worker lease、PostgreSQL session/turn/event、结果正文保护和 mock provider；真实供应商/浏览器/目标部署仍另验 | [媒体 handler](../../internal/server/image_handlers.go)、[TTS](../../internal/server/media_handlers.go)、[任务](../../internal/server/task_handlers.go)、[Realtime](../../internal/server/realtime.go)、[统一细图](unified-metering.md) |
| 财务与恢复 | 客户硬预占、不可变证据、唯一结算/释放、成本、补偿、恢复/投影 | [billing](../../internal/billing)、[计费合同](../../specs/001-commercial-mvp/contracts/billing.md) |
| 经营报表与对账（026/028/034.5） | 当前请求创建窗口、COIN消费/退回/净额、文本与媒体原结算分配边的分币种付款基准、独立completed现金退款、全部attempt采购成本与可空的同币种毛利；平台只读同一有界快照，缺失/不完整分配、unknown、多币种或未知成本均不伪造毛利，请求级CSV保留协议计量元数据，控制台按042三态联合解析完整文本快照/媒体空三元组/无快照文本并失败关闭 | [reporting](../../internal/reporting)、[HTTP](../../internal/server/operating_reports.go)、[控制台](../../web/src/components/OperatingReport.vue)、[细图与口径](operating-reports.md)、[034.5验证](../verification/034-5-reporting-wallet-composition.md) |
| 展示配置（034.6） | 独立追加式显示名/约合版本，匿名只读当前安全DTO，admin以再认证、CSRF、operation幂等和CAS追加；约合仅前端BigInt展示并带版本/仅供参考，不进入会计、计量、请求、退款或付款基准 | [展示服务](../../internal/billing/coin_display.go)、[HTTP](../../internal/server/coin_display_handlers.go)、[前端配置](../../web/src/components/CoinDisplaySettings.vue)、[细化架构](coin-display.md)、[验证](../verification/034-6-coin-display.md) |
| 共同入账与双审券（022-A） | 人工核款/运营赠额唯一入账、六命令回执、独立HMAC、一次codes、来源查询与未知提交保护 | [funding](../../internal/billing/funding.go)、[核验](../../internal/billing/funding_verify.go)、[券命令](../../internal/billing/voucher_commands.go)、[安全查询](../../internal/billing/voucher_query.go)、[keyring](../../internal/security/voucher.go)、[HTTP](../../internal/server/commerce_handlers.go)、[017迁移](../../migrations/017_funding_vouchers.sql)、[证据](../verification/funding-vouchers.md) |
| 分组售价（023-A） | 单tenant单组、绝对价/缺价拒绝、不可变请求快照、原操作回执、缺价预览和分组倍率批量编译；已完成限定本地集成验收 | [Tx helper](../../internal/pricing/pricing.go)、[管理](../../internal/catalog/pricing_commands.go)、[倍率编译](../../internal/catalog/group_price_compile.go)、[查询](../../internal/catalog/pricing_queries.go)、[HTTP](../../internal/server/pricing_handlers.go)、[023-A合同](../../specs/023-periodic-products/a-contract.md)、[030合同](../../specs/030-model-aliases-group-multipliers/spec.md) |
| 独立本地支付沙箱（022-B0） | P协议、M模拟器/receiver/持久回调和私密运行证明已编码；专项真实PG/race和真实进程短程通过，长程故障验收按记录推进；独立M/Q进程限定验证；应用接线另见B3 | [协议](../../internal/paymentproto)、[模拟器](../../internal/mockpsp)、[接收器](../../internal/paymentreceiver)、[运行证明](../../internal/paymentruntime)、[版本1 SQL/inventory](../../internal/paymentsandboxschema)、[离线QA](../../internal/paymentsandboxqa)、[精确合同](../../specs/022-self-service-payments/b-runtime-contract.md)、[验证记录](../verification/payment-sandbox.md) |
| 周期预算核心（023-B） | 020追加迁移、billing预占/采购/派发/原窗收尾、受限角色与启动核验已接线；Reader/Commander与HTTP/控制台已接线，核心全Go/HTTP专项/前端/真实多tab/隔离main浏览器通过；最终020相关回归与预览升级通过，独立三态只读核验器和CLI专项通过，交叉回归继续 | [纯基础层](../../internal/periodicbudget)、[HTTP冻结片](../../specs/023-periodic-products/b-http-contract.md)、[Tx合同](../../specs/023-periodic-products/b-tx-contract.md)、[Reader合同](../../specs/023-periodic-products/b-reader-contract.md)、[Commander合同](../../specs/023-periodic-products/b-commander-contract.md)、[核心接线](../../specs/023-periodic-products/b-integration-contract.md)、[020迁移](../../migrations/020_periodic_budgets.sql)、[核心验证](../verification/periodic-budgets.md) |
| 周期预算离线核验 | 实际owner LOGIN、六表owner及完整最新迁移，同一RR只读快照核19类异常与3类历史缺证；0/2/3/1退出码，不修复数据 | [Verifier](../../internal/periodicbudget/verifier.go)、[CLI](../../cmd/moni-aigate/periodic_verify.go)、[迁移快照核验](../../migrations/verify_readonly.go)、[精确合同](../../specs/023-periodic-products/b-verifier-contract.md) |
| 周期预算命令前缀（023-B-P1..P3） | 纯核验与隔离 SQL 候选已接显式 V3：71表来源、87表钱包、112表basis、128表catalog、受保护开账/observer/APP runtime；保留旧Base与legacy缺证；采购历史屏障缺证未关闭，catalog正式双轮/负例race已通过，B-P3整体未完成，尚未接正式迁移/启动/在线来源钱包 | [纯包](../../internal/periodicbudgetprefix)、[完整组合合同](../../specs/023-periodic-products/b-prefix-profile-contract.md)、[候选 SQL](../../specs/023-periodic-products/b-prefix-candidate.sql)、[完整组合架构](periodic-budget-prefix-profile.md)、[验证](../verification/periodic-budget-prefix-profile.md) |
| 采购身份 SQL 材料（023-B-P4-D1-I） | 六函数纯 codec 已实现，原 Go JSON/摘要 ABI 的真实 PG/race 差分通过；不查询业务表、不安装或授予业务权限，普通 main 无依赖；完整 writer/来源/历史重放与新 profile 尚待实现 | [材料包](../../internal/procurementidentity/materials.go)、[冻结合同](../../specs/023-periodic-products/b-procurement-identity-contract.md)、[验证](../verification/procurement-identity-leaf.md) |
| 采购关系 SQL 材料（023-B-P4-D1） | 固定摘要、单次schema引用与全域keys/checks/FK分段装配；32新表715列（68 generated）、18原表110个nullable新增列。仅隔离关系DDL，无root/validator/guard/ACL或默认业务调用 | [材料包](../../internal/procurementprefixschema/materials.go)、[原件合同](../../specs/023-periodic-products/b-procurement-original-ddl-contract.md)、[关系验证](../verification/procurement-relation-materials.md) |
| 采购纯核基础（023-B-P4-D1-R0） | 40类原件482列与32类前缀715列DTO、72数组共享预算、旧23数组173字段Base无损投影已实现并通过定向race；未导出Check；已有私有重放叶子与Required枚举，完整来源、finish历史cut、aggregate及新profile仍缺 | [类型](../../internal/procurementprefix/types.go)、[原件](../../internal/procurementprefix/original_types.go)、[投影](../../internal/procurementprefix/base_projection.go)、[冻结合同](../../specs/023-periodic-products/b-procurement-core-dto-contract.md)、[本片验证](../verification/procurement-account-prefix.md) |
| 采购历史重放叶子（023-B-P4-D1-R1） | 已有请求/账户/成本私有重放、Reconcile/finish局部核验、来源关系与真实资金/PB效果；covered PB命令的历史动态快照已补精确前缀；legacy cut、历史absence、业务资格及逐对象依赖未齐，无公共Check/Proven或线上接线 | [模块与调用图](procurement-replay.md)、[动态快照与DML验收](../verification/procurement-pb-snapshot-dml.md)、[来源内容与效果](../verification/procurement-source-relations.md) |
| 采购账户命令writer（023-B-P4-D1-W0） | 20函数/29触发器及精确账户ACL隔离候选；actual APP基础、203项提交失权、232次必要W DML故障与50次正控制已限定PG验收；仅create/configure，完整故障与其余根/profile未接 | [材料](../../internal/procurementaccountwriter/materials.go)、[最新验收](../verification/procurement-pb-snapshot-dml.md)、[完整出生根设计](../../specs/023-periodic-products/b-procurement-attempt-birth-writer-contract.md) |
| 采购request＋attempt出生（023-B-P4-A2） | 独立38函数/68trigger材料、精确ACL与安装catalog；actual APP组合、PB新建/后配、故障及争用限定race通过。完整矩阵、executor及线上profile仍未接 | [材料](../../internal/procurementattemptbirth/materials.go)、[验证](../verification/procurement-attempt-birth.md)、[细图](procurement-attempt-birth.md) |
| 采购候选执行器（A5-S1..S3） | 三根固定ABI、显式Runner/业务适配与只读Observe已实现并限定验证；未知提交不重放，观察不授派发权；无默认启动接线，完整历史专项暂缓 | [协议](../../internal/procurementexecution/query.go)、[Runner](../../internal/procurementexecution/runner.go)、[Observe](../../internal/procurementexecution/observe.go)、[事务验收](../verification/procurement-execution-runner.md)、[观察验收](../verification/procurement-execution-observer.md) |
| 采购历史写入合同（023-B-P4-D1-S） | 共同/账户/成本及PB、81个PP错误（含PP906）、完整ACL/锁图和四域重放读取合同已冻结；关系材料与纯核基础已交，完整受控writer/独立重放/新profile未完成；宽TEXT exact-link RC原语实验通过，685项候选关系未改 | [共同协议](../../specs/023-periodic-products/b-procurement-source-contract.md)、[账户](../../specs/023-periodic-products/b-procurement-account-contract.md)、[成本/request](../../specs/023-periodic-products/b-procurement-cost-request-contract.md)、[精确链接候选](../../specs/023-periodic-products/b-procurement-exact-link-contract.md) |
| 支付资金接缝（022-B2） | 021追加完整支付SQL、第三来源helper、十方向核验与三角色最小权限；真实PG专项通过；订单领域/worker/HTTP现由B3接线 | [021](../../migrations/021_payment_sandbox.sql)、[第三来源](../../internal/billing/funding_sandbox.go)、[角色](../../internal/operations/payment_roles.go)、[冻结合同](../../specs/022-self-service-payments/b2-funding-contract.md)、[B3设计](../../specs/022-self-service-payments/b3-http-ui-contract.md) |
| 应用支付闭环（022-B3） | 订单/通知/安全视图、双manifest/022证明、独立真实worker、2网络/4证据槽、HTTP/UI和main已接线；专项PG/race及两轮真实主进程、最终浏览器整链通过限定本地验收；在途SIGTERM/真实Guard失权独立真实进程补验通过 | [领域与运行](../../internal/payments)、[HTTP](../../internal/server/payment_handlers.go)、[准入](../../internal/server/payment_admission.go)、[启动](../../cmd/moni-aigate/payment_startup.go)、[022](../../migrations/022_payment_runtime_attestation.sql)、[前端](../../web/src/components/PaymentsPage.vue)、[分层证据](../verification/payment-application.md) |
| 来源分配算法与027生产接线 | 原package-private FIFO/finish/逆序refund算法已复用到四个现行资金入口；旧C0历史重放/证明仍冻结，不作前置 | [算法](../../internal/billing/lot_plan.go)、[冻结范围](../../specs/022-self-service-payments/c0-lot-contract.md#12-根冻结纯分配算法切片2026-11-01)、[验证](../verification/funding-lot-planners.md) |
| 独立账本与来源关联纯核验（022-C0-V0-L/T3窄片） | ledger三类原始行十方向大整数检查；新增manual/voucher receipt双向关联core；均不接DB或authority，来源core由固定reader使用，不授全源coverage | [纯包](../../internal/fundinglotverify)、[账本合同](../../specs/022-self-service-payments/c0-verifier-contract.md#12-首个有界实施片-v0-l原始账本行独立纯重放根冻结)、[来源合同](../../specs/022-self-service-payments/c0-source-link-contract.md)、[账本验证](../verification/funding-ledger-rows.md)、[来源验证](../verification/funding-source-links.md) |
| 同RR账本读取（022-C0-V0-R） | 私有caller-owned RR、实际LOGIN、四表窄shape/history与函数解析前置；三表128条keyset至完整EOF后独立核算，保留journal额外事实；原15项真实PG/race与vet专项保留，读取core现与T3共用；该原入口自身不发proof | [reader](../../internal/billing/funding_ledger_read.go)、[共享core](../../internal/billing/funding_ledger_query.go)、[冻结合同](../../specs/022-self-service-payments/c0-ledger-reader-contract.md)、[原验证](../verification/funding-ledger-reader.md) |
| C0离线结构与权限导出 | 固定001–022/DDL/ACL/provision与工具源码；ordinary/sandbox各自before/after，双轮十文件一致、失败DDL清理通过；只生成未审候选 | [生成器](../../scripts/funding-lot-descriptor/main.go)、[冻结窄片](../../specs/022-self-service-payments/c0-schema-check-contract.md#9-根冻结窄片metadata-only-离线-descriptor-生成器)、[元数据证据](../verification/funding-lot-descriptor.md) |
| C0正式静态检查与事务证明 | 固定PG16.15 profile、ordinary五变体/无worker、sandbox三schema八角色；Snapshot/Installation/Runtime三入口与同tx opaque证据，最终leaf真实PG race已通过；不授维护或资金权限 | [API](../../internal/fundinglotcatalog/types.go)、[核验与证明](../../internal/fundinglotcatalog/proof.go)、[固定root](../../internal/fundinglotcatalog/expected_embedded.go)、[细化图](funding-lot-catalog.md)、[冻结合同§10](../../specs/022-self-service-payments/c0-schema-check-contract.md#10-根冻结完整静态检查器的实现与正式期望启用) |
| 独立 APP 完整运行核验（022-C0-R1-B / B-P3） | 原WalletReadV2固定84表/六条映射；新显式V3接128表catalog、87表九算法、12条共用历史映射，保留原事务proof/APP V1三方绑定及30秒界；候选实际验收见记录，无普通main/ready或在线来源钱包接线 | [原编排](../../internal/fundinglotruntime/runtime_compose.go)、[V3入口](../../internal/fundinglotruntime/prefix_compose.go)、[原件绑定](../../internal/fundinglotruntime/runtime_bindings.go)、[共同材料](../../internal/fundinglotprefixcompat/materials.go)、[原细图](runtime-composer.md)、[新细图](periodic-budget-prefix-profile.md)、[原验收](../verification/runtime-composer.md)、[新验收](../verification/periodic-budget-prefix-profile.md) |
| 维护双锁Gate与快照（022-C0-T0/T1） | T0真实PG/race已验；T1私有单次RR、ONLY125/固定catalog stage、总期限及终结状态，历史真实PG/race124终态全PASS；T0/T1历史片不含Permit、main或资金接线 | [Gate](../../internal/maintenancetrust/gate.go)、[身份](../../internal/maintenancetrust/identity.go)、[冻结合同§10](../../specs/022-self-service-payments/c0-permit-contract.md#10-根冻结t0专用连接双session-gate与清理)、[细化图](maintenance-gate.md)、[T0验证](../verification/maintenance-gate.md)、[T1验证](../verification/maintenance-snapshot.md) |
| 固定109表basis / strict v2叶子 | 原二进制basis摘要、metadata前置、严格canonical及旧v1绑定；纯模块不授权限，受保护phase已装配；无在线启动接线 | [basis包](../../internal/fundinglotbasis)、[proof包](../../internal/fundinglotproof)、[basis合同](../../specs/022-self-service-payments/c0-basis-reader-contract.md)、[v2合同](../../specs/022-self-service-payments/c0-proof-v2-codec-contract.md)、[验证](../verification/basis-proof-v2.md) |
| 受保护钱包开账事务 | 同原Permit第八once、pre68/birth/109basis、自持计划、固定writer、strict v2/实际84post及post109比较后唯一提交；库级候选，无正式迁移/CLI/在线运行 | [生命周期](../../internal/maintenancetrust/funding_lots_phase.go)、[编排](../../internal/maintenancetrust/funding_lots_run.go)、[写入](../../internal/maintenancetrust/funding_lots_writer.go)、[proof](../../internal/maintenancetrust/funding_lots_proof.go)、[合同](../../specs/022-self-service-payments/c0-protected-init-phase-contract.md)、[验证](../verification/protected-init-phase.md) |
| 最小旧数据投影 / 纯开账规划 | 原68表一致Facts到九组深复制原件；独立来源与ledger校验、确定ID开账写集；无DB stamp/epoch/proof/写权 | [投影](../../internal/fundinglotscan/seed_projection.go)、[规划](../../internal/fundinglotinit/types.go)、[合同](../../specs/022-self-service-payments/c0-init-planner-contract.md)、[验证](../verification/init-planner.md) |
| 真实维护授权（022-C0-T2） | 同原Snapshot发行一次Permit；实际身份、完整history/前驱、新鲜停服及仅Init账户锁；T2专库专项通过，不授资金写入 | [Attest/Verify](../../internal/maintenancetrust/permit.go)、[冻结合同](../../specs/022-self-service-payments/c0-authority-contract.md)、[T2证据](../verification/maintenance-authority.md) |
| 受控维护读取与五个局部reader（022-C0-T3） | ReadLease、封闭codec、完整Rows生命周期、原authority入口/出口重核；固定五reader为ledger、PB、manual/voucher、sandbox capture直接关联及采购；其中采购有五项局部摘要；本行五类scope不提供全来源coverage/basis/epoch，生产CLI仍未实现 | [lease](../../internal/maintenancetrust/lease.go)、[Rows](../../internal/maintenancetrust/lease_rows.go)、[codec](../../internal/maintenancetrust/lease_codec.go)、[集成包](../../internal/maintenancescan)、[manual/voucher reader](../../internal/billing/funding_source_read.go)、[sandbox reader](../../internal/billing/funding_source_capture_read.go)、[采购reader](../../internal/billing/procurement_attempt_read.go)、[采购历史reader](../../internal/billing/procurement_command_read.go)、[历史读取合同](../../specs/022-self-service-payments/c0-procurement-history-read-contract.md)、[命令观察合同](../../specs/022-self-service-payments/c0-procurement-command-contract.md)、[成本消息合同](../../specs/022-self-service-payments/c0-procurement-cost-journal-contract.md)、[账本core](../../internal/billing/funding_ledger_query.go)、[纯核验core](../../internal/fundinglotverify)、[PB core/guard](../../internal/periodicbudget/verifier_maintenance.go)、[采购预算合同](../../specs/022-self-service-payments/c0-procurement-budget-contract.md)、[attempt合同](../../specs/022-self-service-payments/c0-procurement-attempt-contract.md)、[sandbox窄合同](../../specs/022-self-service-payments/c0-sandbox-capture-link-contract.md)、[T3租约合同](../../specs/022-self-service-payments/c0-read-lease-contract.md)、[采购验证状态](../verification/procurement-budget-maintenance.md)、[此前来源reader证据](../verification/funding-source-links.md)、[T3历史专项](../verification/maintenance-read-lease.md)、[T3集成记录](../verification/maintenance-read-lease-integration.md) |
| 退款v2纯协议（022-C1-P） | v1已验capture只读桥、严格六种DTO、四摘要域与三用途HMAC、不可变opaque；独立Python向量及race/vet/fuzz通过，无运行接线 | [纯包](../../internal/paymentrefundproto)、[精确合同](../../specs/022-self-service-payments/c1-protocol-v2-contract.md)、[独立向量](../verification/payment-refund-v2-golden.json)、[验证](../verification/payment-refund-protocol-v2.md) |
| 退款v2本地模拟（022-C1-M） | 隔离mock overlay已通过命令/查询canonical、终局fact、累计上限/并发、冲突、not_seen/in_progress和immutable query专项；仍未接入普通runtime、签名HTTP/UI、C1-S生产SQL或钱包Q/F资金效果 | [协议输入](../../internal/mockpsp/refund_input.go)、[仓储](../../internal/mockpsp/repo_refunds.go)、[集成专项](../verification/payment-refund-c1-m.md)、[schema资源](../../internal/paymentrefundschema)、[模拟合同](../../specs/022-self-service-payments/c1-m-mock-contract.md)、[SQL候选](../../specs/022-self-service-payments/c1-m-mock-schema.sql) |
| 通用向量计量纯层（024-B0-P） | 闭合八维、两侧完整schema绑定、有理率总和一次ceil、上界/actual区分、规范摘要和旧token等价adapter；专项race/vet/fuzz通过，尚未被网关运行模块调用 | [纯模块](../../internal/metering)、[冻结合同](../../specs/024-extension-platform/b0-pure-contract.md)、[证据](../verification/metering-vectors.md) |
| 统一计量共同值域（028-U阶段1） | current-only 空库基线已落地两维文本 schema、profile/计划/报价/观察/终态向量；发布 operation、catalog/routing/billing 复验、报表/采购读端、客户R/结算/capability/route complete guard、受限 APP 六协议链和十类 guard 逐项 PostgreSQL 证据已汇合。全局发布事实按合同不含 tenant_id，租户事实具备跨租户/跨 request-attempt/权限/回滚负控；完整当前 MVP gate 已通过 | [当前细图与边界](unified-metering.md)、[共同合同](../../specs/028-unified-metering-media/u-domain-contract.md)、[存储草案](../../specs/028-unified-metering-media/u-storage-contract.md)、[阶段任务](../../specs/028-unified-metering-media/tasks.md) |
| 采购资金 | 平台共享账户、永久凭据绑定、累计预算、逐attempt预占、未知占用、双人更正与人工观察 | [procurement](../../internal/procurement)、[采购账务](../../internal/billing/procurement.go)、[019合同](../../specs/019-procurement-accounts/contract.md)、[014迁移](../../migrations/014_procurement_accounts.sql) |
| 运维与安全 | 最小数据库角色、实例 advisory lock、恢复闸门、密钥轮换 | [operations](../../internal/operations)、[security](../../internal/security)、[telemetry](../../internal/telemetry)、[config](../../internal/config) |
| 自助身份 | 邮箱证明后最小权限开户、当前MFA下恢复密码、全部会话撤销、加密邮件队列/有界投递与清理；默认关闭注册与邮件 | [身份事务](../../internal/identity/self_service.go)、[匿名HTTP](../../internal/server/self_service_handlers.go)、[outbox](../../internal/identity/mail_outbox.go)、[worker](../../internal/mailworker/worker.go)、[SMTP](../../internal/maildeliver/smtp.go)、[021合同](../../specs/021-self-service-identity/contract.md) |
| 站内经营告警（024-A，限定本地验收通过） | 四个固定来源、规则CAS、共同确认、不可变历史及观察新鲜度；默认关闭评估 | [领域](../../internal/alerts)、[worker](../../internal/alertworker/worker.go)、[HTTP](../../internal/server/alert_handlers.go)、[准入](../../internal/server/alert_admission.go)、[019迁移](../../migrations/019_operations_alerts.sql)、[精确合同](../../specs/024-extension-platform/a-contract.md)、[验证范围](../verification/operations-alerts.md) |
| 控制台 | 渠道/模型/别名/成本经营、客户 Key/钱包/账单、六协议 Playground | [web/src](../../web/src)、[别名组件](../../web/src/components/ModelAliases.vue)、[别名 wire](../../web/src/model-aliases.ts)、[路由](../../web/src/router.ts)、[路由编辑器](../../web/src/components/RouteEditor.vue)、[成本编辑器](../../web/src/components/CostEditor.vue)、[成本编辑状态与金额合同](../../web/src/cost-aware-routing.ts)、[内嵌入口](../../web/embed.go) |
| 数据演化 | 追加 SQL、嵌入摘要校验；服务角色不执行迁移 | [migrations](../../migrations)、[角色配置](../../deploy/init-roles.sh) |
| 架构同步 | 内容清单、文档链接与完整性检查、显式复核历史 | [检查器](../../scripts/check-architecture)、[开发约定](../../AGENTS.md) |

### C0离线结构与权限候选

[元数据生成器](../../scripts/funding-lot-descriptor/main.go)只操作固定专用测试库中的随机schema和四角色，不接入普通main或资金事务。它先由原迁移/provision安装001–022，再安装固定候选C0 SQL/ACL；ordinary和sandbox分别导出完整before/after，原函数正文逐字节保留，结构依赖和ACL依赖分别编码。两轮独立安装的十个文件一致，资源精确清理及故障DDL清理通过；输出均标为`unreviewed_descriptor_candidate`，不是正式expected，也不发行InstallationProof、epoch或RuntimeProof。[证据](../verification/funding-lot-descriptor.md)记录固定来源、摘要和实际验收范围。

C0新增16表及41函数，表/列数据权限和函数EXECUTE对projector/PUBLIC为零；显式`fl_source_proof`及其数组对projector/PUBLIC的有效USAGE为零。PG16自动生成的16个table row type及16个数组保留默认USAGE，projector有效USAGE为true且无grant option；类型USAGE不授予表SELECT或函数EXECUTE。正式checker精确核这34个type的owner、raw/default ACL、有效权限及依赖，不能用“全部type零权”替代。当前资金、数据模型和运行角色未应用这些候选对象。

### C0正式静态检查与事务证明

[`fundinglotcatalog`](../../internal/fundinglotcatalog)已实现[冻结合同§10](../../specs/022-self-service-payments/c0-schema-check-contract.md#10-根冻结完整静态检查器的实现与正式期望启用)。固定root由ordinary五种形态各两轮独立安装、完整sandbox两轮及根独立来源/差异审阅形成；声明期嵌入，初始化只做静态SHA/严格解析，运行不从live DB更新expected。旧导出器及原001–022/ACL/provision pins保持不变。[变体证据](../verification/funding-lot-variants.md)、[完整peer证据](../verification/funding-lot-catalog-peers.md)与[collector证据](../verification/funding-lot-catalog-collector.md)分别记录实装、元数据、角色和解析层验收，最终出口见[正式checker汇总](../verification/funding-lot-catalog.md)。

接口继承调用方RR；Snapshot可RO/RW，Runtime仅actual选定LOGIN的RO，Installation仅增加发行时全空。真实认证身份、配置/实际TCP endpoint、DB/schema/owner/角色OID、具体wrapper/Conn/PID/backend_start/top xid在前后重核；Installation.Catalog返回新wrapper避免调用方赋值篡改empty证据。五秒覆盖发行全调用；原节点/类型I/O/其他执行对象先预检，再有界逐record采集，依赖multiset的raw/distinct上界分别从固定root得出。失败固定错误、零证明，不控制事务或改权限。

普通APP/projector与sandbox五runtime均禁止数据库CREATE及三类database grant option；PUBLIC默认CONNECT/TEMPORARY可保留，不能从namespace权限推断DB边界。类型默认USAGE和十组跨域负权分别核。当前expected只认证专库PG16.15/initdb catalog-profile，plpgsql language OID14038及C/default collation环境已记录；任意PG16/1Panel安装需后续独立profile或受审符号绑定，不自动接纳未知OID。该模块未发Permit/epoch/完整RuntimeProof，没有修改普通资金链或长期预览。

最终完整leaf race217.140秒通过，47个顶层测试、176场景PASS、3个独立capture/diagnostic/export在本命令skip；原五秒预算保持。前两轮真实预算失败与查询等价优化保留在[汇总证据](../verification/funding-lot-catalog.md)，独立清理审计确认本片角色/schema/随机DB/backend全部归零、public与database ACL未变。metadata-only observer保留DTO验证，公开issuer以同一完整已认证variant的Schema/Roles逐节点精确比较承担actual封闭校验，无公开skip口。

### 维护双锁Gate与单次快照

[Gate](../../internal/maintenancetrust/gate.go)与[非权威身份预检](../../internal/maintenancetrust/identity.go)按[根冻结T0](../../specs/022-self-service-payments/c0-permit-contract.md#10-根冻结t0专用连接双session-gate与清理)实施。专用连接不从pool借还；取得前、每次明确true及释放前后核本PID的完整advisory集合。入口共用父期限与30秒的较早值；只有明确false每50ms轮询，失回复不重发或补偿解锁。Close使用独立最多5秒，401→402明确成功并最终无锁；异常立即封闭socket registry、关闭真实底层连接，再有界清理pgx，防其异步取消晚到dial漏关。副本共态、busy拒绝及首次cleanup结果保持幂等。

Acquire本身仍不发BEGIN。T1按[根冻结生命周期](../../specs/022-self-service-payments/c0-snapshot-lifecycle-contract.md#10-根冻结范围与尚未开放的能力)建立唯一顶层RR，rawTx/Conn/context不导出；固定SET后Init第一条SELECT之前一次取得ONLY125全局C序SRE。唯一内置catalog stage保留原五秒issuer预算，stage全程独占；总期限watcher只标失效并立即关原始socket，不并发pgx。Commit/Rollback/Close保留Committed/RolledBack/Unknown/Abandoned及首次结果。账户行锁由T2在完整认证后执行，T1历史范围不含账户业务SELECT、Permit或epoch。sandbox真实super/datdba身份、可信manifest与[完整v1前驱](../../specs/022-self-service-payments/c0-predecessor-contract.md)由T2认证，T3在其原Permit上发行ReadLease与五个局部结果；独立完整来源及后续初始化仍待完成。T0/T1历史验收保留原范围，T1真实PG/race115.412秒、46顶层/124终态全部PASS，见[历史验证](../verification/maintenance-snapshot.md)，当前细节见[维护架构](maintenance-gate.md)。

### 同RR原始账本读取

[私有reader](../../internal/billing/funding_ledger_read.go)保持调用方的Repeatable Read事务、连接、backend、top xid、DB/schema及真实LOGIN身份；既不提交，也不取得维护或资金许可。它先核四表的permanent heap/owner/RLS/继承、所用builtin列和单列主键，再核history表解析与helper两个函数名的完整搜索路径重载集合，拒绝同名/default/variadic覆盖后才调用原迁移helper。

三张账本表分别显式投影、128条C序keyset至真实EOF；完整收集后只调用独立`fundinglotverify.CheckLedgerRows`一次。额外journal原列保留在同snapshot，不以JOIN过滤孤儿行，不以逐页AND代替全局算术。100000行/16MiB是整份逻辑输入硬界，30秒为全部读取共用deadline；私有RR入口失败仍返回原四个固定错误及整个零snapshot。T3[独立维护集成](../../internal/maintenancescan)经真实ReadLease调用同一[读取core](../../internal/billing/funding_ledger_query.go)，入口前置由原T2承担，Require与固定算法成功并正常Finish后才保存私有snapshot和ScanProof。领域窄query/rows接缝及算法只返回不可信事实，不接受Permit/ScanProof或外部报告，不发行authority。成功摘要仍仅`supplied_ledger_rows`，不声称全部来源/Key/采购/周期/支付/lot图已核验。

### 独立本地支付沙箱（022-B0）

`moni-payment-sandbox`运行模拟器或接收器；它们保留独立装配。B3另将普通网关连接到同一专用mock API，使用新的APP/worker证明与独立受限worker；两种运行链路分别验收。离线QA使用专用127.0.0.1:55439/moni_test建三个随机schema：应用克隆、mock、receiver，及B0七个无membership的owner/runtime/projector角色；B3离线应用QA另增第八个真实worker LOGIN。mock/receiver各自实际LOGIN只读写自己的schema；它们不能访问应用资金或对方业务表，应用/投影角色也不能进入沙箱schema。离线installer会沿真实人工双审与投影建立非空资金基线，所有专项前后逐字段摘要比较；这不是在线PSP入账。

离线支付 QA 初始化只给 APP 和投影角色授予应用 schema 内 invoker 函数的执行权。仅由触发器调用的 definer 函数继续禁止运行角色直调。B3 再通过 `ProvisionFor` 恢复支付域的精确授权矩阵。

启动先验证私有文件、DSN、数据库/schema/角色OID、精确静态catalog inventory、最小权限、不可变marker/key摘要，再取得独占ownership；失败前不打开listener。运行时fresh Guard失败永久fence并取消服务。模拟器API与QA control分别认证并有独立准入；receiver仅接受固定路径的exact raw HMAC通知。签名密钥、nonce、token、DSN不进入日志或持久安全回执。关闭先取消并排空HTTP、事务与两个回调槽，再释放ownership。

两个回调槽的进程内`ClaimDue + Prepare`预IO阶段由互斥锁串行，避免一个槽提交claim并释放gate后，另一个槽的迟到候选立即占用该事件Prepare gate。外部连接造成的真实gate竞争仍返回`ErrDeliveryDeferred`并保留原lease至到期，不重发同claim或提前释放；互斥锁在HTTP前释放，两个网络槽仍可并发发送。`TestPostgresCallbackRunnerClaimPrepareSerializesSlots`以owner-only fixture触发器确定性阻塞首个Prepare，并以`TryLock`证明互斥在实际Prepare期间未释放，释放后原deferred lease不变；`TestRepositoryDeliveryPGPrepareContentionPreservesLease`继续证明外部竞争不改原租约/attempt或制造IO证据。

```mermaid
sequenceDiagram
    participant Q as 离线QA/测试客户端
    participant M as 独立mock API/control
    participant D as mock专用schema
    participant R as 独立receiver
    participant I as receiver专用schema
    Q->>M: 固定命令ID checkout / capture control
    M->>D: canonical命令/永久回执/订单/effect同tx
    D-->>M: COMMIT确认
    M-->>Q: 原始持久回执
    M->>D: 空槽claim一条/代际/60秒租约/签名身份
    D-->>M: claim COMMIT确认
    M->>D: 独立Prepare / fault消费 / fresh校验
    Note over M,R: 释放全部业务锁与事务后才发送；最多2个HTTP在途
    M->>R: 固定loopback通知+raw HMAC
    R->>I: 同tx DB时刻验签/inbox+receipt或conflict
    I-->>R: COMMIT确认
    R-->>M: 202新回执 / 200原回执 / 409冲突
    M->>D: 仅安全ACK data或受控失败分类/代际CAS
    Note over Q,I: 没有应用钱包写入；未知COMMIT/发送不确定不得立即重发effect
```

mock的16张自有表分为环境/版本/key、命令/processing/results、订单/transition/capture、永久query、control/fault以及notification/delivery/attempt/observation；receiver六表是环境/版本/key、inbox、receipt和conflict。canonical业务体及回执不可变；target session gate先于merchant/行锁，网络不持锁。过期租约与退避可恢复通知投递；每次实际claim消耗次数，第20代转review并保留迟到证据，禁止第21代。这些代码规则的真实长程与崩溃覆盖按[验证记录](../verification/payment-sandbox.md)分别标注，不将短PG或SQL checkpoint当作完整运行验收。

<!-- architecture:protocols -->
## 现行资金来源与钱包开账（027）

023正式迁移新增六张来源表及开账原件；[运行 helper](../../internal/billing/lot_runtime.go)在 `ApplyFundingTx`、`Reserve`、`finish`、`ApproveRefund` 原事务内维护来源。来源FIFO、结算沿原分配收费/释放、消费退款逆原收费边，不恢复Key/周期已消费额度。数据库对事件、余额、分配、journal、账户及租户复合FK建立约束；角色/函数在启动前只读验证，支付worker不获人工/券/开账读取权。[明细架构](wallet-sources.md)列出数据、锁序、API、权限与故障边界。

开账是停服后owner通过 `open-wallet` 向未使用空钱包显式导入非现金初始余额；同业务意图重读原件，不改造旧历史。`check-wallet-sources` 与平台核对为5秒RR只读观察，不修钱。023拒绝已有金融历史/非零余额；已有开发库保留，当前版本使用独立新库。此决策不增加旧余额导入、旧退款或双模型兼容路径。

来源回执/筛选与累计摘要统一覆盖六类来源，必填`manual_bonus_amount`、`manual_unknown_amount`和`wallet_opening_amount`；来源余额五桶和原件累计分别展示，不将开账计为销售收入。034.2增加独立`wallet_requests`、追加式`wallet_operator_settings`、成对人工来源及同单付费优先FIFO，详见[034.2合同](#0342-角色付款基准独立申请与成对来源)与[资金来源明细](wallet-sources.md)。通用查询DTO输出UTC并保留精度和分页instant，前端保持严格UTC解析。

隔离研究只修正原001–022材料及历史helper的固定基线身份，不接受023或新增proof/profile，也未进入serve。旧descriptor继续对当前迁移/provision漂移拒绝；旧checkout镜像正例及其变异矩阵不再作为当前测试，其覆盖边界缩减与首轮失败保留在本片记录。

## 对外协议与产品能力

正式渠道目标已明确为OpenAI/Codex、Claude、DeepSeek、Gemini、GLM及硅基流动等第三方平台，逐渠道profile、采购费率和实际用量认证范围见[接入计划](../design/provider-qualification-plan.md)。当前协议实现不等于这些平台所有模型已获可售认证。

所有推理入口使用客户 API Key。Console session 不等价于客户推理授权；Playground 使用客户自己输入的 Key。有效模型权限是“平台启用与能力 profile ∩ 租户授权 ∩ 成员授权 ∩ Key 范围”，并叠加来源地址、地域、期限、预算和运行限额。

| 协议 | 入口 | 当前范围与计费 |
| --- | --- | --- |
| OpenAI Chat | `POST /v1/chat/completions` | 文本 JSON/SSE；基础客户端函数工具转发与按 index 的分片展示；stop/length/tool_calls/content_filter 终态；输入/输出 token |
| OpenAI Responses | `POST /v1/responses` | 文本与基础函数工具；输入/输出 token |
| Anthropic Messages | `POST /v1/messages` | 文本与基础工具；输入/输出 token |
| OpenAI Embeddings | `POST /v1/embeddings` | 非流，受界限的批量输入；仅输入 token |
| Jina Rerank | `POST /v1/rerank` | token 计费的非流检索重排；仅输入 token |
| Gemini native | `POST /v1beta/models/{model}:generateContent` / `:streamGenerateContent` | 无状态纯文本 JSON/SSE；thinking 计入输出，cache 是输入子集 |
| 图片生成 MVP | `POST /v1/images/generations`、`GET /v1/images/generations/{id}` | 受限 inline PNG；当前走 media profile、wallet reservation/settlement、artifact persistence 和 mock adapter |

模型列表为 `GET /v1/models`。协议由显式发布的 profile 决定，模型上架不代表它的任何任意参数或端点都可以透传。当前不是全部 SDK/供应商认证：托管工具、多模态、Realtime、Gemini 工具和其他计费方式仍在后续范围。协议约束见[009 检索](../../specs/009-retrieval-protocols/spec.md)、[010 Gemini](../../specs/010-gemini-native/spec.md)及[provider 类型](../../internal/provider/types.go)。

<!-- architecture:request -->
## 一次请求怎样经过系统

```mermaid
sequenceDiagram
    participant C as 客户应用
    participant S as server / identity
    participant K as catalog / PostgreSQL
    participant B as billing / PostgreSQL
    participant R as routing
    participant U as provider / 上游
    participant W as 恢复与投影 worker
    C->>S: API Key + 协议请求 + 幂等身份
    S->>S: 鉴别 Key、来源/期限、平台/租户速率
    S->>K: AuthorizedModel 读取授权模型、profile 与路由 revision
    K-->>S: 模型权限、profile 与路由版本
    S->>S: Parse 校验协议与输入/输出硬界
    S->>K: CandidateSnapshot 读取路由绑定、CostQuote与P0质量预过滤
    K-->>S: 候选与报价快照
    S->>R: NewPlan 冻结候选与报价，尚未选择渠道
    R-->>S: 冻结的路由 plan
    S->>S: acquireKeyRuntime 获取最新 Key 运行许可
    S->>S: admission.acquire 等待准入队列
    S->>B: T0 Reserve（售价、周期准入、钱包预占；P0另冻付款/FX/执行快照）
    B-->>S: 持久请求 + reservation
    S->>R: plan.Start 实际筛选/比价，获取渠道/凭据双容量租约
    R-->>S: 完整版本身份、CostQuote 与解释
    S->>B: RecordAttempt（报价冻结、采购U预占、P0请求累计成本复核）
    S->>B: PrepareDispatch，全部锁后复核三scope/时限/报价及P0商品/质量/累计门禁，提交 sending
    B-->>S: 持久发送授权
    S->>S: 事务外再检查实例 Guard
    S->>U: 事务外发送；legacy最多两次安全 attempt，P0服务端固定一次
    U-->>S: JSON / SSE + 最终 usage
    S-->>C: 流式内容；成功终态等待财务完成
    S->>B: T1.9 固化终结证据；采购held转spent或保留unknown
    S->>B: T2 唯一结算 / 释放 / 待核对；P0收费分支固定全额消费原预占
    B-->>S: 资金结果
    S-->>C: 成功终态或可查询的失败
    W->>B: 客户恢复与独立采购恢复；消费 outbox 更新统计
    Note over W,U: 恢复与投影绝不重发模型生成
```

`Reserve`、`RecordAttempt` 和 `PrepareDispatch` 是数据库内的最新准入检查点；撤权、来源策略、Key 范围/期限、渠道启停与凭据撤销不能只依赖请求开始时的缓存。`PrepareDispatch` 提交 `sending` 是允许发送的边界，之后的限制不能追溯撤回已在途请求，也不能阻止其财务收尾。[短阶段调度](../../internal/server/admission_queue.go)和[派发读取批次](../verification/dispatch-read-batches.md)优化只减少往返，不省略这些锁和新快照。

032 在 Reserve 后增加可选的精确缓存分支：仅不可变路由版本显式开启、非流式、无工具且规范请求摘要匹配时读取同租户缓存。命中通过 [`RecordCacheFinalization`](../../internal/billing/cache.go) 和原 `Settle` 完成同价唯一结算，没有 attempt/event/采购预占；未命中才进入原 attempt 循环。命中响应的本地写失败沿既有交付事实处理，后台清理只删除过期缓存行。

默认 `manual/allow` 且没有采购单价上限的路由，按渠道优先级/权重与健康/容量选择渠道。018 增加可选采购比价与硬单价门禁，详细规则见下文。然后在渠道的不可变凭据池中按成员权重/容量选择凭据；增加池成员不会额外扩大渠道的业务权重。已选择的渠道版本、池 revision、凭据、精确上游模型与采购报价写入 attempt。最多两个生成 attempt；仅在已证明无消费且满足策略时换渠道，未知消费、已经输出或同渠道换 Key 都不能触发重放。

健康动作按 [043 修正案](../../specs/043-circuit-health-attribution/spec.md) 修正失败到 rest 的映射：渠道级熔断键仍为 `channel+上游模型`；裸 5xx 在 60 秒窗口内被同键另一个凭据以相同失败类+相同上游状态码复现、且该键近 5 分钟有可信成功时判定为请求的错，撤回配对计数且不施加 rest（[`attributed`](../../internal/routing/routing.go)，跨请求配对是 032「不同渠道换 Key」合同下的结构适配，magpie 原型为同请求两账号）；429 冷却下沉为 `channel+上游模型+凭据` 成员级（[`CredentialCooldown`](../../internal/routing/routing.go)、`credential_cooldown` 已登记路由决策与回放白名单）；上游 529 归类 `overloaded`，固定 30 秒短休、不计爬梯、不持久化。全部进程内、重启清空；归因只撤回健康动作，不改变 `Consumption` 重试资格与对外错误码。故障注入矩阵见 [`gateway_health_attribution_integration_test.go`](../../internal/server/gateway_health_attribution_integration_test.go)。

上游错误按显式机器码区分请求级与 binding 级影响。032 起，`model_not_found`、`model_not_available`、`unsupported_model` 与 `context_length_exceeded` 都可写入 `route_binding_isolations`；上下文超限不计内存渠道故障，但按冻结矩阵持久隔离对应 binding。裸状态码或人类可读消息仍不能触发 binding 隔离；相关分类与跨租户回归见 [`internal/provider/classification.go`](../../internal/provider/classification.go)、[`internal/server/gateway.go`](../../internal/server/gateway.go) 和 [`binding_isolation_integration_test.go`](../../internal/server/binding_isolation_integration_test.go)。

请求幂等和财务幂等各自持久化。提交结果未知时不得以“没收到响应”为由重试网络请求。客户取消、连接中断和 SSE 尾包丢失必须保留消费可能性，不能直接当成免费成功或零成本。

### 客户资金与上游成本

客户售价固定在请求的零售版本快照中，与最终选到哪个渠道无关。T0 在一个事务内冻结钱包与 Key 可用额度，写请求、reservation、平衡分录和恢复/outbox 依据；T2 只使用可信最终 usage，并以原始预占为上限结算、释放剩余。客户钱包、售价、Key 额度与客户周期预算采用 COIN 微币整数，不用浮点数累计；供应商成本与采购预算仍为 CNY 微元，付款法币使用独立 `FiatMoney` 类型，不与微币隐式互赋。

成本按每一次已准入 attempt 保存：`channel + upstream_model + effective_at` 命中的成本版本、输入/输出每百万 token 单价，以及 `contract/invoice/unknown` 依据。已知最终用量才能核算可能消费的请求；缺价格或缺用量必须保持 unknown，不能记为零。已明确 `not_sent` 或满足供应商无消费合同的 `rejected` 证据可以确认为零成本，不能与未知消费混淆。平台可以追加幂等成本修正，修正不会改变零售价格、客户钱包或原始事实。[成本接口](../../internal/server/reports.go)、[成本与证据逻辑](../../internal/billing/evidence.go)、[平台成本查询](../../internal/billing/query.go)。

仍可能消费但没有可信最终量的请求进入待核对。数据库时钟和行锁控制 24 小时硬截止：届时仍未结算则释放客户冻结；晚到证据只能补充平台成本，不能自动再扣客户。退款追加补偿分录，累计不超过原消费，不重置 Key 已消费数。[恢复](../../internal/billing/recovery.go)、[结算](../../internal/billing/settle.go)、[财务审批](../../internal/billing/orders.go)。

### 034.1 虚拟币单位边界

[`current_004_virtual_coin_units.sql`](../../migrations/current_004_virtual_coin_units.sql) 将客户 `journals`、`funding_receipts` 与 `price_versions` 的外层 `currency` 改为 `COIN`，金额和费率数值不缩放；`cost_versions`、采购观察、供应商成本和支付法币事实继续使用 CNY。计量 canonical、历史请求快照和 `TextRates.currency` 刻意保留冻结的 CNY 规范化标签，不能把它与零售外层币种混为一谈。迁移只追加，先移除旧 CHECK 再回填并添加新 CHECK，显式暂停/恢复不可变及 deferred 来源校验触发器，支持非超级用户的 schema owner。

[`current_005_immutable_pricing_history.sql`](../../migrations/current_005_immutable_pricing_history.sql) 在同一升级事务中恢复 current_004 曾改写的历史 pricing operation 与审计原字节，不保留其存储列。[`pricingOperationSQL`](../../internal/catalog/pricing_commands.go) 验证原始 CNY 指纹后在读取时投影 COIN 的当前指纹与结果，历史原件不再改写；`pre_coin_input_fingerprint` 仅作为原 operation 的迁移证明，供浏览器持久化的原 operation ID 做严格只读恢复，不提供旧 DTO 或第二套历史事实。支付 SKU/订单的 `amount` 使用 [`billing.FiatMoney`](../../internal/billing/fiat.go)，钱包到账 `wallet_credit_amount` 使用 `billing.Money`，处理器内部同样分型。控制台分开显示币、付款法币和采购成本；026 经营窗口报表的付款基准与同币种毛利留到 034.5，不在本片混合改写。实际存量升级、原 operation 重放、角色边界及前端验证见[034.1 验证记录](../verification/034-coin-units.md)。034.1 的验证不覆盖后续分片；当前 034.2、034.3 与 034.3b 见下节。

### 034.2 角色、付款基准、独立申请与成对来源

[`current_006_paired_wallet_sources.sql`](../../migrations/current_006_paired_wallet_sources.sql) 将充值单限定为 `pending/approved`，增加制单、申请、审批角色字段和 `paid/grant/unknown` 付款基准。`paid` 必须同时记录 `FiatMoney` 与法币币种，纯赠送和未知基准的法币字段必须为 NULL；`amount`、`bonus_amount` 分别受 1e12 微币硬上限约束。receipt/lot 的来源与退款资格组合、直接 SQL guard 和 Go 写入口使用同一封闭集合，人工现金来源为 `manual_credit/cash_original`，赠送、未知、兑换券和开账不可现金退款。

同一 `paid` 充值可写 `manual_credit` 与 `manual_bonus` 两个 receipt、两个独立 journal operation 和对应 lot；纯赠送只写 bonus，未知只写 `manual_unknown`。`wallet_credit_pair_valid` 在 COMMIT 前核对成对数量、金额、主 journal、法币字段与时间关系，缺任一来源整体回滚。赠送时间为 `max(clock_timestamp(), paid_created_at + 1µs)`，因此同单先消耗付费来源，跨单仍按 FIFO；审批重放只读取并复核原来源，不补写第二套事实。[充值制单](../../internal/billing/orders.go)、[成对入账](../../internal/billing/credit_funding.go)、[输入边界](../../internal/billing/credit_input.go)。

[`wallet_requests`](../../internal/billing/wallet_requests.go) 是独立的客户申请，不是充值单或钱包事实。`open/linked/closed` 中前两种状态均无钱包效果；财务在同租户 `topup/open` 申请上制单时，同事务继承 `requested_by` 并回填唯一 `linked_order_id`，审批入账同事务关闭申请。每租户最多 20 个 `open+linked` 申请，数据库 guard 对直接 SQL 同样执行上限、身份和状态约束；`cash_refund` 在 034.4 前只能创建或关闭，不能关联。客户接口为 `GET/POST /api/wallet/requests` 与 `POST /api/wallet/requests/:id/close`，平台使用 `GET /api/platform/wallet-requests` 和对应 close；现有充值创建增加可选 `request_id`，没有旧的 `credit_orders.requested` 兼容路径。[HTTP](../../internal/server/wallet_request_handlers.go)、[客户组件](../../web/src/components/WalletRequests.vue)。

`wallet_operator_settings` 以追加版本保存单人运营开关，初始为 true。`GET/PUT /api/platform/wallet-operator-settings` 仅 admin；PUT 要求近期再认证、CSRF、规范 `operation_id`、正整数 `expected_revision`、理由和显式二次确认。服务事务以 advisory lock 串行化 CAS，设置与审计同时提交，同操作同内容返回原版本，异内容或过期版本拒绝；应用角色只有 SELECT/INSERT，UPDATE/DELETE 由权限和不可变触发器共同拒绝。开关只在批准时快照到钱包单据，只有双方均为 admin 的自批才写 `single_operator_exception`，其他业务域不继承例外。[设置服务](../../internal/billing/operator_settings.go)、[设置 HTTP](../../internal/server/operator_settings_handlers.go)、[管理员面板](../../web/src/components/WalletOperatorSettings.vue)。

当前应用、worker、projection 的数据库表/列/函数权限由[版本化角色核验](../../internal/operations/payment_roles.go)严格检查；离线历史 schema 只允许缺失的 034 表和函数跳过，当前 schema 不存在缺失表回退。034.3 与 034.3b 见下节；034.4 现金退款、034.5 报表展示和 034.6 约合/显示名仍属后续分片，不在本节点宣称完成。专项与最终分组结果见[034.2验证记录](../verification/034-2-paired-wallet-sources.md)。

### 034.3 五桶会计与静态退款事实

[`current_007_refund_buckets.sql`](../../migrations/current_007_refund_buckets.sql) 为 lot 余额增加 `refund_held_amount/retired_amount`，为事件增加 `delta_refund_held/delta_retired`，并新增独立租户 `REFUND_HELD` 账户。守恒扩展为 `available + held + consumed + refund_held + retired = issued`；存量行和两个新 delta 均为零，既有 funding/reserve/finish/consumption-refund 仍要求新 delta 为零。现有 Go 写路径只更新旧三桶，SELECT 读取并保留新桶，034.3 不向应用或 worker 授予新桶 UPDATE。

静态 `cash_refund_orders` 只用于会计校验，应用角色只有 SELECT，不提供订单写入口、状态迁移服务、币价读取、现金退款 HTTP/控制台或告警。每个迁移使用独立非零规范 UUID 作为 journal operation，订单 ID 仅作 reference 与事件外键；`funding_lot_events.refund_order_id` 对旧 kind 必须为 NULL，对三种退款 kind 必须非空，且 `(refund_order_id,kind)` 唯一。`refund_hold/cash_refund_hold`、`refund_retire/cash_refund_retire`、`refund_release/cash_refund_release` 各有精确 delta、两条账户行、订单状态与 journal pointer；retire/release 必须引用同订单同 lot 同金额的更早 hold，且只允许 `paid+cash_original` 来源。

`wallet_cash_refund_order_valid` 在 deferred root guard 中校验 requested 无事实、approved/transfer_executed 只有 hold、completed 为 hold+retire、cancelled/failed 为无 hold 或 hold+release，避免退休与释放共存、孤儿订单和独立第二事实源。订单业务身份不可改、不可删除。`wallet_cash_refund_journal_valid` 校验独立 operation、journal kind/reference、订单 pointer、两条账户行和事件闭环；`FUNDING_CLEARING = Σ delta_retired` 只对 retire 生效。[静态订单校验](../../migrations/current_007_refund_buckets.sql)、[guard fixtures](../../internal/billing/refund_buckets_integration_test.go)。

[`lockAccounts`](../../internal/billing/store.go) 和 journal 投影把 `REFUND_HELD` 作为非负租户账户按 ID 初始化/加锁。五桶纯投影、文本和媒体 Reserve/Finish、消费退款保留原分配与零新 delta，Reserve 仍只按 `available_amount>0` 选源。[来源运行投影](../../internal/billing/lot_runtime.go)、[媒体投影](../../internal/billing/media.go)、[账户投影](../../internal/billing/journal_batch.go)。

`check-wallet-sources` 将本金、五个事件前缀和、journal kind、REFUND_HELD 账户与来源汇总纳入 `balanced`，保留 034.2 的 pair 检查；错误计数只报不一致，unknown 总额继续由资金来源摘要单列。逐来源接口和[前端 DTO](../../web/src/wallet-sources.ts)增加 `refund_held_amount/retired_amount` 并验证五桶守恒，Wallet 顶部余额构成和“退款处理中”汇总仍归 034.5。验收范围与分组结果见[034.3验证记录](../verification/034-3-refund-buckets.md)；034.3b 见下节，034.4 生产现金退款状态机不在前两片能力内。

### 034.3b 币价版本与付费来源冻结

[`current_008_coin_rate_versions.sql`](../../migrations/current_008_coin_rate_versions.sql) 建立唯一币价版本关系 `coin_rate_versions`，按 `(fiat_currency,effective_at)` 唯一并禁止 UPDATE/DELETE。精确 CNY `1/1`、epoch 创世行是唯一允许 NULL maker/approver 的版本，不伪造系统用户；其他版本必须同时记录真实 maker/approver，满足双人或受控单人例外，且 `effective_at>=created_at`。当前没有调价 HTTP、控制台或写命令。

人工 `manual_credit` 与沙箱 `sandbox_capture` 的 paid receipt 在各自入账事务内通过 [`coinRateAt`](../../internal/billing/coin_rates.go) 按数据库时刻选择同币种最新生效版本，并冻结到 `funding_receipts.buy_rate_version_id`。没有版本返回 `coin_rate_unavailable`，整个入账事务回滚；USD 只有显式版本存在时才可入账，`fx_note` 不参与计算，也不存在 CNY/USD 默认回退。`paid` 必须引用版本、非 paid 必须为 NULL；`(buy_rate_version_id,fiat_currency)` 复合外键保证引用版本与付款币种一致。存量 paid receipt 回填到 CNY 创世版本，非 paid 保持 NULL。

币价查询只存在于人工和沙箱 paid 入账路径，不进入 Reserve、结算或消费退款。数据库 journal validator 只核对冻结引用非空，版本存在性及币种一致性交给 CHECK/复合外键，避免余额 guard 间接读取币价表；静态源码检查与币价表改名后的真实 PostgreSQL 请求/结算/消费退款共同覆盖该边界。APP、payment worker 和 projection 对该全局参考表只有 SELECT，所有运行时角色均无 INSERT/UPDATE/DELETE。

`cash_refund_orders.buy_rate_version_id/refund_rate_version_id` 到版本表的 nullable 外键已安装，但现金退款金额计算、版本选择、状态机、生产写权限、HTTP、控制台与告警仍归 034.4。034.3b 不宣称这些能力或真实支付/供应商验收完成。验证证据见[034.3b验证记录](../verification/034-3b-coin-rates.md)。

### 034.4 现金退款状态机与待处理告警

[`current_009_cash_refund_workflow.sql`](../../migrations/current_009_cash_refund_workflow.sql) 将静态现金退款事实扩展为生产状态机：`requested → approved → transfer_executed → completed`，requested/approved 可 cancelled，approved/transfer_executed 可 failed。一来源一张未完成单由部分唯一索引强制；终态只能补写对应 journal 指针，其他字段不可改。requested 只有资格预览，批准重新读取全部可用币，调用方不能指定币数或金额。`approved_at` 由数据库批准触发器写入且不可回改，当前币价与 `single_operator` 均取该时刻快照；034.3 静态历史由 hold journal 时间回填。

批准写 `cash_refund_hold`：来源 `available−k/refund_held+k`、租户 `AVAILABLE−k/REFUND_HELD+k`；完成写 `cash_refund_retire`：来源 `refund_held−k/retired+k`、租户 `REFUND_HELD−k/FUNDING_CLEARING+k`；取消/失败写 `cash_refund_release` 恢复可用。每次迁移使用独立 journal operation 和递增 lot revision，事件带 `refund_order_id`，复用 034.3 五桶、前缀和、actor 与 deferred guard。Go [`big.Int`](../../internal/billing/cash_refund.go) 与 SQL `numeric` 按 §7.3 复核 `min(原付款比例, 当前币价比例)`，缺买入/当前版本失败关闭，直接 SQL 修改冻结金额或版本同样被拒绝。

客户 `requested_by` 来自同租户 `cash_refund/open` 独立申请，创建与 linked 同事务，completed/cancelled/failed 才关闭申请；制单、审批、执行、释放/退出角色和单人运营快照由数据库与 journal actor 共同验证。`cashRefundTransaction` 只对已知序列化失败有限重试，未知 COMMIT 返回 `cash_refund_commit_unknown`、销毁连接，恢复不自动批准、完成、释放或重发模型请求；调用方按 ID/business_ref 只读回查。[核心状态机](../../internal/billing/cash_refund_actions.go)、[事务边界](../../internal/billing/cash_refund_tx.go)。

平台接口为 `GET/POST /api/platform/cash-refunds`、`GET /api/platform/cash-refunds/:id`、`GET /api/platform/cash-refunds/by-business/:ref` 和五个迁移动作，严格 JSON、金额字符串、Idempotency-Key 和独立意图摘要。[HTTP](../../internal/server/cash_refund_handlers.go) 与[独立控制台](../../web/src/views/CashRefundsView.vue) 分离 requested 预览和已冻结事实，不触发或验证外部银行转账。APP 可创建订单并更新状态列和两个退款桶，worker/projection 无订单写权限；历史 provision 保持旧订单只读与旧三桶，当前才开放新函数和写边界。

第五种 `cash_refund_pending_aged / tenant` 复用 024-A 的 aging 参数、样本、滞回和部署/恢复边界，只读 `approved/transfer_executed AND approved_at<=as_of-age`，不锁业务根、不自动迁移退款。[只读来源](../../internal/alerts/source_sql.go)、[评估](../../internal/alerts/evaluate.go)、[执行计划与1001来源验收](../../internal/alerts/cash_refund_integration_test.go)。验证范围见[034.4验证记录](../verification/034-4-cash-refunds.md)。

041-P2 在同一告警域增加[三种上游质量规则](../../specs/041-profit-hybrid-platform/p2-upstream-quality-alerts.md)。规则作用域为 `channel`，`scope_id` 指向渠道版本，精确上游模型保存在[参数](../../internal/alerts/quality.go)中。[来源 SQL](../../internal/alerts/source_sql.go)按最近 5/10/15 分钟的已持久文本尝试聚合协议成功率、流式首内容 P95 和供应商用量缺口，复用上游质量的终态、首内容与用量判定。参数、样本与决策同时受 Go 与 [`current_027`](../../migrations/current_027_upstream_quality_alerts.sql) 的数据库函数校验，样本不足或延迟不足 50 条时保持原状态。评估只读事实，不改变路由、预算或结算。

[无可用渠道告警](../../specs/041-profit-hybrid-platform/p2-no-channel-alert.md)补齐路由前 503 的盲区。入口中间件在结果为 `no_channel` 时调用[写入器](../../internal/server/no_channel_writer.go)，按实例与自然分钟在内存聚合，每 5 秒 upsert 到 [`gateway_no_channel_minutes`](../../migrations/current_028_no_channel_alerts.sql)，退出时尽量刷出。写入失败只记安全错误码，不影响响应，也不产生上游尝试。规则 `no_channel_burst` 使用保留的 `platform` 作用域，[来源 SQL](../../internal/alerts/source_sql.go)只读当前实例在完整分钟内的计数；实例刚启动、窗口未填满时返回 `hold`，避免把缺失历史误判成正常或已恢复。

[平台只读值班角色](../../specs/041-profit-hybrid-platform/p2-platform-observer-role.md)把 `platform_observer` 加入平台角色。它可以读网关监控、上游质量、告警、渠道与试调历史、调用记录、查单、报表、采购账户和平台账号，但不能执行任何平台写操作，也看不到钱包、订单、退款和券。服务端用 [observer 判定](../../internal/server/server.go)替代这些只读入口的 admin 判定，`platform()` 中间件对非 GET 请求继续要求 admin；告警与采购的读取白名单同步扩展。角色写入由 [`current_029`](../../migrations/current_029_platform_observer_role.sql) 的 CHECK 约束约束，账号管理界面可把现有账号设为该角色。

### 034.5 余额构成、客户回执与付款基准报表

本片不追加迁移，不改变钱包、结算、现金退款或路由写路径。[WalletComposition](../../internal/billing/wallet_composition.go) 在同一 SQL 快照中汇总 lot 的 `paid/grant/other` 可用额、推理 HELD 与退款 REFUND_HELD，并与三类租户账户余额核对；`GET /api/wallet` 返回 `paid_available/grant_available/other_available/refund_held`，可用总额和三来源构成来自同一次一致性读取，前端仅在退款冻结大于零时显示该项。客户入账回执增加原 receipt 的 `basis_kind/fiat_currency/fiat_amount`，非付费币种和金额为 JSON null，不含供应商成本或采购字段。[钱包页](../../web/src/views/WalletView.vue)、[回执解析](../../web/src/commerce.ts)、[回执面板](../../web/src/components/FundingPanel.vue)。

[经营报表读取器](../../internal/reporting/read.go) 在同一 RR READ ONLY 快照追加读取文本 `funding_settlement_lots`、媒体 `media_settlement_lots`、共享 lot/receipt 与 completed 现金退款。每条分配边以 `big.Int` 计算 `floor(charged×fiat/issued)`，grant/opening 为零，unknown、缺买入版本、缺付款字段、缺失或合计不等于 settlement 的分配边均使毛利为 null；`payment_basis` 按 CNY/USD 分列。`charged/refunded/net_revenue` 仍是 COIN，后者不再作为毛利输入。只有请求全部结算、成本全已知、分配完整且付款基准仅 CNY 时，毛利才是 CNY 付款基准减已知采购成本；多币种不折算、不猜测。

`cash_refunded` 只汇总报表时间窗及可选 tenant 内 completed 订单的实际法币，不冲减付款基准，也不按模型或请求重复分摊；summary 展示汇总，model/request 映射和请求级 CSV 现金退款列为空。JSON/CSV 与[控制台](../../web/src/operating-report.ts)严格区分 COIN 微币和 CNY/USD 微法币，拒绝旧 `micro_cny` 消费口径。权限沿用平台报表与现有 APP SELECT，没有新增表、第二事实源、运行时写权限或供应商/生产验收。完整验证见[034.5验证记录](../verification/034-5-reporting-wallet-composition.md)。

### 041-P2 平台请求查单

「运营与成本报表」按完整请求 ID 读取单次调用，独立于经营报表日期窗。管理员、财务经办和财务审批沿用平台报表权限。查询在同一有界只读快照读取文本或媒体的请求、资金、路由和尝试，按所属客户绑定来源事实。媒体请求按 ID 定位使用 `current_023` 索引；多条记录命中时返回冲突，由操作员指定客户后重查。

客户币数与供应商原币成本分别显示。尝试使用实际持久化的计量证据、渠道版本、上游模型和当前成本，采购成本可见已记录的 outer 与 inner 组件。缺值保持待核对，控制台只渲染业务字段。参见[查询](../../internal/server/request_lookup.go)、[控制台](../../web/src/components/PlatformRequestLookup.vue)和[子规格](../../specs/041-profit-hybrid-platform/p2-request-lookup.md)。

查单快照同时读取同租户、同文本请求的唯一收费核对单及原预占截止。收费核对列表支持请求和租户联合精确查询，并复用既有权限与制复核入口。回查附文本来源，便于跨来源 ID 冲突时精确定位；历史核对状态随原单读取。[联动合同](../../specs/041-profit-hybrid-platform/p2-request-reconciliation-links.md)、[收费核对 HTTP](../../internal/server/billing_handlers.go)、[控制台](../../web/src/views/PlatformView.vue)。

### 034.6 独立展示版本与约合

[`current_010_coin_display.sql`](../../migrations/current_010_coin_display.sql)新增独立 `coin_display_versions`，创世为“币”且约合关闭，后续显示名/比例版本追加不可变。它不是 `coin_rate_versions` 的扩展，也没有钱包、settlement、route或metering外键。当前只取最大version；显示名限1..32字节，约合关闭时三个字段全NULL，开启时只允许CNY/USD和正int64有理数。APP仅SELECT/INSERT，worker/projection无业务写入，历史schema按capability处理，既有68个受审函数不变。

`GET /api/coin-display`只公开当前version、显示名、币种和比例；admin通过`GET/PUT /api/platform/coin-display-settings`及operation回查管理最近50版。[展示服务](../../internal/billing/coin_display.go)以独立advisory lock串行CAS，写操作要求近期再认证、CSRF、operation幂等、二次确认和`coin_display.updated`审计；异意图与过期revision冲突，未知结果只读核查，不自动重试。[HTTP](../../internal/server/coin_display_handlers.go)不进入模型请求处理器，真实网关测试将展示表改名后仍完成请求与结算。

前端[公开配置模块](../../web/src/coin-display.ts)和[管理页](../../web/src/components/CoinDisplaySettings.vue)分别严格解析安全DTO与历史/命令。[`coin()`](../../web/src/format.ts)以BigInt向零截断计算约合，显示版本与“仅供参考”；[MetricMoney](../../web/src/components/MetricMoney.vue)保留基础金额样式。读取失败只保留默认“币”且不显示约合，配置不写localStorage。会计币价、请求、预占、结算、退款、报表付款基准与canonical均不读取展示比例。详见[展示架构](coin-display.md)与[034.6验证](../verification/034-6-coin-display.md)。

### 041-P0 商品、经济快照与贡献毛利

[聚焦合同](../../specs/041-profit-hybrid-platform/p0-economic-foundation.md)冻结 SQL/API/ACL/恢复边界。当前只暴露内部 `catalog.PublishServiceOffer` 和既有请求/报表接口，不注册未来配置管理路由。版本表只引用既有 model/profile/price/route/binding/channel/physical/cost 权威；route 与 offer 在同一 model 锁/CAS 事务发布，binding 固定质量证据，route 固定 ExecutionPolicy。生命周期指针与不可变版本分离，撤回只影响新准入，不阻断历史财务收尾。

Reserve 从原 funding reservation lot/receipt 计算付费基准下界，grant/opening 为已知零，unknown/缺版本/分配不完整失败；`request_economics_snapshots` 同时保存规范字节、JSONB 投影与 SHA-256，并冻结 USD/CNY 原币向量、FX 报价、执行/任务/质量版本。FX 只在显式有向报价和有效期内使用，收入向下、成本向上加费用缓冲；同币种为恒等转换。没有实际换汇事实只能标 `fx_snapshot` 折算贡献毛利。

`cost_versions.currency` 与现有定价 operation 支持 CNY/USD；计量 canonical 和历史人民币数值不改写。Route decision 固化执行政策、任务候选、报价币种与成本上界；RecordAttempt/PrepareDispatch 从原报价及 physical bounds 重算 U，并把较早 outer 实际/保留成本和最新 inner 成本纳入请求级门禁。P0 数据库与 Plan 都固定一个 outer attempt，缓存关闭，unknown 成本/付款/FX 失败关闭，SafeToRetry 与 committed/恢复不重放不变。

034.5 的同一 [`reporting.Read`](../../internal/reporting/read.go) RR 只读管线按原分配边累计消费退款，使用 `floor((charged-refunded)×fiat/issued)`；退款币再消费只确认当前净消费，lot 超原收款即失败而非截断。outer 当前成本指针与 `attempt_cost_components` 最新 inner 修订进入原币成本向量；contract 只标暂估，全部相关成本 invoice 才标账单确认，成本更正可下降或为负。请求增加 offer/task 维度，CSV 只追加列，前端严格区分暂估、账单确认和 FX 折算，不显示净利润。

新表 APP 仅获必要 SELECT/INSERT，生命周期只有受控状态列 UPDATE；版本、快照、成本组件和撤回历史禁止改删，projection 无新表权限。后台恢复与报表没有模型执行权限。真实供应商、external commercial、生产及配置管理 UI 均不在本片资格范围。

[质量证据锁迁移](../../migrations/current_019_profit_quality_evidence_locks.sql)让两个既有触发器在固定 schema 路径下以迁移所有者权限取得行锁，使受限 APP 能在派发时持共享锁复核证据，撤回则持排他锁；证据表对 APP 仍为不可变授权，撤回和派发的事务顺序沿用原合同。

### 041-P1 K3-Dynamic 商品与规则行披露

[聚焦合同](../../specs/041-profit-hybrid-platform/p1-k3-dynamic.md)在 P0 表上实现 direct-only、test-only 的 `branded_dynamic` 商品。发布侧 [`internal/catalog/service_offer_disclosure.go`](../../internal/catalog/service_offer_disclosure.go) 以单一 `k3_dynamic_rules_v1` 闭集校验披露文档与真实路由/政策的一致性（候选 upstream 集合精确相等、恰一 primary、规则行 target 必须是已公布候选、质量下限/结算/缓存/attempt 数与政策表逐值相等、statement 必须含「并非固定」），发布与公开读取共用同一权威，不一致失败关闭。`branded_dynamic` 发布要求无 auto、无降档、≥2 个同档 direct 候选；无降档由结构保证（同档候选+单 attempt），`tier_changed` 恒不出现。

请求侧 [`internal/billing/economics.go`](../../internal/billing/economics.go) 在 offer 任务解析后、任何资金/快照写入前拒绝非推理场景的 reasoning 参数；[`internal/catalog/public_catalog.go`](../../internal/catalog/public_catalog.go) 对 `test_active` offer 的公开模型追加 `dynamic_offer` 只读投影（不含采购价、证据内部字段或渠道身份），撤回即消失。控制台 [`web/src/views/PricingView.vue`](../../web/src/views/PricingView.vue) 以规则行（声明/适用场景/候选承载顺序/公开质量下限/固定标签）渲染披露，前端严格解析新可选字段。候选选择继续走 [`internal/routing`](../../internal/routing) 的 cost_first/粘性/回放，证据/成本/毛利硬过滤先于排序；响应 `model` 回显商品名由既有 `RequestedName` 机制保证。

[商品路由保护](../../specs/041-profit-hybrid-platform/p1-offer-route-guard.md)覆盖普通路由发布、编辑与历史切换。[模型归属查询](../../internal/catalog/route_edit.go)依据整个逻辑模型的历史，在模型行锁与版本核对后拒绝越过商品流程的变更。管理员与值班角色均可查历史，受管模型禁用普通编辑入口。公开目录只披露活动路由匹配的商品。存量错位的模型停止新预占，保留冻结请求与既有结算。[迁移 034](../../migrations/current_034_offer_route_ownership.sql)仅增加两个查询索引。

### 029/031 验收合同冻结与计数

[029](../../specs/029-phase1-acceptance/spec.md) 与 [031](../../specs/031-deterministic-mock-upstream/spec.md) 已于 2026-11-15 评审冻结，技术内容不变，见[冻结评审记录](../design/freeze-review-029-031-2026-11-15.md)。当前清单为 41 个唯一验收 ID，后续终验必须在同一提交上覆盖专用 PostgreSQL、deterministic mock 和隔离浏览器（桌面+390px），逐项写 `docs/verification/phase1/<ID>.md` 与 `summary.json`。2026-11-16 已在提交 `2634329bb3befd52749a2c8afb08b3260b6180d1` 上完成 41/41 整单通过，第一阶段本地 MVP 正式验收完成并具备内测条件；真实供应商、正式支付商、生产 SLA、HA 和 032 仍不在本次认证范围。

### 所有者交接与待审批单终止

租户所有者可在「成员与权限」向同租户有效成员交接。接收人获得 owner 和租户已授权模型的完整访问权，原所有者以 member 身份保留原模型授权和密钥。交接在同一事务修改双方成员关系并保存审计回执，平台成员编辑通过同一租户锁保护最后一位有效所有者。控制台可以凭原操作编号回读回执，交接后按最新权限刷新导航。[身份事务](../../internal/identity/ownership.go)、[接口与验收合同](../../specs/001-commercial-mvp/contracts/console-lifecycle.md)。

人工核款和消费退款的待审批单由独立财务审批人拒绝，或由仍有制单权限的原制单人撤销。三个终态共用单据行锁，拒绝和撤销持久化操作者、原因及时间，关联的充值申请同时关闭并保留原关联。终止回执与审计在同一事务提交，原账本、资金来源及结算保持原值。备份恢复包含终止回执并重新收紧触发器函数权限。[资金事务](../../internal/billing/order_termination.go)、[数据库约束](../../migrations/current_020_wallet_order_terminations.sql)、[恢复流程](../../scripts/restore.sh)。

### 平台账号角色管理

「平台账号」沿用管理员分页列表，角色修改以原角色为前置条件。角色事务复核有效管理员及其会话。角色变更与宿主账号启停共用事务锁，保护最后一位有效管理员。同事务更新目标平台角色、结束其全部登录会话并写入变更审计。客户成员关系和 API Key 继续沿各自身份合同运行。登录按新角色应用现有 MFA 策略。[角色合同](../../specs/001-commercial-mvp/contracts/platform-account-roles.md)、[角色事务](../../internal/identity/platform_roles.go)、[控制台](../../web/src/components/PlatformRoleEditor.vue)。

核款、消费退款及现金退款的新状态转换继续在写入时核对操作者权限。历史资金校验读取不可变单据、审批快照和对应流水，以交易时的额度、分工和资金来源关系核对。[current_021 迁移](../../migrations/current_021_wallet_role_history.sql)。

现金退款单尚未冻结且原制单人失去资格时，独立审批人可关闭该单。应用持单据锁和账号锁重新检查资格，数据库验证本次审计与终态。关联客户申请同事务关闭。原单保留业务号、原始原因和关闭审计，同一付款来源可重新制单。[关闭合同](../../specs/034-virtual-coin/close-ineligible-cash-refund.md)、[资金事务](../../internal/billing/cash_refund_close.go)、[current_022 迁移](../../migrations/current_022_close_ineligible_cash_refund.sql)。

### 032 第二阶段文本数据面（分片实施）

032 按 2.1–2.5 分片实施，当前代码与专项证据不等于阶段收口。[规格](../../specs/032-phase2-text-data-plane/spec.md)、[实施设计](../../specs/032-phase2-text-data-plane/design.md)和[任务状态](../../specs/032-phase2-text-data-plane/tasks.md)保留完整边界。

- **2.1 测量**：[`scripts/phase2-baseline`](../../scripts/phase2-baseline/README.md) 使用正常部署态完整商业链路和 031 mock，保存三轮配置、逐请求原始样本、活动流、资源与正确性证据。mock 直接输出进程内单调时钟微秒间隔，runner 不对反序列化 wall-clock 时间戳做差。当前仅实现 Chat 短 SSE 入口；固定 4 vCPU/8GB、100 活动流三轮和 Bifrost/Rust LiteLLM 对照未执行，见[基线状态](../verification/phase2/032-baseline.md)。
- **2.2 健康与首事件**：[`current_012`](../../migrations/current_012_phase2_route_health.sql) 为不可变路由版本追加 `failure_threshold/open_ms/half_open_tokens`，Candidate/Attempt 使用同一路由快照，内存健康键为 channel+上游模型，半开令牌为 1..4。credential/quota 只持久隔离对应 credential，032 的 model/context 错误沿 binding isolation；rate_limit 与网络/服务/协议故障不授予重试。网关在写下游前预读首个完整事件，可信无消费错误才可换渠道，committed 后绝不切换。043 修正案在不动上述版本参数与重试资格的前提下修正失败到 rest 的映射：裸 5xx 同类同码跨凭据配对撤回（60 秒窗口+5 分钟成功近因）、429 冷却下沉凭据成员级、529 `overloaded` 固定 30 秒短休不计爬梯，全部内存态，见 [043](../../specs/043-circuit-health-attribution/spec.md)。
- **2.3 客户周期预算**：继续复用 023-B tenant/Key UTC control 与 Reserve 同事务完整 R 准入，不新增余额。推理 402 对外为 `budget_exceeded`，安全字段只有 scope/reason/window_used/limit_amount/window_reset_at；Playground 展示拒绝详情，拒绝事务不产生已接受 request、reservation、attempt 或上游接收。
- **2.4/2.5 缓存**：D-032-1=A、D-032-2=同租户授权后跨 Key 共享。[`current_013`](../../migrations/current_013_phase2_text_cache.sql) 新增默认关闭的 `cache_ttl_seconds`、请求规范摘要、TTL 缓存表及 `source='cache'` 的无 event/attempt finalization 分支；[`current_014`](../../migrations/current_014_phase2_function_paths.sql) 为新增/替换 validator 固定部署 schema/`pg_catalog`/`pg_temp` 路径。[Store](../../internal/billing/cache.go) 事务内重读并锁定缓存行，数据库 guard 证明原请求已唯一结算且双侧 usage confirmed_final；命中复制 retail 最终量、写完整 supplier 零向量，再沿原钱包/资金来源/唯一 settlement 收尾。正文不进入日志、trace、报表或请求详情；projection 无缓存表权限，后台清理不生成模型请求。

上述实现的专项范围与未验收项必须随 [032 任务](../../specs/032-phase2-text-data-plane/tasks.md) 和 [专项验证记录](../verification/phase2/032-implementation.md) 一起阅读；真实供应商、生产资格和完整 029 最终回归不由局部测试替代。

### 018 采购单价门禁与成本感知路由

常规路由编辑按活动版本保留熔断、缓存、粘性、质量和发布策略。模型锁及版本对比与发布在同一事务中，同一渠道可编辑不同上游模型的绑定。商品版本由其专用发布流程维护。[管理台维护合同](../../specs/041-profit-hybrid-platform/p2-gateway-onboarding.md#管理台维护)

018 后端与控制台已实现并通过限定本地验收，实际范围见[018 验证记录](../verification/cost-aware-routing.md)。不可变路由策略新增 `cost_mode=manual|cost_first` 与 `unknown_cost_policy=allow|deny`；完整路由发布仍受模型 revision CAS 保护，每个 binding 可设置输入/输出两维 `max_*_cost_rate`。上限 `null` 表示该维不限，`"0"` 要求该维已知免费；API 费率采用十进制字符串，内部为 CNY 微元/百万计费 token。`cost_first` 必须拒绝未知成本；manual/allow 无上限保留旧行为。启用成本管控后，缺报价、缺任一维或 basis unknown 均被拒绝，不会把未知按零参与比较。

选路先排除权限/地域/启停/撤销、已尝试、健康/容量和成本硬限制不合格的候选，再取最高 priority 层；`cost_first` 仅在该层比较 `S = input_upper_bound × input_rate + output_limit × output_rate`，使用 `big.Int` 不提前舍入。同价保留原渠道权重，再按成员权重选择凭据；跨渠道统一比价需配置相同 priority。S 是保守用量界对应的比较分数，不能当作实际账单、共享采购预算预占或实际最优成本。

候选读取冻结 `CostQuote`（版本、两维费率、basis）；`RecordAttempt` 在原准入锁后核对当前报价并冻结；`PrepareDispatch` 取得全部父记录/渠道/凭据/reservation/attempt 锁后，以新的数据库时钟重新选当前生效报价，再比较冻结版本/费率/basis 和上限，最后才提交 `sending`。报价变化以 `cost_quote_stale` 拒绝，不发送、不自动重报价/重规划，客户冻结按未发送证据收尾。`sending` 之后的调价不影响在途请求和原财务收尾，不在共用收尾锁 helper 增加成本门禁。

成本发布使用 `expected_channel_revision` 与渠道 UPDATE 屏障，版本和审计同事务；数据库 INSERT 触发器让直接 SQL 同样参与渠道管理 revision 和派发同步。新发布同渠道/精确上游模型/生效时刻的重复版本被拒绝，历史同刻多版本按 `effective_at DESC, created_at DESC, id DESC` 确定选择。未来调价即便没有后续写入，也会在 sending 前的新时钟校验中被发现。仅平台管理员可查看采购报价与完整候选解释；平台 probe 和目录发现继续沿自己的合同，不使用客户成本偏好。[018 规格](../../specs/018-cost-aware-routing/spec.md)、[013 迁移](../../migrations/013_cost_aware_routing.sql)、[报价同步检查](../../internal/billing/cost_policy.go)、[竞态验证源码](../../internal/billing/cost_policy_integration_test.go)。

这些门禁约束本库登记的采购单价，不能强制供应商外部的真实扣款；自动查价、汇率、缓存折扣、阶梯价及供应商真实余额同步仍需后续规格。019累计采购预算见下文；客户售价、钱包、最多两次安全尝试和不重放规则保持独立合同。

### 019 共享采购账户与双边资金

永久credential绑定使多个渠道、多个客户共用同一采购账户；没有绑定的成员逐个标记legacy_unmanaged。绑定后所有新attempt强制完整已知报价和候选→attempt→sending一致性，manual/allow或旧渠道版本不能绕过。账户累计预算为CNY微元，余额事实用NUMERIC、API用字符串；候选按实际请求硬界和账户快照初筛，真正保证由RecordAttempt的数据库账户锁与持久预占完成。

锁序为原tenant/身份/Key/model/channel/credential → 客户reservation → attempt → 采购account（FOR NO KEY UPDATE）→ 采购reservation。账户管理只锁account不回取前层，绑定从channel UPDATE开始。全部锁后重新采样数据库时间检查报价与截止；暂停或预算收紧阻新sending，已发证据和资金收尾继续。客户释放、退款与24小时截止均不释放采购未知占用。独立采购恢复可释放过期且未获许可的prepared；sending崩溃只能保留unknown，恢复没有生成网络调用能力。

可信usage把采购held转spent并释放差额；超硬界保存完整成本、暂停账户；证据冲突保留spent并恢复保守held，独立双人对账。语义证据指纹追加去重，提案同时冻结资金revision和证据数量，新冲突使旧待审失效；同义重复不重开已裁决结果。unknown/disputed异常即使账户被手工改active也不能新发；已确定成本异常仍需管理员显式决定恢复。采购成本更正不追加扣客户，减少spent需要供应商invoice证据，旧单人成本接口拒绝受控attempt。

账户配置、永久绑定和人工余额观察均有持久operation_id及applied/rejected回执。控制台未知写仅只读查询原ID；金额无损，身份/页面/关闭epoch隔离晚回。观察带来源、语义、时刻和known/unknown/unsupported/error，不参与预算准入。采购历史不可变、投影角色无采购读取权；deferred校验要求账户余额＝采购预占合计＝不可变事件合计。该校验会随账户历史增长增加查询开销，性能阶段须按保留不变量的增量合同优化。[冻结合同](../../specs/019-procurement-accounts/contract.md)、[HTTP](../../internal/server/procurement_handlers.go)、[控制台](../../web/src/views/ProcurementView.vue)、[采购竞态测试](../../internal/billing/procurement_integration_test.go)。

### 020 匿名模型目录与售价观察

访客通过独立公开布局 `/pricing` 访问 `GET /api/public/models` 及 `/:id`，页面在私有 loadMe/MFA 路径之前分流，匿名请求省略凭据。公开只读取 `public_visible AND enabled` 模型，旧/新模型默认私有；只返回逻辑模型名、六协议能力限制和当前客户售价的白名单DTO。原始profile、渠道/供应商地址或秘密、采购成本、租户与内部健康均不进入公开响应。私有、停用和不存在详情同404，异常公开profile或无界字段整次503，不伪造能力或以旧缓存兜底。

单次SQL使用一个数据库时钟（含空页），售价按 `effective_at DESC, created_at DESC, id DESC` 选择当前版本；既有001同模型/生效时刻唯一约束保留。公开、已登录当前价和Reserve采用同序，但公开观察不锁定调用价格或授予模型/Key权限。金额使用规范int64字符串和前端BigInt；缺价unavailable与零价区分，检索协议输出价固定0。固定50条、额外取1判断更多，按C排序和严格筛选绑定cursor分页；每批保留独立观察时刻。

匿名总桶20rps/burst40、每来源2rps/burst8、来源总数≤4096（含unknown）；metadata Guard前最多4在途，满额立即429，2秒context包含DB pool等待且许可仅归还一次。独立于登录/收费桶；原ready/Guard仍可返回instance_unavailable，恢复模式仅允许原本就ready且Guard有效的只读访问，不能重新置ready。无模型网络调用和资金写入。

仅admin可在原CSRF/再认证/MFA/恢复门禁下修改公开标记；完整CAS使用独立字符串public_revision，启停不覆盖公开列，停用保留预设，重启用恢复展示。冲突或结果不明先只读核查，显式新编辑才提交。迁移015和DB触发器使直接SQL也不能伪造revision。[冻结合同](../../specs/020-public-catalog/contracts.md)、[015迁移](../../migrations/015_public_catalog.sql)、[本地验证](../verification/public-catalog.md)。

## 自助身份与邮件链路（021）

```mermaid
sequenceDiagram
    participant B as 匿名身份页面
    participant H as 公开身份 HTTP
    participant DB as PostgreSQL
    participant W as 独立邮件 worker
    participant S as SMTP
    B->>H: 同源邮件请求，无 Cookie 权限
    H->>DB: 主体频控 + 单次证明 + 加密 outbox + 审计
    DB-->>H: COMMIT
    H-->>B: 统一 202 accepted
    W->>DB: 只锁 outbox，claim 60秒租约与 generation
    DB-->>W: COMMIT / 发送前只读复核
    W->>S: 事务外有界投递，固定 Message-ID
    S-->>W: SMTP 接受或安全失败码
    W->>DB: generation CAS ACK / 有限退避 / 清密文
    Note over W,DB: SMTP接受后崩溃可重复同proof；原60秒lease自然恢复
    B->>B: 邮件 fragment 在 Router 前移除，仅内存持有
    B->>H: 用户显式提交证明、密码及当前 MFA
    H->>DB: 锁身份与证明，锁后新时钟校验，原子身份变更
    H-->>B: 需重新登录，不签发 Cookie
```

`GET /api/auth/capabilities`仅返回全站有效能力与原因。默认`AUTH_REGISTRATION_ENABLED=false`、`MAIL_TRANSPORT=disabled`；reset flag默认为true但无邮件不能使用。初始化标志和Bootstrap管理员同事务，旧库仅有admin时回填，公开注册不能抢先封死初始化。开户前只签发证明；完成后新user为none、新tenant owner的allow_all_models=false，零余额、无模型授权与API Key。

密码恢复锁序user→subject→challenge→当前MFA→全部session families按ID；最后锁等待后重读DB时钟/密码revision/TTL。正确因素消费、密码变更、证明消费、所有family撤销与审计同事务，普通改密也由DB增加revision。API Key独立；此前已完成session认证的普通在途业务写仍沿既有行为，不承诺全部撤回。

SMTP与资金恢复分开运行，最多2个空闲槽claim，5次有限重试；lease60秒、网络20秒、发送前至少25秒余量。仅锁outbox，提交后才网络IO；旧代际ACK无效。SMTP接受与ACK不原子，可重复同一邮件，proof仍只消费一次；sent不代表客户实际收件。终态/自然失效清秘密、7天保留后删元数据；第5次claim崩溃过租约转dead。功能关闭/恢复模式暂停投递但有效Guard下继续失效清理；Guard失败全部停止。正常退出取消邮件IO，已开始Guard检查独立最长1秒完成，避免正常取消误伤HTTP排空。

025-A1-M已验两个真实SIGKILL窗口：claim后/220前，以及最终250后、实际APP的FinishMail被物理行锁阻塞时。替代进程保留原60秒lease，自然generation2，分别1/2封同Message-ID和proof，sent清密文且proof未消费。SMTP全程上界小于9秒，FinishMail观察/kill/零连接小于4.5秒，限定证据与清理见[邮件进程记录](../verification/mail-lifecycle-025.md)。这不证明外部收件、容器、HA或灾备。

匿名POST使用严格4KiB DTO、同源、实例Guard、独立有界IP/主体限流及4个hash槽。前端四条匿名路由省略凭据；GET/刷新不消费证明，不自动POST，unknown后仅显式登录核查。fragment及history.state在createWebHistory之前清理，token/password/MFA不写storage；loadMe epoch同时隔离晚回状态与401事件。真实收件、域名信誉和生产反滥用保留外部门禁。[详细设计](../design/self-service-identity.md)、[016迁移](../../migrations/016_self_service_identity.sql)。

<!-- architecture:data -->
## 分组售价与请求快照（023-A）

价格组与tenant隔离、模型授权、Key scope及预算独立。tenant只能归属一个组，NULL为公共默认域；组价格是两维绝对价。管理服务使用不可变pricing_operations保存原safe_input/fingerprint/result，组修改与归属各自CAS；创建/发布首回201、重放200。原operation GET永远解码原snapshot，不根据当前资源拼回。当前active admin可写，三平台读角色每请求重查；客户只看自己当前域。

```mermaid
sequenceDiagram
 participant Admin as 当前平台管理员
 participant Catalog as catalog价格管理
 participant DB as PostgreSQL
 participant Reserve as billing.Reserve
 participant Price as pricing Tx helper
 Admin->>Catalog: 规范命令 / operation_id / CAS
 Catalog->>DB: operation advisory → tenant NO KEY UPDATE（仅分配）→ actor SHARE → model/group
 Catalog->>DB: 原结果receipt → 资源变更/assignment → audit，同tx提交
 Reserve->>DB: tenant SHARE读取组/revision → 原会员/user/Key/model授权锁
 Reserve->>Price: LockAssignedGroupTx（SHARE，退休可用）
 Price->>DB: 单SQL时刻 / 精确域 / latest有效版本
 alt 当前域缺价
 Price-->>Reserve: nil + priced_at
 Reserve-->>Reserve: price_unavailable 503，无请求/上游/资金
 else 当前域有价（含合法0）
 Price-->>Reserve: version / rates / priced_at
 Reserve->>DB: 完整request快照 → 钱包硬预占
 end
```

钱包等待前冻结组/revision/version/两费率/观察时刻，钱包锁后仅复查原Key与deadline。后续调组、组退休或晚发布不重写已接纳请求，也不阻止历史有利收尾。旧请求新增三列全NULL为legacy，不能补成“当时默认价”；新请求须完整，DB触发器与request列权限共同禁止改价。

匿名目录与旧平台默认价接口显式过滤NULL域；客户模型/报价和已生效历史在同SQL核对当前user/tenant/membership/模型授权后读取本域，不回落默认。平台缺价preview以目标tenant当前启用且已授权模型为范围，每页统一SQL时刻并返回完整context；可明确接受缺价分配，预览不保证未来调用可用。列表50+1、游标绑定当前actor/接口/target、末页空串；新读/写/preview/客户报价各有独立有界准入。额外模型报价不改变/v1/models结构。

数据关系为tenant→price_group、price_version→可选group、group/归属事件→immutable operation、request→原price与组快照。018只追加列/表/guard与唯一性，NULLS NOT DISTINCT保护默认域同生效时刻唯一；历史不更新，不产生资金。app仅组状态列、tenant业务及pricing列、request生命周期三列有UPDATE权；projector无新表读取权。退休并发验收的观察器不将 `pg_stat_activity.query` 与 `pg_blocking_pids` 当作同一时刻快照，而是在原期限内等待完整的双价格组 SHARE 谓词，避免模型语句旧文本造成误判；生产锁顺序、SQL和资金路径不变。023-A真实PG分包回归/并发故障、227项前端/strict、真实main浏览器和018预览升级通过[限定本地验收](../verification/tenant-pricing.md)；周期预算与商品不因A接通而完成。

023-A的assignment-first并发验收现用同一pg_locks采样中的精确tenant tuple与事务XID等待边，替代pg_stat_activity SQL文本推定；pgx批处理下两种观察可不同步。该场景关闭可选幂等键以避免先行FK KEY SHARE使tuple排队标记省略，仍实际核分组/价格/revision及钱包与禁止重试掩盖死锁。生产锁序、价格选择、身份/权限、迁移、超时和请求路径均无变化；模块/链路图不变。CI失败及修正范围见[CI屏障记录](../verification/pricing-lock-ci.md)。

## 周期预算核心（023-B）

020引入tenant、Key与procurement三种独立control，UTC自然日/月，首次cap从下一完整周期生效。客户按最终Reserve时刻记录完整R，两种客户scope共享同一次钱包预占；采购每个实际attempt按冻结报价完整预占U。control.total_held包含旧期与legacy未决占用，当期spent与全部held共同参与新准入；关cap仍持续记账。配置日历固定，退款不减少spent，自然换期不复制/重置allocation。

```mermaid
sequenceDiagram
    participant C as 受限APP账务事务
    participant P as 原tenant/Key/model/价格父锁
    participant B as 客户control UUID序
    participant L as 钱包accounts ID序
    participant D as PostgreSQL源/事件/投影
    C->>P: 原授权与售价快照
    C->>B: LockCustomerTx与首配同步屏障
    C->>L: 锁全部AVAILABLE/HELD账户
    C->>D: request/reservation，DB生成最终admitted_at
    C->>D: 全R周期准入 + 原钱包journal + 双scope初占事件
    D-->>C: 整体COMMIT或整体回滚
    Note over C,D: 派发另锁采购account/control，最后UPDATE prepared→sending返回唯一At
    C->>D: 同At复验三scope、Key/request/24h、原成本报价
    Note over C,D: 网络在COMMIT之后，持采购锁不进入客户钱包
    C->>D: 原settlement或019采购effect回原allocation/window
```

预算事件绑定真实reservation/唯一settlement/019采购event；数据库guard验证初占完整性、来源投影、创建事务与scope屏障，防止漏mirror或直接改汇总。采购allocation到attempt只有受保护的逻辑引用，避免account持锁后因FK回取attempt形成反环；窗口/control间为真实复合FK。Finish先完成必要model锁升级，再客户control→账户；采购证据/恢复/更正只取account→supplier control→采购source，不取客户control或钱包。

Reader与Commander已实现：当前DB授权、RR只读分页、规范签名cursor，配置CAS/原不可变operation、首配≤1000完整导入、未知COMMIT不重放。六表APP仅精确状态投影列可更新，projector无权读取；[角色检查](../../internal/operations/periodic_roles.go)在main启动listener前核验实际LOGIN和effective权限闭包。020核心已通过最终全Go真实PG race；020版本产品HTTP/UI、浏览器与最终相关回归及评审预览升级已通过，见[验证](../verification/periodic-budgets.md)。

[管理HTTP](../../internal/server/periodic_budget_handlers.go)已注册tenant/Key/采购三类GET/PUT、wallet只读、窗口与allocation分页及两域原operation核查；main在listener前初始化签名Reader和Commander。Cookie/session、CSRF、可选MFA、再认证、恢复与实例Guard保持既有准入；领域事务再次验证当前数据库权限。B独立[有界准入](../../internal/server/periodic_budget_admission.go)共享32总读、额外8核查，写8，actor分别4总读/1核查/1写；5/10秒工作deadline覆盖fresh Guard、pool/锁/语句及响应编码。strict五字段8KiB输入和128KiB整次响应不返回半页，任何未知驱动错误只映射安全503。

控制台按[HTTP/UI合同](../../specs/023-periodic-products/b-http-contract.md)从wallet/Key/tenant/采购入口进入独立预算页，完整区分当期spent/held与carry。IndexedDB以actor/身份域/目标为复合键，在单个readwrite事务complete后才发PUT；刷新恢复pending为unknown，只核查原operation，不能换ID重发。身份/目标epoch和实际AbortSignal阻止晚回覆盖；270项web与strict构建、原生IndexedDB跨tab原子互斥及隔离真实main浏览器已通过；020版本最终server/cmd真实PG race和预览升级通过，见[记录](../verification/periodic-budgets.md)。当前58123固定该020验收包，首页及52资源匹配，没有升级尚未配套的支付运营接线。

### 独立只读核验

`verify-periodic-budgets [--timeout 30s]`在服务配置、实例锁、worker及listener之前独立分支，仅使用明确的离线owner DATABASE_URL。实际连接必须为LOGIN、current_user=session_user且拥有六张预算表；完整当前嵌入迁移（含022）与来源权限同一RR READ ONLY快照核对。默认30秒、允许1秒至10分钟，总预算覆盖连接、扫描和只读COMMIT；不取业务行锁、不调用在线预算helper、不按当前权限/价格/时钟重判历史。

核验从客户/采购来源双向查漏，再核原effect、事件序列、allocation/window/control投影、配置/operation/audit。19项异常计数、10项扫描计数和3项缺证计数均以JSON十进制字符串返回。全部可证明且一致为balanced/退出0；发现损坏为mismatch/退出2；无损坏但旧终态成员、legacy采购effect边界或原动态快照缺见证为indeterminate/退出3；执行/权限/迁移/超时失败退出1且无部分报告。它不补账、不重发请求，也不把净SUM相等称作全历史完整。源码与SQL详见[冻结合同](../../specs/023-periodic-products/b-verifier-contract.md)。

### 支付资金第三来源（022-B2）

[021](../../migrations/021_payment_sandbox.sql)追加支付表及不可变/租约/身份/资金完整性约束，默认policy关闭、无marker与业务事实。旧A资金谓词原位替换并保留OID/owner/依赖；人工与券走静态旧分支，sandbox走独立分支，使worker无需读取A表。资金helper仅接受capture定位键，在实际RC worker事务重建order、identity、首选evidence、effect和代次关联，账户锁后再次核对；固定system actor、capture operation、order reference及SANDBOX_FUNDING_CLEARING。外层Processor的审计/终态CAS未完整时不能提交；已有完整receipt只返回原回执。

```mermaid
flowchart LR
    Original[已签名持久原件\nnotification / query] --> Evidence[规范evidence / 独立processing]
    Evidence --> Identity[不可变交易identity]
    Identity --> Selection[订单首份合法selection]
    Selection --> Capture[capture + 唯一effect]
    Capture --> Helper[ApplyFundingTx\n实际worker / 同一事务]
    Helper --> Receipt[funding_receipt / journal两分录]
    Receipt --> Credited[唯一credited / 安全audit / 终态CAS]
    Credited --> Projection[原reports-v1异步投影]
    Order[冻结订单 / SKU版本] --> Identity
```

图表示SQL/helper与B3 Processor共同实施的完整关系；APP接收、唯一资金处理与网络Runner已接线，真实main/最终浏览器整链已通过[限定本地验收](../verification/payment-application.md)，在途SIGTERM/真实Guard失权独立真实进程补验通过。VerifyFunding扩至十计数，VerifyLedger/Rebuild复用完整来源核验；摘要严格六字段，三来源SUM使用NUMERIC，前端同步严格解析和独立“本地模拟入账”标签/筛选，不当作现金收入。来源lot、原路退款和拒付仍待022-C。

APP和projector由普通ProvisionFor收紧B表/列ACL，worker显式owner provision。43份函数以审定021静态摘要/签名/属性/path核验，worker明示31 EXECUTE；继承、SET/ADMIN闭包、PUBLIC、grant option、SECURITY DEFINER和全schema表/视图越权均拒绝。projector对B表/本族函数零权，其runtime仅查pg_catalog权限；环境归属由owner离线三角色核验及APP私密启动证明负责。APP/worker不能借owner SET ROLE冒充真实LOGIN。普通main现于listener前装配运行证明；普通off且无B历史不注册通知或创建支付worker，带完整证明的sandbox或历史off构造独立worker。

[022](../../migrations/022_payment_runtime_attestation.sql)新增默认空的运行证明表；没有自动nonce、key或endpoint回填。它把原环境marker与typed DB/schema/owner/三运行角色OID、两个nonce摘要及canonical proof摘要关联，复用不可变历史触发器。APP/worker仅SELECT，projector零权，支付权限清单现为23表；021的43份静态函数与worker31 EXECUTE保持。role核验在普通public schema遇到内建pg_database_owner时，以当前database.datdba核实际迁移对象所有者；其他schema仍精确核nspowner，不接受任意owner或放宽在线身份。

### 应用订单、支付执行与通知（022-B3）

`internal/payments`现拥有完整Service/Processor/Runner及APP/worker专用运行证明。配置`PAYMENTS_MODE=off`为默认；live在连接前拒绝。普通off没有marker、证明或B业务事实时，只做当前迁移、权限和历史空性核验，不读秘密、不创建支付连接池或出站，也不注册通知。sandbox及带历史证明的off必须提供同环境的两个私密manifest；APP、projection和worker三条DSN都在首次连接前受literal-loopback白名单约束。实际listener必须匹配不可变callback origin。完整双nonce/keyset/OID、角色闭包、M/Q负权限与022 canonical proof在ready前核验；不允许按mode=off丢弃历史。

```mermaid
sequenceDiagram
    participant U as 客户/管理员浏览器
    participant A as APP Service / 当前身份
    participant D as APP PostgreSQL schema
    participant W as 独立worker LOGIN / Processor
    participant M as 隔离mock PSP
    U->>U: IndexedDB原子持久原operation
    U->>A: SKU或订单命令 / CSRF / 近期再认证
    A->>D: claim + 父锁/当前授权 + 效果savepoint
    A->>D: 冻结订单/原outbox/终态receipt同tx
    D-->>A: 确认COMMIT
    A-->>U: 原receipt与安全快照
    W->>D: claim/prepare原命令与generation
    Note over W,M: 共享两个网络slot；IO期间没有业务事务
    W->>M: checkout/cancel或原query
    M-->>W: 原命令观察或HMAC权威query
    W->>D: 观察/首份query/规范evidence
    M->>A: raw HMAC notification
    A->>D: 同tx inbox/evidence或冲突
    D-->>A: 确认COMMIT
    A-->>M: 首份持久inbox ACK
    W->>D: 四证据slot之一：原件/订单/身份/selection
    W->>D: 唯一effect/capture/journal/receipt/audit/代际CAS
    Note over A,W: 未知COMMIT不重放；没有客户端强制到账入口
    U->>A: GET原operation/订单/观察
    A-->>U: 当前权限下安全DTO / 模拟入账
```

命令的父锁、当前授权和语义决策先于效果savepoint，rejected也持有父锁至提交。Create已提交后若安全订单读取失败返回结果未知，浏览器保留原ID。平台观察按logical order UUID读取，未知订单的review也可查；租户页面仍只读取自己当前授权范围。HTTP写和匿名通知各有独立10rps/burst20及4在途；人类另有actor+scope 1rps/burst2。5秒期限覆盖读取body，严格JSON、128KiB响应和8KiB ACK，UTC6和金额字符串保持一致。

Processor的opaque lease/work/response绑定实例、原ID、generation、canonical请求与摘要。mutation最多10次、query/evidence最多20次；网络2共享slot、证据4slot和独立有界lease回收不预取。Recovery仅安全读、durable通知和权威query；不发送mutation或应用资金。正常取消不永久fence；真实Guard丢失停止ready与所有支付执行。SIGTERM并行停止新HTTP及Runner，join全部IO/事务后关闭worker pool，最后释放Instance。

控制台`/payments`与`/platform/payments`使用独立IndexedDB journal，事务complete后才发送；reload/离线/失真/GET404均保留原操作。每身份域128项、epoch/AbortSignal与跨tab原子互斥，最多五次只读核查，不重试写。policy CAS未知结果须读取当前版本并显式开始新意图。页面持续标注本地模拟，没有真实付款URL或模拟到账按钮。当前专项与集成证据见[应用支付验证](../verification/payment-application.md)，来源lot/原路退款/拒付、正式PSP和最终生产验收继续独立门禁。

```mermaid
erDiagram
    PAYMENT_SANDBOX_ENVIRONMENT ||--o| PAYMENT_RUNTIME_ATTESTATIONS : "singleton与environment_id"
    PAYMENT_RUNTIME_ATTESTATIONS {
        boolean singleton PK,FK
        text environment_id UK,FK
        oid database_oid
        oid schema_oid
        oid schema_owner_oid
        oid app_role_oid
        oid worker_role_oid
        oid projector_role_oid
        text app_nonce_digest
        text worker_nonce_digest
        bytea proof_canonical
        text proof_sha256
    }
```

[B3运行合同](../../specs/022-self-service-payments/b3-runtime-contract.md#10-根冻结与精确追加ddl2026-11-01)与[Processor执行合同](../../specs/022-self-service-payments/b-processor-contract.md)已由根冻结：同serve进程的独立真实worker LOGIN/连接池、两网络槽/四证据槽、Guard与正常取消区分、Recovery仅query、原QueryWork绑定、mutation到期order-first锁序。真实PG库级专项、两轮普通main/mock及最终浏览器已通过[限定本地验收](../verification/payment-application.md)；完整唯一资金、原command的HTTP丢回包恢复、Recovery/off、IDB重载和资源清理均有分层证据，真实Guard/在途SIGTERM独立真实进程补验通过，数据库COMMIT回包丢失仍SKIP。C0全资金路径/历史cutover与[全钱包操作序列](../../specs/022-self-service-payments/c0-sequence-contract.md)保持生产候选；已冻结并实现的在线算法仅纯分配层，不写DB、不授资金能力；迁移history窄核验和仅测试候选回归另见下文，见[验证](../verification/funding-lot-planners.md)。原路退款/拒付继续依赖C0整体通过。


### 私有维护授权（022-C0-T2）

[真实授权合同](../../specs/022-self-service-payments/c0-authority-contract.md)冻结并实现唯一二参`Attest(ctx, snapshot)`与`Permit.Verify(ctx)`，只消费原Snapshot内部owned installation。完整固定链为history scalar guard与原helper、编译manifest、实际维护LOGIN/有效owner、两条独立SQL clear→新鲜全runtime采样、16表重空、完整ordinary/v1前驱、仅Init全部账户C序锁、出口复核。全程保留原busy/绝对期限与rawTx，失败/取消/终结开始撤销所有副本并关原socket；没有裸Tx/Conn/context或SQL回调。前驱完整列与安全投影、有限typed时间、262行/1MiB及累计5秒；账户ID按原无限长TEXT语义流式长度前缀摘要。实现见[细化架构](maintenance-gate.md)，T2[专库PG/race](../verification/maintenance-authority.md)333.879秒、89顶层/832父子终态全部PASS；它只覆盖T2版本与范围，T3及整仓回归分别记录。

源码入口：[一次发行与Verify](../../internal/maintenancetrust/permit.go)、[真实身份与新鲜停服](../../internal/maintenancetrust/authority_identity.go)、[manifest与完整history](../../internal/maintenancetrust/authority_manifest.go)、[完整accounts锁](../../internal/maintenancetrust/authority_accounts.go)、[前驱编排](../../internal/maintenancetrust/predecessor.go)、[v1规范编码](../../internal/maintenancetrust/predecessor_codec.go)、[typed rows与资源记账](../../internal/maintenancetrust/predecessor_rows.go)、[服务端有界投影](../../internal/maintenancetrust/predecessor_sql.go)。

### 受控读取租约与局部核验结果（022-C0-T3）

[冻结合同](../../specs/022-self-service-payments/c0-read-lease-contract.md)对应的`Permit.BeginScan(ctx, kind)`现已实现。它保留原Snapshot/rawTx，从BeginScan到Finish/Abort持续持原Gate busy；SQL、遍历和CPU间隙共用一次最多30秒，并取原Snapshot/caller更早期限。每个Permit的同kind只尝试一次，入口与正常出口均完整重核T2 evidence及新鲜runtime停服采样；期间Permit.Verify、另一个scan及Commit/Rollback/Close立即busy，不并发SQL。失败或取消撤销整个Snapshot与全部既有proof，原socket由watcher关闭；正在使用pgx的方法返回后才释放其operation/busy，不另goroutine drain。

[封闭codec](../../internal/maintenancetrust/lease_codec.go)仅接受审阅过的exact内建参数与Scan目标，内部simple protocol，先复制slice及可借用数据；拒绝pgx控制参数、QueryRewriter、Scanner/Valuer/RowScanner、自定义类型和`*any`等出口。参数最多1024项及累计16MiB逻辑bytes，`[]string`逐项含长度框架；Scan经过本地typed临时值再owned复制，不把原Rows交给caller。只开放Deadline/Done/Err取消视图，不导出Context/Conn/Tx/Exec/回调。SQL文本面向同进程受审的固定SELECT reader，未作为任意SQL安全沙箱开放到HTTP或插件。

[Rows生命周期](../../internal/maintenancetrust/lease_rows.go)要求每次Next true恰好Scan一次，真实EOF后同时观察Err和显式Close；跳行、重复Scan、提前Close、未消费Row或悬挂Rows使Finish失败并物理撤销。QueryRow.Scan核恰好一行、EOF、Err及Close。没有pending对象且出口重核成功才返回私有共态`ScanProof`。proof只绑定原Permit/Snapshot/lease nonce与固定kind的正常完成；原Snapshot终结、失败或到期即全部复制proof失效，零值、JSON或同摘要不能重绑。纯Verify可以在另一lease持busy时做绑定核验，不发SQL。

ledger与PB维护入口是[`maintenancescan.VerifyLedgerMaintenance`](../../internal/maintenancescan/ledger.go)与[`VerifyMaintenance`](../../internal/maintenancescan/periodic_budget.go)，只接受真实`*ReadLease`，在包内构造私有adapter并依次Require→固定领域算法→Finish。账本入口通过[billing.ReadLedgerFacts](../../internal/billing/funding_ledger_facts.go)调用[共享core](../../internal/billing/funding_ledger_query.go)的三表分页与独立大整数核算；PB入口调用[ReadBoundedVerificationRows与guard](../../internal/periodicbudget/verifier_maintenance.go)，先累计19关系全部声明字段、全量audit与history，最多100000行、单字段cast text后的UTF8 bytes最多65536、累计16MiB，再执行原业务SQL/列与操作receipt核验，超界整个零结果。schema仅来自租约内固定SELECT，不由维护调用方指定。私有`MaintenanceLedgerResult`/`MaintenanceResult`只在正常Finish后保存本次事实与真实ScanProof，Summary分别为`supplied_ledger_rows`和`periodic_budget_rows`；Verify/Summary继续绑定原Permit和固定kind。

第三个[`maintenancescan.VerifyFundingSourceLinksMaintenance`](../../internal/maintenancescan/funding_sources.go)在同一个ScanFunding lease内组合billing固定[来源reader](../../internal/billing/funding_source_read.go)与[纯关联core](../../internal/fundinglotverify/funding_sources.go)，全量读取`credit_orders`、`voucher_redemptions`、`funding_receipts`并只双向核对人工核款和兑换券source↔receipt关系。sandbox capture收据过去在这里仅计为未覆盖；新增第四个`ScanSandboxSources` reader使用单独的固定合同和扫描kind，不升级`ScanFunding`的既有结果。

新增[`VerifyFundingFinancialMaintenance`](../../internal/maintenancescan/funding_financial.go)仍消费同一个`ScanFunding` kind，与旧三表入口在每个Permit中二选一。它调用[billing私有同session reader](../../internal/billing/funding_financial_read.go)，在原lease里一次完整读取21表：用户/租户、三张账本、人工单据/receipt、批次/券/兑换/撤销、commerce命令与终态、audit/outbox、Key/请求/预占/结算/消费退款。固定128行C序分页，21表累计100000实际行与16MiB原始投影文本，沿原最多30秒期限；完整EOF、Err、Close及ctx复核后登记私有表完成记录。ledger raw沿[唯一三表算法](../../internal/billing/funding_ledger_query.go)读取，不复制其SQL/预算规则；共享用户、租户、账户、journal与line仅读一次，多core不重复计源预算。返回facts只保留owned图及四个安全摘要，无原始值或完成位出口。

四个摘要分别是原ledger、原source links、[`manual_voucher_funding_graph_v1`](../../internal/fundinglotverify/funding_source_graph.go)和[`customer_key_financial_graph_v1`](../../internal/fundinglotverify/customer_key_graph.go)。新来源core核双审券状态/commerce终态、资格时点、精确两行入账及唯一audit/outbox；六种券kind与四种payment kind精确分派，后者只核通用身份/FK而不冒充支付图已验。Key core独立重算R、状态关系、原始消费C、held/spent和approved退款累计；退款不减spent，允许多笔pending退款暂时超过可退款额。零预占/零收费仍需真实零分录。组合保留旧ledger元数据与SourceLinks数字资格，执行错误整体零facts；普通mismatch不跳过其它core。维护wrapper校验四scope、闭合五类错误、唯一Finish后才绑定原Permit，Snapshot终结即撤销。[合同](../../specs/022-self-service-payments/c0-financial-read-session-contract.md)与[验证范围](../verification/funding-financial-graph.md)细化资源、历史缺证和失败边界。

[`maintenancescan.VerifySandboxCaptureReceiptLinksMaintenance`](../../internal/maintenancescan/sandbox_capture_links.go)消费真实`ScanSandboxSources` lease，通过billing的固定 reader完整读取`funding_receipts`与`payment_captures`两表，再由[`CheckSandboxCaptureReceiptLinks`](../../internal/fundinglotverify/sandbox_capture_links.go)按精确TEXT ID双向检查收据和capture的租户、钱包入账金额与币种。没有过滤/join/helper谓词；两表共用每ReadLease 100000行、16MiB逻辑字符串与最多30秒期限，失败返回零facts。结果scope为`sandbox_capture_receipt_reference_v1`，逐capture报告`UnvalidatedCaptureGraphs`和`UnvalidatedLedgerEffects`。它不检查订单、身份、evidence、processing/review/effect链，也不读journal/ledger/outbox/audit或验证PSP真实性；直接链接一致不表示完整SandboxFacts或任何资金效果正确。reader只属于库级维护集成，没有普通main、HTTP、支付worker、线上writer、basis或epoch装配。[窄合同](../../specs/022-self-service-payments/c0-sandbox-capture-link-contract.md)与[本片验证状态](../verification/sandbox-capture-links.md)独立记录；目前真实PG Plan/Init及整仓专库验收待执行。

第五个[`maintenancescan.VerifyProcurementMaintenance`](../../internal/maintenancescan/procurement.go)消费唯一ScanProcurement lease，通过[billing固定reader](../../internal/billing/procurement_attempt_read.go)及[历史扩展reader](../../internal/billing/procurement_command_read.go)完整读取十九表：channels、credentials、versions、credential pool、tenants、requests、cost versions、采购账户、永久绑定、upstream attempts、采购 reservations、budget events、users ID、cost corrections、cost proposals、procurement commands、balance observations、audit events与projection outbox。每表128行C序keyset至EOF，pool用独立复合tuple游标；十九表共用100000行、16MiB投影文本预算和原lease期限，audit只扫一次。

同批原始事实产生五个scope独立摘要：预算投影、attempt绑定/报价、成本双审、命令/余额观察、成本审计/消息。新增[`CheckProcurementCommandGraph`](../../internal/fundinglotverify/procurement_command.go)严格解析闭合before/after JSON，双向核applied命令与不可变binding/observation、精确command审计；历史账户只核快照内部变化和revision，不与当前配置反推比较。新增[`CheckProcurementCostJournalGraph`](../../internal/fundinglotverify/procurement_cost_journal.go)核proposal的proposed/approved审计、legacy correction审计及每个correction的唯一cost_corrected消息；managed按reservation存在性分类，Money必须为规范字符串，无关action/kind不按采购JSON解释。

数据矛盾正常Finish并返回局部mismatch；SQL、EOF/Err/Close、资源、取消或timeout错误返回零结果并撤销lease。五项summary绑定同一个原Permit/ScanProof，只Require与Finish各一次，不组合Procurement coverage。evidence/metering、完整事件重放、PB/客户资金交叉图和供应商消费/发票真实性仍未证明；旧证据冲突不能从最终行猜回原始输入，见[evidence研究](../research/procurement-evidence-lifecycle.md)。本reader仍仅为库级维护能力，无迁移、在线权限或生产装配变化。合同为[历史读取](../../specs/022-self-service-payments/c0-procurement-history-read-contract.md)、[命令/观察](../../specs/022-self-service-payments/c0-procurement-command-contract.md)及[成本审计/消息](../../specs/022-self-service-payments/c0-procurement-cost-journal-contract.md)，本地测试及未执行真实Plan/Init的边界见[状态记录](../verification/procurement-budget-maintenance.md)。

领域raw-facts接口不接受或发行authority；维护入口不接受外部provider或预计算通过位，假的query只能生成无权威局部描述，不能铸造维护结果。原三类历史缺证继续indeterminate，原public Verifier的独立LOGIN/owner/history/RRRO/SET/Commit规则未放宽。资源profile限制客户端返回与保留的逻辑输入，不证明PG排序/CTE/array_agg内存或Go RSS界。

旧五类扫描的局部结果与ScanProof不授全来源CoverageComplete、资金写入或生产运行权，不能拼成init/basis/epoch就绪条件。第六类[68表组合](../../specs/022-self-service-payments/c0-complete-source-reader-contract.md)现已从同raw读取采购evidence/事件、PB与支付来源并运行七算法；旧sandbox两表和采购十九表入口的局部scope保持。lot全序纯重放与第七kind的84表同session读取已实现；protected pre/post、basis、epoch、封闭writer和生产维护CLI尚未完成。历史ReadLease及局部验证保留[T3记录](../verification/maintenance-read-lease.md)的版本范围，新组合另见[本轮记录](../verification/complete-source-reader.md)。

### 资金来源、退款与后续经营设计

[C0生产候选](../../specs/022-self-service-payments/c0-production-schema.sql)以lot三桶和tenant全钱包连续序列连接全部来源、Reserve、finish及消费退款；[列权限](../../specs/022-self-service-payments/c0-production-permissions.sql)和[维护/proof v2](../../specs/022-self-service-payments/c0-maintenance-contract.md)尚在审查，不是生产迁移。旧tenant含零可用opening、新tenant的受保护出生事务、非genesis operation与完整新journal同top-xid及逐settlement退款累计已补入候选SQL。APP tenant INSERT收敛为原八列，UPDATE保留原六列，不授UPDATE(id,created_at)；worker原锁权限保留。五项版本化真实PG/race回归全部实际运行通过，见[候选验证](../verification/funding-lot-candidate.md)、[冻结测试范围](../../specs/022-self-service-payments/c0-candidate-regression-contract.md)及[仅测试源码](../../internal/qa/c0candidate)。测试通过不发行维护许可、不启动main、不分配生产迁移号。[独立重放候选](../../specs/022-self-service-payments/c0-verifier-contract.md)中的纯lot域已按[V0-WL](../../specs/022-self-service-payments/c0-wallet-lots-rows-contract.md)实现，完整受控组合仍未实现；不能只靠正常业务代码或总额守恒证明来源。纯分配算法通过不代表这些接线已经完成。

已实现的窄依赖是[caller-owned RR清单核验](../../migrations/verify_snapshot.go)：在原只读或读写RR事务核对完整latest history，固定安全错误，不Begin/Commit或写库；原VerifyReadOnlyTx仍只接受RR READ ONLY。它不授予维护权限、不核函数/trigger/ACL、不发行epoch，见[冻结合同](../../specs/022-self-service-payments/c0-snapshot-contract.md)与[验证](../verification/migration-snapshot.md)。

[C1原路退款候选](../../specs/022-self-service-payments/c1-refund-contract.md)及[独立v2协议候选](../../specs/022-self-service-payments/c1-protocol-v2-contract.md)将消费退款与支付返还分域，以原lot的Q/F桶、双审和新版本外部事实串联。调度预算耗尽保留held及Q，后到完整终态仍可收尾；最终no_effect必须阻止原命令晚生效。拒付、债务及退款交叉仍须独立合同/SQL/实际验收；当前未注册原路退款或拒付入口。[C2拒付/债务候选](../../specs/022-self-service-payments/c2-dispute-contract.md)固定风险先提交、原lot回收与独立债务、显式原来源偿付及精确反转；[C3交叉/恢复候选](../../specs/022-self-service-payments/c3-cross-recovery-contract.md)继续要求完整原交易最终事实和离库恢复证据，尚未实现。[023-C商品候选](../../specs/023-periodic-products/c-contract.md)另用非现金权益及本金价值条带；[C-V纯算法合同](../../specs/023-periodic-products/c-value-contract.md)与`internal/productvalue`仅处理精确分摊和UTC锚点月，不接DB、购买或资金发放，不把公开模型目录当作订阅。

[024-B0-P](../../specs/024-extension-platform/b0-pure-contract.md)只实现完整已知向量、精确有理计价与摘要，生产价格/预占/媒体证据尚未接线。[025共享执行候选](../../specs/025-production-ha/b0-shared-execution-contract.md)已明确保守活性代价：已授权sending/running不能因TTL过期自动回收；本地join不证明供应商后台计算停止。当前仍为单活，生产DDL、权限、配置桥接及真实双进程验证待冻结与执行。[身份邮件真实进程切片](../../specs/025-production-ha/a1-mail-process-contract.md)已通过两个本地SIGKILL/原租约恢复窗口，见[限定证据](../verification/mail-lifecycle-025.md)；无生产hook。上述候选均不意味着商业收款、媒体或多活已验收。

## 共同入账（022-A0）

A0已实现并通过专项，人工ApproveCredit持原业务根和双财务身份锁，进入共同ApplyFundingTx。helper只接可信source身份和内部scope，持全部账户ID序锁、锁后DB时刻，唯一写入账journal、不可变funding_receipt及一个credited；不自开/提交事务、不回锁父根。manual对手科目FUNDING_CLEARING，voucher source使用独立OPERATING_GRANT_CLEARING，赠额不是现金收入。外层同tx写原审批audit；钱包total_credited按全部receipt累计，六字段兼容。

017严格验证旧approved credit/source/journal/两分录/credited，坏历史拒绝升级；正常历史只回填receipt，不新发钱/事件。提交guard双向验证来源/回执/精确科目及命令/批次/作废决定关系，任意其他journal kind不能绕用清算科目。VerifyFunding/VerifyLedger/Rebuild逐笔核验，保留reports-v1，projector无新增source/券/command读权。A1服务/HTTP/UI已完成限定本地验收；B0-P纯协议已实现并通过race/vet/fuzz；M精确SQL已有[隔离原型稿](../../specs/022-self-service-payments/b-mock-sql-contract.md)，M/Q已冻结实施且真实进程短程通过，旧版本20代长程完成、最新补丁/精确故障另验；B1核心设计/SQL已冻结并通过隔离LOGIN原型，B2第三来源已实施，B3运行证明、领域/worker/HTTP/UI/main已接通，真实主进程/浏览器整链通过限定本地验收，生命周期补验已通过，C继续独立推进。详见[A0合同](../../specs/022-self-service-payments/a-contract.md#12-a0-账务接口与追加-ddl)及[阶段证据](../verification/funding-vouchers.md)。

### 双审运营赠额券（022-A1）

```mermaid
sequenceDiagram
    participant F as finance_operator
    participant A as finance_approver
    participant C as tenant owner
    participant S as server / VoucherService
    participant D as PostgreSQL
    F->>S: create operation + 面额/数量/期限/用途
    S->>D: claim + policy/当前身份锁 + 摘要券 + 回执
    D-->>S: COMMIT确认
    S-->>F: 首次201，一次codes（重读永不重现）
    A->>S: 原batch + expected_revision + 新operation
    S->>D: 独立maker/checker核验，激活，不入账
    C->>S: 原兑换operation + code
    S->>D: claim→batch→policy→tenant/成员/user锁
    S->>D: savepoint→ApplyFundingTx→账户锁后DB时刻
    S->>D: 核销/journal/receipt/credited/audit/终态同tx
    D-->>S: 唯一COMMIT
    S-->>C: accepted安全回执；语义拒绝为200 rejected
    Note over S,D: 提交未知不重试，客户端只GET原operation；404不证明失败
```

`VOUCHERS_ENABLED=false`是默认部署硬上限，DB policy也默认off。硬off挡create/redeem全部POST重放，旧GET不要求HMAC key，已有审批/作废/撤销仍可收尾；Recovery拒全部写。启动时开启硬上限必须严格校验独立HMAC keyring与全部历史引用，失败不监听。code与command用途分域，数据库只存摘要，不可恢复券码。

领域命令READ COMMITTED，业务根/当前授权父锁后savepoint，基础设施错误全回滚；stale撤销仅额外保留不可变rejected decision。严格白名单错误无SQL或秘密；查询REPEATABLE READ按当前平台/tenant角色复验，固定50+1与绑定scope/filter的cursor，时间UTC六微秒、金额字符串。HTTP独立4096桶/20rps全局/最多4在途，5秒预算含pool、锁、已证明回滚最多2次重试和COMMIT；取消回滚失败由pgx销毁连接，许可唯一归还。

平台控制台[批次页](../../web/src/views/VouchersView.vue)、[写入器](../../web/src/components/CommerceWriter.vue)与[安全journal](../../web/src/commerce-state.ts)实现一次展示/迟到丢弃、双审、作废/撤销和只读原回执。钱包[来源面板](../../web/src/components/FundingPanel.vue)显示累计人工/赠额与同步DB时刻。浏览器sessionStorage仅保存五项操作元数据，不保存券、正文、响应或摘要；身份epoch失效丢弃晚回，unknown与GET404不会解锁重发。赠额不是现金收入，不赋予原路退款资格。

## 站内经营告警（024-A）

当前生产源码、有效权限、真实PG/HTTP/浏览器/主进程故障、全量race/vet与019预览均通过，架构只读检查和make check通过，见[验证记录](../verification/operations-alerts.md)。`/platform/alerts` 使用平台会话；admin管理规则，admin/finance_operator/finance_approver读取和确认。HTTP预检查之外，每次读在独立只读RR事务中复查当前角色，写在actor SHARE锁等待后复查；CSRF、MFA、近期再认证、恢复和实例门禁继续有效。客户与推理Key不获得采购或平台告警读权。

```mermaid
sequenceDiagram
    participant UI as 平台告警页面
    participant API as HTTP / 独立有界准入
    participant A as alerts
    participant DB as PostgreSQL
    participant W as 双固定槽 worker
    UI->>API: operation_id / CAS / 精确字符串
    API->>A: 当前会话与敏感操作门禁
    A->>DB: actor SHARE → command → 可选control → rule → runtime → episode
    A->>DB: 规则或第一ACK / 事件 / 审计 / 原回执，同tx
    DB-->>UI: HTTP200 applied或rejected
    W->>W: 单活Guard；一槽一次任务，无排队
    W->>A: 专用APP双连接 / 单评估2秒
    A->>DB: 到期rule SKIP LOCKED → runtime
    A->>DB: 单SQL时刻 / 普通MVCC / 最多1001条来源
    A->>DB: 发生/恢复 + 样本 + runtime + 事件，同tx
    Note over A,DB: 无业务根行锁、无业务FK、无模型/邮件/资金副作用
    UI->>API: unknown时仅GET原operation
```

四种来源为持久渠道quarantined、登记采购预算`limit-spent-held`、客户pending_reconciliation及采购unknown/disputed的预占创建年龄。预算可负且保留100位累计金额；两类积压最多1001条，达到上限显示“至少”，不推算金额。两个来源部分索引按scope/created_at/C排序ID限制扫描；来源缺失或失败保留原发生记录，不能冒充恢复。

每规则至多一个未结束episode。第一ACK只记actor/time，不改变来源；条件恢复、配置实际改变、禁用和退役分别保留结束原因。配置版本、episode协作版本和内部runtime写版本独立；晚回失败须同时匹配配置及runtime版本，不能覆盖较新的成功。事件完整链、当前指针、原命令回执和状态由即时及deferred约束双向核验；退休历史不占64启用/256未退休规则名额。

```mermaid
erDiagram
    alert_control ||--o{ alert_rules : serializes_configuration
    alert_commands ||--o{ alert_rules : last_effect
    alert_rules ||--|| alert_rule_runtime : current_revision
    alert_rules ||--o{ alert_episodes : immutable_generation
    alert_rule_runtime o|--o| alert_episodes : current_unresolved
    alert_episodes ||--|{ alert_episode_events : complete_history
    alert_commands o|--o{ alert_episode_events : user_effect
```

以上关系仅在告警内部。scope_type/id为逻辑来源引用，不通过FK回锁商业表。app无DELETE、历史event不可修改，终态command不可修改；projector无新表权限。HTTP使用独立有界桶和读32/写8全局在途上限，每actor读4/写2；查询2秒、写3秒、50+1分页、显式null末页及256KiB响应上限，金额/revision/计数为字符串，时刻固定UTC六位微秒。

[角色核验](../../internal/operations/alert_roles.go)检查六张告警表及其schema的有效权限，涵盖PUBLIC/继承/列授权、GRANT OPTION、所有权、高权属性及递归SET/ADMIN可提升路径。`ProvisionFor`在同一事务完成授权与矩阵核验，外部group越权导致整次回滚；serve在任何worker/HTTP前用APP和PROJECTOR真实连接只读复验，开关关闭也执行。owner登录后SET ROLE不能作为受限连接。该检查不代替全库对象审计，也不宣称持续阻止离线owner在启动后改ACL。

`OPERATIONS_ALERTS_ENABLED=false`仅暂停评估，规则管理、读取和旧记录确认仍可用；恢复模式只读。启用时main创建专用双连接pool，worker和邮件/财务恢复生命周期分开，退出先取消并join槽再关闭pool。正常60秒评估、记录失败30秒后再观察；超过180秒或时钟回退显示stale，paused/never_evaluated与最后错误分别可见。告警不承担供应商余额认证、自动资金裁决、外发通知或HA。

## 持久化关系与不变量

```mermaid
erDiagram
    tenants ||--o{ memberships : contains
    users ||--o{ memberships : joins
    users ||--o{ session_families : authenticates
    users ||--o| identity_initialization : bootstraps
    identity_mail_subjects ||--o{ identity_challenges : serializes
    users |o--o{ identity_challenges : resets
    identity_challenges ||--o| identity_mail_outbox : delivers
    memberships ||--o{ api_keys : owns
    models ||--o{ model_capability_versions : freezes
    models ||--o{ price_versions : sells
    price_groups |o--o{ tenants : assigns
    price_groups |o--o{ price_versions : domains
    tenants ||--o{ tenant_pricing_assignments : records
    pricing_operations ||--o| tenant_pricing_assignments : proves
    pricing_operations |o--o{ price_versions : publishes
    price_groups |o--o{ request_records : freezes
    models ||--o{ route_policy_versions : routes
    channels ||--o{ channel_versions : publishes
    channel_versions ||--o{ channel_version_credentials : freezes
    channel_credentials ||--o{ channel_version_credentials : participates
    channel_versions ||--o{ model_bindings : binds
    route_policy_versions ||--o{ model_bindings : groups
    route_policy_versions ||--o| service_offer_versions : publishes
    service_offer_versions ||--|| service_offer_states : lifecycle
    service_offer_versions ||--o{ service_offer_lifecycle_events : audits
    quality_evidence |o--o{ model_bindings : qualifies_scenario
    quality_evidence ||--o| quality_evidence_withdrawals : withdraws
    execution_policy_versions |o--o{ route_policy_versions : limits
    economics_policy_versions |o--o{ service_offer_versions : values
    fx_policy_versions ||--o{ fx_policy_rates : quotes
    model_capability_versions ||--o{ channel_profile_release_evidence : scopes
    channel_versions ||--o{ channel_profile_release_evidence : qualifies
    channel_profile_release_evidence ||--o{ channel_profile_release_evidence_credentials : covers
    channel_profile_release_evidence ||--o| channel_profile_release_withdrawals : withdraws
    channel_profile_release_evidence |o--o{ model_bindings : authorizes_commercial
    channels ||--o{ cost_versions : costs
    api_keys ||--o{ request_records : authorizes
    request_records ||--|| reservations : reserves
    request_records ||--o{ upstream_attempts : attempts
    request_records ||--o| request_economics_snapshots : freezes_economics
    upstream_attempts ||--o{ attempt_cost_components : inner_costs
    request_records ||--o{ metering_events : measures
    upstream_attempts |o--o{ metering_events : identifies
    metering_events ||--o{ finalization_records : evidences
    upstream_attempts ||--o{ provider_cost_corrections : corrects
    channel_credentials ||--o| credential_procurement_bindings : permanently_binds
    procurement_accounts ||--o{ credential_procurement_bindings : shares
    upstream_attempts ||--o| procurement_reservations : procurement_hold
    credential_procurement_bindings ||--o{ procurement_reservations : freezes
    procurement_accounts ||--o{ procurement_reservations : aggregates
    procurement_reservations ||--o{ procurement_budget_events : changes
    procurement_reservations ||--o{ procurement_evidence_identities : deduplicates
    procurement_reservations ||--o{ procurement_cost_proposals : adjudicates
    procurement_accounts ||--o{ procurement_balance_observations : observes
    cost_versions |o--o{ upstream_attempts : freezes
    price_versions ||--o{ request_records : freezes
    request_records ||--o| settlements : settles
    tenants |o--o{ periodic_budget_controls : tenant_scope
    api_keys |o--o{ periodic_budget_controls : key_scope
    procurement_accounts |o--o{ periodic_budget_controls : supplier_scope
    periodic_budget_controls ||--o{ periodic_budget_windows : observes
    periodic_budget_controls ||--o{ periodic_budget_allocations : tracks
    periodic_budget_windows |o--o{ periodic_budget_allocations : original_window
    periodic_budget_allocations ||--o{ periodic_budget_events : applies
    periodic_budget_controls ||--o{ periodic_budget_events : serializes
    periodic_budget_controls ||--o{ periodic_budget_configuration_versions : versions
    periodic_budget_operations ||--o| periodic_budget_configuration_versions : proves
    journals ||--o{ journal_lines : balances
    tenants ||--o{ funding_receipts : receives
    journals ||--o| funding_receipts : proves
    credit_orders ||--o| funding_receipts : manual_source
    payment_captures ||--o| funding_receipts : sandbox_capture_reference
    commerce_commands ||--|| commerce_operation_receipts : terminates
    voucher_batches ||--|{ vouchers : issues
    vouchers ||--o| voucher_redemptions : redeems
    voucher_redemptions ||--|| funding_receipts : grant_source
    voucher_batches ||--o{ voucher_revocations : proposes
    voucher_revocations ||--o| voucher_revocation_decisions : decides
    ledger_accounts ||--o{ journal_lines : posts
    request_records ||--o| recovery_jobs : recovers
    tenants ||--o{ projection_outbox : projects
    projection_outbox ||--o{ projection_receipts : consumes
```

图为核心业务关联，省略复合外键、审计表和每个金额字段；实际约束以[001 核心](../../migrations/001_core.sql)、[002 计费](../../migrations/002_billing.sql)及[后续追加迁移](../../migrations)为准。关系中的“拥有/授权”是业务归属，不表示可绕过 tenant/member 复合校验。 ER中的payment_captures与funding_receipts关系仅表达source_kind='sandbox_capture'且source_id精确匹配capture ID的核验范围；它是TEXT引用，不是数据库外键或完整capture图证明。

| 数据域 | 事实与版本边界 |
| --- | --- |
| 身份 | users/password_revision、session_families/sessions、memberships、tenant/member grants、api_keys；初始化标志不可变；mail_subjects/challenges/outbox用途绑定、单次消费与受控秘密清理 |
| 目录 | models.public_visible/public_revision为独立公开线，默认私有；model_capability_versions、channel_versions、route_policy_versions、model_bindings、price_versions、cost_versions 为已发布历史事实；018 冻结成本模式/未知处理/两维上限，逐 attempt 固化报价 |
| 发布资格 | channel_profile_release_evidence/credentials/withdrawals 为 insert-only 证据与覆盖；route release_intent 缺省 test_only，commercial binding 冻结证据 ID，发布与重激活复核 direct 范围、撤回、成本、问题和 live 凭据覆盖；不新建客户或资金事实 |
| 周期预算 | 六表保存稳定control/配置版本/原窗/allocation/不可变event/operation；source stamp和scope屏障保护首次导入，所有projection由精确源event派生；账务与HTTP/控制台已接，专项/多tab/隔离main通过，020最终相关回归/预览已通过，独立三态核验器专项通过，当前源码交叉回归继续 |
| 分组售价 | price_groups状态/配置revision、tenant独立pricing_revision、不可变pricing_operations/safe_input/result与归属事件；request固定域/revision/观察时刻，旧三列全NULL是legacy |
| 凭据池与运营 | channel_version_credentials 固化成员与 revision；撤销永久生效；channel_batch_operations 保存整批 applied/rejected 回执和同事务审计 |
| 调用 | request_records、request_idempotency、reservations、upstream_attempts、metering_events、finalization_records 固化派发与终结依据 |
| 财务 | ledger_accounts/journals/journal_lines 平衡；settlements 唯一；credit/refund/reconciliation 用独立制单/审批身份 |
| 共同入账 | funding_receipts逐source/journal唯一；manual_credit/voucher_grant精确两分录与唯一credited；九表提交保护与A1六命令/当前授权、版本化HMAC及未知COMMIT保护已接通 |
| 采购 | procurement_accounts共享累计预算；credential_procurement_bindings永久归属；procurement_reservations逐attempt占用；budget_events/evidence_identities/commands不可变；cost_proposals双人审批；balance_observations仅人工证据 |
| 告警 | alert_control/commands/rules/runtime/episodes/events；配置、协作和内部写版本独立；完整事件链、第一ACK、同事务终态命令与runtime双CAS；来源逻辑引用，不回锁业务表 |
| 恢复与统计 | recovery_jobs、recovery_gate、projection_outbox/receipts、report_totals/active_report_projection；统计可重建，不能反向成为资金事实 |
| 发现与解释 | 目录发现结果/历史/dynamic stale，以及每次 attempt 的候选解释；目录发现不自动发布模型、价格或授权 |

Key 有三条互不覆盖的 CAS 版本线：015 `access_policy_revision` 管 IP/CIDR；016 `limit_revision` 管 RPM/burst/concurrency；017 `configuration_revision` 管名称、模型/地域、累计预算和期限。消费产生的 spent/held 不会让配置版本失效。发生冲突或写入结果未知时，控制台进入只读核查，再由用户开始新编辑，不能自动重试写操作或凭一次相等 GET 宣称原操作成功。合同见[015](../../specs/015-key-access-policy/spec.md)、[016](../../specs/016-key-runtime-limits/spec.md)、[017](../../specs/017-key-configuration/spec.md)。

渠道版本/池版本、价格/成本和请求历史不能被编辑覆盖。渠道启停、隔离和凭据撤销是当前准入闸门，能限制已有发布绑定；换新凭据池需要显式重新发布路由。迁移以校验和验证，已应用 SQL 不能修改。

<!-- architecture:security -->
## 身份、密钥、网络与观测

Console 使用高熵 Cookie session、CSRF/Origin 检查和 bcrypt 密码；敏感写操作要求近期重新认证。MFA 默认可选，支持 TOTP 二维码、手动密钥和一次性恢复码；`MFA_ENFORCE_PLATFORM=true` 可要求平台/财务绑定，主动启用的账号始终遵守自己的 MFA。API Key 只在创建时返回明文，数据库保留 HMAC 摘要；上游凭据加密保存，历史版本使用 keyring 轮换。[可选 MFA 决策](../decisions/ADR-003-optional-mfa.md)、[身份实现](../../internal/identity)、[密钥实现](../../internal/security/security.go)。

022券使用独立有版本HMAC，code验证与command指纹域分离；与登录Pepper和上游AES keyring不互换。admin仅管理开关/只读，finance_operator制单/原maker作废或提撤销，finance_approver独立审批，tenant owner兑换，billing_viewer仅来源只读。HTTP预门禁后领域再次以当前DB身份核验；projector不得读取任何券/source/commerce command，普通app保留白名单状态列写权，离线owner负责迁移/provision。券秘密只在首次201返回，不进入审计/日志/持久浏览器journal。

入口默认不信任 forwarded headers。只有连接对端命中显式可信代理 CIDR，才接受反代覆盖写入的单值 `X-Real-IP`，用于来源限制与登录限流。上游按渠道网络策略限制 scheme、主机、端口、解析地址和重定向，防止配置后的 SSRF/DNS 重绑定。反代关闭生成 POST 自动重试及 SSE buffering。[客户端地址](../../internal/security/client_ip.go)、[上游网络](../../internal/provider/network.go)、[反代配置](../../deploy/nginx.conf)。

当前单活进程的 Key 桶最多 4096 个，不按 TTL 驱逐；重启恢复满桶，运行限额并非跨实例/跨重启的持久计费额度。默认每 Key 60 RPM/burst 20/concurrency 16，平台 6000 RPM/burst 200，租户 300 RPM/burst 40，全局并发 100、租户 32。额度真实性由数据库的冻结/已消费保证。020的周期硬限额是独立持久准入，不受内存桶重启影响；管理HTTP/UI已接并通过专项/浏览器，020最终相关回归与预览升级通过，当前源码交叉回归继续。全局内存锁内不执行数据库查询。[桶边界](../../internal/server/key_runtime_limiter.go)、[运行限额证据](../verification/key-runtime-limits.md)。

日志与指标保留 request_id、阶段、受限错误码、耗时、终态及最小计量事实；不记录 prompt、模型输出、完整上游 body、会话或密钥。路由解释也不暴露上游地址或凭据。`/metrics` 仅实际 loopback 对端可访问，反代需禁止外部暴露。`/health/live` 表示进程存活；`/health/ready` 联合 DB、实例保护与恢复模式报告，不是供应商 SLA。[telemetry](../../internal/telemetry)、[服务端观测入口](../../internal/server/server.go)。

<!-- architecture:deployment -->
## 部署、角色与故障恢复

```mermaid
flowchart LR
    Internet[公网客户 / 控制台浏览器]
    TLS[外部 TLS 反代\n覆盖 X-Real-IP\nSSE 不缓冲 / POST 不重试]
    App[单活 Go 进程\n内嵌前端 + API + worker]
    AppRole[app 受限数据库角色]
    ProjectRole[projector 独立角色]
    PG[(私网 PostgreSQL\n事务与 advisory lock)]
    Owner[离线 owner / migrator\n迁移、provision、维护]
    Backup[受保护备份\nDB + keyring + AUTH_SECRET]
    Suppliers[允许的上游 API]
    MailSMTP[配置的 SMTP\nTLS 验证 / 最多2连接]
    Internet -->|HTTPS| TLS
    TLS -->|loopback 监听| App
    App --> AppRole
    App --> ProjectRole
    AppRole --> PG
    ProjectRole -->|投影最小权限| PG
    Owner -->|停流 / 排空后执行| PG
    PG --> Backup
    App -->|SSRF 约束的 TLS 出口| Suppliers
    App -->|独立有界邮件 worker| MailSMTP
```

默认形态为单应用实例 + PostgreSQL + TLS 反代，由仓库自带的 Compose/部署脚本完成部署；1Panel 等面板仅作为可选运行环境，不构成部署前提或验收门禁。数据库不公开端口，应用对反代暴露本机监听；app、projector 与 owner/migrator 必须分角色。身份表app仅状态需要的列级UPDATE，projector无身份表读取/写入；密文离线重包仅owner且不恢复已清秘密。CLI 仅 `migrate` 使用迁移连接，其他命令只验证迁移；启动要求单独 `PROJECTION_DATABASE_URL`，拒绝与 app 同一角色。[Dockerfile](../../Dockerfile)、[Compose](../../compose.yaml)、[部署手册](../runbooks/deployment.md)。

025-A0窄切片补齐Compose的021注册/恢复、MAIL_TRANSPORT和六项SMTP配置透传，仅app获得这些环境；默认注册关闭/邮件disabled，迁移与provision不获得SMTP秘密。常规Compose仅保留PAYMENTS_MODE=off，不注入隔离沙箱manifest/worker DSN。YAML/九项声明默认与合成覆盖、环境隔离/原角色端口排空边界的静态检查通过；全局Docker CLI仍无compose插件；另从Homebrew官方SHA验证的隔离Compose 5.6.1完成默认/合成覆盖的真实config --quiet和JSON渲染、九字段/环境隔离检查，见[实际渲染](../verification/compose-render-025.json)。独立临时Colima profile因官方VM镜像下载超时未启动，已删除本轮profile并确认既有profile未变，见[运行环境记录](../verification/compose-runtime-025.json)。容器、1Panel和正式邮件仍须各自验收；此前[静态记录](../verification/compose-config-025.json)保持原未执行结论，[合同](../../specs/025-production-ha/a0-compose-config-contract.md)限定配置范围。此片没有改变模块、数据或单活模型。

单活由 PostgreSQL advisory lock `782193402` 保证，新增副本不能当成 HA。实例保护失败会撤销 ready、取消上游 context 并停止服务；新的正常实例先等待前驱未结束请求的持久 deadline + 5 秒窗口。正常 SIGTERM 关闭 ready，并给予最多 310 秒 HTTP 排空。迁移仅用 `782193401` 串行化迁移，`provision` 也不会自动获取服务锁，两者依赖操作人先停流、排空再执行。离线报表重建和 secrets rewrap 额外强制 `MAINTENANCE_MODE=true` 并尝试取得服务锁；备份/恢复脚本同样使用服务锁。不能把迁移串行锁误认为在线服务已被自动停流。

正常 worker 每 10 秒检查实例保护；非恢复模式下以5秒限时处理最多100个客户恢复任务，再独立以5秒限时处理最多100个采购遗留attempt，随后以独立角色、5 秒限时最多 50 批 × 200 条消费投影 outbox。worker 只推进持久事实和幂等财务状态。恢复模式提供业务只读与恢复授权接口，禁止派发、探测和后台资金恢复；重新开放付费流量须完成双人恢复授权并重启。离线投影重建切换 active projection，不改账本。[进程 worker](../../cmd/moni-aigate/main.go)、[恢复闸门](../../internal/operations/recovery.go)、[报表重建](../../internal/billing/rebuild.go)。

备份需要数据库与解密/认证材料共同保护；只有数据库备份无法恢复上游凭据及 Key 校验。故障恢复依赖持久 evidence、唯一结算与补偿，不重发模型请求。[备份恢复手册](../runbooks/backup-restore.md)、[故障注入记录](../verification/mvp-failure-recovery.md)、[014 正常进程排空](../verification/mvp-release-qualification.md)。容器运行、真实网络分区和异地灾备仍需独立环境验收。

离线恢复省略源环境的数据库授权。恢复事务收回质量证据触发器函数的默认 PUBLIC 执行权，并锁存恢复闸门。应用和投影权限在恢复后由角色 provision 重建。[恢复脚本](../../scripts/restore.sh)、[演练](../../scripts/backup-restore-drill.go)。

<!-- architecture:status -->
## 后续实施的依赖与并行边界

**现行阶段路线（2026-11-10）**：以[四阶段路线](../design/phase-roadmap.md)为准。第一阶段为固定版本 New API 核心业务能力对齐，加文本基础渠道路由与共享钱包结算，协议、媒体、任务和 Realtime 以 deterministic mock 验收；第二阶段为 Bifrost 风格文本数据面；第三阶段为 OpenRouter 风格文本动态路由；第四阶段才是真实供应商认证与生产。前三阶段的渠道与动态路由只覆盖文本：媒体经 `media.Registry` 解析到单个 adapter，`media_*` 表没有 channel/binding，不经过 `routing.Plan`；文本与媒体共享钱包、journal 与 funding lot，但请求、预占、attempt、观察和结算分属两族表，本页不把它们描述为同一组物理表。下段 2026-11-04 顺序与旧候选依赖图保留为历史。

2026-11-04 实施顺序（历史）由[027现行来源](../../specs/027-wallet-sources/spec.md)、[一体化设计](../design/integrated-wallet-media.md)和[028统一计量/媒体规格](../../specs/028-unified-metering-media/spec.md)决定：来源闭环 → 六文本统一向量计量 → 同步媒体 → 异步任务与实时轮次 → 部署/供应商验收 → 性能。下面旧候选依赖图保留研究背景，不再把catalog/profile/proof或其历史组合列为现行媒体前置。

下图是实施依赖，虚线表示可独立推进的设计或纯算法切片；它不表示当前运行时已调用这些模块。当前资金和请求链仍以上文实线系统图为准。阶段完成后先收口证据、更新本页和HLD/LLD，再推进依赖方。

```mermaid
flowchart TB
    Base[当前商业网关与本地应用支付\n已实现，限定本地验收]
    Source[C0 来源追踪\n候选DDL与直接SQL回归已验]
    Catalog[C0 静态对象和最小权限\n固定profile expected / 同RR checker已实现]
    Gate[C0-T0/T1 双锁与私有单次RR\nONLY125与固定catalog stage]
    Permit[C0-T2 维护Permit已实现\n实际身份与完整前驱]
    Lease[C0-T3 ReadLease与七类扫描已实现\n旧五局部 / 68表七算法 / 84表八算法\n固定来源与钱包域coverage]
    Replay[C0 独立全源与来源重放\n不调用写侧planner或SQL谓词自证]
    Init[C0 basis / 最小seed / 纯init计划已实现\n受保护开账事务已实现 / 库级候选\n未知提交观察与在线接线仍后续]
    Online[C0 全资金路径接线\n来源、预占、收尾、消费退款]
    Refund[C1 原路退款\n双审、原来源留置、最终证据]
    Dispute[C2 拒付与债务\n风险先提交、精确回收及反转]
    Recovery[C3 交叉及旧备份恢复\n完整外部事实与离库checkpoint]
    Products[023-C 商品订阅\n非现金权益与本金价值分账]
    Media[024 后续协议和媒体\n硬计量上界、实际usage认证]
    HA[025 生产与共享执行\n容器、恢复、共享许可、真实多进程]
    Perf[最后性能阶段\n商业检查保留、首字节及首内容分报]
    Pure[已实现纯分配与计量\n尚未进入生产资金请求链]
    Wire[C1-P 独立退款v2协议\n纯层已实现并专项验证，不能开放退款]
    Mail[025 配置渲染与邮件进程\n窄片已验，不等于完整生产/HA]
    Base --> Source
    Source --> Catalog --> Gate --> Permit --> Lease
    Source --> Replay
    Lease --> Replay
    Lease --> Init
    Replay --> Init --> Online
    Online --> Refund --> Recovery
    Online --> Dispute --> Recovery
    Recovery --> Products
    Products --> HA
    Media --> HA --> Perf
    Pure -.-> Online
    Pure -.-> Media
    Wire -.-> Refund
    Mail -.-> HA
```

C0[静态检查](../../specs/022-self-service-payments/c0-schema-check-contract.md)、[维护身份](../../specs/022-self-service-payments/c0-permit-contract.md)、[运行helper](../../specs/022-self-service-payments/c0-runtime-helper-contract.md)和[独立重放](../../specs/022-self-service-payments/c0-verifier-contract.md)是分别审阅的合同；维护事务中的核验不冒充APP启动时的新只读事务证明。资金写入、迁移及共享源码由指定负责人串行修改；纯退款协议、只读审查、控制台合同和隔离部署准备可以并行。占用专用库InstanceLock的真实main验收串行执行，不能同时升级长期预览。

T3初版的billing/PB→maintenancetrust依赖曾将固定catalog初始化带入普通main和领域测试child。当前按[隔离合同§7](../../specs/022-self-service-payments/c0-read-lease-contract.md#7-ci-启动回归后的维护集成隔离根冻结)改为maintenancescan单向依赖billing/PB及maintenancetrust→fundinglotcatalog，普通生产与billing/PB测试依赖图不得包含维护/catalog；可执行依赖门禁防止测试重新引入。独立维护消费者仍eager完成固定SHA、严格有界expected、完整DTO/模板及全root canonical字节认证，expected raw parser、owned span缓存、digest后完整bytes.Equal和固定字段预编译全部保留。普通main不再为未使用的维护模块支付初始化成本。既有CLI/helper/main期限、600秒包期限和五秒发行预算不变；历史[启动测量](../verification/catalog-startup.md)仍只证明catalog自身优化，不能当作本次隔离或网关首字节验收。

本地 `make verify-mvp` 使用 `go test -race -p 1` 按包串行访问同一专库，保留全部包/测试、包内显式并发及原期限；这是专库验收调度，不授并发容量或远端CI结论。此前本地串行整仓1172.881秒成功保留原版本身份，精确提交`f572bbd`的[CI run 41359784155](https://github.com/workhold/moni-aigate/actions/runs/41359784155)仍在billing-0原12秒helper、server-2/3原10秒main与other周期核验CLI原60秒观察失败；普通路径不必要的eager初始化是本次隔离要移除的依赖问题。本次修改后的原失败进程、真实双reader/资源界、无权威core、完整整仓及新精确提交CI均须重新验收，结果由[隔离修复记录](../verification/maintenance-integration-isolation.md)，不借用此前本地或T2 CI通过。

## 当前能力与后续边界

| 能力 | 当前状态 | 依据/限制 |
| --- | --- | --- |
| 商业闭环 | 已实现，限定本地验收 | 人工双人入账 → 客户授权/Key → 六协议调用 → 预占/结算 → 报表/成本/退款；[014](../verification/mvp-release-qualification.md) |
| 模型/渠道经营 | 已实现 | 不可变版本、三格式发现、1..32 成员池、跨渠道整批启停；[011](../verification/model-discovery.md)、[012](../verification/credential-pools.md)、[013](../verification/channel-operations.md) |
| Key 经营 | 已实现 | 来源策略、动态运行限额、模型/地域/预算/期限三版本独立编辑；[017 验证](../verification/key-configuration.md) |
| 来源追踪核验基础 | C0完整来源读取与库级候选受保护开账已接线 | [68表合同](../../specs/022-self-service-payments/c0-complete-source-reader-contract.md)与[实现](../../internal/fundinglotscan/reader.go)：同lease扫描固定列并集，七算法、ordinary精确排除、原生时间资格、共享100000行/16MiB；[维护入口](../../internal/maintenancescan/complete_sources.go)绑定原Permit与第六kind。旧五局部scope不变；物理EOF与业务coverage独立，Unproven不授资格。另有[84表八算法](../../internal/fundinglotscan/wallet.go)与[第七kind维护入口](../../internal/maintenancescan/source_wallet.go)，实际调用lot重放并绑定原Permit；另有109表basis与strict v2独立叶子；[受保护开账](../verification/protected-init-phase.md)已装配；新增库级独立停服epoch观察，见[观察流程](#独立停服-epoch-观察)；独立[APP完整运行核验](#独立-app-完整资金运行核验)实现已汇合；限定验证见记录、完整经营验收仍有PB门禁；正式迁移、进程startup/ready、线上资金接线和生产CLI仍后续；[读取验收](../verification/source-wallet-reader.md) |
| 商品价值/期限纯算法 | C-V已实现，无生产接线 | [productvalue](../../internal/productvalue/value.go)精确端点价值差、原本金分区索引归因、UTC6原锚点月/半开term；[合同与专项](../../specs/023-periodic-products/c-value-contract.md)，无购买/权益发放/退款授权 |
| 上游模型成本 | 已实现 | 每渠道精确上游模型的输入/输出单价、生效版本、每attempt快照及unknown；受控采购更正双人审批，尚无自动供应商账单同步 |
| 经营报表与CSV | 026已接平台HTTP/控制台，限定专项验收见记录 | 最长31天/5000请求；消费收入一次、全部尝试成本、退款净额，未知成本或未结算时毛利待核对；独立于累计钱包异步投影，[架构](operating-reports.md)、[验证](../verification/operating-reports.md) |
| 资金来源与钱包开账 | 027已实现现行四写入口、正式023、CLI、HTTP与控制台，专项验收见记录 | 六表来源与开账原件，非现金opening、FIFO和逆序消费退款；新库策略，无历史无损升级或真实原路现金退款；[架构](wallet-sources.md)、[验证](../verification/wallet-sources.md) |
| 成本感知自动路由 | 018 已实现，限定本地验收通过 | 最高优先级内保守 big.Int 比价、未知拒绝、两维采购单价上限，候选/attempt/sending 报价同步；[规格](../../specs/018-cost-aware-routing/spec.md)、[真实 PG/浏览器/预览证据](../verification/cost-aware-routing.md) |
| 文本动态路由 | 033 已实现并完成本地完整 029；真实供应商与生产资格仍独立 | `current_015_phase3_dynamic_routing.sql`、物理模型、完整候选决策、auto、统计排序、粘性、最低毛利门禁和只读回放已进入当前代码；仅 Chat 接受 route 偏好，媒体/任务/Realtime 不参与。见[规格](../../specs/033-text-dynamic-routing/spec.md)与[验证](../verification/phase3-dynamic-routing.md)；P0 场景质量/现金经济基础见下项 |
| 041-P0 经济基础 | direct test-only 内部接缝已实现；配置管理HTTP、真实供应商、external commercial与生产资格未开放 | 不可变 offer/task/quality/execution/economics/FX、Reserve 快照、fixed-full、单attempt、累计成本与统一贡献毛利报表；见[合同](../../specs/041-profit-hybrid-platform/p0-economic-foundation.md)、[迁移](../../migrations/current_016_profit_economics.sql)与[P0验证](../verification/041-p0-economic-foundation.md) |
| 041-P1 K3-Dynamic | direct test-only 商品与公开披露已实现；配置管理HTTP、真实供应商、external commercial与生产资格未开放 | `k3_dynamic_rules_v1` 规则行披露发布/读取共用校验、branded_dynamic 无降档发布约束、严格 reasoning 拒绝、公开 `dynamic_offer` 字段与控制台规则行；见[合同](../../specs/041-profit-hybrid-platform/p1-k3-dynamic.md)与[P1验证](../verification/041-p1-k3-dynamic.md) |
| 媒体/任务/Realtime 路由 | 不参与路由（前三阶段） | 单 profile、单 adapter；`media_*` 表无 channel/binding；与文本共享钱包与账务；媒体动态路由需另立 SDD，见[HLD 结构边界](../design/HLD.md#文本与媒体的结构边界和路由范围2026-11-10) |
| 共享采购账户/预算 | 019已实现，限定本地验收通过 | [冻结合同](../../specs/019-procurement-accounts/contract.md)；跨渠道/Key/租户共享累计预算、逐attempt预占、未知占用和双人更正；周期硬预算已由023-B扩展；余额仅人工证据，供应商余额/账单自动同步待后续 |
| 公开模型目录 | 020已实现，限定本地验收通过 | 默认私有、安全DTO、当前价、筛选/分页、独立准入与admin公开CAS；[020验证](../verification/public-catalog.md) |
| 自助商业化 | 021与022-A完成限定本地验收；B0独立沙箱已编码并通过专项PG，真实进程短程通过、旧版本20代长程完成、最新补丁/精确故障另验；023-A完成限定本地验收 | [A证据](../verification/funding-vouchers.md)、[A1冻结接口](../../specs/022-self-service-payments/a-domain-contract.md)、[B0运行合同](../../specs/022-self-service-payments/b-runtime-contract.md)及[运行证据](../verification/payment-sandbox.md)区分纯协议、实际沙箱、未验故障；B1资金/身份/代次核心已冻结并通过SQL原型，B2已追加021并实现Go第三来源/十方向资金核验/三角色权限，真实PG专项通过；B3领域/worker/HTTP/UI/main已接线，专项与真实进程/浏览器整链通过限定本地验收，真实在途SIGTERM与Guard失权补验已通过；[023草案](../../specs/023-periodic-products/spec.md)、[A0精确合同](../../specs/023-periodic-products/a-contract.md)及[根复核](../../specs/023-periodic-products/review.md)已完成，A已通过[真实PG/浏览器/预览验收](../verification/tenant-pricing.md) |
| 站内经营告警 | 024-A已实现，限定本地验收通过 | 四固定来源、站内第一ACK、完整历史与命令、默认off双槽评估、独立准入与有效数据库角色核验；[024证据](../verification/operations-alerts.md) |
| 更多协议与运行形态 | 024纯计量已实现；028统一文本/媒体/任务/Realtime合同已形成，生产替换仍待实施 | [024](../../specs/024-extension-platform/spec.md)划分站内告警、媒体计量/异步/长连接/外部身份；[告警精确合同](../../specs/024-extension-platform/a-contract.md)经独立反例审查修正后冻结019，隔离DDL/行为/权限/源EXPLAIN原型通过；生产领域/worker/HTTP/UI已接通，真实PG/HTTP/浏览器/主进程故障、全量race与019预览均通过，架构只读检查和make check通过；[025](../../specs/025-production-ha/spec.md)定义真实进程故障、共享许可/HA与生产出口；媒体/Realtime/多活尚未完成 |
| 同步图片 HTTP MVP | 已接当前媒体商业链路，限定本地验收 | `POST /v1/images/generations`、结果访问控制、幂等和未知消费边界已覆盖；有数据库时复用 media request/attempt/observation/reservation/settlement、wallet 和不可变 artifact，开发环境使用 mock provider；[HTTP说明](../design/image-http-mvp.md)、[验证](../verification/unified-metering.md) |
| 容器/生产与正式供应商 | 部分未验收 | 025-A0静态透传和隔离Compose实际渲染已验，实际容器未验；正式渠道 usage/硬界、网络分区/异地灾备与发行许可仍是门禁 |
| 性能 | 目标未达成 | 历史 007 本机 100 并发额外首字节 P95 61.56–69.74ms；目标 4vCPU/8GB 下 ≤50ms，未完成 Rust LiteLLM/Bifrost 同条件对比 |

性能中的“额外首字节”是网关相对于同一 fixture 直连所增加的延迟，首有效内容单独记录；它不等同于真实模型的首 token 时间。历史数据只代表对应版本与本地环境，不能推出新增能力后的当前性能或与竞品相近。[容量方法](../verification/capacity.md)、[007 原始结果](../verification/dispatch-read-batches.md)。

018 本地验证包括真实 PostgreSQL 全 Go race、122 项前端测试及 strict 构建、vet/build、隔离真实 main 的两次完整 SSE、完整路由 CAS 冲突后只读核查与显式新编辑、390×844 移动布局和资金核对；客户两次各收 20 微元，对应采购成本 8/22 微元，客户 held 为 0 且账本平衡。预览 58123 已应用 013 迁移/provision，并以受限角色 ready、非恢复模式运行，首页与 29 项 assets 匹配。这些结果不替代正式供应商、容器、灾备或性能发布门禁；详细执行与资源清理见[018 记录](../verification/cost-aware-routing.md)。

019增加真实PG采购预算/证据/审批竞态及最小角色验证，前端141项与strict构建、全Go race/vet通过；浏览器持久CAS冲突、人工观察、一次SSE与采购资金核对通过，最终仅“余额未知”文案重建后另做窄补验。两轮均客户20/采购22微元、held0和账本平衡，QA资源/秘密清理。预览58123已迁移014/provision并运行最终包，首页和32项assets匹配。证据与首轮/最终包摘要见[019记录](../verification/procurement-accounts.md)。

020增加真实PG公开投影/CAS/分页/异常大行与匿名准入测试，前端156项、strict构建和全Go race通过；最终SQL长度保护修订后另跑catalog/server专项race通过。真实main浏览器验证默认私有、管理员409后只读核查/显式新编辑、精确大整数/零价/缺价、筛选和下架恢复、390px布局，资金事实和生成请求全0；QA资源秘密已清理。58123已迁移015/provision并运行最终包，首页与35项assets匹配。完整证据见[020记录](../verification/public-catalog.md)。021已接续交付身份迁移/事务、公开HTTP、outbox/worker和四个匿名页面；186项前端/strict、最终身份/HTTP代码全Go真实PG race、vet通过，运行器身份生命周期补验11.792s。隔离真实main+本地SMTP/浏览器验证邮件请求、证明GET/fragment清理、零权益及新密码登录；注册与改密提交由HTTP验证，不冒称浏览器修改凭据。零推理/资金、proof单次、outbox终态清密文及资源清理通过。58123已升级016、ready非恢复、首页与40assets匹配，默认注册关闭/邮件disabled；真实SMTP另门禁。[021证据](../verification/self-service-identity.md)。

022-A在017阶段完成限定本地验收，历史包/预览证据见[022记录](../verification/funding-vouchers.md)。023-A现已完成018/helper/管理HTTP/客户报价/控制台，真实PG分包race及并发/COMMIT代理、227项前端/strict、真实main三模式与失败清理16.160s、隔离浏览器与账本核对通过。三笔调用收费8/20/20微元，采购均12，缺组价无新request/扣款，退休原归属继续，调回默认不改旧快照。023-A验收时58123升级018/provision，首页与48assets匹配当期包；历史[023证据与包摘要](../verification/tenant-pricing.md)。024-A验收时已升级019/provision，受限APP及projector有效权限核验在worker/HTTP前通过；ready非恢复，首页及50assets匹配最终包，注册/邮件/券/告警评估默认off，账号与资金事实未变。告警完整链路与主进程故障、最终全Go真实PG race/vet、251项前端和strict构建通过；[024证据](../verification/operations-alerts.md)与[当前包摘要](../verification/operations-alerts-024-preview.json)。

022-B0-P保留标准库纯协议race/vet/89.4%覆盖及393430次fuzz证据。M/Q已实现独立进程装配、模拟器/receiver仓储、HTTP/双槽回调、完整启动权限证明（含精确namespace row/array及额外执行对象拒绝）和离线非空资金fixture；专项真实PG/race、并发/签名/故障消费及资金不变通过。真实进程短程及旧版本20代长程已通过；最新补丁/COMMIT丢包/精确崩溃等仍按[运行证据](../verification/payment-sandbox.md)独立收口，021与B2第三来源已独立实施，B3订单/worker/main现已接线，真实主进程/最终浏览器整链通过限定本地验收，真实在途SIGTERM与Guard失权补验已通过。023-B的[精确合同工作稿](../../specs/023-periodic-products/b-contract.md)已形成核心/命令/权限SQL及真实PG并发原型，源同步/首配/派发反例已修订，B核心/HTTP/UI与020预览已完成限定验收，独立只读核验器专项已通过，C商品/订阅继续独立门禁；024-A生产代码、有效角色边界、全量race/vet、真实PG/HTTP/浏览器/主进程故障与019预览均已验证，架构只读检查和make check通过。025与最后性能阶段继续按独立门禁推进。

最终重建已补验历史不完整报价的只读兼容和分页游标校验；新报价仍须两维完整，既有成本管控不接受部分报价。首轮包与最终包的验证摘要分别保留，最终包另完成浏览器核查/发布及一次 HTTP SSE/资金核对、资源清理和预览更新，见[最终补验](../verification/cost-routing-018-final-browser.json)、[最终清理](../verification/cost-routing-018-final-harness.json)、[最终预览](../verification/cost-routing-018-preview.json)。这不改变上述模块或请求/财务边界。

<!-- architecture:evolution -->
## 每次变更如何同步这份架构

本文件、[演化记录](changes.md)和[机器清单](architecture-manifest.json)共同组成当前架构快照。源码映射是阅读入口，SHA-256 清单检测新增/修改/删除，不需要仓库已有提交。每个快照保留复核时间、变更理由、源文件数量/摘要及后续增量路径。

工作顺序为：阅读对应规格 → 设计缺口先补 SDD/HLD/LLD → 实现与相关验证 → 更新本文件受影响的图、边界、能力状态和来源 → 并行结果汇总后显式复核 → 刷新并执行只读检查。若代码没有改变架构结构，也必须复核现有描述，并在理由中说明结论。要求见[根 AGENTS.md](../../AGENTS.md)。

当前工作划分、可并行实现的边界及各阶段前置依赖见[交付与并行计划](../design/delivery-plan.md)。共享接口/数据合同先冻结；各任务完成专项验证后，由集成人合并检查跨模块行为、能力状态与统一架构，最后建立同一个可复核快照。

```sh
# 源码/设计稳定后，由完成语义复核的集成人执行；理由必须描述实际变更。
go run ./scripts/check-architecture --refresh --reviewed --reason '实现变更与架构影响；同步对应状态/链路/数据边界'
go run ./scripts/check-architecture

# 等价快捷入口；make check 和 make verify-mvp 也执行只读检查。
make architecture-refresh REASON='本次变更与架构影响'
make architecture-check
```

默认检查不会修改任何文件，CI 只运行默认检查；不能用自动 refresh 掩盖缺失的设计。覆盖 `cmd/internal/migrations/scripts/deploy/.github/web`、`specs`、`docs/design/runbooks/verification/decisions`、`docs/architecture` 下后续支持文档/图和根级依赖/构建/部署配置；新目录中的常见代码与配置扩展名也自动纳入，避免新增模块漏检。排除 `.git`、`.local`、`bin`、依赖缓存、`node_modules`、精确 `.vite` 缓存目录组件、`web/dist` 等产物、架构写入临时文件和私密 `.env*`（保留 `.env.example`），不以修改时间判断。正文要求主要架构章节与至少三张 Mermaid 图，并检查本地链接没有失效或越出仓库；正文、演化记录也有独立摘要。

主架构十六张、[C0细化视图](funding-lot-catalog.md)、[维护Gate、Snapshot、Permit与ReadLease细化视图](maintenance-gate.md)及根README概览各一张，共十九张Mermaid图。T2版本使用官方npm Mermaid12.2.0解析及独立临时浏览器实际渲染，原[渲染证据](../verification/architecture-maintenance-authority.json)仅绑定当时四份正文SHA；T3首片十九图也曾使用同版官方Mermaid与独立临时浏览器实际渲染，见[历史T3图证据](../verification/architecture-maintenance-read-lease.json)及[T3集成记录](../verification/maintenance-read-lease-integration.md)。本次维护集成隔离再次修改依赖图，使用同版Mermaid与独立临时浏览器重新解析并渲染十九图，精确正文与PNG身份见[隔离图证据](../verification/architecture-maintenance-integration-isolation.json)，不覆盖旧图记录。此前十六图与检查器race/vet保留原[架构同步验证](../verification/architecture-sync.md)。每轮内容快照均由集成人汇总全部文档后显式刷新，交付前确认只读检查通过。

工具可以发现“源代码或设计已经变化，但架构快照尚未复核”，不能证明自然语言与实现语义一致。`--reviewed` 是执行人的明确复核声明；需要阅读代码、图与验证边界，不能机械刷新。修改覆盖策略也属于代码变更，必须解释原因并复核本文件。机器清单本身不参与自己的哈希，演化记录只引用源快照摘要，避免循环依赖。

022-M/Q本轮新增独立CLI、paymentruntime/schema、mockpsp/receiver与离线QA；模块图/独立通知时序/数据分组/角色边界和源码入口已同步。B0独立进程证据只覆盖原M/Q链路，B3普通main新增的订单/通知/资金与worker另行验收；B0验证范围见[运行证据](../verification/payment-sandbox.md)，不能将已编码或专项PG等同尚未执行的长程和生产验收。

023-B核心已按[冻结接线合同](../../specs/023-periodic-products/b-integration-contract.md)追加020并从billing调用；请求、数据和权限图同步更新，产品HTTP/UI已接并通过专项/多tab/隔离main浏览器，020最终相关回归与预览已通过，独立三态核验器和CLI专项通过，当前源码交叉回归继续。022-B1[核心设计](../../specs/022-self-service-payments/b1-contract.md)及[SQL验证](../../specs/022-self-service-payments/b1-verification.md)已冻结，B2新增[第三来源冻结合同](../../specs/022-self-service-payments/b2-funding-contract.md)，已追加021、实现Go第三来源与三角色核验，真实PG专项通过；领域/worker/HTTP/UI/main现由B3接线，真实主进程/浏览器限定本地验收及未验边界另记。

2026-11-02第三轮[GitHub CI](../verification/github-ci-third-run.md)在精确f64b56f源码上十组全部success：1036顶层PASS、54明确SKIP，web286全PASS，架构/vet/build通过。专用C0与真实main opt-in仍未开启，不覆盖后续T2/T3新增代码或生产环境。

2026-11-02随后[T2发布CI](../verification/github-ci-authority-run.md)在精确46f25e0源码十组success：1066顶层PASS、69明确SKIP，父子3555PASS/109SKIP，web286全PASS，架构/vet/build通过。专用C0与真实main等opt-in仍未开启；当前T3代码以新专项和集成记录为准。


### 023-C-V 与 025-A1-G 独立片

[productvalue](../../internal/productvalue/value.go)使用精确整数前缀`F(k)=floor(P*k/G)`，将权益半开区间映射回原本金条带，并按原本金分区索引归因。拆分不丢舍入余数，零价值权益不补钱；[month](../../internal/productvalue/month.go)从原UTC6锚点直接计算月界，1月31日可恢复到3月31日，term按半开区间分类。它没有来源ID、资金资格、幂等状态或DB/HTTP/worker/生产调用方，不提供购买、发放或退款许可，详见[C-V合同](../../specs/023-periodic-products/c-value-contract.md)。

[025-A1-G合同](../../specs/025-production-ha/a1-model-process-contract.md)冻结私有browser-qa模型fixture和真实main两个SIGKILL窗口：sending已提交但上游未响应，以及最终证据已提交但客户Settle等待AVAILABLE物理锁。运行器不加生产hook，不改原300秒request期限，重启须自然经过deadline+5秒。编译和fixture测试不等于实际主进程故障验收；本轮无显式专库/制品配置，真实运行仍待验，见[运行器验证](../verification/model-lifecycle-025.md)；当前仍为单活动实例，完整HA与生产认证未完成。


2026-11-02本批集成：采购十五表reader/maintenance/QA专项race与vet通过，productvalue的race/vet及三组短fuzz通过，整仓`go test -race -p 1 ./... -count=1 -timeout 600s`通过。独立复核后补严025幂等409/原ID、290..300秒原期限窗口和观察权限前置，最终browser-qa包race/vet再次通过。`make check`的只读架构、全仓vet和前端strict构建均通过；未配置专用数据库，真实Plan/Init、两个模型main SIGKILL窗口及`make verify-mvp`未执行。本次无迁移、新数据库关系、在线资金权限或生产装配变化。


2026-11-02采购历史后续集成：按三份新合同扩为十九表/五局部摘要，audit单次读取复用，单lease预算及唯一Finish保持。独立复核后修复无关outbox空operation的全量pair去重漏检；补丁后四包race与vet通过，整仓Go race的早于该最后补丁版本也通过，具体版本范围见[采购验证记录](../verification/procurement-budget-maintenance.md)。README补充部署主机依赖、已有卷密码边界与贡献入口，启动命令经独立静态核对。本轮未配置专库，真实Plan/Init、容器/1Panel与make verify-mvp未执行。无迁移、新数据库关系、在线资金权限或生产装配变化；完整evidence/事件重放/PB与资金交叉图、全来源/basis/epoch仍后续。

十九表交付最终检查：根复核后架构清单与只读检查通过，`make check`通过（全仓vet及Vue/TypeScript strict构建）；最终验证文字收口后再次同步清单。数据库opt-in仍明确SKIP，原限界不变。


2026-11-02资金同session增量：新增21表固定owned原始图、人工/券独立来源关系及CustomerKey资金纯core，旧ledger reader仅抽取唯一raw读取算法而保留既有入口语义。ScanFunding不新增kind，旧三表与新21表入口每Permit二选一，四摘要只Finish一次。没有新增迁移、数据库关系、在线资金权限、HTTP/main装配、basis或epoch。真实PG QA补足成员模型授权、将真实业务写入放在候选C0触发器安装前、以fixture完成后的legacy基线比较，并校正全表租户计数；未配置专库的执行仍明确SKIP。完整来源/采购evidence/PB/sandbox与phase组合依赖保持开放，见[本轮记录](../verification/funding-financial-graph.md)。


本轮19图的Mermaid12.2.0语法解析通过，逐图内容SHA见[当前图记录](../verification/architecture-funding-financial-graph.json)；本轮未执行浏览器布局渲染，既有PNG仅证明其历史版本。


21表资金片原轮验证：全部并行实现与独立复核汇合后，相关四包race/vet、全仓`go test -race -count=1 ./...`及`make check`通过。该轮真实Plan/Init子用例因缺C0专库配置明确SKIP，未运行`make verify-mvp`；后续真实PG执行单独记录，历史跳过结果不追溯改写。

## 采购、PB与支付来源纯图：实现与读取分层

2026-11-02先补齐三个仅读取传入原行的独立来源算法，随后接通下节的68表同session reader；均无线上调用方。模块图同时展示21表局部reader、68表组合reader与纯算法的依赖，避免将库级算法误画成在线资金装配。

| 核心入口 | 原始依赖 | 主要检查与历史边界 |
| --- | --- | --- |
| [CheckProcurementEvidenceGraph](../../internal/fundinglotverify/procurement_evidence_graph.go) | 23组采购及证据原行 | 同raw内部运行原五局部core；独立Usage/digest、meter出生、identity、全部预算事件、成本与账户配置来源；复杂历史按固定Unproven规则报告 |
| [CheckPeriodicBudgetGraph](../../internal/fundinglotverify/periodic_budget_graph.go) | 18组PB与业务来源原行 | control事件有序重放、allocation/window版本、三层投影、配置/指纹/audit/snapshot；保留三类legacy/prefix缺证，不调用现公共SQL verifier作oracle |
| [CheckSandboxSourceGraph](../../internal/fundinglotverify/sandbox_source_graph.go) | 23张payment表与10张共用表 | stored-verified原件、canonical、SKU链、query/evidence/review到完整资金效果的双向图；不从字面v1 proof构造真实安装认证 |

精确DTO、资源、三态、合法多事件与故障边界见[采购合同](../../specs/022-self-service-payments/c0-procurement-evidence-graph-contract.md)、[PB合同](../../specs/022-self-service-payments/c0-periodic-budget-graph-contract.md)、[支付合同](../../specs/022-self-service-payments/c0-sandbox-source-graph-contract.md)。这三个输入组数不能直接相加当物理读取表数；下节68表reader已对重叠表取固定列并集，只读一次并共用源预算。

原十九表采购reader、PB公共owner Verifier与两表sandbox关联reader保持scope；新核心由下节第六kind组合，不隐式扩展旧入口。业务来源七算法、ordinary排除与唯一Finish已接线；另有独立纯lot重放与第七kind的84表同session接线；pre/post、basis/epoch、资金writer和生产维护CLI仍后续。旧范围真实数据库补验见[原记录](../verification/maintenance-financial-postgres.md)，新组合另见[本轮记录](../verification/complete-source-reader.md)。README保留特性、协议、使用、部署、许可证与验收边界，贡献流程见[指南](../../CONTRIBUTING.md)。

本轮还修复已有商业命令的并发幂等占位：支付和兑换券共用的`commerce_commands`有两个含operation的唯一索引，两个INSERT均使用无target的`ON CONFLICT DO NOTHING`，随后仍逐项核对原命令身份、输入指纹与terminal。没有新表、迁移、权限、通用重试或资金链路变化；原5秒总预算、3秒锁期限与未知提交不重放保持。既有八并发用例增加共同起跑屏障，专项与整仓结果见[并发验证](../verification/commerce-concurrency.md)。

本轮最终`make check`及真实专库下`make verify-mvp`通过，后者959.665秒，含286项前端/strict、全默认Go race/vet/build；维护C0独立opt-in另以210.188秒专项证明原局部范围。19张当前Mermaid语法记录见[本轮图清单](../verification/architecture-source-graphs.json)，完整回归与边界见[机器记录](../verification/source-graph-integration.json)。验证后仅补文档及架构清单，不把历史图记录或专项通过转移到未实现的新reader、完整phase、供应商或生产部署。

## 同租约 68 表业务来源读取

按[根冻结合同](../../specs/022-self-service-payments/c0-complete-source-reader-contract.md)新增无权威叶子包 [fundinglotscan](../../internal/fundinglotscan/types.go)。它固定合并 Financial21、采购新增18、PB新增6、Payment新增23，物理表和共享列各读一次；七项纯算法从同 owned 原行投影。普通服务与 billing/PB 的生产及测试依赖不反向引入 maintenance/catalog。没有迁移、新表、角色权限、在线资金或HTTP变更。

[第六种 ReadLease](../../internal/maintenancetrust/lease.go)保留旧五枚举和scope；[SourceMode](../../internal/maintenancetrust/lease_source_mode.go)来自原authority持有的authenticated predecessor。维护集成自行 Require→mode/schema→固定读取→唯一Finish，私有结果只接受原Permit；假的Query只能生成描述性Facts。原30秒lease、Snapshot更早期限、busy与入口/出口认证继续生效。

全部68表共享100000行/16MiB预算；TEXT/JSONB原bytes、bytea原件、bool每字段1B、native时间envelope每字段32B，单字段65536B，128行显式C序keyset。原时间经timestamptz_send原生8字节/NULL传输并由固定binary plan还原，保留simple protocol且支持year10000；必填NULL/infinity先保留原生值、完成物理EOF，再将不可表示的旧DTO域标input_mismatch而不运行该core；PB保留原生时间交其算法判定。普通模式仍读取23张payment表并精确检查absence/policy/六旁路，合法时仅sandbox为not_applicable。

报告区分PhysicalEOFComplete、七算法执行状态和CoverageComplete；数据mismatch可以与完整执行并存，Unproven或输入资格缺口不能获得完整coverage。范围仅为固定业务来源图，尚无lot全序、protected pre/post、basis、epoch或RuntimeProof。验证和已知边界见[本轮记录](../verification/complete-source-reader.md)，后续按[交付计划](../design/delivery-plan.md)推进。


## 钱包全序声明的独立前置检查

[CheckWalletSequenceRows](../../internal/fundinglotverify/wallet_sequence.go)位于现有纯核验模块，由WL内部调用，84表维护路径经WL实际执行；普通main与在线资金路径仍无调用，未新增持久关系。七组传入原行投影核序列连续/唯一head、旧新tenant genesis、原journal与event top-xid绑定、全局source唯一及legacy互斥、event_count和四项大整数声明。两种新退款kind共用归一源命名空间；同top-xid多次操作仍分别推进seq。

它只返回 `supplied_wallet_sequence_rows` 范围的 RowsConsistent 和计数，不读数据库、不产生EOF/coverage/proof，也不证明来源资格、金额桶、FIFO或退款分配；相互自洽改写的金额仍可能通过这层。原68表来源reader与旧六种ReadLease保持范围；下文新增第七kind的84表来源与lot读取，没有新增资金writer、HTTP/main、角色或迁移。实际lot重放已按下节V0-WL实现；protected pre/post、109表basis、init/epoch和APP接线仍须逐片冻结实现。规格、独立手算与资源/取消边界见[合同](../../specs/022-self-service-payments/c0-wallet-sequence-rows-contract.md)和[验证](../verification/wallet-sequence-rows.md)。


## 所提供原行的完整 lot 域重放

[CheckWalletLotsRows](../../internal/fundinglotverify/wallet_lots.go)在现有纯核验模块新增实际数值重放：九组业务原行与16张C0事实表原列，在共享100000行/16MiB预算后建立私有索引。内部运行WS结构检查，并从receipt、reserve、settlement和approved refund原金额独立推导big.Int状态；事件、分配边和余额cache只作比较对象。该纯层内部调用WS；新增84表维护reader已实际调用此核验器，普通在线服务仍无到它的运行箭头。

它按tenant seq核新旧genesis与legacy集合，推导cutover开账A/H；FIFO按原来源时间和lot ID的C序预占，正序结算保留charge=0尾边，逆原收费边支持分次消费退款。旧terminal的后批退款验证原F0累计后发行新nonrefundable lot；旧未结预占后批结算仍沿opening原边。最后比较三桶、事件链/revision、cache、当前账户与退款累计，反向枚举全部实际事实。时间保留原生NULL/finite/infinity，不用墙钟决定seq。

源金额或必要身份不可确定时，保留可算前缀，只停止该tenant依赖的后缀；缺event locator不会拿下条before或cache恢复金额。确定缺父/跨租户或健康完整重放后的多余效果报告orphan，受损前缀后缀记deferred。输出仅supplied scope、三态和脱敏计数，没有数据库EOF、CoverageComplete、ScanProof或资金权限。人工双审/券资格/capture深层来源仍依赖独立来源域；给定epoch/attestation内部一致不认证真实安装、OID或运行proof。

[冻结合同](../../specs/022-self-service-payments/c0-wallet-lots-rows-contract.md)与[验证记录](../verification/wallet-lots-rows.md)描述完整边界。原68表reader、旧六kind、DDL候选和普通main保持；第七kind与84表读取见下节，uint8 once仍足够。下一步冻结protected pre+basis/init/post/epoch，再推进全部资金写路径、原路退款和拒付。


## 同租约 84 表来源与钱包读取

[冻结合同](../../specs/022-self-service-payments/c0-source-wallet-reader-contract.md)先于实现。新增 [ReadWallet](../../internal/fundinglotscan/wallet.go)在同一个owned raw session扫描68业务表和16张C0事实表；[25组固定钱包绑定](../../internal/fundinglotscan/projection_wallet.go)与原四组来源绑定取物理列并集，九张共享业务表仅增加 tenants.fl_created_xid，其余共用列只读一次。它直接执行原七项来源算法，再以同raw投影实际调用CheckWalletLotsRows；没有重新调用旧Read或拼接旧Facts/Report/ScanProof。模块图的共享检查节点执行原七算法，不重复读取68表。

84表统一100000行/16MiB、128行C序keyset及完整EOF。epoch/attestation按真实singleton键保留false/true，legacy sources按(kind,source_id)逐项分页。TEXT/JSONB/bytea默认65536B，唯一固定例外为attestation.proof_canonical的262144B，SQL资格与Go计账两侧保持一致且仍计总界。时间由timestamptz_send原生8字节/NULL还原；钱包envelope将NULL/infinity/极端年份交算法判定。不可表示的必填TEXT/bool按物理字段去重，受损core标input_mismatch，其余EOF及可执行core继续；无法分页的NULL主键则为执行失败。

WalletFacts私有保存本次session，Summary只给平铺的 complete_source_wallet_graphs_v1 与固定八项执行状态；Wallet保留 supplied_wallet_lots_rows。确定不符优先于indeterminate，CoverageComplete只说明本固定域执行完整，数据mismatch可以同时coverage完整；缺epoch正常报告mismatch，钱包没有N/A。所有执行错误整个零结果，日志/JSON仅脱敏。原Read仍恰68表/七算法/原scope，不查询fl_created_xid或C0。

[第七ScanSourceWallet](../../internal/maintenancetrust/lease.go)保留旧六枚举和uint8 once；[SourceMode](../../internal/maintenancetrust/lease_source_mode.go)仅为第六/第七kind读取原authority predecessor。[唯一可信wrapper](../../internal/maintenancescan/source_wallet.go)在Require成功后接管Abort，取得原schema/mode，私有adapter完成读取和唯一Finish后保存真实proof；Verify/Summary只接受原Permit，Snapshot终结撤销。该结果不授初始化或资金写入权。

现有VerifyInstallation和Attest发行都要求16张C0表为空；证据Verify、BeginScan和Finish不重复空表检查。未来同Init原RR可按Attest→受保护init写入→84表post读取实施，当前受保护writer/phase尚未交付。已提交epoch环境也不能重走原空安装发行入口，须另冻post/runtime authority。ReadLease检查生命周期、codec与非空SQL，不解析SELECT或在SQL层强制只读；受审scanner仅发固定SELECT，不借Init的RW能力写seed或绕过phase。

本批真实维护正例验证开账前的空C0并保留缺epoch不符；非空C0的真实SQL、原值与算法验证使用独立owner RR，只证明reader而非维护postphase。没有迁移、ACL、普通billing/PB/main依赖或在线资金装配变化。验证、环境失败与最终回归独立记录在[本片证据](../verification/source-wallet-reader.md)。下一关口是protected pre+basis、init/post/epoch与全部资金路径；之后继续退款/拒付、商品、扩展、生产/HA，最后性能。

## 固定 109 表 basis 与严格 v2 格式叶子

```mermaid
flowchart LR
  Caller[描述性调用方 / Query
  无 Header / expected / authority] --> Basis[fundinglotbasis.Read]
  Static[固定受审材料
  109表976列 / 22迁移
  15类型与16发送函数] --> Basis
  Basis --> Meta[同Query自读环境与目录
  UTF8 / PG16 / locale与version
  原列与PK / 精确send profile]
  Meta --> Read[ONLY count + 128行binary keyset
  100000行与64MiB / PK+row计账
  完整EOF与record信封校验]
  Read --> Hash[basis v1精确帧
  环境 + 静态材料 + 固定原行]
  Hash --> Facts[私有Facts / 脱敏Summary
  摘要与完成计数 / 无写入权限]
  Input[自报v2字段 / 原v1原件] --> Codec[fundinglotproof
  strict shape / canonical / owned bytes]
  Codec --> Format[CanonicalV2
  格式有效 / 无数据库真实性]
  Owned[真实Permit私有phase owner
自己调用reader及codec] --> Basis
  Owned --> Codec
  Facts -. 外部报告没有权限 .-> Owned
  Format -. 只有owned证据可作初始化绑定 .-> Owned
```

[basis合同](../../specs/022-self-service-payments/c0-basis-reader-contract.md)冻结原109表/976列，不加入16张C0表、tenant新增birth列、as_of、PID、xid或nonce。该reader先比较原列/PK、permanent heap/无RLS与继承、15内建type/16 send完整静态元数据，再对业务原行执行record_send；tenants仅接受原8列或精确第9列fl_created_xid。实际server/client/database UTF8、PG16 minor、locale/provider及stored/actual版本进入域分离SHA帧，名称与事务身份留给未来authority。同一数据可跨plan/init比较，源明文不公开。

分页游标为PK record的原二进制顺序，COUNT与最终行数相等；MATERIALIZED页的窗口前缀预算同时约束剩余行数、PK+row bytes和单记录，超限行返回false拒绝，不能过滤成EOF。Go核record字段数、OID、长度、NULL、固定宽度与PK/row对应值；变长payload保留原字节，不宣称重验全部PG内部编码。metadata独立2048行/1MiB/单文本65536B；业务100000行/64MiB，单PK262144B/row1048576B。这是逻辑输入限制，非server/RSS/网络实际字节界。

[proof v2合同](../../specs/022-self-service-payments/c0-proof-v2-codec-contract.md)冻结21字段、显式ordinary/sandbox可空union、manifest自摘要和sandbox原v1严格原件绑定。生产只用标准库，CanonicalV2私有owned canonical bytes、SHA及deep-copy bindings，fmt/JSON脱敏；原件≤262144B、depth12/8192值节点。合法未知digest仅格式通过，不能由已知root或自报值推导数据库认证。旧v1 wire/loader、相等key时间及重复digest接受条件不改；差分测试在maintenancetrust单向依赖纯叶子，普通领域测试不反向依赖维护。

本片未增加ScanKind、once位、第八pre+basis lease、protected writer、phase owner、epoch、RuntimeProof、迁移/ACL或普通serve/HTTP/worker装配。特别是不能先Finish释放busy再持外部Facts授写权；未来phase须贯穿pre+basis→write→strict v2与84表post→commit-ready，并约束Commit与ready后的新lease。当前Installation/Attest仍要求空C0，ReadLease没有SELECT解析器，叶子报告不能绕过这些边界。cutover basis用于停服plan/init比较，普通startup不能将经营后当前109表数据强等于历史basis；已有epoch的observer/runtime及其最小权限另冻。验收见[basis与v2记录](../verification/basis-proof-v2.md)，下一步仍按[交付计划](../design/delivery-plan.md)推进受保护组合及全资金路径。

## 最小旧数据投影与纯初始化规划

[初始化合同](../../specs/022-self-service-payments/c0-init-planner-contract.md)先于代码冻结。新增`fundinglotverify.LegacySeedRows`九组普通行：tenant仅ID，其余是原account/journal/line/receipt/request/reservation/settlement/refund。旧68不读tenant birth，新出口也不声称读过NULL。

```mermaid
flowchart LR
  Raw[原68表Read私有Facts] --> Project[ProjectLegacySeed
  完整一致资格与资源重核
  新ctx / 零Query / 深复制]
  Project --> Seed[九组普通旧业务行
  不含birth或权限]
  Supplied[调用者提供的九组原件] --> Build[fundinglotinit.Build
  独立关系与ledger核对
  big.Int开账 / 确定UUID]
  Seed --> Build
  Build --> Plan[描述性INSERT计划
  12组数据 + 两空边组
  无DB stamp / 无epoch或proof]
  Owned[真实Permit私有phase
自读pre与basis / 自持seed] --> Build
  Owned --> Phase[固定writer与实际84post
post109相同后唯一提交]
  Plan -. 外部Plan不授权 .-> Phase
```

[投影实现](../../internal/fundinglotscan/seed_projection.go)重核原registry/EOF/报告与100000行/16MiB原预算，ordinary/sandbox资格固定；不修改原Facts，不使用原Read已经结束的ctx，不额外查询或输出秘密原件。它仍只是描述性数据出口，fake Query可以构造普通Facts，所以不授snapshot或资金权限。

[纯规划](../../internal/fundinglotinit/types.go)从历史资金来源和业务原金额重算A/H，与原ledger净和、账户cache三方比较，独立检查journal/请求/预占/结算/退款关系及孤儿。输出准确legacy集合、每旧tenant含零available opening、每未结reserve含零held opening、每tenant seq0/head，以及正额opening各自lot/event/cache和正held allocation。terminal不建held；旧approved已包含A不再发lot；历史receipt不逐笔发新lot。跨tenant合计与A+H使用NUMERIC积分文本，各桶仍限制BIGINT。

生成UUID按epoch namespace与固定长度帧确定，输出按PK字节序；不读clock，不伪造CreatedXID/CreatedAt。Metadata只是计数/总额draft，没有角色/OID/basis或CanonicalV2。九组输入加生成计划与固定metadata预留共享资源界，不等于完整68+84post的容量证明。生产依赖仅stdlib与verify纯类型/检查，不反向依赖scanner、维护权限或在线服务；没有迁移、ACL、HTTP/main、worker或资金接线变化。

上述纯模块的交付范围保留在[原验证记录](../verification/init-planner.md)。受保护组合现由下节实现；外部Plan仍无权限，纯模块仍无SQL或运行时资金接线。


## 受保护钱包初始化事务

按[冻结合同](../../specs/022-self-service-payments/c0-protected-init-phase-contract.md)，[PlanFundingLots / InitializeFundingLots](../../internal/maintenancetrust/funding_lots_run.go) 是原Permit上的同步操作，消费第八once位而不增加公开ScanKind。两个方法自行完成各自原事务的唯一COMMIT后才发布结果；Plan返回五项比较值和描述性计数，Init不接外部Plan、Facts、SQL或回调。它必须在新真实Init快照重读事实，比较epoch及四摘要，不能直接执行上次计划的内存写集。

```mermaid
flowchart TD
  Permit[真实Permit / 原顶层RR] --> Claim[一次认领128 / 永久phase latch
原busy保持到owner和取消回调结束]
  Claim --> Pre[重核owned权限与真实catalog/history
16C0空 / 完整68表七算法
tenant出生事务列完整读且NULL]
  Pre --> Basis[本phase实际109表basis
完整68加生成写集资源重核]
  Basis --> Draft[自持seed和纯计划
从真实证据构造strict v2]
  Draft --> Compare{Plan或Init}
  Compare -->|Plan| Ready[私有ready / 无pending]
  Compare -->|Init比较五字段| Write[固定14组INSERT
DB生成stamp / 完整RETURNING
attestation先于epoch / deferred flush]
  Write --> Post[实际84表八算法与逐组计数
strict v2与epoch全部绑定
真实catalog/history/identity再核]
  Post --> BasisPost[再读109表 / 必须等于本事务pre]
  BasisPost --> Ready
  Ready --> Commit[原owner只发送一次COMMIT]
  Commit -->|确认成功| Result[发布普通结果 / 撤销Permit]
  Commit -->|回复未知| Unknown[保留Unknown / 永久关闭原socket
不重发、不补偿、不改epoch]
  Pre -->|失败或取消| Fail[废弃snapshot与原socket
通用Commit不能绕过phase latch]
  Post -->|任何不符| Fail
```

[固定writer](../../internal/maintenancetrust/funding_lots_writer.go) 仅可在原Init的Writing阶段运行，按静态列/类型逐条INSERT并检查完整返回原件、真实EOF和DB生成的top-xid/原生时间；不将数据库创建时间伪造为EpochAt。历史本金不重复发行，保留含0旧tenant开账、零额与终态预占成员；只写16C0 allowlist。epoch.actor固定为offline-maintenance操作类别，实际LOGIN由原identity复核，不另写audit_events改变基线。

[post](../../internal/maintenancetrust/funding_lots_post.go) 检查实际84表完整资格与各组行数；[证明核验](../../internal/maintenancetrust/funding_lots_proof.go) 重新读取实际epoch/attestation并严格解码全部21字段、原v1、OID、历史基线、manifest、catalog roots及大整数总额。之后再读109表，覆盖84之外41表。全68+生成写集共享10万行/16MiB并预留1MiB metadata；basis独立10万行/64MiB，真实post仍独立检查预算。

[生命周期与唯一提交](../../internal/maintenancetrust/funding_lots_commit.go) 不导出ready句柄，通用Commit在认领phase后不能绕过它；取消watcher只撤销/关socket，不并发drain pgx。提交丢回复保守Unknown，所有错误零结果。库级独立只读观察现按下节新合同实现，测试故障oracle仍不作为部署恢复工具。旧安装/Attest继续要求16表空；独立APP非空运行核验已按[R1-B](#独立-app-完整资金运行核验)汇合实现，限定真实PG专项结果见运行核验记录，完整经营PB验收仍有门禁，正式C0迁移、维护CLI、进程startup/ready及全资金接线另片推进。不能把后续经营的当前109 basis强等于历史cutover摘要。验证详见[本片记录](../verification/protected-init-phase.md)；前面各窄片“phase后续”保留其历史交付范围，以本节和能力表为当前状态。

旧 tenant 的 TEXT 主键/外键统一按[冻结校准](../../specs/022-self-service-payments/c0-protected-init-phase-contract.md#6-验收与交付)处理：空串不等于平台 SQL NULL，tenant 索引保留空键并检测重复。完整来源图的资金关联、采购 binding/approval/cost/metering/finalization 和周期预算 tenant scope 采用相同词法与精确集合边界；Sandbox 按固定命令 kind 决定 platform/tenant scope。原对象 ID、非 tenant 引用、voucher UUID scope、在线 API 输入、金额/状态及所有资源预算不放宽。真实历史 SQL fixture 与原业务 API fixture 分别证明范围，不能以零钱包通过代替有资金来源与跨域关系。


## 独立停服 epoch 观察

[新合同](../../specs/022-self-service-payments/c0-epoch-observer-contract.md)和[入口](../../internal/maintenancetrust/funding_lots_observe.go)把未知初始化的后续观察与原写事务分开：新的物理连接重获双 session 锁后才开始 RR READ ONLY，沿实际 owner/stopped/catalog/history/predecessor 身份验证；不经过要求16表空的Installation/Attest，不返回任何授权句柄。

```mermaid
flowchart TD
  Unknown[原初始化 OutcomeUnknown 保留] --> Acquire[新物理连接 / 重获双 session 锁]
  Acquire --> Observe[唯一 Begin / 固定30秒 / 全程busy
新 RR READ ONLY 与取消关闭]
  Observe --> Auth[完整current catalog与history
真实LOGIN及pins / fresh stopped / 实际v1]
  Auth --> Empty{完整16张C0表是否全空}
  Empty -->|全空| Absent[暂存 Uninitialized
不表示来源图或写许可]
  Empty -->|非空| Wallet[实际84表 / 八算法 / EOF与共享预算
所有 mismatch与unproven必须为零]
  Wallet --> Proof[本次原行深复制双单例
strict v2与实际环境及历史basis绑定]
  Proof --> Compare{目标epoch及四摘要}
  Compare -->|全部相同| Matched[暂存 Matched]
  Compare -->|另一有效ID| Different[暂存 DifferentEpoch]
  Compare -->|同ID摘要不同或损坏| Fail[零结果 / 关闭原socket
禁止重试开账或重放业务]
  Absent --> Exit[重新完整catalog/history/identity/fresh stopped]
  Matched --> Exit
  Different --> Exit
  Exit --> Finish[原只读ROLLBACK / 确认idle
停止并确认取消watcher]
  Finish --> Cleanup[独立最多5秒cleanup
逆序解锁 / 原物理连接关闭]
  Cleanup --> Result[发布普通观察值 / 无资金权限]
  Observe -->|任何失败或取消| Fail
  Wallet -->|任何不完整或不一致| Fail
  Cleanup -->|清理失败| Fail
```

[Rows owner](../../internal/maintenancetrust/funding_lots_observe_rows.go)保持完整EOF/Err/Close和取消期间零部分输出；[无Query投影](../../internal/fundinglotscan/epoch_proof_projection.go)从当前84表原行深复制epoch/attestation，所有字段沿固定SQL资格与预算。strict-v2每个字段与实际pins、受审manifest/catalog、原v1和双单例精确绑定；历史计数/NUMERIC合计沿原独立lot重放核开账成员，不拿当前余额或tenant总数替代。经营后当前109表摘要可以变化，观察不重新计算后强等历史basis。

全部验证、只读终结和cleanup完成才返回三种封闭结论；不同ID也须验证完整图。五项Expected没有原attempt身份，只能说明目标持久状态。失败永远零结果；不修改原Unknown、不重建proof/epoch、不生成模型或支付请求。当前观察器仍是库级候选，没有生产CLI；独立APP RuntimeProof已按下节汇合实现，限定真实PG专项结果见运行核验记录，完整经营PB验收仍有门禁，不从本观察器结果转换发行。实际[观察验证](../verification/epoch-observer.md)保留原范围，正式迁移、进程启动与在线资金接线继续后续。


## 独立 APP 完整资金运行核验

按[R1-B冻结合同](../../specs/022-self-service-payments/c0-runtime-composer-contract.md)新增独立 [`fundinglotruntime`](../../internal/fundinglotruntime)；实现已汇合；限定验证与完整验收缺口见记录。它由库级调用方传入 actual APP LOGIN 的独占 RR READ ONLY，不从维护 Permit/观察结果或 caller Facts 发行证明。当前没有普通 main、HTTP、billing/PB、worker/projector、ready 或资金写入装配；本片也不增加迁移/GRANT/provision。

```mermaid
flowchart TD
    Input[原actual APP RR READ ONLY
pins深复制 / owned expected V2
sandbox已加载自有APP文件] --> Entry[入口完整WalletReadV2 catalog
固定history guard / 完整001–022]
    Entry --> Scan[原tx私有adapter读取84表
共享10万行与16MiB / 八算法 / 全EOF]
    Scan --> Project[同raw纯投影
epoch-v2与APP-v1原件 / 无新增SQL]
    Project --> Bind[严格V2与expected bytes / 全字段actual pins
六条固定历史兼容 / epoch历史basis
sandbox V1三方bytes与APP nonce]
    Bind --> Exit[出口完整catalog与history
两个原CatalogProof最终身份检查]
    Exit --> Issued[原事务RuntimeProof
不存发行ctx / 不持有资金原行或秘密]
    Issued --> Verify[新ctx最多5秒VerifyTx
仅原wrapper-Conn-PgConn-top xid]
    Input -->|任一失败或超界| Fail[nil proof / 取消本次work
不额外drain / caller fresh有界清理]
    Scan -->|任何不完整或不一致| Fail
    Bind -->|任何不符| Fail
    Exit -->|失败或超界| Fail
```

发行累计最多30秒，两次catalog各最多5秒，后续VerifyTx每次总计最多5秒，均沿caller更早deadline且同时核context与绝对时刻。APP文件loader独立最多5秒，保留旧manifest完整严格解析、no-follow/euid/0700/0600与nonce/所有key材料资格，成功只留owned V1原件及APP nonce摘要。新的[V1纯格式API](../../internal/fundinglotproof/v1_public.go)保留旧codec语义；新的[APP同raw投影](../../internal/fundinglotscan/application_payment_proof_projection.go)不增加SQL或84表/776列读取面，只增加精确source pin。

原v2的LegacyV1历史roots按[包内静态材料](../../internal/fundinglotruntime/expected/compatibility-v1.json)映射至当前WalletReadV2，六条完整tuple和22项manifest由[独立工具](../../scripts/check-runtime-compatibility.py)从原catalog与源码重算。expected V2仅比较实际原件，不认证文件来源；当前没有V2文件loader，生产持有/发行/加载另冻。历史basis与epoch绑定，经营后当前109表数据无需等于cutover摘要，历史成员与新业务仍由本次完整重放核对。

RuntimeProof仅覆盖原仍活跃的RR快照；结束/关闭或换事务后不能继续使用，当次wrapper/连接/角色/search_path偏离原身份时拒绝，不能跨RC写事务沿用。失败取消本次work但不接管caller事务：caller使用fresh有界cleanup做Rollback，失败/busy或无法确认idle时关闭连接，不能归还busy pool。本库没有维护O1的自持socket watcher与双锁清理保证。流程、模块、APP/peer权限与寿命详见[完整细图](runtime-composer.md)，实际专项结果见[验证记录](../verification/runtime-composer.md)。R2的V2材料装配、各actual runtime自核、顶层结束确认、startup/ready/guard及在线资金路径仍为后续门禁。

原 WalletReadV2 实际验收确认[非空周期预算历史前缀证据缺口](../../specs/022-self-service-payments/c0-runtime-pb-evidence-gap.md)：原算法对活动held/window历史保留OperationSnapshotPrefixUnproven，旧composer继续拒绝。B-P3现已按新合同将不可变证据接入显式V3组合，保留原Base并独立判断新scope；新路径的实际非空经营验证见[本片记录](../verification/periodic-budget-prefix-profile.md)。候选组合不会自动开放R2在线资金ready，正式迁移与启动装配仍需后续合同和验收。

## 周期预算观察前缀候选（023-B-P1）

按[冻结合同](../../specs/023-periodic-products/b-prefix-contract.md)新增独立 `periodicbudgetprefix` 纯包和隔离 SQL 候选，细节见[模块与数据关系图](periodic-budget-prefix.md)。命令和窗口出生共用观察 ordinal，资金 effect 继续使用原 event_seq；回执 JSON 与 cut 在同一锁内原件上生成。新报告自行运行旧 PB 算法，并在新 scope 按唯一 cut 逐命令认证，原 Base 与两类 legacy gap 保留。

候选只在精确 001–022 后的专用 schema 验证，来源字段与三张证据表不由普通 migrate/provision/main/Compose 安装。旧读取器、basis/catalog roots与APP运行入口不隐式升级；B-P3的显式新profile与完整组合见下节，追加迁移和启动接线继续后续。CI仅在原other分区的测试命令显式开启PB候选专项，沿用该job独立PG/JSONL；新catalog/维护专项仍须各自opt-in，默认SKIP不能当验收。B-P1实际范围见[历史验证](../verification/periodic-budget-prefix.md)。

### 固定历史与候选安装隔离（B-P2）

按[安装合同](../../specs/023-periodic-products/b-prefix-install-contract.md)新增固定 original22 历史材料与同事务核验、纯候选材料包和仅测试支持的安装接缝。测试 fixture 明确应用原 022，候选安装在 caller RR RW 的私有 savepoint 中完成历史检查、完整缺席、DDL、最小授权与局部有效权限复核；失败 fresh 有界回滚，成功仍由 caller 决定最终提交。未来 current 追加不会使历史材料跟随 latest，也不能使已记录新版本的数据库冒充原 22。

新三表、三 source 字段与准确 12 个函数的权限单独验证，包含 PUBLIC/默认授权、角色 SET/ADMIN、owner 与 grant option。旧 `ProvisionFor` 在候选后重跑会扩权，必须检出；不修改旧命令隐式适配候选。普通服务模块、请求/资金链路、正式迁移、worker/部署权限、旧 roots 和 RuntimeProof 均不因本片改变。安装状态机与源码见[细化架构](periodic-budget-prefix-install.md)，实际专项与未验范围见[验证记录](../verification/periodic-budget-prefix-install.md)。

### 完整来源、静态 profile 与受保护组合（B-P3）

按[先行合同](../../specs/023-periodic-products/b-prefix-profile-contract.md)实现 source71/635、wallet87/804 的单session固定读取及三个深拷贝投影；basis112/1004使用新静态descriptor并共用原metadata/分页/hash。新增PeriodicPrefixV3的三个专用catalog API、固定128表/1173列全对象root和profile专属builtin；旧generic API、roots、旧30项scanner源pin与旧basis/golden保留。observer与runtime共用新的无权威12条兼容材料，不重签历史原件。

Gate在唯一Begin时固定profile，V3 Init在首个SELECT前一条C序LOCK锁128表；安装API不可改选，原catalogUsed、kind6/7与第八phase once共用。原受保护phase按owned选择pre71→seed→basis112→draft/writer→post87→basis复读及freshcatalog/authority→唯一commit，source+generated资源和来源守恒包含新增证据；新独立observer和actual APP普通/sandbox composer自行核完整图与原件，保留原事务身份、30秒总界和5秒catalog界。

模块依赖、数据面、状态机、权限、材料与源码链接见[完整细图](periodic-budget-prefix-profile.md)，静态delta与独立重算见[审定记录](../verification/periodic-prefix-catalog-static.md)，实际专项、回归与SKIP边界见[验证记录](../verification/periodic-budget-prefix-profile.md)。候选仍exact original22，正式migration/provision/CLI/main/ready、在线来源资金写入与生产环境认证未在本片启用。

B-P3整体未完成：[采购绝对成本更正的历史提案屏障缺证](../../specs/023-periodic-products/b-prefix-procurement-barrier-gap.md)继续产生`ProposalBarrierUnproven`，owned V3 Plan必须拒绝，不能以拒绝通过替代采购更正后完整成功的合同门禁；下一片须先设计不可变审批消费证据。[catalog CPU诊断](../verification/periodic-prefix-catalog-cpu.md)保留原5秒预算，标准无race诊断与局部解码差分已通过，但原LegacyV1 baseline的catalog race时限仍未通过；该诊断不属于网关TTFB/TTFT性能验收。


### 采购账户与成本完整历史证据（B-P4）

[设计稿 v0.1](../../specs/023-periodic-products/b-procurement-prefix-design.md)面向共享收费账户与可审计成本，覆盖真实账户操作前缀、正常成本资格、审批消费、冲突incoming和request级finalization前驱。原采购图十一项Unproven保留，不能以当前余额、revision或PB journal替代历史。

[权限与事务合同](../../specs/023-periodic-products/b-procurement-writer-authority-contract.md)选择固定闭合DB mutation及独立最小NOLOGIN writer，非业务表/schema owner。真实锁内读取before、执行gate并生成来源和效果；APP没有raw改投影后补证入口。受信业务schema居首以保留原020 namespace锁域，实际LOGIN设计实验已验证该原语，完整角色闭包及攻击矩阵仍待新profile验收。

本轮汇合[共同来源协议](../../specs/023-periodic-products/b-procurement-source-contract.md)、[账户合同](../../specs/023-periodic-products/b-procurement-account-contract.md)、[成本/request合同](../../specs/023-periodic-products/b-procurement-cost-request-contract.md)和[PB最小权限合同](../../specs/023-periodic-products/b-procurement-pb-acl-contract.md)。以下为**候选设计关系，尚未安装为业务表**：

```mermaid
flowchart LR
    Root[不可变 operation root
最后 INSERT seal] --> Step[连续 root steps]
    Step <--> Typed[每步唯一 typed source]
    Typed <--> Original[原业务来源 / journal / audit / outbox]
    Step <--> Node[有 attempt 的步骤
唯一 attempt node]
    Node --> Head[attempt head]
    Typed --> Local[独立 request / account / member 前缀]
    Typed --> Before[锁后真实 before 与完整 cut]
    Before --> Effect[消费已出生 source
核对实际 RETURNING]
    Effect --> PB[原 PB / B-P1 效果与延迟检查]
```

root分request和平台account_command两scope，不伪造平台tenant；一步只有一个canonical child，原件与journal等为双向约束companion。attempt_birth本身无node，managed reserved为node1；其他有attempt根的每步均接同一attempt链。source先保存真实before及预分配输出，效果完成后精确闭合，root最后seal；共享audit/outbox统一六列来源pointer及封闭角色槽。Reconcile完整覆盖propose/approve/release，分审批和最终资金层捕获before，保留原deadline、pending原因更新、内部冲突整体回滚及未消费输入的接受集。全部8类采购事件与同额/零delta动作仍保留。

PB合同按精确表/列及函数划定写面：allocation新INSERT省三项原占位列，由BEFORE派生；不发行配置command、不授control创建或配置变更。dispatch须覆盖tenant/key/supplier三scope，Reconcile还需客户资金/PB收尾。PUBLIC EXECUTE收口和APP顶层COMMIT的invoker只读闭包须独立纳入新profile，不能直接复用旧授权清单。APP锁账户选择仅授created_at单列UPDATE；[真实PG实验](../verification/procurement-account-lock-acl.md)验证四种行锁、写guard及竞争锁，未验证原014组合或真实writer允许分支。

已实现的[身份SQL叶子](../../internal/procurementidentity/materials.go)仅包含六个纯函数，无默认业务调用、安装或财务权限。原Go ABI的真实PG/race差分通过；精确提交2223e40的[远端CI](../verification/procurement-identity-ci.md)10/10任务成功，Go56包为52PASS/4无测试，前端286PASS，新identity为2顶层/8含子项PASS且无SKIP。13套PG专项和1诊断仍未验收，5个父PASS而子全SKIP的范围不变。此前[本机整仓失败](../verification/procurement-identity-leaf.md#本轮整仓集成与未通过项)及三例定向PASS分别保留，远端通过不确定本机超时根因。

本轮继续固定[物理布局](../../specs/023-periodic-products/b-procurement-schema-contract.md)、[执行与锁图](../../specs/023-periodic-products/b-procurement-execution-contract.md)、[完整ACL](../../specs/023-periodic-products/b-procurement-full-acl-contract.md)及[重放读取](../../specs/023-periodic-products/b-procurement-replay-read-contract.md)合同。32新表拆分来源、局部head/前驱、命令与更正、原件与客户finish；完整`pp_record_attempt`由DB执行原检查、首次选价和INSERT/幂等，再由私有helper闭合出生，APP撤attempt直接INSERT。预期报价文字通过BYTEA保留被忽略输入的原接受集，未消费值不转TEXT；报价选择时刻不被当作旧目录完整性证明。单根整体5秒、锁3秒，不给内部SQL逐条续时。RequestHead认证latest/sticky顺序，不能据此认证request状态的全部生命周期。

新纯核按来源闭合/request incoming/attempt cost/account四域独立重放，保留旧Base与十一项缺证计数；候选source/wallet读取105/121表，basis144、catalog160表和显式V4均只完成合同，准确全列物料尚待实现。五个全域只读validator、父表锁用单列UPDATE及拒真实写guard、81个PP SQLSTATE（含PP906未受证域）、未知提交只读观察与三scope PB按合同单独验收，不把APP普通资金权限改成来源证明。

开发工具[列布局检查](../../scripts/check-procurement-layout/main.go)只读比对[32新表/715列物料](../../specs/023-periodic-products/b-procurement-column-layout-v1.json)，其中68 generated、647非generated；更新须显式`--write`。本次逐边关系审查补齐delivery两cause、reset反向类型和new-settlement分支四列，不改写前版711列的[历史验证](../verification/procurement-prefix-layout.md)。JSON本身仍不包含约束、原表扩列或最终reader/catalog。

新增[procurementprefixschema](../../internal/procurementprefixschema/materials.go)固定六份SQL摘要并安全引用一次schema，按新表→原18表110列→所有keys→checks→FK装配。[source](../../specs/023-periodic-products/b-procurement-source-ddl-contract.md)、[account](../../specs/023-periodic-products/b-procurement-account-ddl-contract.md)、[cost](../../specs/023-periodic-products/b-procurement-cost-ddl-contract.md)与[原件](../../specs/023-periodic-products/b-procurement-original-ddl-contract.md)合同逐边同步；PK/UK非deferred，FK validated且初始延迟。原件旧行新增组全NULL，不回填假历史。关系材料没有函数、trigger、GRANT或默认main依赖；隔离PG结构及命名约束测试范围见[验证记录](../verification/procurement-relation-materials.md)。宽TEXT复合UK的旧数据兼容和后续索引宽度仍须解决，不把空fixture安装当旧数据全兼容。

按[DTO合同](../../specs/023-periodic-products/b-procurement-core-dto-contract.md)新增独立[procurementprefix](../../internal/procurementprefix/types.go)：40类原件482列（含全部110扩列）与32新表715列均为静态具名DTO，时间保留NULL/finite/infinity envelope。全部72数组先共享100000行/16MiB预算，普通字段65536B、两列route_decisions272144B，才做解析或索引；[Base投影](../../internal/procurementprefix/base_projection.go)无损保存旧23数组173字段，拒绝int32溢出或不可表示时间并返回零结果。独立测试保留旧readset相关列、逐列核110扩列并用旧scanner ABI核173字段；根定向race通过。随后按[实施合同](../../specs/023-periodic-products/b-procurement-replay-implementation-contract.md)加入私有来源/请求/账户重放叶子及十一类Required精确对象集合；实际调用、候选与完整性见[独立重放细图](procurement-replay.md)和[本轮验证](../verification/procurement-replay-leaves.md)。**当前没有导出的Check**，完整来源、AttemptCost剩余历史cut、原Base调用与最终aggregate仍未完成，不接受caller Base，也不发行consistent或coverage结论。

续片实现[成本历史](../../internal/procurementprefix/attempt_cost.go)与[Reconcile/finish](../../internal/procurementprefix/finish_replay.go)两个私有子域，分别核冻结采购价与客户售价、node成本变化、三action和最终资金时钟、真实账本/PB效果；来源新增严格路由JSON、原18表追踪联合及request26/attempt15冻结列双向核验。账户提案/批准audit金额已校准真实Money字符串ABI。finish历史request/delivery cut与历史PB闭包尚未齐，Complete=false；后续人工来源序的收口见下文，两个子域不冒充完整AttemptCost。完整范围和回归见[续片验证](../verification/procurement-cost-finish-replay.md)。

2026-11-04续片补齐来源域current request/attempt末项、永久dispatch身份及managed journal、p出生/自身最后journal和三处严格Usage JSON；完整链坏序不能充作空历史，新source也不能借legacy NULL豁免。finish按各自deadline使用三个独立墙钟样本，允许时间回退，已释放分支不得恢复收费；[专项与回归](../verification/procurement-current-source-clocks.md)记录实际范围。后续按[收口计划](../../specs/023-periodic-products/b-procurement-replay-closure-plan.md)实现人工P→A→R偏序、原case最后人工来源、proposal/actor消费与派生normal decision的真实before_latest桥；旧人工来源缺失保留私有LegacyCases，当前reason可由自动流程修改。来源域同时独立核Reconciliation/finish完整行内NULL/角色/result/金额/profile及mode/reason/deadline联合；既有结算的reason接受集不缩减，墙钟不互排。人工last-source项已移除，finish仍保留未派生decision的latest/sent观察与历史PB absence/命令动态快照两项Unimplemented。实际范围和回归见[人工顺序验证](../verification/procurement-reconciliation-order.md)；Complete=false、Qualified为空、715列与无公共Check边界保持。

本轮继续按[来源值与连续性实施合同](../../specs/023-periodic-products/b-procurement-replay-implementation-contract.md)补齐40类原件本地值、四类采购命令与采购审计/消息的严格JSON、报价与账户/采购事件行内业务联合，以及attempt/account/member跨链连续性。自动采购成本保留NUMERIC100、人工Money为int64，旧TEXT身份、部分未知报价和平台signed余额的接受集分别保留；错误账户journal不进入正确attempt动作序，错误计数不依赖map遍历顺序。实现、独立反例和最终回归见[验证记录](../verification/procurement-source-values-continuity.md)。该片交付时尚缺PB操作JSON与跨行效果；后续本轮已按独立合同补齐，准确范围见下一段。

本轮按[PB操作JSON](../../specs/023-periodic-products/b-procurement-pb-json-contract.md)、[命令与消息内容](../../specs/023-periodic-products/b-procurement-payload-relations-contract.md)及[精确资金/PB效果](../../specs/023-periodic-products/b-procurement-effect-relations-contract.md)三个合同，加入来源域独立叶子：原生bool/UTC6/日历与长度framing指纹，四类command快照和typed audit/outbox的真实内容、归属及双向集合，客户ledger/tenant与Key PB及供应商PB的原件精确效果。已知业务槽旁全NULL重复原件不能冒充legacy；今天余额、退款额、渠道revision和后来配置不倒填历史。源码与实际验证见[模块细图](../architecture/procurement-replay.md)和[本轮记录](../verification/procurement-source-relations.md)。历史PB命令动态快照与absence、业务cause与资格、逐对象Qualified、完整Base和aggregate仍未齐，来源Complete=false、Qualified为空、无公共Check。

另已形成[历史观察B-HO1设计草案](../../specs/023-periodic-products/b-procurement-historical-observation-design.md)：request序与PB scope序共六表候选，复用已有normal decision前驱及正向PB event桥，补未派生decision的latest/sent与未配置scope/首配导入观察。草案未实现、未安装、未验收；需要全writer/guard/锁图、独立reader/replay、ACL/basis/catalog新版本共同交付，不就地改签715列或回填旧历史。本轮不改变正式迁移、部署、权限或在线资金链路。


按[账户writer合同](../../specs/023-periodic-products/b-procurement-account-writer-contract.md)新增[procurementaccountwriter](../../internal/procurementaccountwriter/materials.go)纯材料包：20函数/29触发器、两个公开账户命令根与精确账户列ACL；只在明确original22+B-P1+identity+关系材料之后隔离装配。APP实际LOGIN调用W owned definer，私有函数invoker，source先出生、原件/command/audit闭合后最后seal root；部分原件或旧未受证账户以PP902/PP906拒绝。schema dollarquote按绑定标识符选择安全delimiter后单次替换。actual APP LOGIN限定专项已通过，完整故障矩阵仍待完成；候选不装配普通main、迁移或在线权限，不能认证其他八类根、完整PB/商业链路。实施与最终结果见[本片记录](../verification/procurement-account-prefix.md)。

[宽TEXT精确链接合同](../../specs/023-periodic-products/b-procurement-exact-link-contract.md)与[268 PK/UK、291 FK清单](../../specs/023-periodic-products/b-procurement-exact-link-inventory-v1.json)冻结原定位FK加双端逐列比较的候选方向：tracked写在真实BEFORE拒绝非RC，子先FOR SHARE锁父，等待后新语句重读，父反向枚举最终子行；legacy接受集和RR只读保留。专库[RC原语实验](../../internal/procurementprefixschema/exact_link_experiment_postgres_test.go)6组race场景通过，仅证明长TEXT/NULL/双端/并发锁与RR分支原语。现有685项关系约束未改；全域逐边映射、不可绕过来源出生/guard/ACL与固定profile仍缺，宽TEXT门禁继续保留。

README的特点、使用及Docker/1Panel步骤已复核，并补[安全报告](../../SECURITY.md)入口。**D1整体、I1完整writer、A0及B-P3尚未完成**：剩余根/全域validator/写guard、完整触发顺序与ACL、完整四域独立重放、宽TEXT全域切换、最终reader/basis/catalog/profile与actual APP全矩阵仍待交付。现有线上模块/调用边、正式业务表、权限和部署不变；旧算法/V3材料不改签，十一项Unproven、R2正式迁移/CLI/启动/在线资金、C1/C2/C3、商品/扩展、真实供应商/支付、目标Docker/1Panel、生产/HA与最终性能边界保持。

### B-P4 本轮关系与提交闭包

本轮按[更正原件](../../specs/023-periodic-products/b-procurement-correction-original-relations-contract.md)、[PB配置与观察](../../specs/023-periodic-products/b-procurement-pb-operation-relations-contract.md)和[PB事件重放](../../specs/023-periodic-products/b-procurement-pb-event-relations-contract.md)合同扩充私有来源域。两类成本cause独立绑定全局operation、原correction内容及attempt/proposal出生桥；周期预算分别核完整配置版本、changed/no-op和观察来源，以及真实source镜像、allocation/window/control三层桶。legacy残余只证明金额边界相容，不能推定历史cut；命令快照动态金额、scope absence/首次完整导入、B-HO1和逐对象资格仍保留。准确源码、验证及架构见[最新记录](../verification/procurement-pb-relations.md)与[细图](procurement-replay.md)。

[账户故障矩阵](../../specs/023-periodic-products/b-procurement-account-writer-fault-matrix.md)补203项实际有效权限逐项撤销，以及operation/account两种锁的真实超时与精确取消；APP拒绝提交后九表逐值恢复baseline，独立清理随机schema/角色。此为真实专库账户候选证据，不扩充业务根或固定SQL，不视为完整writer/profile、生产支付或部署验收。715/482/173列字段边界、旧迁移和在线链路不变；来源Complete=false、Qualified为空且无公共Check。

### B-P4 动态快照与必要 DML 续片

[动态快照](../../internal/procurementprefix/source_closure_pb_snapshot_prefix.go)已接同次私有来源入口：独立按真实effect的event_seq推进桶，在每条covered command的精确cut核carry与窗口H/S/revision/latest-tail；birth ordinal决定窗口当时是否存在，同资金cut也不能合并两种出生顺序。多值身份不任选，今天投影不作expected。已修重复控制对象反复扫描、错指外部allocation污染合法兄弟、可定位重复后缀误拒早cut；模块图与各责任见[重放细图](procurement-replay.md)。来源仍Complete=false/Qualified空，legacy cut、scope absence、完整首配、B-HO1与实际资格/逐对象聚合继续后续。

[必要DML矩阵](../../internal/procurementaccountwriter/account_dml_fault_postgres_test.go)在原候选上逐项撤W的138个必要grant，create/changed-configure共232次原42501故障；25个当前未使用journal grant另做50次成功回滚正控制。真实APP发起、精确ACL恢复、九表全行回滚均实际执行。最终账户包10顶层/478子项、纯核220顶层/1123子项race全PASS且零SKIP/FAIL，首轮测试观测类型错误与修复后结果分别保留，见[验证](../verification/procurement-pb-snapshot-dml.md)。业务SQL、正式权限与线上链路未变。

前轮[真实attempt出生根设计](../../specs/023-periodic-products/b-procurement-attempt-birth-writer-contract.md)冻结时：允许upstream先INSERT，p的原020 stamp与014 identity之后拟加末序BEFORE hook，读取真实NEW.pb_admitted_at一次完整生source再写p，closure最后seal；replay不新生root/source。真实request出生、command+reserve新guard/validator、exact-link、ACL及actual LOGIN验收列为A0–A6前置，当时尚未实现；后续独立A2实现与限定验收见本节末。该候选依赖没有新增为线上调用边。

### B-P4-A0 原规则与 A1 父请求切片

[procurementattemptrules](../../internal/procurementattemptrules/materials.go)已实现五函数独立材料：原UUID Parse接受集、Go路由JSON字节、expected BYTEA联合/Equal、单statement真实DB采时与确定选价。包没有安装器或普通main/billing调用；仅test-only billing直接用原私有规则与真实CostQuote作oracle。真实原001–022/actual APP专库差分2顶层/224子项race PASS，零SKIP/FAIL；报价同生效旧数据经真实012→013边界准备，原guard不禁用，前两轮fixture失败如实保留，见[验证](../verification/procurement-attempt-rules.md)。CI billing分区显式开启这一opt-in，不转称完整attempt根或性能结果。

[A1真实request合同](../../specs/023-periodic-products/b-procurement-request-birth-writer-contract.md)与[最小exact-link合同](../../specs/023-periodic-products/b-procurement-birth-exact-link-integration-contract.md)冻结独立四表、request四列及窄定位关系，不先安装685项旧关系再删宽UK。[关系材料](../../internal/procurementbirthschema/materials.go)提供4表71列、5键、8CHECK、10条真deferred FK；[真实AFTER writer/guards/ACL](../../internal/procurementrequestbirth/materials.go)已实现7函数/16trigger。在原预算/钱包/raw/授权矩阵之上新增父锁、PB等待、回执和catalog四份先行合同与独立测试，actual APP原Reserve与旧片汇合后整包 **32顶层/528子项race PASS，零SKIP/FAIL，62.292s**（五顶层静态或纯wire，其余27顶层真实PG），见[A1限定验证](../verification/procurement-request-birth.md)。原九预算配置、zero/input-only/分组价、pending/Release/recovery、钱包跨价与超时/取消、冻结字段/22错边、291必要失权均回归；两allocation读权继续保守未用。新增八项父资格锁后重读及解锁前26表baseline、两种提前约束、tenant/Key控制行跨价/过期，以及真实成功C/COMMIT帧丢失后的独立已提交事实/三种原幂等观察。catalog核五关系104普通列/38约束/8索引、七完整函数/20trigger、角色/OID/全部grantee普通和系统ACL，78种同事务漂移准确拒绝；仅测试显式调用，不自动发行Qualified/profile。原SQL/摘要/fixture/001–022及线上权限未变。active预算争用、真实UTC窗口跨期、所有旧经营父锁撤权及其余未实测攻击仍开放；不泛化所有未知提交。原Reserve保留21列APP INSERT，等价raw自动birth只认证初态，完整资金来源及A2/A3另验。模块、时序、数据/角色责任见[细图](procurement-attempt-birth.md)。

独立 [A2材料](../../internal/procurementattemptbirth/materials.go)已实现38函数/68trigger、12表262列/七原表38扩列/137约束及精确ACL，完整command＋request＋managed/unmanaged/reserved的限定实际APP组合与catalog验收为12顶层/25子项race PASS、零SKIP/FAIL、18.045s（8顶层真实PG，4静态）。账户create→reserve→configure→reserve、supplierPB新建/后配导入、15DML故障、共享硬限额争用与等待跨scheduled报价均实跑；每次安装在COMMIT前核固定catalog，另核提交后。birth→p复用原双列UK保持NULL激活，未新增宽索引。完整A1差分、逐grant/漂移攻击、未知提交、A5 executor/全域profile和R2正式接线仍开放，普通billing.New与001–022不变。范围与首轮失败/修复见[A2验证](../verification/procurement-attempt-birth.md)。 模块与边界见[细图](procurement-attempt-birth.md)。

README增加Python SDK使用示例，源码/Compose/1Panel步骤已按实际入口复核。普通在线模块、正式迁移、供应商或支付能力没有新增；来源纯核Complete=false、Qualified空，完整writer/profile、B-P3/R2及后续阶段保持未完成。

独立catalog双轮安装、drift与旧profile拒绝候选race矩阵在原5秒界全PASS（3顶层/37子项），仅关闭该专项复验缺口；历史失败、采购命题、B-P3整体及R2仍分别保留。README复核项目特点、使用/部署并补仓库导览；Docker daemon未运行，目标容器/1Panel实装不据静态说明标通过。

2026-11-04继续扩展[A2采购出生验收](../verification/procurement-attempt-birth.md)：新增原规则/宽输入/replay/报价、A2下原Reserve与预算/资金/raw兼容、1339项实际授权及110项catalog漂移反例。catalog结构覆盖权限材料涉及的50关系，补固定依赖正文/owner与全部grantee原始ACL，避免peer/PUBLIC旁路；1339项区分1334必要拒权预期与5项真实有效失权后COMMIT成功控制，保守授权保留。最终整包47顶层/1648子项race全部PASS，0 FAIL/SKIP，535.086秒，含41顶层真实PG与6静态；临时schema/role零残留，见[机器记录](../verification/procurement-attempt-birth-hardening.json)。完整结果、失败修正与场景限制由验证记录单列。模块图、请求链路、数据关系和生产权限没有新增：本轮仅扩大测试证明面，正式迁移、默认billing.New/serve/provision与在线资金接线不变，完整A4/A5、全域profile/R2与供应商/生产门禁继续开放。相关源入口与测试职责已同步[采购细图](procurement-attempt-birth.md)。

测试部署边界同步调整：上一轮[CI 42501](../verification/ci-package-isolation.md)与同installer全局默认函数权限的跨包竞争一致，Make/CI将同库包串行`-p 1`；A2另按完整顶层发现及C序轮转四份，连同billing/server四份及identity/other，共14组独立runner/数据库。110反例保留13语义类，metadata/ACL固定拆分后15fixture/四顶层；原180秒fixture、RC/3s/5s、10分钟进程、race、全部名单核对和包内并发均保留。该变更不改变生产部署、实例并发或TTFB目标。README与前端README已复核特点、首次使用、本地/Docker/1Panel、MFA默认可选及代理路径；正式供应商、支付、目标容器/1Panel与HA仍按原验收边界。

### A4 同步/期限与 A5-S1 候选协议

2026-11-04先冻结[同步](../../specs/023-periodic-products/b-procurement-attempt-synchronization-contract.md)、[故障期限](../../specs/023-periodic-products/b-procurement-attempt-fault-deadline-contract.md)和[A5执行器](../../specs/023-periodic-products/b-procurement-prospective-executor-contract.md)合同。新增9个actual APP顶层分别核绑定/首配双向等待、两真实租户共享采购账户、锁后paused、55P03/定向57014、Key/request cut和单frontend根累计5秒；具体终态、34表回滚与失败历史见[A4记录](../verification/procurement-attempt-synchronization.md)。原guard、材料摘要、ACL与001–022不变；原请求时序和生产权限未新增。active周期cap、跨UTC及24小时财务cut仍未验，不能用首次配置或压缩时钟替代。

新增[procurementexecution](../../internal/procurementexecution/query.go)的S1固定受信schema查询、私有参数快照、BYTEA/NULL联合、恰一行typed回执、旧TEXT replay及NUMERIC100与PP cause分类保持。[S1纯验证](../verification/procurement-execution-protocol.md)是原协议层证据；本轮新增[S2 Runner](../../internal/procurementexecution/runner.go)显式Acquire、RC、LOCAL3s锁/5s语句、确认COMMIT后发布结果。仅attempt在确认回滚且连接idle/ctx有效时对40P01/40001最多三次；unknown毁弃原连接、保留opaque handle，不自动观察/重做或调用模型。Rollback和必要Close共用独立5s绝对清理预算，Release后不再碰已转移连接，外部pool回调须遵pgx不panic约定。

[S3合同](../../specs/023-periodic-products/b-procurement-executor-adapter-contract.md)及[billing](../../internal/billing/prospective.go)/[procurement](../../internal/procurement/prospective.go)两个NewProspective已实现，仅三个方法显式选候选；原外层validator、五字段Attempt/九字段Command、不可变快照及As/Is/PG cause保留。HTTP在原始约束fallback和admission的context/队列判断前处理typed unknown/执行错误，安全503且不泄露handle；普通New/main/provision仍无探测或fallback。实际APP三根、回滚、丢真实COMMIT帧与适配验证见[事务记录](../verification/procurement-execution-runner.md)。[Observe](../../internal/procurementexecution/observe.go)依[冻结合同](../../specs/023-periodic-products/b-procurement-executor-observation-contract.md)实现14组固定投影、独立Go digest、新RR只读快照、来源/root/步骤及既有validator反向关系，完成ROLLBACK和清理后仅返回State/Reason；未知仍未知，不自动轮询或重发。[观察专项](../verification/procurement-execution-observer.md)列出真实提交丢确认/发送前断开的正反控与权限恢复。现有validator不认证完整PB配置/B-P1观察整图；完整legacy、损坏关系和并发snapshot仍未验。按ADR-005冻结这些隔离候选的继续扩展，完整A4/A5/S4、PB错误域与全域profile保持未完成，经营功能不再等待其收口。

模块图、请求/数据关系、精确角色责任及源码入口已复核至[采购细图](procurement-attempt-birth.md)。README沿用实际启动、首次管理员、本地/Docker/1Panel与能力边界，并由独立源码复核确认；当前候选协议不加入常规部署步骤。

最终本地完整清单为56顶层/1652子项race PASS、0 FAIL/SKIP，保留前三分片与休眠后原第四分片整片复验；原失败不删，50顶层实际PG与六静态区分。S1纯race20顶层/56子项另列，不计入该数据库清单。前一精确提交9688929的[14组远端CI](../verification/ci-package-isolation.md#精确提交-9688929-的最终远端审计)全部通过，220测试SKIP名称/理由保留；该结果不覆盖当前A4/S1新提交。
### 2026-11-08 当前 MVP 媒体纵向接线续片

异步 video task 通过现有 media wallet 入口完成当前本地纵向接线。`/v1/tasks` 创建在原文本 request/reservation/attempt/source 引用上建立 `video_generation` media reservation，submit 前标记 media attempt sending，worker 的 submit/observe/cancel/expire 由租户 scoped adapter 调用现有 FinalizeMedia。submission unknown、失败、取消和过期释放冻结，重复观察与 worker lease 重试不生成第二 attempt 或 settlement。`internal/tasks.PostgresStore` 读取 nullable provider/artifact，按 024 的 raw `sha256(canonical)` 保存事件摘要。

图片与 TTS 在结算成功后把受保护 inline bytes 写入不可变 `media_result_artifacts`。读取同时校验 tenant、owner user、API key 和原 request 或 idempotency key，内存缓存只做加速。TTS 只接受范围包含 `mock-tts` 或 `*` 的 API Key，空范围不放行。Realtime 的有数据库入口使用租户绑定的 PostgreSQL persistence 写入 `realtime_sessions`、`realtime_turns` 和 `realtime_events`，事件重复、状态转移和单 inflight 由事务与现有约束保护。经营报表读取媒体请求、唯一媒体结算和全部媒体 attempt，收入只在 request 侧计一次，supplier cost 读取 settlement snapshot，unknown 保留待核对。

异步制品 metadata 与正文现在共用 `media_task_artifacts`。首次下载正文通过原 provider 后一次性写入，新的 Store 和新的短期 grant 可以在进程重启后读取正文，不会再次调用 provider。mock task adapter 按 task ID 恢复观察，worker/provider 重启只产生一个 attempt 和 settlement。

上述是 mock provider 与 55439 隔离专库的限定本地验收；独立 worker 与 app/PostgreSQL 重启、任务/Realtime 收尾和 Compose 业务 smoke 已通过。provider session 的真实供应商恢复、对象存储、浏览器、目标服务器和正式 Release Qualification 仍后置。

下游网关写的操作事实由 [`admin_operations`](../../migrations/current_032_admin_operations.sql) 与追加式 `admin_operation_events` 承载。任何下游写 I/O 前必须先持久化 operation ID、baseline digest、desired 与 actor，本片不提供 dispatch 端点。部分唯一索引保证每资源单写者，`unknown` 保持非终态以继续占位；启动恢复把所有非终态锁为 `unknown` 并用原 ID 核查，因为本地 `prepared` 不能证明请求未发出。`rejected` 必须带 read-back 摘要，状态变更要求同事务存在匹配事件，越权改写 desired 或绕过事件改 state 都被数据库拒绝。[接口](../../internal/server/admin_operations.go) · [状态机](../../internal/catalog/admin_operations.go) · [合同](../../specs/041-profit-hybrid-platform/p2-admin-operation-journal.md)

2026-12-18 AdminConnector 只读层落地。`internal/adminconnector` 定义 `Capabilities/ReadSnapshot/BuildChangePlan` 契约，`Registry` 按 `channel_kind` 注册适配器，重复注册直接 panic。`Capabilities` 恒不声明写能力，`BuildChangePlan` 只产出 add/remove/change 与字段前后值，不生成 desired 版本、不持久化、不执行。New API 作为首个适配器复用既有分页、脱敏与出站策略；`GET /api/platform/channels/:id/admin-connector` 对 admin 与 `platform_observer` 可读，未注册类型返回 `unsupported_kind`，直连渠道返回 404。读取该端点不触发任何下游请求，快照持久化仍走各适配器既有 `Record*Observation`。每资源单写者、operation 持久化与 read-back 留后续独立 SDD。

2026-12-18 ExecutionAdapter 与 ExecutionEvidence 首片落地。`internal/execution` 在 `provider.Client` 外建立一次执行薄接缝，`frozen == nil` 时纯透传，非空时在上游 I/O 前强制首片 ExecutionPolicy（1/1/0/fixed_full_reservation/disabled），失配拒绝。`current_030` 追加不可变 `execution_evidence` 与 `execution_evidence_conflicts`，每个 attempt 以不同 `source_event_id` 追加 `:execution` 与 `:finalization` 两条观察；同键同摘要幂等，异摘要保留冲突且不覆盖原证据。下游 request ID 仅从 `X-Request-Id` / `X-Oneapi-Request-Id` 两个白名单头读取并做长度与字符校验，最终账号与实际模型当前无来源，保持 `unknown`。证据不是终态权威，写入失败只记安全日志，不改变 finalization、metering、attempt 或结算结果。

### 当前 MVP 快速验收入口

`make verify-current-mvp` 与统一运行架构没有新增模块或业务路径；它是一个显式验收编排入口，固定使用 `moni_test@127.0.0.1:55439/moni_test`，按当前 migration、权限/拒迁、028-U 十类 guard、钱包/账务、备份恢复、六文本、媒体/Realtime、provider、Go vet、前端和可用时的 Compose business-qa 分组执行，当前输出为 18 个分组。入口不调用整仓历史 maintenance fixture，实际命令与耗时记录见[当前 MVP 验收记录](../verification/current-mvp.md)和[运行手册](../runbooks/current-mvp-verification.md)。Compose 仍只提供 deterministic mock 工作流证据，不改变真实供应商或生产 Release Qualification 边界。
