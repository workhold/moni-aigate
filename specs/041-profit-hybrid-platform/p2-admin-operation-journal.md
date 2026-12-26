# 041-P2 AdminOperation 日志首片

## 目标

为「修改下游网关配置」建立可恢复的操作事实，先把**持久化与状态机**做对，再谈真正的下游写 I/O。本片不调用任何下游写接口，`unmanaged` 仍是缺省不写。

为什么必须先做这一片：下游写与本地事务的故障模型不同。本地事务失败可以回滚，下游 HTTP 写一旦发出就可能已经生效，而 aigate 侧只看到超时。如果此时允许换一个 `operation_id` 重发，就可能重复应用。现有 `channel_operations` 处理的是本地批量启停，不覆盖跨网络未知态。

## 契约

状态机固定为：

```text
prepared → dispatching → submitted → applied
                              ├→ rejected
                              ├→ partial_needs_review
                              └→ unknown
unknown + 原 operation read-back/证据/审批 → applied | partial_needs_review | rejected(not_applied_confirmed)
```

### 持久化时序

任何下游写 I/O 之前，必须先在本地事务中写入 `operation_id`、baseline digest、resource、desired、actor 与 `prepared`/`dispatching` 状态。缺任何一项都不得发出请求。

### 崩溃恢复

启动时发现非终态 `prepared`、`dispatching`、`submitted`，一律先锁为 `unknown`，再用**原 `operation_id`** 查询。本地 `prepared` 不是可信的 `not_sent`——进程可能在写库后、发请求前被杀，也可能在发请求后、写 `dispatching` 前被杀，本地无法区分。

### 终结规则

- 只有确认未应用才能终结为 `rejected`。
- 不得换 `operation_id` 重发。
- 新 desired 只有在原事实明确后才能创建。
- break-glass 修改默认视为 drift，需要显式 adoption 或重新审批。

### 单写者

每个资源同一时刻只允许一个非终态 operation。第二个写者在第一个终结前被拒绝，避免两个 desired 互相覆盖。

## 存储

`admin_operations` 表：

| 字段 | 说明 |
| --- | --- |
| `id` | 操作 ID，规范 UUID，创建后不可变 |
| `kind` / `resource_id` / `resource_type` | 下游资源身份 |
| `baseline_digest` | 发起时的观察摘要，64 位 hex |
| `desired` | 按资源类型校验的布尔或整数配置，规范化后不可变。旧记录无法安全展示时返回 `null` |
| `actor` | 发起人 |
| `state` | 上述状态机 |
| `created_at` / `updated_at` | 时间 |

部分唯一索引保证单写者：`UNIQUE (kind, resource_type, resource_id) WHERE state IN ('prepared','dispatching','submitted','unknown')`。

`admin_operation_events` 追加式记录每次状态迁移、read-back 摘要与操作者，不可更新或删除。

## 接口

- `POST /api/platform/admin-operations` — 创建 `prepared`，需 admin 与 reauth，校验 baseline digest。
- `GET /api/platform/admin-operations/:id` — 读取单条，admin 与 observer 可读。
- `GET /api/platform/admin-operations?state=&kind=` — 分页列表。
- `POST /api/platform/admin-operations/:id/reconcile` 按原操作 ID 登记管理员提供的核查摘要和固定结论，要求 admin 与 reauth。服务端尚未向下游自动核实。字段和历史投影见[同源边界](p2-admin-same-origin.md)。

本片不提供 dispatch 端点。`prepared` 停在本地，等待后续 SDD 证明具体网关的 ETag/CAS 语义后再接入。

## 验收

1. 单元：状态迁移合法性、单写者冲突、非法转移拒绝。
2. PostgreSQL：单写者索引在并发下生效；非终态在启动恢复时转 `unknown`；read-back 追加事件且不改写原 desired。
3. HTTP：创建 200，重复资源 409，observer 读 200 但写 403，finance 全 403。
4. 同一提交完整 029 与 GitHub 检查通过后合并。
