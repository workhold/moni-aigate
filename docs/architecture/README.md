# moni-aigate 统一系统架构

本文件是当前系统的架构入口，面向开发、平台运营、财务和部署人员。正文描述已经实现的行为；规划在能力表中明确标记。详细约束以关联 SDD 合同和代码为准，实际验收范围以验证记录为准。历史设计中的“未来支持”条目不能覆盖此处的当前状态。

moni-aigate 是对外提供 API 的商业运营平台。它借鉴 New API/One API 的模型接入、渠道经营和客户控制台；核心账务和客户边界由 aigate 统一定义，同时允许在许可证和来源记录完整的前提下纳入上游组件。部署由仓库自带的 Compose/脚本完成，1Panel 等面板只是可选的运行环境，不构成产品定位或验收前提。当前以业务与资金正确性优先，先完善能力，再推进性能专项；竞品全功能、生产发布或性能对标均需独立验收。

首次安装和登录请从[项目首页](../../README.md#快速启动)开始。[文档索引](../README.md)按[部署与恢复](../README.md#部署与恢复)、[网关管理](../README.md#外部网关)和[验证记录](../README.md#验证记录)列出对应手册。建议先看系统上下文、请求时序和部署图，再按模块表进入源码。设计入口：[HLD](../design/HLD.md)、[LLD](../design/LLD.md)、[四阶段路线](../design/phase-roadmap.md)、[上游接入路线](../design/upstream-integration-plan.md)、[能力路线图](../design/new-api-roadmap.md)、[038 能力内收总合同与台账](../../specs/038-new-api-capability-migration/spec.md)、[PR-3 Chat profile](../../specs/038-new-api-capability-migration/openai-chat-profile.md)、[商业 MVP 合同](../../specs/001-commercial-mvp/spec.md)、[035 接入合同](../../specs/035-external-upstream-integration/spec.md)。当前验收入口：[MVP 状态](../verification/mvp-status.md)、[逐项验收边界](../verification/acceptance-execution.md)与[001–028整体盘点](../verification/overall-delivery-inventory.md)。

[ADR-005](../decisions/ADR-005-pre-mvp-single-path.md) 规定现行模型、正式迁移和业务入口是开发基线。租户隔离、硬预占、唯一结算与未知消费不重放保持不变。

**历史归档**　[044](../../specs/044-adr005-archive/spec.md) 将未接线的资金证明、维护扫描、预算与采购前缀试验、旧采购执行器及其专用工具和夹具移出主线。[归档索引](../archive/README.md)收录冻结的设计和验证记录。原源码、测试和工具可在 [archive/adr-005-frozen-candidates](https://github.com/workhold/moni-aigate/tree/archive/adr-005-frozen-candidates)（`f7fd085`）回查。现行采购、周期预算、钱包来源和支付沙箱继续使用原业务事务及正式迁移。

[采购原规则专项](../../internal/billing/procurement_attempt_rules_postgres_test.go)保留[结算重放兼容性差分](../../internal/billing/procurement_identity_postgres_test.go)，以历史 SQL 独立校验 Go 结构的字节和摘要。该材料只进入测试。

构建入口为 `./cmd/moni-aigate`，Compose 按 `migrate → provision → app/worker` 启动，默认应用命令为 `serve`。详见[当前 MVP 验收与路径审计](../verification/current-mvp.md)。

[根编排](../../compose.yaml)的 `new-api` 和 `sub2api` 是两个独立可选 profile，不改变默认服务或业务模拟拓扑。两个网关加入项目网络，管理端口仅映射宿主机回环。New API 使用独立 SQLite 卷，Sub2API 另接专属内部网络的 PostgreSQL 与 Redis。[容器启动脚本](../../deploy/gateway-start.sh)仅处理下游首次启动和密钥复用，主应用与 worker 不管理容器、不挂载下游卷或 Docker socket。启停、升级和 1Panel 操作见[部署手册](../runbooks/deployment.md#可选网关)，[渲染测试](../../scripts/deployment-profiles.test.sh)检查服务集与隔离。渠道准入、商业资格和账务链路不变。

当前 HTTP/WS 等价内测还提供只读 sidecar [`scripts/browser-qa/current-mvp-smoke.sh`](../../scripts/browser-qa/current-mvp-smoke.sh)，只消费已有部署的 API Key、模型和 Realtime URL，不调用 provisioning、不连接数据库；它与 55439 专库的 HTTP/WS smoke 一起证明 disposable/mock 内测边界，仍不等同真实浏览器或供应商验收。

当前服务迁移和启动入口使用 `migrations.ApplyCurrent`/`VerifyCurrent`。安装器在空库执行 `migrations/current_mvp.sql` 和 `migrations/current_*.sql` 当前追加迁移，在已有合法当前 baseline 上只追加缺失的 current-only 文件，并在业务 DDL 前拒绝历史 `schema_migrations`、未知记录、错误 checksum 或其他用户关系。旧库不升级、不转换，`ApplyThrough` 只供隔离历史 fixture 使用。`serve`/`worker` 的只读 `VerifyCurrent` 接受完整当前计划，不把首次 baseline 当作永久版本上限。

2026-11-10 当前空库基线已重建为从已验证当前 schema 导出的单文件快照。`current_mvp.sql` 不再执行 001–023 的历史迁移片段，保留当前服务需要的关系、函数、触发器、默认控制行、约束、索引和当前 ACL，并在安装前继续执行 PostgreSQL 版本、schema owner 与空库门禁。保留的 001–023 历史迁移仅供隔离测试回查。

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

038-PR3 按[deterministic Chat profile 合同](../../specs/038-new-api-capability-migration/openai-chat-profile.md)复用现有 provider 和统一商业链，增加 Chat 双工具 JSON/SSE fixture、按 index 的 Web 工具增量重组与真实 finish reason 展示；浏览器接收完成不再被文案等同为已结算。[`catalog.ListRouteRevisions`](../../internal/catalog/route_revisions.go) 与管理员和值班角色可读的 `GET /api/platform/models/:id/route-revisions` 只读投影安全历史元数据，[路由历史对话框](../../web/src/components/RouteRevisions.vue) 只允许管理员通过既有 activation CAS 切换普通模型版本，受管商品须走专用发布流程；active revision 可下降，冲突/未知结果只读核查，不自动重发 POST；回退后再次发布在模型锁内按历史 MAX+1 分配新号，不复用不可变 route/binding。没有新增 SQL、钱包、计量、路由执行或供应商资格事实，所有 fixture 仍 test-only；专项和整单边界见[PR-3 验证记录](../verification/openai-chat-profile.md)。后续[周期预算目标选择修复](../../specs/038-new-api-capability-migration/periodic-target-selection.md)只扩展控制台入口：平台裸路径展示客户/采购账户选择器，使用既有只读列表和权限，明确选择后进入原深链；没有新增预算、支付、后端 API 或资金事实。

PR-2 侧栏收口按[导航子规格](../../specs/038-new-api-capability-migration/navigation-refinement.md)只重组现有管理入口：`web/src/navigation.ts` 固定四组路径闭集，App.vue 继续使用原角色过滤和路由守卫，空组消失，当前组展开并定位当前项。品牌/底部状态固定，导航区独立滚动；移动抽屉有焦点圈定/返回、Escape、关闭按钮、inert 和背景滚动恢复，并在 200ms 打开动画完成后再次定位当前项。会话偏好不是权限事实，周期预算仅获得现有页面的真实导航入口。该变化不新增业务路由、API、迁移或供应商能力。

029 运行时还修正了任务 HTTP/worker 同身份提交竞争：`tasks.Service.Submit` 对已非 prepared 的任务使用原持久化幂等身份返回同一任务，不新增 adapter 调用、attempt 或生成请求；真实 PostgreSQL 竞争测试验证唯一 submission_accepted/attempt。HTTP `POST /v1/tasks/:id/submit` 走 `SubmitAs`，只有任务所属主体可以触发供应商提交；其他 API Key 得到不存在，后台 worker 仍使用无客户会话的 `Submit`。`GET /v1/tasks/:id` 同样只对任务所属主体返回状态，同租户的其他 Key 不能读取。不存在的任务和无权访问的任务返回同一条不存在响应；已请求取消的任务也不会把状态交给其他 Key。支付主进程的初始化失败仅附加 `payments.SafeErrorCode` 封闭分类，原始错误、DSN、凭据和供应商正文不进入日志；context、SQLSTATE 与网络错误也只映射为固定诊断类别。详细合同见[038 运行时修正](../../specs/038-new-api-capability-migration/release-evidence-gate.md#10-029-发现的运行时修正)。

2026-11-20 第三阶段文本动态路由已进入当前代码路径：[`current_015_phase3_dynamic_routing.sql`](../../migrations/current_015_phase3_dynamic_routing.sql) 追加物理模型、不可变策略扩展、route session、可重建统计窗口和每次选择一行的不可变决策；旧 attempt 五字段数组回填后删除。[`internal/routing`](../../internal/routing) 使用同一 Plan/Engine 完成硬过滤、sticky/priority/order/成本/延迟/吞吐排序和可记录抽签；[`internal/catalog`](../../internal/catalog) 保持完整版本 CAS，[`internal/billing`](../../internal/billing) 保持原预占、采购报价和唯一结算事务。仅 `POST /v1/chat/completions` 接受严格 `route` 偏好，其他文本协议只使用已发布默认值，媒体/任务/Realtime 不参与。[`route-replay`](../../cmd/moni-aigate/route_replay.go) 以只读事务回放固化快照。032 的熔断/cache 字段与 033 策略已合并到同一不可变发布，cache hit 不创建动态路由决策；032 的性能基线、完整 029、真实供应商或生产验收不因本段而完成，具体证据与失败边界见[033 验证记录](../verification/phase3-dynamic-routing.md)。

2026-11-25 路线表不再把 0 阶段标成当前施工项。第四阶段和上游接入步骤改为按 041 选择性内收；单项能力可以下线，New API/Sub2API 整体退役不是完成条件。同一天的 `dynamic-v2` 用已付 CNY 收据的实付分摊下界比较供应商 CNY 上限。赠送记 0，未知来源或 USD 整笔失败关闭。已证明无消费的尝试不把报价上限带入下一次。`quality_score` 不能抬高质量档。USD 交叉估值、场景质量证据和账单确认贡献毛利仍未实施，external commercial 继续拒绝。

[041 盈利商品与混合执行平台](../../specs/041-profit-hybrid-platform/spec.md) 由 aigate 负责商品、质量、最终路由、资金与成本事实。直连供应商和外部网关可以并存。统一工作台仍在分片实施，外部网关商业发布继续由服务端拒绝。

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

New API、LiteLLM 与 Sub2API 外部转发渠道共用[网关配置](../../web/src/components/GatewayConfig.vue)。管理员从[服务端登记的 New API 连接](../../internal/server/new_api_admin.go)、[LiteLLM 连接](../../internal/server/litellm_admin.go)或 [Sub2API 连接](../../internal/server/sub2api_admin.go)中选择与该渠道匹配的管理站点。[New API 连接器](../../internal/provider/new_api_admin.go)只 GET 渠道列表，[LiteLLM 连接器](../../internal/provider/litellm_admin.go)只 GET `/model/info`，[Sub2API 连接器](../../internal/provider/sub2api_admin.go)只 GET账号、分组和代理分页接口。每次刷新将完整白名单快照或失败码和审计一起写入各自的观察表（[New API](../../migrations/current_025_new_api_observations.sql)、[LiteLLM](../../migrations/current_031_lite_llm_observations.sql)、[Sub2API](../../migrations/current_038_sub2api_admin_observations.sql)）。读取接口都按渠道版本、连接和站点选取最近两次成功结果，控制台比较配置并保留未知字段。Sub2API 的 OAuth/session、凭证和代理认证信息在 provider 投影阶段丢弃，历史读取再次执行类型、ID、字段和模型白名单校验。[New API 配置与验收](../verification/041-p2-new-api-readonly.md) · [LiteLLM 合同](../../specs/041-profit-hybrid-platform/p2-lite-llm-readonly.md) · [Sub2API 合同](../../specs/041-profit-hybrid-platform/p2-sub2api-readonly.md)

New API 固定池目前只有 [test-only 审计工具](../../scripts/new-api-fixed-pool)和[证据合同](../../specs/041-profit-hybrid-platform/p3-new-api-fixed-pool.md)。渠道列表只能证明池成员配置仍匹配，不能证明内部账号选择、实际模型或独立 inner request ID。缺少可信 inner dispatch 证据时保持 `unproven`，不开放 external commercial，也不把外层 relay 请求升级为池内证据。

[管理面同源边界](../../specs/041-profit-hybrid-platform/p2-admin-same-origin.md)由[服务端响应策略](../../internal/server/server.go)、[管理元数据校验](../../internal/provider/admin_projection.go)与[操作日志的读写投影](../../internal/catalog/admin_operations.go)共同约束。LiteLLM 的部署地址只返回站点，旧快照在差异计算前过滤。操作记录只接受已定义的数字或布尔配置和固定核查原因，历史不合规字段隐藏，原记录保持不变。管理员登记核查摘要仍需人工取证。执行端在[读取关联头](../../internal/provider/client.go)时排除本次渠道凭据回显。

[AdminConnector](../../internal/adminconnector) 按 `channel_kind` 注册 New API、LiteLLM 和 Sub2API。管理员和值班角色可用 `GET /api/platform/channels/:id/admin-connector` 读取能力，直连渠道返回 404，未注册类型返回 `unsupported_kind`。该接口不访问下游，`BuildChangePlan` 仅计算差异，三个连接器均未开放写入。

下游网关写的操作事实由 [`admin_operations`](../../migrations/current_032_admin_operations.sql) 与追加式 `admin_operation_events` 承载。任何下游写 I/O 前必须先持久化 operation ID、baseline digest、desired 与 actor，本片不提供 dispatch 端点。部分唯一索引保证每资源单写者，`unknown` 保持非终态以继续占位；启动恢复把所有非终态锁为 `unknown` 并用原 ID 核查，因为本地 `prepared` 不能证明请求未发出。`rejected` 必须带 read-back 摘要，状态变更要求同事务存在匹配事件，越权改写 desired 或绕过事件改 state 都被数据库拒绝。[接口](../../internal/server/admin_operations.go) · [状态机](../../internal/catalog/admin_operations.go) · [合同](../../specs/041-profit-hybrid-platform/p2-admin-operation-journal.md)

2026-12-18 ExecutionAdapter 与 ExecutionEvidence 首片落地。`internal/execution` 在 `provider.Client` 外建立一次执行薄接缝，`frozen == nil` 时纯透传，非空时在上游 I/O 前强制首片 ExecutionPolicy（1/1/0/fixed_full_reservation/disabled），失配拒绝。`current_030` 追加不可变 `execution_evidence` 与 `execution_evidence_conflicts`，每个 attempt 以不同 `source_event_id` 追加 `:execution` 与 `:finalization` 两条观察；同键同摘要幂等，异摘要保留冲突且不覆盖原证据。下游 request ID 仅从 `X-Request-Id` / `X-Oneapi-Request-Id` 两个白名单头读取并做长度与字符校验，最终账号与实际模型当前无来源，保持 `unknown`。证据不是终态权威，写入失败只记安全日志，不改变 finalization、metering、attempt 或结算结果。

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

[ZQ 直连计量合同](../../specs/041-profit-hybrid-platform/p3-zq-direct-usage.md)在[模型表单](../../web/src/views/PlatformView.vue)显式选择，经[目录](../../internal/catalog/store.go)保存不可变 profile。[适配器](../../internal/provider/client.go)核对实际直连渠道与上游模型后才启用[扩展用量解析](../../internal/provider/usage.go)。[流式解析](../../internal/provider/response.go)将中途累计量与终态隔离。预占仍以 PostgreSQL 时钟复核 300 秒 HTTP 期限，并只为跨进程时钟差保留 5 秒上界容差，不延长结算或恢复期限。未改变价格、结算、路由或数据库结构，未增加商业资格。

[供应商账单工具](../../scripts/supplier-credit-audit/README.md)在隔离环境下[按摘要一一关联](../../scripts/supplier-credit-audit/main.go)并[按原单位核对](../../scripts/supplier-credit-audit/credits.go)。无数据库、网络或客户账务写入路径。[取消专项](../../internal/billing/cancellation_audit_integration_test.go)守住唯一结算、待核对与逾期释放边界。[流式出口](../../internal/server/gateway.go)在写失败时将仍处于 pending 的协议标为 incomplete，避免丢失终态。[断开回归](../../internal/server/stream_write_failure_integration_test.go)覆盖缓冲帧先于读取消到达的竞态。

[ZQ 原单位账单](../../specs/041-profit-hybrid-platform/p3-zq-credit-statements.md)由[请求与利润](../../internal/server/request_profit.go)读取本地观察。仅管理员和财务操作员可[发起核对](../../internal/server/zq_credit_handlers.go)。服务端按执行证据选择原始直连凭据，经[同源只读客户端](../../internal/provider/zq_statement.go)获取价目和单笔消费，再[复核关联并留痕](../../internal/server/zq_credit_store.go)。[追加表](../../migrations/current_037_zq_credit_statements.sql)限制一次消费只能关联一条尝试。[原单位计价](../../internal/server/zq_credit.go)分开展示实扣、线性金额和差额。高峰按账单时间与价目交叉验证，最低收费和取整保留未知。该观察不进入法币成本与零售结算，取消不重放。[核对面板](../../web/src/components/ZQCreditPanel.vue)和[数据校验](../../web/src/zq-credit.ts)由[专项浏览器测试](../../internal/server/zq_credit_browser_test.go)连接真实本地应用验证。

[真实直连 profile 验证记录](../verification/041-p3-deepseek-direct.md)补充了用户授权 ZQ 渠道的四场景和两个工作台回读。工具调用以响应实际包含 `tool_calls` 为通过条件；取消的客户结算和供应商 credits 观察保持分离。该记录不扩展供应商资格，也不确认最低计费、取整或法币采购。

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

现行资金链路见[资金来源与开账](wallet-sources.md)，跨模块职责见[资金、媒体与经营一体化设计](../design/integrated-wallet-media.md)。

<details>
<summary>展开服务、领域模块与支付沙箱依赖图</summary>

```mermaid
flowchart TD
    CLI[cmd/moni-aigate\n装配、CLI、启动与排空]
    Web[web\n控制台与内嵌静态资源]
    HTTP[internal/server\nHTTP 编排与准入]
    Identity[identity\n会话、租户、Key]
    Catalog[catalog\n模型、渠道、版本、发现、公开投影与分组售价]
    Pricing[pricing\n既有Tx内精确价格域选择]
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
    Routing[routing\n候选、采购比价与容量租约]
    Provider[provider\n协议、usage、SSE、网络]
    Billing[billing\n预占、结算、成本、双审券、统一入账与投影]
    Procurement[procurement\n共享采购账户、永久绑定、命令回执]
    Reporting[reporting\n当前请求窗口 / 精确经营汇总与CSV]
    Operations[operations\n实例保护、角色配置、恢复闸门]
    Mail[mailworker / maildeliver\n独立生命周期、SMTP与清理]
    AlertWorker[alertworker\n双槽 / 专用双连接 / Guard]
    Alerts[alerts\n经营与网关质量告警 / 规则与历史]
    Security[security / telemetry / config]
    PG[(PostgreSQL)]
    subgraph PureModules[分配、计量和协议]
      LotPlanner[billing lot_plan\nFIFO / 原收费分配 / 逆原来源退回]
      Metering[metering\n八维完整向量 / 精确费率 / 上界与摘要]
      Inference[inference\n不可变计划 / 原报价 / 分侧观察]
      StrictJSON[strictjson\n唯一有界JSON语法层 / 无损Unicode]
      RefundProto[paymentrefundproto\n退款v2封闭协议 / v1只读桥 / 三用途签名]
    end
    Inference --> Metering
    Inference --> StrictJSON
    Metering --> StrictJSON
    Billing --> LotPlanner
    Billing --> Metering
    Routing --> Metering
    MockPSP --> RefundProto
    RefundProto -->|仅已验证capture值的只读桥| PaymentProto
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

图中实线表示主要装配、调用或存储关系。`server` 在数据库事务外发起上游调用。`provider` 不写财务状态，也不自动重试生成请求。`routing` 管理内存健康与容量，数据库事务复核最新准入条件。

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
| 周期预算核心（023-B） | billing预占/采购/派发/原窗收尾、受限角色与启动核验已接线；Reader/Commander与HTTP/控制台已接线，专库、浏览器和只读核验器已通过限定本地验收 | [纯基础层](../../internal/periodicbudget)、[HTTP冻结片](../../specs/023-periodic-products/b-http-contract.md)、[Tx合同](../../specs/023-periodic-products/b-tx-contract.md)、[Reader合同](../../specs/023-periodic-products/b-reader-contract.md)、[Commander合同](../../specs/023-periodic-products/b-commander-contract.md)、[核心接线](../../specs/023-periodic-products/b-integration-contract.md)、[020迁移](../../migrations/020_periodic_budgets.sql)、[核心验证](../verification/periodic-budgets.md) |
| 周期预算离线核验 | 实际owner LOGIN、六表owner及完整最新迁移，同一RR只读快照核19类异常与3类历史缺证；0/2/3/1退出码，不修复数据 | [Verifier](../../internal/periodicbudget/verifier.go)、[CLI](../../cmd/moni-aigate/periodic_verify.go)、[迁移快照核验](../../migrations/verify_readonly.go)、[精确合同](../../specs/023-periodic-products/b-verifier-contract.md) |
| 支付资金接缝（022-B2） | 021追加完整支付SQL、第三来源helper、十方向核验与三角色最小权限；真实PG专项通过；订单领域/worker/HTTP现由B3接线 | [021](../../migrations/021_payment_sandbox.sql)、[第三来源](../../internal/billing/funding_sandbox.go)、[角色](../../internal/operations/payment_roles.go)、[冻结合同](../../specs/022-self-service-payments/b2-funding-contract.md)、[B3设计](../../specs/022-self-service-payments/b3-http-ui-contract.md) |
| 应用支付闭环（022-B3） | 订单/通知/安全视图、双manifest/022证明、独立真实worker、2网络/4证据槽、HTTP/UI和main已接线；专项PG/race及两轮真实主进程、最终浏览器整链通过限定本地验收；在途SIGTERM/真实Guard失权独立真实进程补验通过 | [领域与运行](../../internal/payments)、[HTTP](../../internal/server/payment_handlers.go)、[准入](../../internal/server/payment_admission.go)、[启动](../../cmd/moni-aigate/payment_startup.go)、[022](../../migrations/022_payment_runtime_attestation.sql)、[前端](../../web/src/components/PaymentsPage.vue)、[分层证据](../verification/payment-application.md) |
| 资金来源与开账（027） | 同一账务事务内按来源 FIFO 预占，沿原分配结算或释放，消费退款逆原收费边退回 | [分配算法](../../internal/billing/lot_plan.go)、[运行事务](../../internal/billing/lot_runtime.go)、[来源与开账](wallet-sources.md) |
| 退款v2纯协议（022-C1-P） | v1已验capture只读桥、严格六种DTO、四摘要域与三用途HMAC、不可变opaque；独立Python向量及race/vet/fuzz通过，无运行接线 | [纯包](../../internal/paymentrefundproto)、[精确合同](../../specs/022-self-service-payments/c1-protocol-v2-contract.md)、[独立向量](../verification/payment-refund-v2-golden.json)、[验证](../verification/payment-refund-protocol-v2.md) |
| 退款协议沙箱（022-C1） | 模拟器校验退款命令和查询。原路退款与拒付仍无正式业务入口 | [协议输入](../../internal/mockpsp/refund_input.go)、[模拟仓储](../../internal/mockpsp/repo_refunds.go) |
| 通用向量计量纯层（024-B0-P） | 闭合八维、两侧完整schema绑定、有理率总和一次ceil、上界/actual区分、规范摘要和旧token等价adapter，供路由与账务复用 | [纯模块](../../internal/metering)、[冻结合同](../../specs/024-extension-platform/b0-pure-contract.md)、[证据](../verification/metering-vectors.md) |
| 统一计量共同值域（028-U阶段1） | current-only 空库基线已落地两维文本 schema、profile/计划/报价/观察/终态向量；发布 operation、catalog/routing/billing 复验、报表/采购读端、客户R/结算/capability/route complete guard、受限 APP 六协议链和十类 guard 逐项 PostgreSQL 证据已汇合。全局发布事实按合同不含 tenant_id，租户事实具备跨租户/跨 request-attempt/权限/回滚负控；完整当前 MVP gate 已通过 | [当前细图与边界](unified-metering.md)、[共同合同](../../specs/028-unified-metering-media/u-domain-contract.md)、[存储草案](../../specs/028-unified-metering-media/u-storage-contract.md)、[阶段任务](../../specs/028-unified-metering-media/tasks.md) |
| 采购资金 | 共享账户、凭据绑定、累计预算、逐次预占、未知占用与双人更正。提交结果未知或执行失败保留原 HTTP 503 分类 | [procurement](../../internal/procurement)、[采购账务](../../internal/billing/procurement.go)、[019合同](../../specs/019-procurement-accounts/contract.md)、[采购错误分类](../../internal/procurementexecution/errors.go)、[HTTP 映射](../../internal/server/procurement_execution_errors.go) |
| 运维与安全 | 最小数据库角色、实例 advisory lock、恢复闸门、密钥轮换 | [operations](../../internal/operations)、[security](../../internal/security)、[telemetry](../../internal/telemetry)、[config](../../internal/config) |
| 自助身份 | 邮箱证明后最小权限开户、当前MFA下恢复密码、全部会话撤销、加密邮件队列/有界投递与清理；默认关闭注册与邮件 | [身份事务](../../internal/identity/self_service.go)、[匿名HTTP](../../internal/server/self_service_handlers.go)、[outbox](../../internal/identity/mail_outbox.go)、[worker](../../internal/mailworker/worker.go)、[SMTP](../../internal/maildeliver/smtp.go)、[021合同](../../specs/021-self-service-identity/contract.md) |
| 站内经营告警（024-A，限定本地验收通过） | 四个固定来源、规则CAS、共同确认、不可变历史及观察新鲜度；默认关闭评估 | [领域](../../internal/alerts)、[worker](../../internal/alertworker/worker.go)、[HTTP](../../internal/server/alert_handlers.go)、[准入](../../internal/server/alert_admission.go)、[019迁移](../../migrations/019_operations_alerts.sql)、[精确合同](../../specs/024-extension-platform/a-contract.md)、[验证范围](../verification/operations-alerts.md) |
| 控制台 | 渠道/模型/别名/成本经营、客户 Key/钱包/账单、六协议 Playground | [web/src](../../web/src)、[别名组件](../../web/src/components/ModelAliases.vue)、[别名 wire](../../web/src/model-aliases.ts)、[路由](../../web/src/router.ts)、[路由编辑器](../../web/src/components/RouteEditor.vue)、[成本编辑器](../../web/src/components/CostEditor.vue)、[成本编辑状态与金额合同](../../web/src/cost-aware-routing.ts)、[内嵌入口](../../web/embed.go) |
| 数据演化 | 追加 SQL、嵌入摘要校验；服务角色不执行迁移 | [migrations](../../migrations)、[角色配置](../../deploy/init-roles.sh) |
| 架构同步 | 内容清单、文档链接与完整性检查、显式复核历史 | [检查器](../../scripts/check-architecture)、[开发约定](../../AGENTS.md) |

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

## 媒体制品与任务持久化

异步 video task 通过现有 media wallet 入口完成当前本地纵向接线。`/v1/tasks` 创建在原文本 request/reservation/attempt/source 引用上建立 `video_generation` media reservation，submit 前标记 media attempt sending，worker 的 submit/observe/cancel/expire 由租户 scoped adapter 调用现有 FinalizeMedia。submission unknown、失败、取消和过期释放冻结，重复观察与 worker lease 重试不生成第二 attempt 或 settlement。`internal/tasks.PostgresStore` 读取 nullable provider/artifact，按 024 的 raw `sha256(canonical)` 保存事件摘要。

图片与 TTS 在结算成功后把受保护 inline bytes 写入不可变 `media_result_artifacts`。读取同时校验 tenant、owner user、API key 和原 request 或 idempotency key，内存缓存只做加速。TTS 只接受范围包含 `mock-tts` 或 `*` 的 API Key，空范围不放行。Realtime 的有数据库入口使用租户绑定的 PostgreSQL persistence 写入 `realtime_sessions`、`realtime_turns` 和 `realtime_events`，事件重复、状态转移和单 inflight 由事务与现有约束保护。经营报表读取媒体请求、唯一媒体结算和全部媒体 attempt，收入只在 request 侧计一次，supplier cost 读取 settlement snapshot，unknown 保留待核对。

异步制品 metadata 与正文现在共用 `media_task_artifacts`。首次下载正文通过原 provider 后一次性写入，新的 Store 和新的短期 grant 可以在进程重启后读取正文，不会再次调用 provider。mock task adapter 按 task ID 恢复观察，worker/provider 重启只产生一个 attempt 和 settlement。

上述是 mock provider 与 55439 隔离专库的限定本地验收；独立 worker 与 app/PostgreSQL 重启、任务/Realtime 收尾和 Compose 业务 smoke 已通过。provider session 的真实供应商恢复、对象存储、浏览器、目标服务器和正式 Release Qualification 仍后置。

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

[告警详情](../../web/src/views/AlertsView.vue)将质量规则的作用域作为 `version_id` 传给[监控页](../../web/src/views/GatewayMonitorView.vue)。规则使用最近一个配置窗口，历史发生记录按冻结模型与首次触发样本的微秒边界定位。管理员和值班角色可重读该区间的已持久尝试，继续下钻到调用记录。首次样本保留原值，重算可能包含后到的证据。财务角色无监控入口。

[无可用渠道告警](../../specs/041-profit-hybrid-platform/p2-no-channel-alert.md)补齐路由前 503 的盲区。入口中间件在结果为 `no_channel` 时调用[写入器](../../internal/server/no_channel_writer.go)，按实例与自然分钟在内存聚合，每 5 秒 upsert 到 [`gateway_no_channel_minutes`](../../migrations/current_028_no_channel_alerts.sql)，退出时尽量刷出。写入失败只记安全错误码，不影响响应，也不产生上游尝试。规则 `no_channel_burst` 使用保留的 `platform` 作用域，[来源 SQL](../../internal/alerts/source_sql.go)只读当前实例在完整分钟内的计数；实例刚启动、窗口未填满时返回 `hold`，避免把缺失历史误判成正常或已恢复。

[平台只读值班角色](../../specs/041-profit-hybrid-platform/p2-platform-observer-role.md)把 `platform_observer` 加入平台角色。它可以读网关监控、上游质量、告警、渠道与试调历史、调用记录、查单、报表、采购账户和平台账号，但不能执行任何平台写操作，也看不到钱包、订单、退款和券。服务端用 [observer 判定](../../internal/server/server.go)替代这些只读入口的 admin 判定，`platform()` 中间件对非 GET 请求继续要求 admin；告警与采购的读取白名单同步扩展。角色写入由 [`current_029`](../../migrations/current_029_platform_observer_role.sql) 的 CHECK 约束约束，账号管理界面可把现有账号设为该角色。

### 034.5 余额构成、客户回执与付款基准报表

本片不追加迁移，不改变钱包、结算、现金退款或路由写路径。[WalletComposition](../../internal/billing/wallet_composition.go) 在同一 SQL 快照中汇总 lot 的 `paid/grant/other` 可用额、推理 HELD 与退款 REFUND_HELD，并与三类租户账户余额核对；`GET /api/wallet` 返回 `paid_available/grant_available/other_available/refund_held`，可用总额和三来源构成来自同一次一致性读取，前端仅在退款冻结大于零时显示该项。客户入账回执增加原 receipt 的 `basis_kind/fiat_currency/fiat_amount`，非付费币种和金额为 JSON null，不含供应商成本或采购字段。[钱包页](../../web/src/views/WalletView.vue)、[回执解析](../../web/src/commerce.ts)、[回执面板](../../web/src/components/FundingPanel.vue)。

[经营报表读取器](../../internal/reporting/read.go) 在同一 RR READ ONLY 快照追加读取文本 `funding_settlement_lots`、媒体 `media_settlement_lots`、共享 lot/receipt 与 completed 现金退款。每条分配边以 `big.Int` 计算 `floor(charged×fiat/issued)`，grant/opening 为零，unknown、缺买入版本、缺付款字段、缺失或合计不等于 settlement 的分配边均使毛利为 null；`payment_basis` 按 CNY/USD 分列。`charged/refunded/net_revenue` 仍是 COIN，后者不再作为毛利输入。只有请求全部结算、成本全已知、分配完整且付款基准仅 CNY 时，毛利才是 CNY 付款基准减已知采购成本；多币种不折算、不猜测。

`cash_refunded` 只汇总报表时间窗及可选 tenant 内 completed 订单的实际法币，不冲减付款基准，也不按模型或请求重复分摊；summary 展示汇总，model/request 映射和请求级 CSV 现金退款列为空。JSON/CSV 与[控制台](../../web/src/operating-report.ts)严格区分 COIN 微币和 CNY/USD 微法币，拒绝旧 `micro_cny` 消费口径。权限沿用平台报表与现有 APP SELECT，没有新增表、第二事实源、运行时写权限或供应商/生产验收。完整验证见[034.5验证记录](../verification/034-5-reporting-wallet-composition.md)。

### 041-P2 平台请求查单

「运营与成本报表」按完整请求 ID 读取单次调用，独立于经营报表日期窗。管理员、财务经办和财务审批沿用平台报表权限。查询在同一有界只读快照读取文本或媒体的请求、资金、路由和尝试，按所属客户绑定来源事实。媒体请求按 ID 定位使用 `current_023` 索引；多条记录命中时返回冲突，由操作员指定客户后重查。

客户币数与供应商原币成本分别显示。尝试使用实际持久化的计量证据、渠道版本、上游模型和当前成本，采购成本可见已记录的 outer 与 inner 组件。缺值保持待核对，控制台只渲染业务字段。参见[查询](../../internal/server/request_lookup.go)、[控制台](../../web/src/components/PlatformRequestLookup.vue)和[子规格](../../specs/041-profit-hybrid-platform/p2-request-lookup.md)。

[请求与利润工作台](../../web/src/components/RequestProfitSummary.vue)从报表行或原查单进入。报表请求 ID 使用同一条带客户和来源的链接，媒体不再误查同 ID 文本尝试。[服务端](../../internal/server/request_profit.go)复用[经营报表取数](../../internal/reporting/read.go)，在原查单的只读快照下按客户和来源限定单笔事实。窗口以租户区分同号媒体请求和尝试，分配边仅限入选请求。多次媒体尝试只对结算所指的一次计已知成本，其余保留未知，单笔工作台保留逐次明细并暂缓汇总。保留未知金额与执行证据冲突，隐藏下游标识。管理员、财务和平台值班均可读，值班不获写权限。未新增账务写入、迁移或模型调用。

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

[商品与路由工作台](../../web/src/views/OfferRoutingView.vue)由[只读入口](../../internal/server/offer_routing.go)限定管理员和值班权限。[目录快照](../../internal/catalog/offer_routing.go)按准确活动路由与所属价格范围连接当前商品、候选和证据。[追加索引](../../migrations/current_035_offer_routing_samples.sql)支持按模型与路由版本读取近 24 小时最多 50 条文本请求。管理员和值班人员都能按样本的租户和文本来源定位查单。按历史决策回放不重发请求，迁移记录缺少绑定时不推断候选身份。普通编辑仍由原写接口控制，受管商品不能借此更改。

[供应与执行工作台](../../web/src/views/SupplyExecutionView.vue)由[只读投影](../../internal/server/supply_execution.go)提供渠道、版本、凭据池、发现/试调、连接器快照和执行证据摘要。单次读取使用可重复读快照，列表按不可变渠道 ID 翻页，界面按名称排序。最近尝试按 `tenant_id + request_id + attempt_id` 关联 finalization，未知用量、成本和冲突保持原状态。[渠道时间索引](../../migrations/current_036_supply_attempts.sql)服务跨版本的近 24 小时聚合与最近 50 次文本尝试。连接器复用同版本、同连接、同站点的两次成功快照计算资源差异，缺基线返回空值。请求链接附带租户和文本来源，渠道版本直接打开相应版本的调用记录，页面刷新为显式 GET，`platform_observer` 没有写入口。

[K3 请求与资金专项](../../specs/041-profit-hybrid-platform/p1-k3-verification.md)涵盖会话继承、首派前切换候选和流式计量。[成本依据](../../internal/economics/admission.go)在首次派发前保留已知为空的成本向量。[决策回放](../../internal/routing/replay.go)只读原快照，缺少必要成本证据的历史决策仍拒绝回放。[HTTP 与恢复测试](../../internal/server/k3_business_integration_test.go)核对实际派发次数、逐块商品名和断流后的预占。[计费测试](../../internal/billing/k3_dynamic_integration_test.go)另查结算前两份终态用量不一致时的证据与资金状态。请求详情在有物理模型 ID 时成对渲染标签与值，避免生成结果和账务信息错位。

### 029/031 验收合同冻结与计数

[029](../../specs/029-phase1-acceptance/spec.md) 与 [031](../../specs/031-deterministic-mock-upstream/spec.md) 已于 2026-11-15 评审冻结，技术内容不变，见[冻结评审记录](../design/freeze-review-029-031-2026-11-15.md)。当前清单为 41 个唯一验收 ID，后续终验必须在同一提交上覆盖专用 PostgreSQL、deterministic mock 和隔离浏览器（桌面+390px），逐项写 `docs/verification/phase1/<ID>.md` 与 `summary.json`。2026-11-16 已在提交 `2634329bb3befd52749a2c8afb08b3260b6180d1` 上完成 41/41 整单通过，第一阶段本地 MVP 正式验收完成并具备内测条件；真实供应商、正式支付商、生产 SLA、HA 和 032 仍不在本次认证范围。

[039 验收证据复用](../../specs/039-acceptance-evidence-reuse/spec.md) 要求同次运行、同一干净提交和完整原始 Go 事件。默认 029 仍串行执行。[040 并行验收](../../specs/040-acceptance-parallelism/spec.md) 由[分片计划](../../scripts/acceptance-shard-plan/main.go)、[隔离运行器](../../scripts/acceptance-parallel-runner.py)和[证据校验器](../../scripts/check-acceptance-evidence-v2.py)共同校验测试归属、独立数据库、命令、日志与清理结果。CI 与并行运行器共用 **10 个逻辑分片**。billing 和 server 各 4 片，identity 与 other 各 1 片。identity 在同一分片内依次运行 4 个测试进程，合计 **13 个执行部分（parts）**。`P1-PC-01` 仍强制执行 `TestPostgresProcurementAttemptOriginalRules`，业务矩阵和必需测试保持不变。

### 当前 MVP 快速验收入口

`make verify-current-mvp` 与统一运行架构没有新增模块或业务路径；它是一个显式验收编排入口，固定使用 `moni_test@127.0.0.1:55439/moni_test`，按当前 migration、权限/拒迁、028-U 十类 guard、钱包/账务、备份恢复、六文本、媒体/Realtime、provider、Go vet、前端和可用时的 Compose business-qa 分组执行，当前输出为 18 个分组。命令与耗时记录见[当前 MVP 验收记录](../verification/current-mvp.md)和[运行手册](../runbooks/current-mvp-verification.md)。Compose 仍只提供 deterministic mock 工作流证据，不改变真实供应商或生产 Release Qualification 边界。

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

图表示SQL/helper与B3 Processor共同实施的完整关系；APP接收、唯一资金处理与网络Runner已接线，真实main/最终浏览器整链已通过[限定本地验收](../verification/payment-application.md)，在途SIGTERM/真实Guard失权独立真实进程补验通过。VerifyFunding扩至十计数，VerifyLedger/Rebuild复用完整来源核验；摘要严格六字段，三来源SUM使用NUMERIC，前端同步严格解析和独立“本地模拟入账”标签/筛选，不当作现金收入。来源分配已由 027 接入，原路退款与拒付仍待验收。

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

[B3运行合同](../../specs/022-self-service-payments/b3-runtime-contract.md#10-根冻结与精确追加ddl2026-11-01)与[Processor执行合同](../../specs/022-self-service-payments/b-processor-contract.md)已由根冻结：同serve进程的独立真实worker LOGIN/连接池、两网络槽/四证据槽、Guard与正常取消区分、Recovery仅query、原QueryWork绑定、mutation到期order-first锁序。真实PG库级专项、两轮普通main/mock及最终浏览器已通过[限定本地验收](../verification/payment-application.md)；完整唯一资金、原command的HTTP丢回包恢复、Recovery/off、IDB重载和资源清理均有分层证据，真实Guard/在途SIGTERM独立真实进程补验通过，数据库COMMIT回包丢失仍SKIP。

### 资金来源、退款与后续经营设计

[消费退款](wallet-sources.md)沿原收费分配退回平台钱包。[现金退款](#0344-现金退款状态机与待处理告警)依赖人工转账凭证。自动原路退款、拒付、债务和订阅权益仍须单独实现与验收。

[025 共享执行设计](../../specs/025-production-ha/b0-shared-execution-contract.md)要求已授权的请求不能因本地租约过期直接回收。当前仍为单活。[身份邮件恢复](../verification/mail-lifecycle-025.md)覆盖两个本地进程故障窗口。[模型进程故障合同](../../specs/025-production-ha/a1-model-process-contract.md)与[运行器验证](../verification/model-lifecycle-025.md)单独记录，完整 HA 与生产资格尚未验收。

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

[四阶段路线](../design/phase-roadmap.md)与[交付计划](../design/delivery-plan.md)区分本地功能、性能和生产资格。文本通过 `routing.Plan` 选择渠道，媒体通过 `media.Registry` 解析单个 adapter。两者共享钱包、journal 和 funding lot，分别记录请求、预占、尝试、观察与结算。

图中虚线表示后续需要单独验收的范围。

```mermaid
flowchart LR
    Wallet[027 资金来源与共享钱包] --> Text[六种文本协议与动态路由]
    Wallet --> Media[媒体、任务与 Realtime]
    Wallet --> Payment[模拟支付与人工现金退款]
    Text -.-> Supplier[逐供应商核对用量、成本与账单]
    Media -.-> Supplier
    Text -.-> Perf[固定资源性能与同口径对照]
    Payment -.-> PSP[正式支付、原路退款与拒付]
    Compose[单机 Compose] -.-> HA[共享许可、灾备与多实例验收]
```

## 当前能力与后续边界

| 能力 | 当前状态 | 依据/限制 |
| --- | --- | --- |
| 商业闭环 | 已实现，限定本地验收 | 人工双人入账 → 客户授权/Key → 六协议调用 → 预占/结算 → 报表/成本/退款；[014](../verification/mvp-release-qualification.md) |
| 模型/渠道经营 | 已实现 | 不可变版本、三格式发现、1..32 成员池、跨渠道整批启停；[011](../verification/model-discovery.md)、[012](../verification/credential-pools.md)、[013](../verification/channel-operations.md) |
| Key 经营 | 已实现 | 来源策略、动态运行限额、模型/地域/预算/期限三版本独立编辑；[017 验证](../verification/key-configuration.md) |
| 资金来源与核对 | 027 及 034 已接现行账务链 | [资金来源](wallet-sources.md)、消费退款、人工现金退款和五桶余额。停服开账与只读核对分别使用 `open-wallet`、`check-wallet-sources` |
| 上游模型成本 | 已实现 | 每渠道精确上游模型的输入/输出单价、生效版本、每attempt快照及unknown；受控采购更正双人审批，尚无自动供应商账单同步 |
| 经营报表与CSV | 026已接平台HTTP/控制台，限定专项验收见记录 | 最长31天/5000请求；消费收入一次、全部尝试成本、退款净额，未知成本或未结算时毛利待核对；独立于累计钱包异步投影，[架构](operating-reports.md)、[验证](../verification/operating-reports.md) |
| 资金来源与钱包开账 | 027已实现现行四写入口、正式023、CLI、HTTP与控制台，专项验收见记录 | 六表来源与开账原件，非现金opening、FIFO和逆序消费退款；新库策略，无历史无损升级或真实原路现金退款；[架构](wallet-sources.md)、[验证](../verification/wallet-sources.md) |
| 成本感知自动路由 | 018 已实现，限定本地验收通过 | 最高优先级内保守 big.Int 比价、未知拒绝、两维采购单价上限，候选/attempt/sending 报价同步；[规格](../../specs/018-cost-aware-routing/spec.md)、[真实 PG/浏览器/预览证据](../verification/cost-aware-routing.md) |
| 文本动态路由 | 033 已实现并完成本地完整 029；真实供应商与生产资格仍独立 | `current_015_phase3_dynamic_routing.sql`、物理模型、完整候选决策、auto、统计排序、粘性、最低毛利门禁和只读回放已进入当前代码；仅 Chat 接受 route 偏好，媒体/任务/Realtime 不参与。见[规格](../../specs/033-text-dynamic-routing/spec.md)与[验证](../verification/phase3-dynamic-routing.md)；P0 场景质量/现金经济基础见下项 |
| 041-P0 经济基础 | direct test-only 内部接缝已实现；配置管理HTTP、真实供应商、external commercial与生产资格未开放 | 不可变 offer/task/quality/execution/economics/FX、Reserve 快照、fixed-full、单attempt、累计成本与统一贡献毛利报表；见[合同](../../specs/041-profit-hybrid-platform/p0-economic-foundation.md)、[迁移](../../migrations/current_016_profit_economics.sql)与[P0验证](../verification/041-p0-economic-foundation.md) |
| 041-P1 K3-Dynamic | direct test-only 商品与公开披露已实现；配置管理HTTP、真实供应商、external commercial与生产资格未开放 | `k3_dynamic_rules_v1` 规则行披露发布/读取共用校验、branded_dynamic 无降档发布约束、严格 reasoning 拒绝、公开 `dynamic_offer` 字段与控制台规则行；见[合同](../../specs/041-profit-hybrid-platform/p1-k3-dynamic.md)与[P1验证](../verification/041-p1-k3-dynamic.md) |
| 041-P3 ZQ DeepSeek Flash 真实 profile | 用户授权 ZQ 账户/渠道/模型四场景已验证；DeepSeek 官方、法币采购、最低额和取整规则仍未确认 | `zq_deepseek_flash_v1` 计量合同、原单位账单观察与两个工作台回读；见[验证合同](../../specs/041-profit-hybrid-platform/p3-deepseek-direct-profile.md)与[记录](../verification/041-p3-deepseek-direct.md) |
| 媒体/任务/Realtime 路由 | 不参与路由（前三阶段） | 单 profile、单 adapter；`media_*` 表无 channel/binding；与文本共享钱包与账务；媒体动态路由需另立 SDD，见[HLD 结构边界](../design/HLD.md#文本与媒体的结构边界和路由范围2026-11-10) |
| 共享采购账户/预算 | 019已实现，限定本地验收通过 | [冻结合同](../../specs/019-procurement-accounts/contract.md)；跨渠道/Key/租户共享累计预算、逐attempt预占、未知占用和双人更正；周期硬预算已由023-B扩展；余额仅人工证据，供应商余额/账单自动同步待后续 |
| 公开模型目录 | 020已实现，限定本地验收通过 | 默认私有、安全DTO、当前价、筛选/分页、独立准入与admin公开CAS；[020验证](../verification/public-catalog.md) |
| 自助商业化 | 021与022-A完成限定本地验收；B0独立沙箱已编码并通过专项PG，真实进程短程通过、旧版本20代长程完成、最新补丁/精确故障另验；023-A完成限定本地验收 | [A证据](../verification/funding-vouchers.md)、[A1冻结接口](../../specs/022-self-service-payments/a-domain-contract.md)、[B0运行合同](../../specs/022-self-service-payments/b-runtime-contract.md)及[运行证据](../verification/payment-sandbox.md)区分纯协议、实际沙箱、未验故障；B1资金/身份/代次核心已冻结并通过SQL原型，B2已追加021并实现Go第三来源/十方向资金核验/三角色权限，真实PG专项通过；B3领域/worker/HTTP/UI/main已接线，专项与真实进程/浏览器整链通过限定本地验收，真实在途SIGTERM与Guard失权补验已通过；[023草案](../../specs/023-periodic-products/spec.md)、[A0精确合同](../../specs/023-periodic-products/a-contract.md)及[根复核](../../specs/023-periodic-products/review.md)已完成，A已通过[真实PG/浏览器/预览验收](../verification/tenant-pricing.md) |
| 站内经营告警 | 024-A已实现，限定本地验收通过 | 四固定来源、站内第一ACK、完整历史与命令、默认off双槽评估、独立准入与有效数据库角色核验；[024证据](../verification/operations-alerts.md) |
| 统一计量与媒体 | 文本、图片、TTS、视频任务和单轮 Realtime 已接入限定本地链路 | [统一计量](unified-metering.md)使用本地 mock 验证，真实供应商、正式容量和多活另验 |
| 同步图片 HTTP MVP | 已接当前媒体商业链路，限定本地验收 | `POST /v1/images/generations`、结果访问控制、幂等和未知消费边界已覆盖；有数据库时复用 media request/attempt/observation/reservation/settlement、wallet 和不可变 artifact，开发环境使用 mock provider；[HTTP说明](../design/image-http-mvp.md)、[验证](../verification/unified-metering.md) |
| 容器、生产与正式供应商 | 单机 Compose 已完成限定本地验收 | 空库安装、角色授权、应用与 worker 启动、重启及业务 smoke 已验证。正式渠道用量与成本、网络分区、异地灾备、HA 与发行许可仍是独立门禁 |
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

现行文档索引、工程规则和在用合同纳入架构快照。[归档索引](../archive/README.md)也在快照内。其余归档只允许不可执行的常规 `.md`、`.json`、`.sql` 和 `.png` 文件，排除在现行快照外。程序、符号链接与可执行文件会使检查失败。默认检查不会修改任何文件，CI 只运行默认检查；不能用自动 refresh 掩盖缺失的设计。覆盖 `cmd/internal/migrations/scripts/deploy/.github/web`、`specs`、`docs/design/runbooks/verification/decisions`、`docs/architecture` 下后续支持文档/图和根级依赖/构建/部署配置；新目录中的常见代码与配置扩展名也自动纳入，避免新增模块漏检。排除 `.git`、`.local`、`bin`、依赖缓存、`node_modules`、精确 `.vite` 缓存目录组件、`web/dist` 等产物、架构写入临时文件和私密 `.env*`（保留 `.env.example`），不以修改时间判断。正文要求主要架构章节与至少三张 Mermaid 图，并检查本地链接没有失效或越出仓库；正文、演化记录也有独立摘要。

工具可以发现“源代码或设计已经变化，但架构快照尚未复核”，不能证明自然语言与实现语义一致。`--reviewed` 是执行人的明确复核声明；需要阅读代码、图与验证边界，不能机械刷新。修改覆盖策略也属于代码变更，必须解释原因并复核本文件。机器清单本身不参与自己的哈希，演化记录只引用源快照摘要，避免循环依赖。

2026-12-28 033 组合矩阵验收补片：`internal/routing/dynamic_combination_matrix_test.go` 通过同一 `NewDynamicPlan`/`Engine` 入口覆盖授权、任务范围、质量证据、区域/禁用、容量、熔断、凭据冷却、采购状态与成本未知的拒绝优先级，分别验证 quality/cost/health 粘性打破及 fallback/unknown consumption 边界。该片只增加测试与规格，不改变运行时、数据表、权限或供应商资格；032 固定资源性能和真实上游资格仍按原门禁。
