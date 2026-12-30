# moni-aigate

[![CI](https://github.com/workhold/moni-aigate/actions/workflows/ci.yml/badge.svg)](https://github.com/workhold/moni-aigate/actions/workflows/ci.yml)

moni-aigate 是一款可自部署的商业化 AI 网关，将 Vue 3 控制台嵌入单个 Go 二进制文件，以 PostgreSQL 16 记录客户调用、计费和采购成本。

**`v0.1.0-dev`** · [快速启动](#快速启动) · [第一次调用](#第一次调用) · [运营工作台](#架构与工作台) · [文档索引](docs/README.md)

- **账务可追溯**　租户钱包相互隔离，调用前硬预占，按可信最终用量唯一结算。无法确认消费时保留预占，转入待核对，不自动重发生成请求。
- **动态路由**　先按客户授权、商品候选范围和模型能力筛选，再根据健康、容量、成本与回退策略选择上游。
- **三大工作台**　按请求查结算与利润，按商品回放路由决策，按渠道查看每次上游尝试。
- **统一只读观测**　在同一个控制台查看 New API、LiteLLM 和 Sub2API 的配置快照与版本差异。
- **单机运行**　同一程序分别运行应用和后台任务。PostgreSQL 保存业务事实，无需单独部署前端。

## 能力与验证边界

| 验证范围 | 已经验证的行为 | 仍有限制的部分 |
| --- | --- | --- |
| 本地模拟上游 | Chat、Responses、Messages、Embeddings、Rerank、Gemini 文本，以及授权、预占、结算和退款 | 真实模型须逐项确认协议和用量 |
| 本地媒体与支付沙箱 | 图片、TTS、视频任务、单轮 Realtime 和模拟支付 | 真实媒体供应商和正式支付商尚未认证 |
| ZQ 直连 DeepSeek | JSON、SSE、函数调用、首段后取消四笔真实请求均匹配供应商账单，两个工作台可回查 | 仅覆盖指定 ZQ 渠道与测试钱包，尚未验证 DeepSeek 官方直连的法币毛利 |
| 外部网关只读管理 | New API 内部渠道、LiteLLM 部署及来源已用本地真实进程验证。Sub2API 账号、分组和代理已通过隔离测试 | Sub2API 只读管理尚未用专用账号实连，OAuth/session 凭证不可读。三种连接器均未开放下游配置写入 |
| 自部署 | 本地 Compose 初始化、重启及独立数据库备份恢复演练 | 固定资源性能、生产部署和高可用（HA）尚未验收 |

ZQ 测试中，前三笔各结算一次。取消的那笔仍被上游收取 1 credit，平台保留预占，未扣客户款。
供应商实扣的 credits、客户钱包的 COIN 和法币采购成本分开记录。缺少成本依据时，毛利留空。详见[验证记录](docs/README.md#验证记录)。

## 快速启动

确认本机 8080 端口可用。先用 Git 获取源码，再从仓库根目录选择 Compose 或源码启动。已有完整仓库可跳过克隆。

```sh
git clone https://github.com/workhold/moni-aigate.git
cd moni-aigate
```

### Docker Compose 一键部署

推荐先用 Compose 在本机试用。需要 Docker、支持 `up --wait` 的 Compose、Go ≥ 1.26、OpenSSL 和 curl。
Go 用于生成私有配置。镜像构建会编译前端，Compose 会创建 PostgreSQL 服务并依次执行迁移和授权。
若仅安装了支持上述选项的独立命令 `docker-compose`，请将下文的 `docker compose` 替换为 `docker-compose`。

首次安装请使用全新的数据卷。确认 `docker context show` 指向试用环境后，整段执行以下命令。已有实例请跳到[日常启停](#日常启停)。

```sh
(
  set -eu
  umask 077
  docker info >/dev/null
  go run ./cmd/moni-aigate init-env --out .env
  docker compose config --quiet
  docker compose build

  admin_file=$(mktemp)
  openssl rand -hex 24 > "$admin_file"
  printf '初始管理员密码文件 %s\n' "$admin_file"
  docker compose run --rm -T app bootstrap \
    --email admin@example.com --password-stdin < "$admin_file"

  docker compose up -d --wait app worker
  docker compose ps
  curl -fsS http://localhost:8080/health/ready
)
```

确认 `app` 健康、`worker` 正在运行，健康接口返回 `status=ready` 和 `recovery_mode=false`。
打开 [本地控制台](http://localhost:8080)，账号为 `admin@example.com`，初始密码保存在终端提示的文件里。
请保存密码并删除该临时文件。新环境没有示例模型、上游凭据和客户余额，浏览界面无需接入付费供应商。

#### 日常启停

在原目录用 `docker compose stop` 停止主站并保留数据。再次启动用 `docker compose up -d --wait app worker`，通过 `docker compose ps` 查看状态。

`init-env` 不覆盖已有 `.env`，`bootstrap` 仅限空用户库。
若安装中断，用 `docker compose ps -a` 检查 `migrate` 和 `provision` 的退出状态。请保留原配置和密钥。
**`docker compose down -v` 会删除数据库卷。** 升级或恢复前请先阅读[部署与恢复手册](docs/README.md#部署与恢复)。

#### 可选网关

默认不启动下游。首次安装后按需启用，管理端口仅绑定 `127.0.0.1`。1Panel 用户在目标机终端进入原项目目录执行同一套命令。

| 网关 | 启用 | 停用并保留卷 |
| --- | --- | --- |
| New API · 3000 | `docker compose --profile new-api up -d gateway-new-api` | `docker compose --profile new-api stop gateway-new-api` |
| Sub2API · 8081 | `docker compose --profile sub2api up -d gateway-sub2api` | `docker compose --profile sub2api stop gateway-sub2api gateway-sub-db gateway-sub-redis` |

升级前备份下游卷，在 `.env` 固定 `NEW_API_IMAGE` 或 `SUB2API_IMAGE`。例如 `docker compose pull gateway-new-api && docker compose up -d gateway-new-api`，Sub2API 则将服务名换为 `gateway-sub2api`。数据兼容时改回旧版并重跑即可回滚。
部署不附带供应商凭据、OAuth/session 或商业资格。管理员初始化、双开、升级及 1Panel 操作见[部署手册](docs/runbooks/deployment.md#可选网关)。

### 源码本地启动

适合修改程序或使用已有 PostgreSQL 16 实例。需要 Go ≥ 1.26、Node.js 22.12+（22 系列）和 OpenSSL。
先构建前端，再编译内嵌控制台的程序。

```sh
npm --prefix web ci
npm --prefix web run build
go build -trimpath -o bin/moni-aigate ./cmd/moni-aigate
./bin/moni-aigate init-env --out .env
```

按[开发手册](docs/runbooks/development.md#建立本地数据库与角色)创建专用空库及三个登录角色。`init-env` 只生成配置文件。
在 `.env` 中填入应用、投影和迁移连接 `DATABASE_URL`、`PROJECTION_DATABASE_URL`、`MIGRATION_DATABASE_URL`。
本机试用把 `LISTEN_ADDR` 改为 `127.0.0.1:8080`。仅加载自己创建并核对过的配置文件。

```sh
(
  set -eu
  set -a
  . ./.env
  set +a
  ./bin/moni-aigate migrate
  DATABASE_URL="$MIGRATION_DATABASE_URL" ./bin/moni-aigate provision

  umask 077
  admin_file=$(mktemp)
  openssl rand -hex 24 > "$admin_file"
  printf '初始管理员密码文件 %s\n' "$admin_file"
  ./bin/moni-aigate bootstrap --email admin@example.com --password-stdin < "$admin_file"
  ./bin/moni-aigate serve
)
```

另开终端，在同一目录启动后台任务。

```sh
set -a
. ./.env
set +a
./bin/moni-aigate worker
```

登录地址与初始密码的保管方式同上。以后启动时，在两个终端分别加载配置并运行 `serve` 和 `worker`。

## 第一次调用

以下以普通直连 Chat 模型为例。实际调用可能产生上游费用。

1. 在「模型与路由」发布对外模型，例如 `demo-chat`，选择 OpenAI Chat 协议并填写上下文及输出上限。
2. 在「上游渠道 → 接入渠道」配置供应商地址和服务凭据。返回模型的「路由」，绑定渠道版本和精确的上游模型名。若对接已有网关，另选「接入上游网关」。
3. 在「售价版本」发布客户售价，在「渠道成本版本」维护该渠道与上游模型的采购价。没有可靠报价时保留未知状态。
4. 在「客户与成员」创建客户及成员，通过「授权」开放该模型，核对地域限制。
5. 在「平台账号」分别设置财务制单员和审批员。隔离试用可在「人工核款」选择纯赠送 `grant`，填写业务号、凭证引用和正数赠送额，由另一人审批。
6. 客户登录后在「API 密钥」创建有权访问该模型的 Key。明文仅在创建时显示，保存后可在「API 联调」试用。

### curl

从密码管理器或私有环境加载客户密钥 `MONI_API_KEY`，切勿使用上游凭据。先用 `GET /v1/models` 查看可用模型，再将下例的 `demo-chat` 换成实际对外名称。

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

流式调用可在请求体中加入 `"stream": true` 并为 curl 加上 `-N`。函数工具由客户端执行。
保存响应头中的 `X-Request-ID`。遇到超时或断流，请运营人员先在「请求与利润」查单，避免重复派发和计费。

### OpenAI Python SDK

在客户端虚拟环境中执行 `python -m pip install openai`，沿用上面的两个环境变量。下例会发起另一笔独立请求。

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

**数据面**负责鉴权、授权、选路和预占，再把请求发往直连供应商或外部网关。每次上游尝试单独计量，客户按原请求结算。回退可能增加采购成本，流式进度不能替代最终用量。

**控制面**管理租户、模型、渠道、商品与价格版本。单个活动应用实例提供同源控制台和 API，后台进程处理异步任务。详见[系统设计与源码地图](docs/README.md#系统设计)。

| 要回答的问题 | 控制台入口 | 可核对的内容 |
| --- | --- | --- |
| 一笔请求如何收费，为什么没有毛利？ | 运营与审计 → 请求与利润 | 请求结果、客户结算、各次尝试的用量与成本、缺失的计价依据 |
| 某个商品为何选中这个模型？ | 渠道与定价 → 商品与路由 | 商品版本、候选资格、路由策略与历史决策回放 |
| 哪个渠道版本出了问题？ | 运营与审计 → 供应与执行 | 渠道状态、管理快照、调用记录和上游执行证据 |

### 仓库导览

- [cmd/moni-aigate](cmd/moni-aigate/) 提供服务、后台任务和维护命令。[web](web/) 包含 Vue 3 控制台和静态资源嵌入入口。
- [internal](internal/) 实现身份、模型目录、路由、供应商适配、计量、账务和报表。[migrations](migrations/) 保存数据库基线和增量迁移。
- [compose.yaml](compose.yaml) 定义单机服务，[deploy](deploy/) 提供角色初始化脚本与反向代理示例。
- [scripts](scripts/) 提供检查和验收工具，[specs](specs/) 保存功能规格。日常查阅[现行文档](docs/README.md)，过往方案见[历史归档](docs/archive/README.md)。

## 配置与安全

- **密钥**　`init-env` 生成权限为 `0600` 的私有文件。保管好 `MASTER_KEY` 和 `AUTH_SECRET`，不要提交 `.env`，也不要用新密钥覆盖已有实例的配置。
- **网络**　Compose 默认只向宿主机回环地址发布端口。本机生成的配置使用 `PUBLIC_ORIGIN=http://localhost:8080` 和 `COOKIE_SECURE=false`。改端口时同步更新 `PORT` 与 `PUBLIC_ORIGIN`。
- **对外访问**　使用 HTTPS，把 `COOKIE_SECURE` 设为 `true` 并填写实际公开访问源。`TRUSTED_PROXY_CIDRS` 默认留空，仅填实际反向代理的来源网段。关闭代理对生成请求的自动重试。
- **账号与运营**　自助注册、邮件投递、网关试调、经营告警评估和支付默认关闭。默认不强制平台账号绑定 MFA，已绑定的账号仍须验证。需要强制平台账号绑定时，设置 `MFA_ENFORCE_PLATFORM=true`。
- **网关管理**　业务 Key 与只读管理凭据分开保存。管理连接文件只在服务端读取，容器部署时须只读挂载到 `app`。

配置入口见 [.env.example](.env.example)、[Compose 服务定义](compose.yaml)和[网关管理说明](docs/README.md#外部网关)。

## 验证

```sh
npm --prefix web ci
make check
npm --prefix web test
```

`make check` 校验架构和上游来源，执行 `go vet` 并构建前端。执行 `make verify-mvp` 前，按[开发手册](docs/runbooks/development.md#开发验证)准备独立 PostgreSQL 测试集群。请勿将 `TEST_DATABASE_URL` 指向试用库或生产库。完整回归与性能测量见[验证入口](docs/README.md#验证记录)。

## 路线图

1. **核实采购成本**　用官方直连法币账单逐笔核对客户收费与毛利。另行取得 ZQ 最低收费、取整、半单位和零用量规则及 credits 入账依据。
2. **验证单机运行**　在固定资源下完成三轮性能测试，在目标主机演练部署、升级、备份与恢复。
3. **确认外部供货条件**　核实 New API 固定池的内部派发，只在有专用账号且条款允许时试点 Sub2API。订阅成本分摊未确认前保留未知成本。
4. **商业发布**　外部网关渠道的商业发布仍关闭，开放前须完成服务端与数据库约束及真实供应商资格验证。正式支付商和高可用部署单独验收。

进度见[当前任务与交付计划](docs/README.md#当前任务)。

## 贡献与许可

提交变更前请阅读[贡献指南](CONTRIBUTING.md)和[开发约定](AGENTS.md)。一般问题请提交到 [GitHub Issues](https://github.com/workhold/moni-aigate/issues)，安全问题请按[安全报告说明](SECURITY.md)处理。报告中请移除密钥、个人信息和真实请求正文。

**项目尚未选定源码发布许可证。** 第三方依赖与上游组件遵循各自的许可和通知要求，详见[来源与许可](docs/README.md#来源与许可)。
