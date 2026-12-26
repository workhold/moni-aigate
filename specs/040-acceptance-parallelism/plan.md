# 040 分阶段实施计划

[040 设计](spec.md)的分片、合并器、容器和双 worker 调度已实现。029 仍默认使用 serial v1。以下按 [044 归档](../044-adr005-archive/spec.md)后的现行合同说明各阶段。原始测量单列，不能代替现行复验。

## PR-A：CI/本地共享分片器

**范围**

- 从 `.github/workflows/ci.yml` 提取可调用的 Go/CLI 分片实现，覆盖 go list、顶层 Test/Fuzz/Example 发现、C 序轮转、锚定 `-run` 和完整分区校验。
- 输出不可变 `shard-plan.json`：schema、commit/tree、10 个逻辑片、精确包/测试清单、命令和 digest。
- 新包自动进入 `other`；billing/server/identity 的父子测试不拆；identity 四份顺序执行。

**验收要求**

CI 和本地 10 片计划覆盖全部在用包和测试。缺包、重复包、重复测试、无效标识和无效 `-run` 负例通过。

`scripts/acceptance-shard-plan` 生成精确 argv、摘要、原始发现结果和 CI 文件。旧版曾验证 14/14 片等价及 `attempt-0`、`identity-0` 实跑。离线采购候选归档后，`attempt-0..3` 已退出调度。

## PR-B：v2 证据合并器

**范围**

- 保留 `scripts/check-go-test-evidence.py` 的 v1 路径，由 `check-acceptance-evidence-v2.py` 验证 v2 索引和原始分片 JSONL。
- 验证 10 片和 13 个执行单元完整覆盖、77 个唯一测试到 82 个绑定、current-MVP 100 个唯一测试、SKIP multiset 和清理证明。
- 使用合成证据和只读测试验证 `verify-current-mvp.sh` 的 opt-in 兼容。

**验收要求**

缺片、跨 attempt、错误 digest/数据库身份、FAIL、必需项 SKIP、基线不符、重复 PASS、损坏日志、错误清理和 v1/v2 混用全部失败关闭；039 standalone 行为不变。

v2 在同一 HEAD 重新发现计划和 other 的测试，检查 identity 共享数据库、跨包同名和唯一终态。原 211 条 SKIP 基线剔除 189 个归档用例，余 22 条。LiteLLM 只读管理和 New API 转发的真实网关用例在现行隔离环境缺配置，额外两项 SKIP 会使 v2 校验失败。合成证据只覆盖校验逻辑，详见[SKIP 基线](spec.md#skip-基线)。

## PR-C：容器 runner 与 workers=1 canary

**范围**

- 实现每片 PostgreSQL+Go runner 的一次性 cluster/volume/netns 生命周期、私有凭据、镜像摘要和清理证明。
- 保持片内 `127.0.0.1:55439/moni_test`、角色/ACL/锁隔离、原始日志、资源采样和 `fail-fast=false`。
- workers=1 验证工具链、真实 loopback 和零新增宿主监听，不用于双 cluster 互见证明，也不作为默认拓扑。

**验收要求**

单分片工具链和清理成立；workers=2 再证明同名角色/default ACL/advisory lock 互不影响。数据库身份全部不同，进程/DB/日志/清理失败均无可复用证据。

镜像固定摘要，资源归属以 run_id、cidfile 和标签核验。退出时须证明确实清理了容器、卷和网络命名空间。单片或部分分片不生成可复用 manifest。

旧版 `83eeb73` 的 `attempt-0` 真实 canary 有 6 PASS、12 个基线内 SKIP、0 FAIL、零新增宿主监听，资源清理通过独立核验。`80ed12d` 修复 cidfile 空或半写的启动竞态，运行中允许 pending，退出后仍严格校验。详见[历史验证记录](../../docs/verification/acceptance-container-runner.md)。

## PR-D：workers=2 完整 029 与默认化

**范围**

- workers=2 通过显式 `PHASE1_ACCEPTANCE_PARALLEL_WORKERS=2` 接入 `phase1-acceptance.py`，与直接传入既有 manifest 的 `PHASE1_ACCEPTANCE_GO_EVIDENCE_V2` 互斥；未设置时仍是 serial v1。保留前端、独立 identity/mail real-main、支付、邮件、备份恢复、Compose、浏览器和 mock deployment 的原串行链；server 包内 actual-main 及其子进程只能使用本分片数据库/netns。
- 首个并发对的两个 PostgreSQL 同时存活后、任何测试 part 启动前，完成同名 role/default ACL/advisory lock 互见证明。A 撤销默认权限并删除同名 role 不得改变 B；A 持锁期间 B 必须能取得并释放同值 advisory lock。证明失败不阻断其他安全分片的诊断执行，但整单和 manifest 失败关闭。
- 协调器在专用 Linux Docker VM 的 host netns 内运行固定 Go 镜像，使用 VM 的 Docker CLI/socket；它只观察 VM 宿主监听，不能将 macOS 55439 的串行尾部专库误判为并行片资源，也不向测试容器暴露 Docker socket。协调器名称/cidfile 绑定新 run_id，`--rm` 和精确 ID 清理均须核验。
- 每轮使用新的 detached git worktree、run_id、artifact 目录和全套资源，保留 HEAD/tree/status 校验。每片先复制无 alternates 的独立 Git common，支持 nested-worktree 测试而不写主仓或其他片。PR-A `-list` 已产生的同 attempt build/module cache 可以共享以减少重复冷编译，但模块缓存只读、`-count=1` 禁止测试结果复用。集成模式必须显式提供仓库外 `--artifacts` 与 `--output`，禁止默认 artifact 路径或前一轮生成文档阻断下一轮。两轮间不做选择性复用。
- 同一干净候选连续两次完整 029，记录各片、双库证明、合并、串行尾部、整单墙钟和带时间戳的容器资源曲线。
- 保持 serial v1 默认。现行计划须先核对同提交串并行结果，完成两轮验收并独立复核后才能考虑切换。

**验收要求**

连续两轮 41/41、0 FAIL、0 必需 SKIP、100/100 复用，无 OOM/超时/残留；浏览器与独立生命周期证据齐全，CI 和架构检查全绿。

内部合并逐字段匹配预检生成的 `source_override=(plan,other_tests)` 并绑定 run_id。current-MVP 启动时，对 100 个 current-MVP 和 77 个矩阵必需测试的并集做一次严格 v2 校验和源码重新发现。成功后才允许各组复用。phase1 只从绑定 run_id、commit 和完整计数的原子输出展开矩阵结果，report/proof 不能替代原始日志与源码校验。

### 归档前的实测

旧版 14 片、17 个执行单元去重前曾 41/41 通过，整单 3554.532 秒，比串行基线慢 827.514 秒。去重后提交 `d9b55f0025bcfe806e5e420128858975cfaa3be6` 的 `703d1b8ac30142b5b9c01d08a627ada1` 与 `0fd4416271584b3b8829a91c57f50902` 连续两轮达到 41/41、0 FAIL、0 必需 SKIP、100/100 current-MVP 复用。整单 2668.525 和 2636.994 秒，浏览器与独立生命周期证据齐全，无 OOM、超时或残留。历史失败、VM 时钟回拨、磁盘耗尽和已中止的浅层校验轮次见[候选记录](../../docs/verification/acceptance-workers-2.md)、[VM 时钟分析](../../docs/verification/acceptance-workers-2-clock-analysis.md)和[去重性能记录](../../docs/verification/acceptance-workers-2-performance.md)。

## 后续另行立项

- workers>=3、拆 `other`、并行真实 main/支付/邮件/Compose、跨机器调度。
- 这些工作必须依据 PR-D 的资源测量和新的 SDD，不在 040 首批承诺范围。
