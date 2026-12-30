# moni-aigate

[![CI](https://github.com/workhold/moni-aigate/actions/workflows/ci.yml/badge.svg)](https://github.com/workhold/moni-aigate/actions/workflows/ci.yml)

moni-aigate 是面向 API 服务运营团队的商业化 AI 网关，使用 Go 单二进制、PostgreSQL 16 和内嵌的 Vue 3 控制台，统一管理客户授权、模型路由、采购与结算。

**`v0.1.0-dev`** · [快速启动](#快速启动) · [第一次调用](#第一次调用) · [文档索引](docs/README.md) · [部署手册](docs/runbooks/deployment.md)

- **账务可追溯**。按租户隔离钱包，调用前硬预占，按可信最终用量唯一结算。消费结果未知时保留待核对状态，不自动重发生成请求。
- **路由受商品约束**。先检查授权、模型能力和商品候选范围，再按策略考虑健康、容量、成本和回退条件。
- **三大运营工作台**。从客户请求查到结算和采购成本，从商品回放路由决策，从渠道追踪每次上游尝试。
- **外部网关只读接入**。在同一个控制台查看 New API、LiteLLM、Sub2API 的配置快照与变更。
- **单机部署**。同一程序分别运行应用与后台任务，PostgreSQL 是业务事实源，无需单独部署前端。

## 能力与验证状态

| 范围 | 已验证 | 仍需确认 |
| --- | --- | --- |
| 文本与账务 | 本地模拟上游已覆盖 Chat、Responses、Messages、Embeddings、Rerank、Gemini 文本，以及授权、预占、结算、退款和核对 | 每种真实供应商、模型、协议组合需独立验证 |
| 媒体与支付 | 本地模拟图片、TTS、视频任务、单轮 Realtime 和支付沙箱 | 真实媒体供应商与正式支付商 |
| [ZQ 直连 DeepSeek](docs/verification/041-p3-deepseek-direct.md) | JSON、SSE、函数调用、首段后取消四笔真实请求均匹配 ZQ 账单，并在两个工作台回查 | 仅覆盖指定 ZQ 渠道和测试钱包。最低计费、取整及 credits 到法币的换算待核对 |
| 外部网关管理 | [New API](docs/verification/041-p2-new-api-readonly.md) 内部渠道、[LiteLLM](specs/041-profit-hybrid-platform/p2-lite-llm-readonly.md) 部署与来源、[Sub2API](docs/verification/041-p2-sub2api-readonly.md) 账号、分组及代理的只读快照 | Sub2API 仅做过源码与隔离测试，尚未连接真实实例。未开放下游配置写入 |
| 部署与经营 | 本地 Compose 初始化、重启、备份恢复演练 | 官方直连法币毛利、固定资源性能、生产部署与高可用均未认证 |

ZQ 的前三笔请求各结算一次。取消时供应商仍扣了 1 credit，平台未扣测试客户款，预占留待核对。
供应商实扣、客户消费和法币采购成本分别记录。缺少成本依据时，毛利留空。

## 快速启动

以下两种方式任选其一。请从完整仓库的根目录开始，使用独立空库，避免复用业务数据。

### Docker Compose（推荐）

需要 Docker、支持 `up --wait` 的 Compose、Go ≥ 1.26（生成配置）、OpenSSL 和 curl。
若本机只有独立命令 `docker-compose`，将下文的 `docker compose` 替换为 `docker-compose`。
先用 `docker context show` 确认目标环境。

**1. 创建本机配置并构建镜像。** 已有 `.env` 时保留原文件，跳过第一行。

```sh
go run ./cmd/moni-aigate init-env --out .env
docker compose config --quiet
docker compose build
```

**2. 初始化首个管理员。** 在同一个终端执行下列命令。`bootstrap` 仅适用于空用户库。

```sh
umask 077
admin_file=$(mktemp)
openssl rand -hex 24 > "$admin_file"
printf '管理员密码文件 %s\n' "$admin_file"
docker compose run --rm -T app bootstrap \
  --email admin@example.com --password-stdin < "$admin_file"
```

Compose 在新卷中启动 PostgreSQL，初始化应用与投影角色，再依次运行 `migrate`、`provision`。
看到 `administrator created` 后继续。将文件中的单行密码保存到密码管理器，确认能登录后用 `rm "$admin_file"` 删除临时文件。

**3. 启动服务并登录。**

```sh
docker compose up -d --wait app worker
docker compose ps
curl -fsS http://localhost:8080/health/ready
```

应看到 `app` 健康、`worker` 正在运行，健康接口返回 `status=ready` 且 `recovery_mode=false`。
打开 [http://localhost:8080](http://localhost:8080)，用 `admin@example.com` 和刚才生成的密码登录。
新环境没有示例客户、上游凭据、模型或余额。浏览控制台无需接入付费上游。

`docker compose down` 会停止服务并保留数据卷。再次启动只需执行第 3 步。
**`down -v` 会删除数据库卷。** 请保留与数据卷配套的 `.env`，重新生成密钥可能导致已有凭据无法解密。

### 源码启动

需要 Go ≥ 1.26、Node.js 22.12+（22 系列）、PostgreSQL 16 和 OpenSSL。先构建控制台，再编译嵌入静态资源的程序。

```sh
npm --prefix web ci
npm --prefix web run build
go build -trimpath -o bin/moni-aigate ./cmd/moni-aigate
./bin/moni-aigate init-env --out .env
```

按[开发手册](docs/runbooks/development.md#建立本地数据库与角色)建立专用空库和三个登录角色。已有私有配置时跳过 `init-env`。
将对应的 `DATABASE_URL`、`PROJECTION_DATABASE_URL`、`MIGRATION_DATABASE_URL` 写入私有 `.env`。
本机试用把 `LISTEN_ADDR` 改为 `127.0.0.1:8080`。在同一终端加载自己创建的配置，再初始化服务。

```sh
set -a
. ./.env
set +a
./bin/moni-aigate migrate
DATABASE_URL="$MIGRATION_DATABASE_URL" ./bin/moni-aigate provision
umask 077
admin_file=$(mktemp)
openssl rand -hex 24 > "$admin_file"
printf '管理员密码文件 %s\n' "$admin_file"
./bin/moni-aigate bootstrap --email admin@example.com --password-stdin < "$admin_file"
./bin/moni-aigate serve
```

在另一个终端进入仓库根目录，加载同一配置并启动后台任务。

```sh
set -a
. ./.env
set +a
./bin/moni-aigate worker
```

登录地址与密码保管方式同上。后续启动只需加载配置并分别运行 `serve` 和 `worker`。
升级时按[部署手册](docs/runbooks/deployment.md)备份并执行迁移，服务启动时只读校验数据库版本。

## 第一次调用

以一个直连的 Chat 模型为例。只想浏览界面时可以跳过本节，实际调用可能产生上游费用。

1. **接入供应商**。在「上游渠道 → 接入渠道」配置直连地址和服务凭据。已有外部网关时另选「接入上游网关」。
2. **发布模型与路由**。在「模型与路由」发布对外模型，例如 `demo-chat`，选择 Chat 协议并填写计量上界。在该模型的「路由」中绑定渠道版本和精确的上游模型名。
3. **独立定价**。在「售价版本」发布客户售价，在「渠道成本版本」维护该渠道与上游模型的采购价。没有可靠报价时保留未知状态。
4. **授权客户**。在「客户与成员」创建租户和成员，通过「授权」开放该模型，并核对地域限制。
5. **准备余额**。在「平台账号」分别设置财务制单和审批人员。隔离试用可在「人工核款」选择纯赠送 `grant`，填写业务号、凭证引用和正数赠送额，由另一人审批。
6. **创建客户密钥**。客户登录后在「API 密钥」创建 Key，确保允许调用目标模型。明文仅在创建时显示，可在「API 联调」试用。

### curl

将客户 Key 通过私有环境变量 `MONI_API_KEY` 注入，切勿使用上游凭据。先列出获授权的模型，再把示例中的 `demo-chat` 替换为实际对外名称。

```sh
export MONI_BASE_URL=http://localhost:8080/v1
curl -sS "$MONI_BASE_URL/models" -H @- <<EOF
Authorization: Bearer $MONI_API_KEY
EOF

curl -sS -i "$MONI_BASE_URL/chat/completions" \
  -H 'Content-Type: application/json' -H @- \
  -d '{"model":"demo-chat","messages":[{"role":"user","content":"Hello"}],"max_tokens":128}' <<EOF
Authorization: Bearer $MONI_API_KEY
EOF
```

保存响应头中的 `X-Request-ID`。遇到超时或断流，请运营人员先在「请求与利润」查单，避免重复派发和计费。

### OpenAI Python SDK

在客户端虚拟环境中安装 `python -m pip install openai`，沿用上面的两个环境变量。
下例会发起另一笔独立请求。

```python
import os
from openai import OpenAI

client = OpenAI(
    base_url=os.environ["MONI_BASE_URL"],
    api_key=os.environ["MONI_API_KEY"],
    max_retries=0,
)
response = client.chat.completions.create(
    model="demo-chat",
    messages=[{"role": "user", "content": "Hello"}],
    max_tokens=128,
)
print(response.choices[0].message.content)
```

## 架构与工作台

```text
客户请求 → 鉴权与租户授权 → 路由选择与资金预占 → 直连供应商或外部网关
上游返回 → 核验请求结果与最终用量 → 结算、释放或转入待核对
```

**数据面**按请求固定计价与路由依据，逐次记录上游尝试。回退可能产生多笔采购成本，客户结算仍以原请求为单位。
函数调用由客户端执行。流式输出进度不能代替可信最终用量。
如需流式 Chat，在请求体中设置 `"stream": true` 并为 curl 加上 `-N`。

**控制面**管理租户、渠道、模型、商品与价格版本。应用提供同源控制台和 API，后台进程处理异步任务。
当前部署使用单活动应用实例。详见[系统架构与源码地图](docs/architecture/README.md)。

| 排查问题 | 控制台入口 | 可以核对的内容 |
| --- | --- | --- |
| 这笔请求为什么收费，毛利为何为空？ | 运营与审计 → 请求与利润 | 请求结果、结算、每次尝试的用量与成本、缺失依据 |
| 客户购买的商品为何选中这个模型？ | 渠道与定价 → 商品与路由 | 商品版本、候选资格、路由策略和历史决策回放 |
| 哪个渠道版本出现异常？ | 运营与审计 → 供应与执行 | 渠道状态、管理快照、调用记录和执行证据 |

### 仓库导览

| 路径 | 内容 |
| --- | --- |
| [cmd/moni-aigate](cmd/moni-aigate/) | 服务、后台任务、数据库初始化与维护命令 |
| [internal](internal/) | 身份、模型目录、路由、供应商适配、计量、账务和报表 |
| [web](web/) | Vue 3 控制台与 Go 静态资源嵌入入口 |
| [migrations](migrations/) | PostgreSQL 基线与按顺序追加的迁移 |
| [deploy](deploy/) · [compose.yaml](compose.yaml) | 角色初始化、反向代理示例与容器编排 |
| [scripts](scripts/) · [specs](specs/) | 构建检查、验收工具与功能规格 |
| [docs](docs/README.md) · [历史归档](docs/archive/README.md) | 现行手册、设计与验证依据，另存冻结的历史材料 |

## 配置与安全

- `init-env` 生成权限为 `0600` 的私有文件，拒绝覆盖已有配置。`MASTER_KEY` 和 `AUTH_SECRET` 须妥善保管，数据库备份与密钥恢复见[备份恢复手册](docs/runbooks/backup-restore.md)。
- Compose 默认仅向宿主机回环地址发布应用端口。本机生成的配置使用 `PUBLIC_ORIGIN=http://localhost:8080` 和 `COOKIE_SECURE=false`。更改端口须同步更新 `PORT` 和 `PUBLIC_ORIGIN`。
- 生产环境使用 HTTPS、`COOKIE_SECURE=true` 和准确的公开访问源。`TRUSTED_PROXY_CIDRS` 默认留空，仅填写实际反向代理的来源网段。
- 自助注册、邮件投递、网关试调、经营告警评估和支付默认关闭。`MFA_ENFORCE_PLATFORM` 默认关闭，已绑定 MFA 的账号仍须验证。
- 外部网关的业务 Key 和只读管理凭据分开配置。`NEW_API_ADMIN_CONNECTIONS_FILE`、`LITELLM_ADMIN_CONNECTIONS_FILE`、`SUB2API_ADMIN_CONNECTIONS_FILE` 指向服务端私有文件，容器部署还须将文件只读挂载到 `app`。

更多选项见[配置示例](.env.example)、[Compose 服务定义](compose.yaml)和[运维手册](docs/runbooks/deployment.md)。

## 验证与路线图

```sh
npm --prefix web ci
make check
npm --prefix web test
```

`make check` 校验架构、上游来源，执行 `go vet` 和前端生产构建。
数据库测试要求[独立的 PostgreSQL 测试集群](docs/runbooks/development.md#开发验证)。不要把 `TEST_DATABASE_URL` 指向试用库或生产库。
准备专库后执行 `make verify-mvp`。完整回归另见[浏览器与全量验收流程](docs/verification/phase1-acceptance-runner.md)。

进度与验收依据见[实施台账](specs/041-profit-hybrid-platform/tasks.md)和[交付计划](docs/design/delivery-plan.md)跟踪。

1. 接入按法币出账的官方直连，逐笔核对客户收费、采购账单与毛利。
2. 按[基线手册](scripts/phase2-baseline/README.md)在固定资源上完成三轮性能测试，在目标主机演练单机部署、升级、备份和恢复。
3. 取得 [New API 固定池](docs/verification/041-p3-new-api-fixed-pool.md)内部派发证据，验证 Sub2API 受限实例，明确订阅成本分摊和外部商业准入条件。
4. 独立验收正式支付商与高可用部署。

## 贡献与许可

提交变更前请阅读[贡献指南](CONTRIBUTING.md)和[开发约定](AGENTS.md)。
一般问题可提交到 [GitHub Issues](https://github.com/workhold/moni-aigate/issues)，安全问题请按[安全报告说明](SECURITY.md)处理。请移除密钥、个人信息和真实请求正文。

**项目尚未选定源码发布许可证。** 第三方依赖与上游组件遵循各自的许可和通知要求。
详见[来源与复用策略](docs/decisions/ADR-001-source-strategy.md)和[依赖来源清单](docs/research/dependency-provenance.md)。
