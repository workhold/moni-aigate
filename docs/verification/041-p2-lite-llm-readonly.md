# LiteLLM 只读管理接入

## 配置

1. 在 LiteLLM 侧准备一个只读管理身份。LiteLLM 的 `proxy_admin_viewer` 角色对全部管理路径默认放行 GET，并对写入返回 403，正好对应本片的只读边界。虚拟 Key 可在创建时指定 `user_role`；主 Key 同时具备写权限，不应交给 aigate。
2. 在 aigate app 进程可读的私有位置保存 JSON 数组。`service_url` 与上游渠道保存的完整业务基础地址匹配，`admin_url` 填 LiteLLM 根地址。每个业务地址下的连接名称唯一。

```json
[
  {
    "name": "只读",
    "service_url": "https://relay.example.org/v1",
    "admin_url": "https://litellm.example.org",
    "token": "<LiteLLM proxy_admin_viewer 虚拟 Key>"
  }
]
```

3. 将 `LITELLM_ADMIN_CONNECTIONS_FILE` 设为 app 内的文件绝对路径，挂载方式与 New API 相同。升级按既有流程应用 `current_031` 迁移并重新执行角色授权。
4. 在「上游渠道」选择 LiteLLM 外部转发渠道，打开「网关配置」，选择连接后点「刷新网关配置」。列表按 deployment 展示，并标出每条来自数据库还是 `config.yaml`。`config.yaml` 条目在 aigate 内只读，修改仍需编辑文件并重启 LiteLLM，界面会直接说明这一点。

## 只读边界

- 连接器只发出 `GET /model/info`，不携带 Cookie，不跟随重定向。
- 响应只保留白名单字段。`litellm_params` 里除 `model`、`api_base`、`custom_llm_provider` 外全部丢弃，因此即使代理意外返回原始 `api_key`，也不会进入 DTO、数据库或界面。
- 单价用字符串原样保留，`null` 表示 LiteLLM 未定价，不折叠成 0。

## 本地实测

2026-12-18 使用 LiteLLM `v1.110.1`（镜像 `ghcr.io/berriai/litellm-non_root:v1.110.1`）、`store_model_in_db=true`、专用 PostgreSQL 16 与 aigate 实际应用进程。全部为本地测试配置，`api_base` 指向不可达的本地端口，不产生任何真实供应商请求。

- 真实进程同时载入两个 `config.yaml` 模型，并通过 `POST /model/new` 创建两个数据库模型，其中一个与配置模型共用 `shared-public-name`。`GET /model/info` 返回四条 deployment，其中同名两条分别标记 `db_model=false` 与 `db_model=true`，证明按 deployment 而非按公开模型名建模是必要的。
- `proxy_admin_viewer` 令牌读 `/model/info` 返回 200，`litellm_params` 中不含 `api_key`。同一令牌 `POST /model/new` 返回 403，复查模型列表确认未持久化。aigate 连接器发出的请求只有一条 GET。
- aigate 侧刷新成功写入一条观察记录，快照不含供应商 Key。用过期 `expected_observation` 重提返回 409 且不新增记录。
- 专项测试 `TestLiteLLMAdminActualReadOnly` 覆盖上述真实进程链路，默认在未设置 `AIGATE_LITELLM_ADMIN_BASE_URL` 时跳过。
