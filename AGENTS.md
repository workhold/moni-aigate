# moni-aigate 开发约定

本仓库按 SDD 推进。先阅读对应 `specs/<编号>/` 的规格、设计与任务，以及 `docs/design/HLD.md`、`docs/design/LLD.md`；发现未设计的行为，先补齐状态机、接口/数据合同、故障与验收边界，再修改实现。用户的明确指令优先。

## 新规格与实验

- 尚未接入主程序的实验候选先在独立分支验证，确定采用后随主程序接线一起合入。现有独立工具和测试照常维护。
- 新规格写清最早能做真实验证的节点、通过标准和所需证据。缺少必要凭据时，记录缺少的证据和待验范围。
- 数据库变更只追加小范围迁移，保留现有基线与已应用的 SQL。

## 统一架构必须与变更同步

从[文档索引](docs/README.md)进入[统一架构](docs/architecture/README.md)。[归档](docs/archive/README.md)仅供回查，现行规格与工程规则继续纳入架构校验。每次代码、测试、依赖、迁移、部署、CI 或设计合同变更，都必须复核统一架构中的模块图、请求链路、数据关系、权限边界、能力状态和源码链接。

1. 实施前确认涉及哪些架构部分；缺失的能力先写规格与设计。
2. 实施后更新受影响的架构正文和关联设计/验证记录；没有架构影响时也要明确说明原因。不得把规划能力写成已实现，不得用本地 fixture 通过替代供应商或生产验收。
3. 并行任务先汇总全部结果，再由集成人复核并执行：

   ```sh
   go run ./scripts/check-architecture --refresh --reviewed --reason '本次变更及其架构影响；无结构变化时说明复核结论'
   go run ./scripts/check-architecture
   ```

4. 将统一架构正文、`docs/architecture/changes.md` 和 `architecture-manifest.json` 与源码一起交付。默认检查只能读；禁止在 CI 中自动 refresh，禁止为了通过检查盲目刷新或降低覆盖范围。

SHA-256 清单检测源文件与设计的增加、修改和删除，不依赖 Git 初次提交或文件时间。工具只能验证内容同步和本地链接，不能代替语义复核；`--reviewed` 表示执行人已经完成上述复核。每次刷新会保留理由和文件变更历史，供观察系统演化。

## 实施与验证边界

- 保持租户隔离、不可变发布版本、硬预占、唯一结算及未知消费不重放；后台恢复任务不得重发模型生成请求。
- 应用、投影与迁移角色分离。生产与测试凭据不写入仓库和日志。
- 先运行与变更相关的有意义测试；涉及商业链路时使用专用 PostgreSQL 测试库。跳过数据库测试不能标为商业验收完成。
- `make check` 与 `make verify-mvp` 包含只读架构检查。并行阶段可先运行专项测试，待集成稳定后刷新架构快照并执行最终检查。

## Agent skills

### Issue tracker

工单与规格发布到 GitHub Issues（`workhold/moni-aigate`）；本 checkout 无 GitHub remote，`gh` 操作需显式带 `-R workhold/moni-aigate`。See `docs/agents/issue-tracker.md`.

### Triage labels

使用默认五个 triage 标签：`needs-triage`、`needs-info`、`ready-for-agent`、`ready-for-human`、`wontfix`。See `docs/agents/triage-labels.md`.

### Domain docs

单上下文布局：根 `GLOSSARY.md` + `docs/adr/`，按需惰性创建；与 `specs/` SDD 体系互补，不重复规格内容。See `docs/agents/domain.md`.
