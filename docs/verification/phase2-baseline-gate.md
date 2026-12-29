# 032 固定资源性能基线门禁

本文件定义 032 固定资源首片的可复现入口和证据边界。它把一次测量分成资源核验、网关负载、商业正确性和审查裁决四步。脚本不会创建资源，也不会把声明的 Compose 限额当成实际限额。

## 固定 profile

`[fixed-resource-profile.example.json](../../scripts/phase2-baseline/fixed-resource-profile.example.json)` 固定以下配置：

| 组件 | CPU | 内存 |
|---|---:|---:|
| app | 4 | 8 GiB |
| PostgreSQL | 2 | 4 GiB |
| load generator | 2 | 2 GiB |
| mock upstream | 1 | 1 GiB |

网关负载为 100 个并发客户端、100 条预期活动流，每轮预热 60 秒、采样 300 秒，共 3 轮。缓存关闭，正常商业链路开启，mock 使用显式 `slow_ttfb:25` 指令。竞品、真实供应商、生产流量和 032 的 50ms 裁决不属于这个 profile。

开始前要把配置中的源码 commit、tree digest、地址和 API key 环境变量替换为本次独立部署值。`tree_clean` 必须来自实际检出状态，不能复制模板值。

## 可复现执行

从仓库根目录运行配置检查和三轮测量：

```sh
scripts/phase2-baseline/run-fixed-profile.sh \
  --config /path/to/fixed-resource-profile.json \
  --output /path/to/run-<id> --execute
```

命令内部固定执行三轮，生成 `input.json`、`samples.jsonl`、`measurement.json`。API key 只从配置声明的环境变量读取，永不进入这些文件。每轮都必须保留成功、拒绝、超时和断流样本。不得在一次测量中编译源码或同时运行其他 QA。

测量完成后，独立的 PostgreSQL/应用检查根据同一 `run_id`、源码身份、输入摘要、测量摘要和完整 request identity 生成 `correctness.json`。证据格式见 `[resource-evidence.example.json](../../scripts/phase2-baseline/resource-evidence.example.json)` 和既有 `correctness.example.json`。随后只做无网络的绑定：

```sh
scripts/phase2-baseline/run-fixed-profile.sh \
  --config /path/to/fixed-resource-profile.json \
  --output /path/to/run-<id> --finalize
```

`--finalize` 只在所有资源和商业正确性证据已经独立核对后运行。`report.json` 中的 `performance_conclusion` 仍为 `not_adjudicated`，因为 runner 不替代人工性能裁决。

## 资源证据

每个组件须从实际运行时采集至少两条单调时间样本，填写 `resource-evidence.example.json` 中的 `samples_jsonl`。Docker、Colima 或目标编排器的实际 CPU/内存限制应由独立检查记录。声明的 Compose 文件、示例 JSON 或单轮 `docker stats` 都不能单独满足 `verified=true`。

样本应使用进程或容器累计 CPU 秒数与 RSS 字节数。报告按总 CPU 增量除以总单调时间计算平均 CPU，不能把不等间隔采样做成无权平均百分比。时钟来源、源码树、配置摘要和运行 ID 必须与测量目录一致。

## 通过条件和当前状态

完整证据至少包括：

- 三轮预热/采样原始样本和唯一 request identity
- 100 条实际活动流峰值、goodput、错误、超时、p50/p95/p99、TTFB、可观测 TTFC 和逐请求额外延迟
- app、数据库、负载器、mock 的实际资源限制与 CPU/RSS 曲线
- 钱包、Key、许可、attempt、结算、账本和未知消费重放均通过独立 PostgreSQL 检查
- 冷/热连接、TLS、长流、慢客户端和工具场景的另行证据

当前仓库只有本地诊断和历史容量记录。固定 4 vCPU/8 GiB 的完整三轮、竞品同工件对照及正式 50ms 裁决仍未完成，因此不能把本 PR 或本地 `deployment-qa.sh` 结果写成性能达标或生产认证。目标主机、1Panel、正式域名反代和真实供应商资格继续按[部署手册](../runbooks/deployment.md)单独验收。

## 固定资源严格门禁脚本

`[scripts/performance-parity/run.sh](../../scripts/performance-parity/run.sh)` 是容量 fixture 的严格入口。它要求：

- `PERF_RESOURCE_PROFILE` 指向独立采集的 JSON，状态为 `verified`，四个组件均有实际限额和至少两条资源样本；
- `PERF_ROUNDS=3`，否则拒绝运行；
- `PERF_DATABASE_URL` 指向本次专用 PostgreSQL，`PERF_OUTPUT_DIR` 必须是新的目录；
- 源码工作树干净，且每轮报告都通过 fixture 自带的账务、结算、资源清理检查。

例如：

```sh
PERF_RESOURCE_PROFILE=/private/run/resource-evidence.json \
PERF_ROUNDS=3 \
PERF_DATABASE_URL='postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable' \
PERF_OUTPUT_DIR=/private/run/capacity-$(git rev-parse --short HEAD) \
scripts/performance-parity/run.sh
```

脚本会调用 `TestCapacityConcurrentStreams` 三次，写出 `round-1.json`、`round-2.json`、`round-3.json` 及对应日志，并生成 `summary.json`。summary 明确写入 `diagnostic_only_not_032_acceptance`、`target_50ms_adjudicated=false`、`competitor_comparison=not_compared` 和 `production_verified=false`。它不会创建钱包、供应商请求、生产资源或隐藏失败。

## 两个入口的关系

`run.sh` 与 `phase2-baseline/run-fixed-profile.sh` 是两个有意分开的入口。前者是短 burst 正确性/瓶颈诊断，后者才是 032 的 60 秒预热、300 秒采样和三轮持续基线。burst 的 JSON 不能拼接成持续基线，持续基线的某一轮也不能替代 burst 正确性检查。两者都必须保留原始报告和清理证据。

阶段 runner 接受 `source.tree_clean=false` 以便保留诊断数据，但该字段会使 `clean_exact_source` 门禁为 false，最终报告只能是 `not_accepted`。正式门禁必须从干净检出开始，不能通过改报告或复制 `tree_clean=true` 绕过。
