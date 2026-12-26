# 采购 attempt 出生：原规则、真实来源与预占效果

本页承接[完整 attempt 根](../../specs/023-periodic-products/b-procurement-attempt-birth-writer-contract.md)，按 A0 原规则、A1 真实父请求、A2/A3 attempt 与预占效果推进。A2 的独立材料、renderer、真实 writer/guard/validator/ACL 已实现，限定专库 race 与固定 catalog 检查已通过；完整 A4/A5、全域来源认证和生产接线继续后续。当前正式安装仍为 001–022，普通 `serve` 不安装这些材料。

## 模块、调用与状态

```mermaid
flowchart TD
    Original["原 billing / routing<br/>现行业务规则"] --> Oracle["仅测试：原 Go 独立 oracle"]
    Identity["procurementidentity<br/>既定六函数材料"] --> Rules["procurementattemptrules<br/>五函数材料：A0 已实现"]
    Rules --> PGTest["A0 专库 actual APP<br/>路由字节 / UUID / Equal / 真实选价差分"]
    Oracle --> PGTest
    Schema["A1 四表与窄定位关系<br/>独立历史候选"] --> Birth["procurementrequestbirth<br/>真实 request 自动出生"]
    Birth --> Matrix["A1 既有专项证据<br/>预算 / 等待 / 权限 / COMMIT / catalog"]
    subgraph Candidate["birth-exact-link-a2-v1：新独立装配，已实现"]
        Renderer["procurementattemptbirth<br/>13 SQL + 2 JSON / 固定 SHA / renderer"]
        Relations["12 表 262 列 / 七原表 38 扩列<br/>137 约束 / typed exact-link"]
        Functions["38 函数 / 68 hooks / 精确列 ACL<br/>九只读入口 / 三公开业务根"]
        Request["原 APP Reserve → 新 capture<br/>origin / head0 / pointer / step / seal"]
        Account["create / configure / replay<br/>command + reserve 完整账户前缀"]
        Attempt["完整 pp_record_attempt<br/>managed / unmanaged / replay"]
        Effects["真实 p late hook → PE / A / PB<br/>journal / head / node / step / seal"]
        Renderer --> Relations
        Renderer --> Functions
        Functions --> Request
        Functions --> Account
        Functions --> Attempt
        Request -->|真实请求快照| Attempt
        Account -->|账户origin与head前置| Effects
        Attempt --> Effects
    end
    Schema -. "同源定义，非叠装旧 writer" .-> Relations
    Identity --> Functions
    Rules --> Functions
    Relations --> Request
    Relations --> Effects
    Request --> A2PG["A2 限定race PASS：47顶层 / 1648子项<br/>整链 / 规则 / 请求兼容 / 授权 / catalog"]
    Effects --> A2PG
    Effects --> Sync["A4 同步与期限专项<br/>绑定 / PB先后 / 双租户 / 准确PID / 累计5s"]
    Adapter["S3 显式 NewProspective<br/>原 validators / 公开 DTO / typed HTTP"] --> Runner["S2 procurementexecution.Runner<br/>RC / 3s锁 / 5s语句 / 确认 COMMIT"]
    ABI["A5-S1 固定三根协议<br/>参数快照 / typed行 / PP分类与cause"] --> Runner
    Runner -->|仅固定三个根| Functions
    Runner --> Unknown["可能已提交：unknown / opaque handle<br/>不重做 / 不调用模型"]
    Unknown -->|调用方显式提供新 context| Observe["Runner.Observe：已实现的库级候选<br/>新 RR READ ONLY / 14 固定投影 / 原 digest"]
    Observe -->|同一快照核正反关系| ReadOnly["三个既有只读 validator<br/>准确原件 / root / steps / journal / PB限定关系"]
    ReadOnly --> Observation["ROLLBACK 与清理后：presence / unresolved<br/>不返回业务 DTO / 不授予重发许可"]
    Observation -. "后续专项，非 MVP 能力前置" .-> Future["历史核验完整矩阵 / PB异常域 / 全域profile<br/>正式迁移与装配须另设计"]
    A2PG -. "后续独立门禁" .-> Future
    Sync -. "范围以专项记录为准" .-> Future
```

实线为已实现的材料依赖、调用与隔离测试关系，不代表相应测试均已通过。虚线为同源定义或后续专项；A2 不在已运行的 A1 writer 上叠装。A0/A1/A2 的实际执行均限于显式专库装配；材料包没有数据库连接或自动安装。S2 Runner 通过固定三根调用数据库，S3 两个显式构造器保留原业务校验与DTO；普通 New/main/provision 不选择候选。[只读 Observe](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/observe.go)已实现，opaque handle 和观察结果不授予派发或经营许可；实际范围分别见[事务验收](../verification/procurement-execution-runner.md)与[观察验收](../verification/procurement-execution-observer.md)。按[MVP 架构决策](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/docs/decisions/ADR-005-pre-mvp-single-path.md)，尚未完成的历史核验专项不再阻塞业务能力开发，也不因此标为完成。

## A0 的实际规则边界

[新材料包](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptrules/materials.go)只提供固定 SQL 字节、版本和 SHA-256；[规则正文](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptrules/materials/attempt-rules-v1.sql)包含以下五个函数，全部 SECURITY INVOKER，撤销 PUBLIC EXECUTE，不授予角色或 DML。

| 函数 | 实际责任 |
| --- | --- |
| `pp_at_uuid_parse_v1` | 保留原 `google/uuid.Parse` 接受集，包括 38 字节任意 ASCII 包裹；不把原文字身份归一化 |
| `pp_at_route_json_v1` | 五字段路由、1000 项、完整 int64 / uint64、20 reason 与原错误分支；输出与 Go JSON 逐字节一致 |
| `pp_at_expected_shape_v1` | 检查 expected BYTEA 的存在性联合；保留空、NUL、非法 UTF8、负或 NULL rate |
| `pp_at_quote_equal_v1` | 消费时比较原字节与 nullable rate，沿真实 `CostQuote.Equal`；不代替 Known 或政策检查 |
| `pp_at_current_quote_v1` | 单条 SQL 用一个真实 DB 时钟稳定选价；无报价仍返回一行采时及 NULL 成本维度 |

前四个函数 IMMUTABLE / PARALLEL SAFE；只读选价函数 VOLATILE / PARALLEL UNSAFE，不自行取渠道锁。完整根仍需在真实锁等待后以新语句重读资格，保留原错误顺序与 5 秒 statement 界。

[独立差分](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/billing/procurement_attempt_rules_postgres_test.go)直接调用原私有 `validID`、`validatedRouteDecisions`、`currentAttemptCostSQL` 和公开 `CostQuote.Equal` 作 oracle。它在随机 schema 中安装原 001–022、原 identity 和新材料，再由实际受限 APP LOGIN 执行。报价同生效时刻的旧数据在真实 012→013 迁移边界前准备，不禁用原 013 的新发布约束。CI 的 billing 分区显式开启专库变量；本地未设置变量时明确 SKIP。

## A1 的独立候选与既有证据

[A1 合同](../../specs/023-periodic-products/b-procurement-request-birth-writer-contract.md)与[exact-link 集成合同](../../specs/023-periodic-products/b-procurement-birth-exact-link-integration-contract.md)冻结独立四表、request 四列和窄 locator FK，不先安装旧 685 项关系再删除宽 UK。原件与来源的完整 payload 由双端 guard 和最终只读核验逐列比较；单列原 TEXT 身份保留，不用 hash 或新长度上限替代相等。

原 Reserve 保留 APP 的 21 列 INSERT，故同一 actual APP 手写的完全等价 INSERT 也会自动出生。该来源只认证真实初态与冻结事实，不能证明完整 Reserve 已经受控执行；客户资金来源、零售选价时刻的完整资格、后续 request decision 和 attempt 根仍有各自责任。原 018/020 触发器、资金硬预占与最终 COMMIT 保持真实运行。

[独立 DDL](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementbirthschema/materials.go)与[request writer](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/materials.go)均已实现；四表 71 列、5 键、8 CHECK、10 条 native deferred FK 配套七函数、16 trigger、五个 deferred trigger。W 为无登录角色，仅 capture 为 definer；APP 无来源写权或私有 EXECUTE，W 对 origin/head/step 三项行锁列的实际 UPDATE 由 guard 拒绝。原候选 SQL/摘要保持；在原预算/钱包/raw/授权四份专项之上，再增加父锁、PB等待、提交回执和catalog四份先行合同/独立测试。最终整包 **32 顶层 / 528 子项 race PASS，0 SKIP/FAIL，62.292s**，含五个静态或纯wire顶层，其余27个为真实PG；总数已含上轮23/423及初片，详见[真实 PG 记录](../verification/procurement-request-birth.md)。

| 新增验收面 | 当前证明与保留边界 |
| --- | --- |
| [预算与资金](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_budget_postgres_test.go) | tenant/Key九种配置、零价/input-only/分组价、pending/Release/recovery及三处故障；fresh enabled只证明配置与追踪，active cap和正向settled另验 |
| [真实钱包等待](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_wait_postgres_test.go) | 真实锁证据下保留较早零售价、过期回滚、55P03与精确57014；不代替PB锁等待或COMMIT未知 |
| [raw与误授](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_raw_postgres_test.go) | 等价raw/同xid双请求、原020缺reservation、写隔离、冻结逐槽、真实guard与capture内错边；request允许同值no-op，来源表任意UPDATE拒绝 |
| [有效授权](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_grant_fault_postgres_test.go) | 291必要失权、全行与canonical ACL恢复；原PUBLIC重叠单独控制。W两allocation SELECT因原020身份不变的AND短路当前不使用，另以有效撤权成功验证，不能称所有现有grant均必需 |
| [父行与提前约束](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_parent_wait_postgres_test.go) | 八项真实等待后的资格变更及26表解锁前baseline；ALL IMMEDIATE先由原020报23514，单提前origin_complete由A1报PP902，回滚/恢复正控完整 |
| [PB控制行](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_pb_wait_postgres_test.go) | 精确原LockCustomerTx和blocking PID，tenant/Key两种控制行跨价保留120与四种期限回滚；不证明active cap或窗口跨期 |
| [提交回执丢失](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_commit_unknown_postgres_test.go) | 实际APP socket的真实C/COMMIT帧零泄漏与独立已提交可见性；原Store仍传输失败，三种原幂等观察无重复资金/出生。纯wire六控制另列，不泛化所有未知窗口 |
| [catalog/全部grantee](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementrequestbirth/request_birth_catalog_postgres_test.go) | 独立固定DDL参考与正文pins，五关系104列/38约束/8索引、七函数、20trigger、角色/OID/普通和系统ACL；78项同事务漂移准确拒绝，回滚复核。仅测试显式调用，未自动发行profile/Qualified |

先行合同分别为[预算](../../specs/023-periodic-products/b-procurement-request-birth-budget-contract.md)、[钱包等待](../../specs/023-periodic-products/b-procurement-request-birth-wait-contract.md)、[raw](../../specs/023-periodic-products/b-procurement-request-birth-raw-contract.md)、[授权](../../specs/023-periodic-products/b-procurement-request-birth-grant-fault-contract.md)、[父行](../../specs/023-periodic-products/b-procurement-request-birth-parent-wait-contract.md)、[PB等待](../../specs/023-periodic-products/b-procurement-request-birth-pb-wait-contract.md)、[回执](../../specs/023-periodic-products/b-procurement-request-birth-commit-unknown-contract.md)和[catalog](../../specs/023-periodic-products/b-procurement-request-birth-catalog-contract.md)。仍需active预算争用、真实UTC窗口跨期、全体旧经营父锁授权撤还及其余未实测攻击，完整A1尚未关闭。fresh控制必须遵守原020下一周期生效，不能改时钟或手改control冒充active。原SQL/权限未变，验证修正不靠人为增加读取。

## A2 的独立装配与源码

按[装配合同](../../specs/023-periodic-products/b-procurement-attempt-installation-contract.md)新增 [procurementattemptbirth](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials.go)，候选为 `birth-exact-link-a2-v1`。它在原 001–022＋B-P1 干净前驱与独立 identity/A0 之上一次装配完整 command＋request＋managed/unmanaged attempt。不能混装旧 account v1 mutation/validator/trigger 或 A1 封闭 writer/validator/trigger，也不提供已有业务 A1 schema 的升级转换。

包内 **13 SQL＋2 JSON** 由 [material pins](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/material_pins.go)固定未渲染原件 SHA-256。renderer 先核完整材料清单及每项字节，再对 schema/APP/W 标识符一次 quoting、绑定预期 OID并避开 dollar-quote 冲突。`SQL` 与 `Permissions` 分离，须由受审安装者在同一事务依序安装；两个 descriptor 只返回静态期望，没有公共 Check、Qualified 或运行授权构造器。

| 材料 / 源码入口 | 当前实际责任 |
| --- | --- |
| [preflight](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/preflight-v1.sql)、[tables](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/a2-tables-v1.sql)、[扩列](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/a2-original-columns-v1.sql)、[constraints](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/a2-constraints-v1.sql) | 拒旧候选混装；12 表 262 列、七原表 38 nullable 扩列、137 约束；无 backfill，不改原 001–022 |
| [pure](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/account-pure-v1.sql)、[authority](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/authority-v1.sql) | 同源五账户纯函数、两固定 session/current/OID/事务配置核验；不复用旧 mutation 或其权限 |
| [validators](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/validators-v1.sql)、[guards](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/guards-v1.sql) | 四只读 leaf＋五固定只读接口、无递归 writer 边；完整原件/typed 输出双向核对，真实暂态按固定来源和阶段封闭 |
| [account writer](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/account-writer-v1.sql)、[attempt writer](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/attempt-writer-v1.sql)、[request capture](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/request-capture-v1.sql) | 两账户公开根、一完整 attempt 公开根；原 APP Reserve 的真实 request 自动出生；managed reserved 效果及私有最后 seal |
| [triggers](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/triggers-v1.sql)、[permissions](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/permissions-v1.sql) | 68 个真实 hooks；38 函数 ownership 与精确列/普通函数 ACL，不授宽表 DML |
| [relation descriptor](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/relation-descriptor-v1.json)、[catalog descriptor](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/materials/catalog-v1.json) | 精确物理关系、逐边 NULL 激活 registry、函数正文及 hooks 的静态期望；不能代替实际 catalog 认证 |

38 函数中仅三公开业务根与真实 request capture 为 W-owned SECURITY DEFINER，其余为 INVOKER。五纯函数与 identity/A0 前置的责任分开；不能把同名函数、渲染成功或静态计数当成真实 APP 执行成功。

## managed attempt 的真实执行顺序

以下为实现的 managed 初次出生顺序；每个箭头表示当前源码调用或真实 DML，不表示完整故障矩阵已验。`p` 为采购 reservation、`PE` 为采购事件、`A` 为采购账户，`U` 为冻结输入/输出上界与本次成本价计算出的硬预占。

```mermaid
sequenceDiagram
    participant APP as actual APP LOGIN
    participant Root as pp_record_attempt
    participant Close as private closure
    participant DB as 原件及来源表
    participant Hook as p末序BEFORE hook
    participant Effect as pp_account_effect
    participant PB as 原020与B-P1
    participant Read as 只读validator
    APP->>Root: 完整输入，RC / lock3s / statement5s
    Root->>DB: 原检查及父锁，等待后新statement重读
    Root->>DB: A0首次选价Q1，真实attempt INSERT
    Root->>Close: tenant / request / actual attempt
    Close->>DB: 重读真实binding，判定managed
    Close->>DB: account N → namespace同步 → control N → head U
    Close->>Read: 验证尚无本次p的完整账户前缀
    Close->>DB: 锁后重新选价并核gate与request期限
    Close->>DB: INSERT p，尚无本次origin/transition
    DB->>PB: pb_procurement_stamp，采真实admitted_at
    PB-->>DB: NEW.pb字段
    Note over DB,Hook: 原identity后执行zz_pp_attempt_birth_p
    DB->>Hook: 完整NEW与真实admitted_at
    Hook->>DB: 一次INSERT origin / head0 / reserved transition
    Hook-->>DB: 派生NEW xid与origin/last journal pointer
    DB-->>Close: p RETURNING
    Close->>DB: managed PB UUID、actual p与同xid核验
    Close->>PB: 按actual admitted_at执行pb_gate
    Close->>DB: 重核Key、两期限、admission时报价与route限价
    Close->>Effect: root / attempt / attempt_birth / attempt
    Effect->>DB: 固定source推导PE，A.held += U
    Effect->>PB: 新allocation与同PE event，推进原PB桶
    Effect->>DB: reserve journal → account head
    Effect-->>Close: 唯一PE / journal ID
    Close->>DB: step1 birth / step2 transition / node1 / attempt head1
    Close->>DB: 唯一最后INSERT root seal
    Close->>Read: 只读验证完整root
    Close-->>Root: 固定typed结果
    Root-->>APP: applied与原五事实字段
    APP->>DB: COMMIT
    DB->>Read: 原014/020与新deferred反向完整核验
    Read-->>DB: 全部约束成功
    DB-->>APP: COMMIT成功
```

原 upstream attempt INSERT 先于来源，只允许受控新根的初态与冻结 quote pointers；不能提前伪造 source。p BEFORE 的真实顺序为原 `pb_procurement_stamp`→原 `procurement_reservation_identity`→新 `zz_pp_attempt_birth_p`。末序 hook 使用原采样 `NEW.pb_admitted_at` 一次生完整 origin/transition，随后派生 p pointer；没有 pending source、origin UPDATE 或 caller phase。p/PE/A/PB/journal/head 暂不齐全只允许留在当前事务，不能成为可提交状态；root 的唯一 seal 归 private closure。

`pp_account_effect(root_id,attempt_id,source_kind,source_id)` 为固定四参 ABI，本片精确调用 `pp_account_effect(root,attempt,'attempt_birth',attempt)`，不接外部金额、before、ordinal 或账户目标。只消费同 root 的真实来源；未来合法 evidence_choice/approval_consumed/recovery discriminator 返回 PP906，陌生或损坏 discriminator 返回 PP902，NULL 协议错误 PP903。managed PB 在 p RETURNING 后补核原 `pb_uuid` 接受集；unmanaged 原 TEXT 身份不统一收紧。

unmanaged 不进入账户/PB效果：冻结首次 Q1，仅 origin/head0、step1 和最后 root，无 p/PE/transition/journal；closure 不跨 schedule 重选。已存在序号的 replay 仍先执行原 checks，再只核四身份，返回旧五事实字段，root/source SQL NULL；不调用 closure、不补来源、不重做采购。RecordAttempt 不发送模型请求；派发许可与未知消费恢复仍有独立责任。

## 账户账本前缀与关系边

账户按 N→head U 串行锁，锁后新 statement 认证 command＋reserve 完整前缀，允许 create→reserve→configure→reserve。head 配置、桶与实际 A 逐值一致；账户 journal 的 ordinal 不等于配置 revision，reservation 的自身 last journal 也不等于账户全局前驱。

| 新步骤 | 账户 / attempt 的准确结果 |
| --- | --- |
| create | account/head 从零桶出生，journal ordinal1、previous NULL；command source、原command/audit、step与最后root闭合 |
| configure / noop / revision_conflict | 对存在账户追加唯一 command journal并推进ordinal；只有实际配置变化增加configuration revision，noop/冲突不变；保留H/S。not_found有原command/audit/source/root但无account journal |
| managed reserve | A 与head的H增加U，S/配置revision不变；journal前驱为该账户旧tail，p before五项NULL、after为rev1/prepared/H=U/S0；原PE、transition、p pointer及journal逐值闭合 |
| attempt链 | birth为step1无node；reserved transition为step2及唯一node1/previous NULL，head由0推到1、member_count=0/member_tail=NULL |
| supplier PB | 未配control仍做namespace同步并要求无allocation/event；已配control使用真实admitted_at的唯一`origin=new` allocation及同PE事件。后配Commander导入是另一条原控制配置路径，不能当新出生helper的legacy兜底 |

关系候选总 **137＝22 PK/UK＋46 CHECK＋69 FK**，原 001–022/B-P1 约束另行保留。A1 的10条不变；A2的59条准确分类为 **12条保留native＋1条复用既有双列UK的NULL激活保持替换＋46条locator**。第13条是 `pp_ad_birth_p`：`pp_attempt_origins(attempt_id,account_id)`→原014既有 `procurement_reservations(attempt_id,account_id)` UK，MATCH SIMPLE、DEFERRABLE INITIALLY DEFERRED。managed两列非NULL才激活；unmanaged account_id=NULL时关闭，不强迫不存在的p出生。它不是旧六列native原样保留，也不是单列attempt locator；其余binding/xid/journal/admitted_at的完整旧tuple由exact guard/validator闭合。

其余 locator 按真正对应子槽引用自然单列PK或固定双列step，不以宽TEXT/payload UK替代精确关系，也不因同表有id就选错槽。descriptor对全部59边保留旧/新激活列与合法分支的NULL review；当旧tuple关闭而新locator激活时，必须确认合法分支本已要求该父存在。来源/step/root/journal/transition/node 不可UPDATE/DELETE/TRUNCATE；head仅在固定状态机中推进。

## 权限、限定验证与后续责任

业务根核actual APP session、固定APP/W OID与RC/3s/5s；W是NOLOGIN/NOINHERIT，非表/schema owner。APP不获private helper EXECUTE，原attempt直接INSERT撤回，原Reserve的request INSERT仍由真实capture出生；APP原管理/客户资金及PB Commander能力保留。原Key/reservation行锁只授created_at单列UPDATE，七父guard拒W真实写；不授未使用credential/root锁权。W仅四原表xmin，APP原sidecar单独保留；普通列SELECT与系统列不混为表级扩权。

九只读入口均INVOKER，不加锁/DML，不进入writer或形成递归叶子图；actual session为APP，current仅合法APP/W，不要求写根的RC/timeout，允许RR/read-only。deferred在actual APP顶层COMMIT执行，APP必须具有准确SELECT/EXECUTE传递闭包。静态ACL/描述符已实现不等于全部grantee、继承、误授和逐项有效撤权均完成实测。

[A2业务PG测试](../verification/procurement-attempt-birth.md)覆盖基础命令/request/managed/unmanaged/replay、supplier PB新配/后配导入、15 DML故障边界/**34表全快照**、raw/private拒绝、账户硬预算争用和锁后重价。最终新增包 **12顶层 / 25子项 race全部PASS，0 SKIP/FAIL，18.045s**：四顶层为静态检查（3 material＋1 catalog inventory），八顶层为真实PG（七组合业务＋一catalog）。专库随机 `ab_*` schema/roles 最终 **0/0**；精确命令、原件字节/SHA与失败历史由[验证记录](../verification/procurement-attempt-birth.md)保存。该结果没有使用真实模型或支付供应商。

[test-only catalog inspector](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/catalog_postgres_test.go)在每个fixture安装事务COMMIT前执行，独立顶层另于提交后重复核验。期望从认证冻结材料在可回滚子事务中独立重建，不抄actual定义；结构检查已由原19张扩至权限材料涉及的50张关系，另核38候选函数的renderer原文、固定依赖函数的正文/签名/安全属性/固定owner、68 hooks及完整触发器顺序、混装inventory、APP/W身份与membership、有效普通/系统列ACL及全部grantee原始ACL、schema与O/W默认ACL。W覆盖全部固定历史关系，APP覆盖50张明确变更关系；范围仍是测试显式调用，不发行runtime profile或Qualified。

本轮扩展[规则](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/attempt_rules_postgres_test.go)、[请求兼容](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/request_compat_postgres_test.go)、[有效授权](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/attempt_grant_postgres_test.go)与[漂移反例](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/catalog_drift_postgres_test.go)。1339项固定授权区分1334项必要拒权预期与5项effective loss后managed COMMIT成功正控制，不删保守授权、不增加人为读取；21项W与1项APP锁用原值UPDATE继续拒绝。110项漂移分四顶层/15个独立fixture，逐项同事务语义拒绝、回滚后完整接受并执行真实APP组末正控。全部结果及首次失败的实际原因由[扩展验收记录](../verification/procurement-attempt-birth.md#扩展规则请求兼容授权与-catalog-反例)单列，不将首轮12/25计数当成新增矩阵结果。

最终当前包47顶层/1648子项race全部PASS、0 FAIL/SKIP，535.086秒，含41顶层真实PG与6静态；临时`ab_*` schema/role均为0。[机器记录](../verification/procurement-attempt-birth-hardening.json)绑定本轮测试源与原件摘要，不与首轮或单项重跑累加。

这些测试的安装会暂时改变同一创建者的global default FUNCTION ACL，随机schema不足以隔离另一个包的安装。Make和CI使用`-p 1`串行同库包；A2与billing/server分别发现完整顶层名单并轮转四份，当前共14组独立runner/数据库。fixture原180秒、业务RC/3s/5s、CI进程10分钟及包内真实并发保持。上一轮CI的42501与修订合同见[隔离记录](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/docs/verification/ci-package-isolation.md)；这不是产品权限、网关并发或性能变化。

首次unmanaged可空FK激活错误已按上一节修复。首次完整七业务PG顶层中，account-wait用例自身在持account后发布成本价，反转原channel→account锁序而死锁；现先按原channel顺序真实发布1500ms后生效报价，再持account等待跨生效，保持原3s/5s且不改生产锁序。修订后包含在上述整包通过中；不把失败删成未发生，也不将等待用例扩大成全部时钟/父锁验收。

剩余矩阵继续按[安装合同](../../specs/023-periodic-products/b-procurement-attempt-installation-contract.md)逐项收口，不能笼统抹去已完成的原规则/路由字节/quote/Reserve兼容、逐grant及漂移攻击。本轮新增绑定/PB双向等待、双租户及累计期限的准确范围另见下节；同request同序号并发、排队降限、supplier disabled、unmanaged跨新报价不重价、更多来源/seal攻击、具名A1差分及未知COMMIT仍开放。当前1339项授权限于managed first-window，不泛化其它路径；active cap/真实跨UTC周期及24小时财务cut仍未验。未实现dispatch/delivery、finalization/incoming、cost/member/correction、proposal/approval、case/recovery/finish/outbox；保留列或generated discriminator不表示启用这些域。没有正式迁移、线上安装/profile、默认provision或失败回退。

实际测试、失败修正和当前保留边界分别见[A0原规则](../verification/procurement-attempt-rules.md)、[A1真实父请求](../verification/procurement-request-birth.md)与[A2出生/效果](../verification/procurement-attempt-birth.md)。来源纯核仍 `Complete=false`、Qualified为空、无公共Check；D1/I1、B-P3历史命题、全域profile、R2、生产支付、真实供应商、目标容器/1Panel、HA与最终性能阶段没有因局部通过而关闭。

## A4 同步/期限与 A5-S1 协议

新增[同步测试](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/attempt_sync_postgres_test.go)使用原BindCredential/ConfigureProcurement和实际APP独立backend。准确阻塞PID与namespace模式核绑定/首配的两种先后：只让新请求应用新绑定，后配预算只导入真实旧hold，不回填出生时的control/admission。两租户共享300采购预算时仅一个240hold成功；paused等待用完整34表扣除已独立核准的合法configure增量，账户/head其余字段逐值同旧。

[期限测试](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/attempt_deadline_postgres_test.go)核真实55P03/定向57014、Key/request跨cut与同根两次等待累计5秒；故障后旧来源/资金前缀保持，独立新request恢复控制另验。保持180秒fixture/RC/3s/5s，不伪造24小时财务期限或active周期。实际执行、测试数据唯一性失败和主机休眠影响均保留于[A4记录](../verification/procurement-attempt-synchronization.md)，最终数字以该记录为准，不与前轮47/1648累加。

| 新模块 / 入口 | 当前责任及尚未开放的边 |
| --- | --- |
| [procurementexecution/query.go](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/query.go) | 三根受信schema限定查询和私有参数快照；quote BYTEA/nullable rate及JSON bytes保持；不是SQL运行器 |
| [receipt.go](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/receipt.go) | 固定列型/恰一行、NULL union、原replay TEXT与NUMERIC100；协议失败零回执，独立晚到执行错误保持cause |
| [errors.go](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/errors.go) | 固定入口域PP分类与原cause；没有业务包/HTTP包装、PB文本推断或自动重试 |
| [A5冻结合同](../../specs/023-periodic-products/b-procurement-prospective-executor-contract.md) | S2事务、Observe与S3显式构造器/API/HTTP已实现并限定验证；完整S4/默认服务装配仍后续，见[事务](../verification/procurement-execution-runner.md)及[观察验收](../verification/procurement-execution-observer.md) |
| [observe.go](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/observe.go)、[固定查询](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/observe_rows.go) | 本Runner过程内handle、新caller预算至多5秒、一次Acquire与RR只读；列名/OID/NULL、排流、准确错误主因，ROLLBACK及独立共享5秒清理后才发布结果 |
| [账户核验](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/observe_account.go)、[attempt核验](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/observe_attempt.go)、[共享关系](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementexecution/observe_shared.go) | 14组固定原件投影、独立Go摘要、原回执/来源/root/steps/journal，managed/unmanaged与必需V1/V2/V3；不查询当前资格代替历史回执，不返回DTO或修改业务表 |
| [实际PG观察专项](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/observer_postgres_test.go)、[wire控制](https://github.com/workhold/moni-aigate/blob/f7fd08586fbceb40026c7d04353656a29eddfa5a/internal/procurementattemptbirth/observer_wire_test.go) | 真实成功COMMIT丢确认正控、发送前断开反控、账户分支和重放、managed/unmanaged/PB、权限恢复与实际APP只读生命周期；完整legacy、坏关系与并发snapshot仍未验 |

S1的[纯协议验证](../verification/procurement-execution-protocol.md)不证明数据库或财务提交。普通billing/procurement.New不探测候选、不失败fallback；正式001–022不变。PB异常没有可信域tag时继续保留原执行错，全等价门不靠开放PG Message/Context猜测关闭。
