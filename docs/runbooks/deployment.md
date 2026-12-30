# Compose 部署与升级（1Panel 等面板可选）

交付的是可运行开发版，Compose 部署必须在目标主机完成构建、启动和重启验收。仓库提供了不依赖浏览器的临时环境验收脚本，脚本会创建独立项目名、随机秘密和 PostgreSQL 卷，并在退出时清理。正式发布前须完成[剩余验收](../verification/acceptance-execution.md)，特别是目标容量与选定真实渠道的usage契约。

当前源码使用 `current_mvp.sql` 加全部 `current_*.sql` 的 current-only 迁移计划，并默认 `PAYMENTS_MODE=off`。001–024 文件只保留给隔离历史 fixture，不能作为当前服务的迁移入口。Compose 配置渲染和本机临时容器启动/重启验收已通过；正式供应商仍按目标环境验收，1Panel 等面板导入同一编排为可选方式，非部署前提。


当前部署使用 `migrations.ApplyCurrent`。首次安装只接受空的当前数据库，后续部署可在已验证的 current baseline 上追加缺失 `current_*.sql`。安装器在业务 DDL 前发现历史/未知 `schema_migrations`、错误 checksum、缺少 current baseline、业务关系或其他用户关系即拒绝，不升级、转换或删除旧金融事实。保留原库和备份，建立独立空数据库后按当前计划与 `provision` 初始化。旧 C0 维护证明是隔离研究，不能替代当前开账命令。

当前基线文件是 `migrations/current_mvp.sql`，追加文件采用 `migrations/current_*.sql` 命名，由当前运行时按 checksum 顺序安装并由 `VerifyCurrent` 校验完整计划。文档下方保留的 001–024 升级叙述属于历史记录，不能作为当前升级路径。

停服空钱包的显式非现金开账与核对（先在私有环境中填入目标tenant、唯一业务号、正微元整数与active管理员ID）：

```sh
MAINTENANCE_MODE=true DATABASE_URL="$MIGRATION_DATABASE_URL" ./bin/moni-aigate open-wallet \
  --tenant "$TENANT_ID" --reference "$OPENING_REFERENCE" \
  --amount "$OPENING_MICRO_CNY" --actor "$ADMIN_USER_ID"
./bin/moni-aigate check-wallet-sources --tenant "$TENANT_ID"
```

开账须真实owner及服务同实例锁，只允许未使用的零余额钱包；初始余额不算现金收款，不赋予原路退款资格。同意图重读原件、异意图冲突；未知提交先只读核查原业务引用，不自动重试。核对只报告差异，不修余额；返回不平衡时CLI非零退出。平台控制台的“资金来源”页提供同租户明细和只读核对。精确设计见[027](../../specs/027-wallet-sources/spec.md)。

022-C0 离线维护实验、历史钱包初始化和采购前缀检查已归档。部署、恢复及开账不得执行归档脚本或 SQL。参见[范围](../../specs/044-adr005-archive/spec.md)。

## 首次安装

使用专用服务器/目录检出完整仓库，安装Docker Compose v2，以下命令均在仓库根目录执行。下方生成配置的 `go run` 需要Go ≥1.26；也可在可信开发机生成私有配置并安全传入部署主机。`migrate`使用 `build: .` 构建本地镜像，`provision`和app复用该镜像，因此需要根 `Dockerfile`、Go/Web源码及 `deploy/init-roles.sh`，仅保存Compose文件和脚本不足以首次构建；当前流程不假定存在已发布的预构建镜像。生成环境后配置HTTPS域名，文件权限保持0600；运行密钥与日常数据库访问权限分开保管。备份脚本会生成包含明文keyring的受保护完整包，必须存放于加密介质，详见恢复手册。

在仓库外准备权限0600的初始管理员密码文件，内容为12–72字节的一行密码，将下面私有路径替换为实际路径。已有 `.env` 时跳过生成步骤；`init-env`不覆盖已有文件。

```sh
go run ./cmd/moni-aigate init-env --out .env
# 编辑PUBLIC_ORIGIN=https://your-domain，COOKIE_SECURE=true，PORT=8080
# MFA默认可选；若要求平台/财务账号先绑定，添加MFA_ENFORCE_PLATFORM=true
# .env由Compose读取，不要提交到Git。
docker compose config --quiet
docker compose build
# bootstrap 会等待迁移与受限角色授权依赖完成；此时尚未启动对外app。
docker compose run --rm -T app bootstrap --email admin@example.com --password-stdin < /absolute/private/admin-password
# 首个管理员创建成功后，再启动单活动 app 和异步 worker。
docker compose up -d app worker
```

如果主机只提供独立的 `docker-compose` 命令，将上面命令中的 `docker compose` 替换为 `docker-compose`。运行前必须确认命令连接的是目标 Docker daemon，不能把临时验收项目接到生产项目名或生产数据卷。

`MFA_ENFORCE_PLATFORM=false`（未设置也为false）允许未绑定账号密码登录；`compose.yaml`将该变量传给app。设为true并重建app容器后，未绑定的平台管理员/财务账号必须先设置验证器；已经启用MFA的账号始终须第二因子，关闭强制策略不会取消个人绑定。敏感操作近期密码验证、权限、双人审批仍生效；本地二维码和手动绑定入口均保留。

平台管理员可在「上游渠道 → 接入上游网关」登记已部署的 New API 或通用 OpenAI 兼容网关。模型目录读取使用渠道服务 Key 和既有出站策略。Chat 流式试调由服务端 `GATEWAY_ONBOARDING_PROBE_ENABLED` 控制，默认关闭；仅在隔离验收环境显式设为 `true` 并重新启动 app。试调可能产生上游用量，结果只用于接入检查；外部渠道商业发布须经过独立资格门禁。

不带数据库URL的Compose配置会在容器内部建立owner/app/projection连接。`deploy/init-roles.sh`仅在全新PG卷初始化运行，并先将`public` schema owner设为`moni_owner`，满足当前024/current MVP的迁移身份门禁；已有卷改密码须通过数据库角色维护同步，不能只改.env。数据库不映射公网端口，app仅映射宿主机127.0.0.1。若机器不安装Go，可在有Go的开发机构建/生成私有env后安全传入；本项目不把示例MASTER_KEY当作可用秘密。

## 可选网关

根 [compose.yaml](../../compose.yaml) 的两个 [Compose profile](https://docs.docker.com/compose/how-tos/profiles/) 可以单独使用，也可以同时使用。默认不启用。完成上面的主站初始化后，在原项目目录执行。已有实例请沿用同一 Docker context、Compose 项目名与私有 `.env`。

| Profile | 默认镜像 | 仅宿主机访问 | 项目网络内的服务地址 |
| --- | --- | --- | --- |
| `new-api` | `calciumion/new-api:v1.0.0-rc.53` | `http://127.0.0.1:3000` | `http://gateway-new-api:3000` |
| `sub2api` | `weishaw/sub2api:0.2.33` | `http://127.0.0.1:8081` | `http://gateway-sub2api:8080` |

### 启动与初始化

三种启动方式任选其一。指定服务名可只启动所选网关及其依赖，避免重跑主站的迁移和授权。若需与主站一起启动，执行 `docker compose --profile new-api up -d` 或 `docker compose --profile sub2api up -d`。

```sh
docker compose --profile new-api up -d --wait gateway-new-api
docker compose --profile sub2api up -d --wait gateway-sub2api
docker compose --profile new-api --profile sub2api up -d --wait gateway-new-api gateway-sub2api
```

用 `docker compose --profile new-api --profile sub2api ps -a` 查看状态。端口冲突时只需修改 `.env` 中的 `NEW_API_PORT` 或 `SUB2API_PORT` 并重跑对应启动命令，内部地址不变。远程主机通过 SSH 本地转发访问管理端口。不要把下游管理页反代到公网。

推荐使用 Docker Engine 28.0.0 或更新版。[Docker 端口发布说明](https://docs.docker.com/engine/network/port-publishing/)指出，较早版本可能允许同一二层网络的其他主机访问回环映射。项目网络内的其他容器也能访问网关，请只接入受信任的服务。

- **New API** 使用独立 SQLite 卷。首次启动后立即从受信任的本机浏览器打开管理地址并完成管理员设置。健康检查通过时仍可能尚未设置管理员。
- **Sub2API** 额外启动独立 PostgreSQL 18 和 Redis 8，二者只加入 `sub-backend` 内部网络，不发布端口。首次空卷安装的管理员邮箱为 `admin@sub2api.local`，可在首次启动前用 `SUB2API_ADMIN_EMAIL` 指定。安装后修改环境变量不会重置账号。

在受信任的**本机终端**将 Sub2API 随机初始密码保存到私有文件。若主机由多人管理，避开会记录终端输出的面板，妥善保管文件。登录改密并确认新密码可用后删除临时文件和卷中的初始密码副本。

```sh
umask 077
admin_file=$(mktemp)
docker compose --profile sub2api exec -T gateway-sub2api cat /app/data/.initial-admin > "$admin_file"
printf '初始密码文件 %s\n' "$admin_file"
# 完成改密并验证后再执行以下两行
# rm "$admin_file"
# docker compose --profile sub2api exec -T gateway-sub2api rm /app/data/.initial-admin
```

**部署和渠道登记分开进行。** 不预置真实供应商凭据、OAuth/session，不自动写入路由或授予外部商业资格。仅在账号授权和供应商条款允许时接入。无需挂载 Docker socket，app 和 worker 不管理容器。

登记渠道时使用服务地址及该网关对应的 API 路径，例如 New API 的 `http://gateway-new-api:3000/v1`。容器内的 `127.0.0.1` 指向容器自身。私网 HTTP 及自定义端口须按渠道显式配置 `allowed_cidrs`。用下列命令核实目标在项目默认网络的地址，仅放行所需 IP（IPv4 用 `/32`），重建后重新核实。推理 Key 与[只读管理凭据](../README.md#外部网关)须分别配置。

```sh
docker compose exec -T app getent hosts gateway-new-api
docker compose exec -T app getent hosts gateway-sub2api
```

### 停用、升级与回滚

先停用相关路由并排空在途请求。仅停止选定服务，保留数据。省略 profile 不会停止已运行的网关。若曾持久设置 `COMPOSE_PROFILES`，还需移除对应项，以免下次启动时重新拉起。`down` 会影响主站，`down -v` 还会删除卷。

```sh
docker compose --profile new-api stop gateway-new-api
docker compose --profile sub2api stop gateway-sub2api gateway-sub-db gateway-sub-redis
```

升级前记录原镜像引用和摘要，停止相关组件后将下列卷连同对应版本的编排、[启动脚本](../../deploy/gateway-start.sh)及私有配置一起加密备份。主站的备份脚本不覆盖下游。卷名通常带 Compose 项目前缀。

- New API 备份 `gateway-new-data`，内含 SQLite、会话及加密密钥。
- Sub2API 同时备份 `gateway-sub-data`、`gateway-sub-db-data`、`gateway-sub-redis-data`、`gateway-sub-db-auth`、`gateway-sub-redis-auth`。独立服务首次安装生成随机口令。启动脚本会检查 Sub2API 应用卷和数据库是否同时已初始化，无法识别所有混用备份的情况。勿单独替换某个卷，发现密钥缺失时先恢复匹配的备份。

在 `.env` 中把 `NEW_API_IMAGE` 或 `SUB2API_IMAGE` 改为已核对的完整版本引用或摘要。参考 [New API 发布记录](https://github.com/QuantumNous/new-api/releases)和 [Sub2API 发布记录](https://github.com/Wei-Shaw/sub2api/releases)，确认启动命令、用户权限、迁移及挂载兼容。按需选择一组，未修改版本时只会重新拉取原引用。

```sh
docker compose --profile new-api pull gateway-new-api &&
  docker compose --profile new-api up -d --wait gateway-new-api
docker compose --profile sub2api pull gateway-sub2api &&
  docker compose --profile sub2api up -d --wait gateway-sub2api
```

重查健康状态、管理员登录和渠道地址后再恢复路由。**回滚**时，数据仍兼容才可把 `.env` 改回记录的旧镜像并重复对应的 `pull && up` 命令。若已发生不兼容迁移，停止相关服务，先在隔离项目恢复升级前的成套卷和旧版编排并验证，再切换。独立 PostgreSQL 和 Redis 的跨版本升级须另做数据迁移与恢复演练。

## 在 1Panel 中部署

1. 通过 [1Panel 终端](https://1panel.cn/docs/v2/user_manual/terminal/)连接目标节点，进入完整仓库。用 `docker context show` 和 `docker compose ls` 确认目标与项目名。按[首次安装](#首次安装)准备权限为 `0600` 的 `.env` 并引导管理员，已有实例跳过初始化。
2. 在原目录按需运行上面的 profile 命令。使用[容器 → 编排](https://1panel.cn/docs/v2/user_manual/containers/compose/)核查服务，不要为同一项目再导入一份。若使用面板创建项目，确认项目目录包含完整源码、Dockerfile、`deploy/init-roles.sh`、`deploy/gateway-start.sh` 和私有配置。仅粘贴 YAML 无法完成构建。面板不支持 profile 参数时，回到终端使用同一项目名执行命令。
3. 网站反向代理只指向主站，按下节配置 HTTPS、SSE 和可信代理。面板不需要向应用提供 Docker 控制权。本仓库未提供 1Panel 商店安装包，面板实机仍须在目标环境验收。

## 反向代理与健康检查

在1Panel网站/OpenResty建立HTTPS反向代理，合并[nginx.conf](../../deploy/nginx.conf)。示例上游 `127.0.0.1:8080` 要求代理能够访问宿主机环回；若 OpenResty 使用独立容器网络，该地址指向代理容器自身。须先在目标环境确认代理到应用的可达路径，再配置上游和可信代理 CIDR，保持数据库与应用上游端口不向公网开放。SSE需`proxy_buffering off`，`proxy_next_upstream off`，超时覆盖300s总deadline并留排空余量。其他CDN/负载均衡也应关闭生成POST自动重试，避免网关之外重复生成。安全Cookie和Origin必须与最终访问域名一致。

反代部署还须设置`TRUSTED_PROXY_CIDRS`为应用实际看到的边缘代理源CIDR。默认空表示不信任任何转发头；单机直接反代可显式设`127.0.0.1/32,::1/128`。容器端口转发后源地址可能为bridge/NAT地址，须在目标环境核实并尽可能使用单地址CIDR，不能照抄环回或设全网。该配置只影响客户端身份解析，不授予模型、资金或管理权限；Compose会传给app。

随附nginx示例用`proxy_set_header X-Real-IP $remote_addr`覆盖客户端输入，并清除X-Forwarded-For。应用仅接受受信peer的单一合法X-Real-IP，重复/链/非法头退回peer，忽略XFF。登录限流和015 Key来源白名单共同使用这一来源规则；IPv4-mapped传输地址转普通IPv4，zone/非法地址视为未知，受限Key遇到未知来源拒绝。若边缘前还有CDN，先独立核实CDN来源/真实IP还原配置；不要将未经验证的公网header直接透传为身份。

启用Key来源限制前，核实应用看到的peer、代理覆盖header和目标客户端出口地址；`TRUSTED_PROXY_CIDRS`与客户白名单是两个不同边界，信任某个代理不等于自动允许它后面的所有客户端。客户策略为空表示不限来源，受限策略最多32项IP/CIDR且不接受全网`/0`；配置、GET只读核查和CAS编辑见[开发手册](development.md#客户key来源策略015)。请求在鉴权时固定来源，预占/尝试/派发锁内复查当前策略；`sending`提交后已获发送授权，后续收紧不撤回请求或阻断资金收尾。

`/health/live`只说明进程存活；`/health/ready`检查应用实例守卫和数据库连接，并返回 `recovery_mode`。Compose 的 app healthcheck 使用同一个 readiness 地址，因此容器显示 healthy 代表应用已完成监听前的初始化。`recovery_mode=true`仍可登录只读/核对，但收费关闭。worker 没有 HTTP 端口，验收时要同时检查其容器处于 running；它通过数据库任务租约工作。

## 非浏览器部署验收

在仓库根目录先运行 `scripts/deployment-profiles.test.sh`。该脚本用合成配置校验默认、业务模拟、单网关和双网关的渲染结果，无需启动容器。

在仓库根目录运行一次性验收。脚本会检查 Compose 渲染，构建镜像，启动 PostgreSQL，完成一次 `migrate`，再次运行当前迁移计划并确认其幂等成功，再以 `--no-deps` 重复执行幂等 `provision`，创建首个管理员并确认重复 bootstrap 被拒绝，然后启动 app/worker。它会检查 live/ready、容器状态，重启 app/worker，再重启 PostgreSQL 并等待应用恢复。

```sh
scripts/deployment-qa.sh
```

脚本默认使用宿主机 `127.0.0.1:18080`，可通过 `DEPLOY_QA_PORT=18081` 改变端口。它不使用浏览器、正式 `.env` 或已有 Compose 项目。构建、镜像拉取、PostgreSQL 启动、端口占用或 Compose/daemon 缺失会使验收失败，并保留失败前的服务状态和最近日志供诊断；成功时会清理临时卷。设置 `DEPLOY_QA_BUSINESS=true` 会额外启用 `business-qa` mock provider、HTTP provisioning 和五条业务 smoke，成功后仍会清理整个临时项目。当前脚本实际检查文本、图片、TTS、异步 task 结果下载和 Realtime WebSocket。

对已经完成一次性配置的开发环境，可使用业务 smoke。它只读取现有客户 Key、模型和商业引用，不创建钱包、路由、价格、任务引用或供应商事实。缺少某条能力的输入时返回 `SKIP`，设置 `BUSINESS_QA_FAIL_ON_SKIP=true` 可把它提升为失败；不会把跳过写成通过。

若需要只验证当前 MVP 的 HTTP/WS 等价内测路径，使用 [`scripts/browser-qa/current-mvp-smoke.sh`](../../scripts/browser-qa/current-mvp-smoke.sh)。该 sidecar 只允许 `postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable` 作为 `TEST_DATABASE_URL`，并要求已有 API Key、模型和 Realtime URL；它不执行 provisioning，不接受旧 identity/scalar fixture 输入，也不会使用 5432。文本 HTTP 和 Realtime WebSocket 是必选断言，媒体/task 只有在明确提供当前引用时才启用。

需要一次性建立可丢弃的内测数据时，启用 Compose 的 `business-qa` profile。该 profile 只加入一个显式的 Python mock 上游，不改变默认 Compose 服务或生产运行路径。provision 脚本通过管理 HTTP API 创建模型、渠道、路由、价格、租户、双人充值和客户 Key。

```sh
docker compose --profile business-qa up -d postgres migrate provision app worker qa-provider
BUSINESS_QA_BASE_URL=http://127.0.0.1:18080 \
BUSINESS_QA_ADMIN_PASSWORD='...' \
scripts/deployment-business-provision.sh > /tmp/moni-aigate-business.env
set -a; . /tmp/moni-aigate-business.env; set +a
scripts/deployment-business-qa.sh
```

mock 上游只返回固定文本 usage，不能作为真实供应商或真实成本证据。内置 provisioning 会为临时租户建立任务所需的原 request/reservation/attempt/source 引用；独立运行业务 smoke 时，任务和 Realtime 检查仍要求显式提供这些引用或 WebSocket URL，缺少时会 SKIP。

```sh
scripts/deployment-business-qa.sh --help
bash scripts/deployment-business-qa.test.sh
BUSINESS_QA_BASE_URL=http://127.0.0.1:18080 \
BUSINESS_QA_API_KEY='...' \
BUSINESS_QA_MODEL='...' \
scripts/deployment-business-qa.sh
```

图片/TTS、异步任务和 Realtime 只有在分别提供当前完整请求体、原 request/reservation/attempt/source/profile/schema 引用或 WebSocket URL 时才会执行。该脚本仍属于开发环境 smoke，不替代真实供应商、浏览器、1Panel 或生产部署验收。

## 升级与回滚

1. 先确认上一版没有需要保留的未推送代码，备份数据库及对应keyring/AUTH_SECRET；记录镜像摘要与迁移checksum。
2. `docker compose stop app worker`，等待 app 最长320s排空；不同时启动新旧 app。若进程强杀/失锁，新版启动先等待旧请求持久执行窗口结束，再接新请求，旧请求由恢复 worker 裁决，不能重放生成。
3. 构建新镜像；`docker compose run --rm migrate`、`docker compose run --rm provision`，完成后启动app。迁移以owner运行，serve只读校验checksum且不自动改表。
4. 检查ready、账本平衡、只读目录与控制台、一个预算内的受控真实渠道样例，监控未知usage/冻结/成本待核对。真实样例预算由经营者自己确定，本次未发生。
5. 只在数据库schema仍兼容时回退旧镜像。涉及不兼容数据恢复时走[恢复手册](backup-restore.md)，不能覆盖数据库后立刻开放充值/收费。

本版没有自动down migration。当前完整schema为001–024，后续升级只能追加新迁移，不编辑已应用文件。以下010–013为对应阶段的历史变更说明。010为Key新增规范来源列表和独立`access_policy_revision`，并为请求新增不可更新的`client_ip INET`；旧Key来源默认不限、旧请求来源为NULL，不伪造历史来源。011为Key增加默认60RPM/burst20/并发16的三元组及独立`limit_revision`，数据库限制范围并防止直接指定版本绕过。012追加独立`configuration_revision`，只随名称/模型/地域/累计额度/期限实际变化递增，不改写历史字段，也不为旧字段增加会阻断资金更新的严格CHECK。013增加不可变路由成本策略、binding两维采购单价上限及成本INSERT的渠道同步触发器；旧路由manual/allow，历史同刻报价保留并确定性选择，新同刻报价拒绝。成本发布与已有渠道management_revision/CAS共同生效，调价不追溯改变sending后的采购快照。三版本及spent/held互不干扰，app/projector不因此扩大权限。先排空旧实例，再以owner完成迁移及provision，受限serve只读Verify。财务历史不会因应用回滚删除；015及016最终执行状态分别见[来源报告](../verification/key-access-policy.md)与[运行限额报告](../verification/key-runtime-limits.md)，017专项/全量及隔离浏览器、58123迁移/角色/资源核对已通过限定本地验收，见[基本配置记录](../verification/key-configuration.md)。018实现、013迁移后的受限预览/29项静态资源与权限核对见[成本路由记录](../verification/cost-aware-routing.md)；本地通过不等同目标容器/1Panel验收。

## Key运行限额与进程生命周期（016）

Key可配置RPM 1..6000、burst 1..200、并发1..16，平台固定6000RPM/burst200、租户300RPM/burst40及全局100/租户32并发继续生效。运行限额API/控制台使用独立CAS，配置下次被新调用准入观察到时才切换，修改不会重新补满旧桶；已获运行许可的排队及在途请求继续，来源与`sending`发送授权边界保持独立。用法见[开发手册](development.md#客户key动态运行限额016)。

运行态仅在单活动进程内，最多4096份Key桶，进程运行期间无TTL驱逐。满时新Key返回503 `limiter_unavailable`，已有Key继续；不实现分布式计数或持久速率历史。重启会清空内存计数并使桶重新满，数据库配置仍保留。升级/故障重启须遵守前面的单实例排空、持久执行窗口与恢复流程，不能通过并行启动实例扩大限额。限流不是资金预算，原硬预占、未知消费不重放、结算/释放/退款与恢复仍必须完成；016浏览器和预览最终验收状态只以[独立记录](../verification/key-runtime-limits.md)为准。

## Key基本配置与生效边界（017）

基本配置使用第三个独立CAS版本，编辑不会换发秘密、清运行桶或重置消费。模型/地域/期限在预占、attempt、派发前按当前配置复查，`sending`后不撤回已获发送授权的调用；结算、释放、退款和恢复继续。下调累计额度须覆盖锁内最新spent+held，0是零预算、null是无累计上限；期限null会移除期限，已过期Key可因此明确重新启用，撤销Key不能恢复。操作、历史字段兼容及未知结果核查见[开发手册](development.md#客户key基本配置017)。周期预算、分组商品、自助商业、正式供应商、容器/灾备、许可与性能门禁仍分别待验。

2026-10-31本机58123已完成012迁移和owner provision后以受限serve启动，ready且非恢复模式；首页及28项assets与最终dist逐字节一致，实际app不是owner/superuser，projector不能读取Key新增字段。这是本地升级核对，不代表容器/1Panel目标环境或生产部署已认证，证据见[017记录](../verification/key-configuration.md)。

## 密钥轮换与故障

022-A兑换券默认关闭：`VOUCHERS_ENABLED=false`与数据库voucher policy共同控制新发行/兑换。启用前配置独立`VOUCHER_HMAC_KEYS`（JSON版本→规范raw-base64url的32随机字节）和`VOUCHER_HMAC_ACTIVE_KEY`，通过私密部署配置注入；不复用MASTER_KEY/AUTH_SECRET，不把真实值放进命令输出或仓库。Compose已透传三项。开启硬上限时启动会检查全部历史券摘要和命令指纹引用的版本，缺任一版本直接拒绝监听，即使DB policy仍off。

轮换采用排空重启并保留全部被引用的旧版本，不能仅切active后删除旧key。关闭硬上限不要求配置HMAC，可GET旧回执并继续已有审批/作废/撤销；所有create/redeem POST（含旧operation重放）409，使用原operation GET核查。Recovery仍拒全部写。券码只有首次确认COMMIT的201显示一次，丢失不能从DB恢复；作废/双审撤销后才明确新建。017本地预览升级与限定验收见[记录](../verification/funding-vouchers.md)，不代表容器或正式支付验收。

- 上游秘密变更：渠道更新创建新credential/channel版本，再发布binding。旧版本在途保留；明确凭据失效会撤销并隔离，不因重启解除；明确model_not_found等机器码仅隔离对应channel_version/upstream_model，新建版本并重新发布才恢复，其他模型不受影响。
- 主密钥变更：保留所有旧key，设置MASTER_KEYS_JSON及新的MASTER_KEY_ID；停app，`MAINTENANCE_MODE=true`以owner执行`rewrap-secrets`，再启动并验证；对应旧备份需要的旧key必须保留。重包保持秘密本身和身份ID不变。
- AUTH_SECRET参与Key/会话/HMAC身份，不能按主密钥重包方式随意更换；丢失将不能验证原Key/幂等摘要，须完整恢复或按专门迁移计划换发。
- DB不可用、专用锁会话失效、权限查询/解密失败均拒绝新派发。HTTP503不证明此前请求未执行，使用request_id核对；不能让客户端循环重发生成。
- 对不明usage只做核对或到期释放，禁止按R/估算量直接扣款。对已结算消费退款走双人订单，不改余额或删分录。

## 024-A经营告警与角色核验

024-A验收版本要求001–019；当前源码已追加至001–024，启动始终校验完整当前迁移，不能用旧版本清单启动新程序。019追加站内告警与两类未决来源部分索引；排空旧实例后，离线owner执行migrate/provision，完成后启动APP及独立PROJECTOR。`OPERATIONS_ALERTS_ENABLED`默认false，Compose已透传；开关只控制评估，恢复模式只读，不开启也须满足新表最小权限。

provision在同一事务配置并核验六表有效权限；serve在worker/HTTP前核验两条真实连接。禁止表/列越权、GRANT OPTION、schemaCREATE、owner、高权属性及SET/ADMIN可提升路径；无害group允许存在。外部group越权由离线运维修正，不自动撤销共享group授权。owner登录后SET ROLE不能视为受限服务连接。失败在监听前终止，不以授予owner绕过。

独立双槽/双连接评估在SIGTERM取消并join后关pool，不占财务恢复或邮件槽。确认、停用和退役不改变来源或资金，不提供外发通知与HA。语义及本地边界见[验证记录](../verification/operations-alerts.md)；正式容器/1Panel和供应商认证仍需目标环境。

## 自助身份配置与支付部署边界

Compose 已透传 `AUTH_REGISTRATION_ENABLED`（默认 false）、`AUTH_PASSWORD_RESET_ENABLED`（默认 true）、`MAIL_TRANSPORT`（默认 disabled），以及 `SMTP_HOST`、`SMTP_PORT`、`SMTP_FROM`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_TLS_MODE`（默认 starttls）。启用邮件须同时配置正确 HTTPS `PUBLIC_ORIGIN`、实际 SMTP 地址/端口/发件人、配对用户名密码及供应商要求的 TLS 模式；使用受保护部署环境保存秘密。开关及邮件配置变更须重建 app 容器。默认部署不发送邮件，单独启用注册开关不能绕过有效证明和邮件流程。`docker-compose config --quiet` 与 `docker-compose build` 已在本次验收主机通过，Docker CLI 的 `compose` 子命令仍不可用，因此验收脚本会自动选择可用的 Compose 命令。本机已通过镜像代理完成 PostgreSQL 16.15 容器验收，1Panel 和正式收件仍需目标环境完成。

Compose 当前包含独立 `worker` 服务，执行 `moni-aigate worker`，使用与 app 相同的当前数据库和 task lease 运行异步任务状态机。该 worker 只写任务事实，未获得计量表、wallet 或 payment worker 权限。验收脚本为每次临时项目生成独立镜像标签和随机环境，避免改写其他项目的本地镜像标签；本机临时项目已完成 app/worker/PostgreSQL 启动与重启恢复，目标环境和 1Panel 仍需单独验收。

2026-11-10 本机部署补验继续使用 Docker daemon 的 Colima profile，并从镜像代理取得 PostgreSQL 16.15 后标记为 `postgres:16-alpine`。`DEPLOY_QA_BUSINESS=true DEPLOY_QA_PORT=18092 scripts/deployment-qa.sh` 通过 current-only 空库迁移、幂等二次 migrate、provision 两次、bootstrap/重复 bootstrap、live/ready、文本/图片/TTS/异步 task/Realtime smoke，以及 app/worker/PostgreSQL 重启恢复。第一次业务 smoke 的 task submit 出现一次 503，第二次完整重跑通过，未修改 task 或账务代码掩盖该结果。该证据不覆盖目标 1Panel、真实域名反代、浏览器业务调用或真实供应商。

`PAYMENTS_MODE=off` 为常规部署默认。022-B3目前仅为 literal `127.0.0.1:55439/moni_test` 隔离本地模拟，要求成对私密 APP/worker manifest、精确 listener 与环境证明；常规 Compose 不透传这些文件或 worker DSN。不能用容器内 postgres 服务名替换目标后绕过证明。live 在连接前拒绝；带沙箱历史而缺原证明也拒绝启动。支付入口的已验范围见[应用支付证据](../verification/payment-application.md)，不是生产收款能力。来源 lot 维护、原路退款和后续生产方案仍按各自 SDD 门禁推进。
