# 041-P2 AdminConnector 只读层

## 目标

把「读取下游网关配置」从 New API 专用代码提升为通用管理连接器契约，让第二种网关接入时不必复制连接、快照、差异和权限逻辑。本片只交付 `Capabilities`、`ReadSnapshot`、`BuildChangePlan` 三个只读能力，不开放任何下游写操作。

现有 New API 接入（`p2-new-api-readonly.md`）的行为、接口和权限保持不变。它成为本契约的首个适配器，原有 `/new-api` 端点继续可用。

## 契约

```go
// internal/adminconnector
type Connector interface {
    // Kind 与 channel_versions.channel_kind 一致。
    Kind() string
    // Capabilities 返回该渠道版本当前可用的只读能力和缺失条件。
    Capabilities(ctx context.Context, target Target) (Capabilities, error)
    // ReadSnapshot 读取一次下游配置，返回规范化快照与安全错误码。
    // 不写数据库；调用方负责持久化与审计。
    ReadSnapshot(ctx context.Context, target Target, connection Connection) (Snapshot, error)
    // BuildChangePlan 比较期望状态与观察快照，生成只读差异草稿。
    // 不执行、不持久化，不产生 desired 版本。
    BuildChangePlan(desired State, observed Snapshot) (ChangePlan, error)
}
```

- `Target` 只含渠道 ID、版本 ID、服务地址、出站 CIDR，不含凭据。
- `Connection` 含连接名、管理站点和endpoint，令牌只在服务端内存，`json:"-"`。
- `Snapshot` 含适配器种类、观察时间、规范化资源列表和摘要；资源字段按适配器白名单投影，原始响应不透出。
- `Capabilities` 声明 `read_snapshot`、`build_change_plan` 恒为 true，`write` 恒为 false；`blocked_reason` 说明不可用条件（无连接、配置无效、渠道停用）。
- `ChangePlan` 只描述差异：每个资源给出 `add / remove / change`、字段级前后值和受影响的已发布绑定。它不是可执行指令，不包含 desired 版本号，不写库。

## 注册与边界

- `Registry` 按 `channel_kind` 注册适配器；未注册种类返回 `unsupported_kind`，不回退到通用 HTTP 抓取。
- 浏览器只访问同源 `GET /api/platform/channels/:id/admin-connector`。服务端返回 capabilities、最近两次成功快照和 change plan。该端点对 `admin` 与 `platform_observer` 可读。
- 刷新继续走各适配器既有端点（New API 为 `/new-api/refresh`），本片不新增刷新入口，避免两套并发写入路径。
- 连接文件格式、令牌校验、出站策略、响应上限全部沿用适配器现有实现，不在通用层放宽。
- 通用层不持有数据库写权限；快照持久化仍由各适配器的 `Record*Observation` 完成。

## 验收

1. 单元测试：`BuildChangePlan` 对新增、移除、字段变更、映射变更和无差异分别给出正确草稿；不产生 desired 版本或写库调用。
2. 契约测试：未注册 `channel_kind` 返回 `unsupported_kind`；`Capabilities` 永不声明写能力。
3. PostgreSQL + HTTP：`admin` 与 `platform_observer` 读 200，`finance_*` 读 403；响应不含令牌、供应商 Key、原始响应。
4. 真实本地 New API：现有只读令牌读取成功、写入被拒的验收继续通过，证明适配器重构未改变既有行为。
5. 同一提交完整 029 与 GitHub 检查通过后合并。
