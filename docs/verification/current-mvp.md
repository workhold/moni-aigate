# 当前 MVP 快速验收入口

## 默认运行时路径审计（2026-11-10）

> 本节保留当时的审计结论。[044](../../specs/044-adr005-archive/spec.md) 已移除离线维护扫描和 descriptor 工具及其专属消费者，原始材料见[历史归档](../archive/README.md)。

本记录只判断默认构建、启动、迁移和部署链路，不把历史 fixture、维护组合器或离线 descriptor 工具当成当前服务入口。

| 阶段 | 现行入口 | 证据 |
| --- | --- | --- |
| 构建 | `go build -trimpath -o bin/moni-aigate ./cmd/moni-aigate`；Dockerfile 使用相同 Go 包 | `Makefile`、`Dockerfile` |
| 迁移 | `moni-aigate migrate` → `migrations.ApplyCurrent` | `cmd/moni-aigate/main.go`、`migrations/embed.go` |
| 角色/权限 | `moni-aigate provision` → `operations.Provision` | `cmd/moni-aigate/main.go`、`compose.yaml` |
| 服务 | 默认 `serve`；启动后执行 `migrations.VerifyCurrent`、实例单活、服务初始化与 HTTP 监听 | `cmd/moni-aigate/main.go` |
| 异步任务 | Compose 独立 `worker`，仍使用当前二进制和 task lease | `compose.yaml`、`cmd/moni-aigate/main.go` |

Compose 的默认依赖顺序是 `postgres` 健康 → `migrate` 完成 → `provision` 完成 → `app`/`worker` 启动。默认入口没有第二个应用二进制或旧启动脚本。

`go list -deps ./cmd/moni-aigate` 的默认命令不包含历史 maintenance reader、`internal/maintenancescan`、`internal/fundinglot*` 或 descriptor CLI。`migrations` 包仍保留 original22 材料，因为维护/组合包和隔离测试直接使用它；这属于包级编译材料，不等于历史安装路径进入默认运行时。

本轮没有安全删除项：历史验证 API 和 descriptor CLI 仍有明确的测试、维护或离线消费者。删除前必须先关闭这些消费者并补 SDD 替代合同；当前只把它们从默认运行时和部署入口隔离，不把审计结果写成已清理。

可重复审计命令：

```sh
./scripts/current-runtime-path-audit.sh
go list -deps ./cmd/moni-aigate
go test -run '^$' ./cmd/moni-aigate
go vet ./...
```

`make verify-current-mvp` 是当前统一架构的显式验收入口。它固定使用：

```sh
TEST_DATABASE_URL='postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable' \
  make verify-current-mvp
```

未设置 `TEST_DATABASE_URL` 时脚本使用上述默认值；传入 5432、容器内数据库名或其他账号会立即失败。数据库组全部实际连接 PostgreSQL，不会因为环境变量缺失而静默跳过。

入口按顺序执行并打印每组命令、PASS/FAIL/SKIP 和耗时：

| 分组 | 当前范围 |
| --- | --- |
| 结构检查 | 当前架构与上游来源的只读检查 |
| current-only 安装 | 空库安装、`VerifyCurrent`、追加迁移、历史库/非空库拒迁 |
| 权限与拒迁 | 实际 LOGIN 角色、APP/worker/payment 边界、历史业务事实拒绝 |
| 028-U guard | schema/capability/route/retail/supplier 五类全局事实与 request/attempt/observation/finalization/procurement 五类租户事实的十类 guard；canonical、quote、并发、回滚、实际 LOGIN 表面和权限专项 |
| wallet/billing/settlement | 手动充值双审、钱包来源、预占、结算、退款、媒体钱包和回滚 |
| 备份恢复 | current-only source/target `VerifyCurrent`、checksum、恢复到新空库、恢复锁、收费写入封锁、钱包/账本/审计事实和备份点后事实边界 |
| 六种文本 | Chat、Responses、Messages、Embeddings、Rerank、Gemini 的统一报价、采购、计量、结算和幂等链路 |
| provider | DeepSeek 缓存字段、流式/非流式 usage、未知量和超时边界 |
| Config → Server wiring | provider/config/catalog/server race/compile，以及 Config 到 provider timeout 的静态接线审计；接线缺失会明确 FAIL |
| 媒体与实时 | 图片、TTS、异步 video task、单 turn Realtime 的当前 PostgreSQL 链路及状态机安全测试 |
| Go vet / 前端 | 当前核心包 `go vet`、前端测试和生产构建 |
| Compose | Docker daemon 可用时执行 current migration、provision、bootstrap、app/worker/数据库重启及 business-qa mock smoke |

该入口不会默认调用 `go test ./...`，也不会执行 `internal/maintenancescan`、`internal/maintenancetrust`、`internal/fundinglot*` 等历史 maintenance fixture。历史材料仍可由各自专项命令单独运行，但其结果不进入当前 MVP 入口。

Compose business-qa 使用确定性的 mock provider，结果只能证明开发环境的接口、权限、计量和恢复工作流；没有真实供应商 usage、成本或生产认证。Docker daemon 或 Compose 命令缺失时，Compose 组明确输出 `SKIP`，不把缺失环境写成通过。其他数据库组不会因此跳过。

前端依赖缺失时入口先执行一次 `npm --prefix web ci`；安装失败会使依赖、测试和构建组分别保留失败结果。provider timeout 接线审计要求配置层具备 connect/header/first-event/idle/progress 五项边界，并由 Server 传入 provider client；当前若仍使用空 `provider.ClientOptions{}`，审计会失败。真实 reasoning 输出/供应商 profile 尚未认证，usage 子集测试不能替代 reasoning 协议验收。

失败组的日志保留在临时目录；设置 `VERIFY_CURRENT_MVP_LOG_DIR=/path/to/logs` 可指定持久目录。成功后默认清理临时日志。退出码为 0 表示执行的组全部通过（允许明确的 Compose 环境 SKIP），非 0 表示至少一个实际执行的组失败。

该脚本只增加验收编排，不增加运行时路径、数据库对象、provider 或媒体能力；完整 Goal 状态仍以各能力的专项证据和真实供应商边界为准。

## 2026-11-10：主分支 current MVP 验收

在 `codex/initial-mvp` 使用 PostgreSQL 16.15 专用库执行：

```sh
PATH="/opt/homebrew/bin:$PATH" \
TEST_DATABASE_URL='postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable' \
GOCACHE=/tmp/moni-aigate-final-gocache make verify-current-mvp
```

18 个分组全部通过：架构与采购布局、current-only 安装/追加、旧事实拒迁与实际 LOGIN 权限、028-U 十类 guard（含 closure 和全局事实审计）、wallet/funding/billing/settlement、备份恢复与 recovery lock、provider usage/timeout、provider/config/catalog/server 编译 race、配置与价格 operation race、Config→Server timeout wiring、六文本商业链、图片/TTS/异步 video/Realtime PostgreSQL 路径、媒体状态机安全、Go vet、前端342项测试、前端生产构建和 Compose business-qa smoke。Compose 实际覆盖空库迁移与幂等重跑、provision/bootstrap、防重复 bootstrap、文本/图片/TTS/task/Realtime，以及 app/worker/PostgreSQL 重启恢复。

Compose 和媒体使用 deterministic mock，只证明开发环境内测的接口、权限、计量、钱包边界和恢复行为，不证明真实供应商 usage/cost、浏览器验收或生产部署。该入口有意排除历史 maintenance fixture；历史 full-race 超时不被改写为当前 MVP 通过。完整 028-U 商业出口与目标环境权限闭包、真实供应商、正式支付、1Panel、HA 和性能门禁仍未完成。

独立的[浏览器等价内测 smoke](browser-qa.md)已在 55439 专库通过：真实构建二进制的二租户 HTTP 测试覆盖跨租户请求不可见、缺 CSRF、错误 Origin 和客户 API Key 边界；脚本还覆盖图片 PNG、TTS WAV、异步 task 制品和 Realtime WS 的响应结构。它仍不等同真实浏览器 UI、真实供应商或生产环境验收。

对于已部署且已有业务引用的环境，另提供 [`scripts/browser-qa/current-mvp-smoke.sh`](../../scripts/browser-qa/current-mvp-smoke.sh) 只读 sidecar。它强制 `TEST_DATABASE_URL` 为本机 55439 `moni_test`，但不连接数据库、不创建身份/租户/钱包/任务事实，只要求文本 HTTP 和 Realtime WebSocket 实际通过；可选媒体/task 输入缺失时显式 SKIP。

## 2026-11-16 终验工具与 Compose 核款修复

在 029 的 `7afe425` 运行中，Config→Server timeout 审计因宿主没有 `rg` 而失败，不能据此认定 provider 未接线。静态审计改用标准 `grep -R -E`，字段存在、Server 使用 `ProviderTimeouts`/`ClientOptions()` 且无空 `ClientOptions{}` 的路径已直接验证。产品 provider 配置与超时未改。

同轮 Compose 核款脚本的 `paid` 请求只有 COIN 数量，缺少当前 `paid` 合同必需的 `fiat_currency`/`fiat_amount`，服务端正确拒绝 `invalid_credit`。fixture 现补齐 `basis_kind=paid`、`fiat_currency=CNY`、`fiat_amount=1000000`，与服务端规范化及既有 harness 一致；没有放宽校验、增加 SKIP 或修改会计币价。修复后，完整 current-mvp 在同一修复工作树上 18 个分组全部通过，含静态接线审计、六文本、媒体、真实 Compose 核款和 app/worker/PostgreSQL 重启恢复；最终 41 项仍需在修复 PR 合入后的新 merge commit 上整单重跑。
