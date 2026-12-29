# 032 performance entry points

本目录的 `run.sh` 是短 burst 诊断入口。它固定调用现有
`internal/server.TestCapacityConcurrentStreams` 三次，每次 100 并发请求，验证
账务、结算、锁和资源清理，并留下三份 JSON 报告。它不模拟 60 秒预热与 300
秒采样，也不替代 phase2 baseline。

需要完整 032 文本基线时使用
[`../phase2-baseline/run-fixed-profile.sh`](../phase2-baseline/run-fixed-profile.sh)。
该入口调用 `scripts/phase2-baseline`，每个 repeat 进行 60 秒预热和 300 秒采样，
并在三轮完成后等待独立的 correctness evidence 再 finalize。两种入口都要求
固定资源证据，输出都明确不裁决 50ms、竞品或生产资格。

## burst 诊断

```sh
PERF_RESOURCE_PROFILE=/private/run/resource-evidence.json \
PERF_ROUNDS=3 \
PERF_DATABASE_URL='postgres://moni_test@127.0.0.1:55439/moni_test?sslmode=disable' \
PERF_OUTPUT_DIR=/private/run/burst-$(git rev-parse --short HEAD) \
./scripts/performance-parity/run.sh
```

`PERF_RESOURCE_PROFILE` 必须是独立检查得到的 `fixed-4cpu-8gib-v1` JSON，不能
使用仓库中的 `resource-evidence.example.json`。其中 `source_commit_sha` 和
`source_tree_sha256` 必须精确匹配干净检出的当前源码。脚本拒绝未验证资源、
来源不匹配、非三轮、脏工作树和已存在的输出目录。

Burst 报告的 `measurement_scope` 仍然是诊断范围，不能写成正式持续负载或
竞品对照结果。完整基线的固定资源和三轮持续负载仍需按
`docs/verification/phase2-baseline-gate.md` 执行。
