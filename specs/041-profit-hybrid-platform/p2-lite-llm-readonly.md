# 041-P2 LiteLLM 只读管理接入

## 目标

把 LiteLLM 作为第二种下游网关接入统一管理面，验证 `AdminConnector` 契约对“一个公开模型名对应多个 deployment”的网关是否真的通用。本片只交付只读快照与配置差异，不开放任何 LiteLLM 写操作。

LiteLLM 与 New API 的概念差异必须在契约里显式表达，不能用扁平渠道列表硬套：

| 概念 | New API | LiteLLM |
| --- | --- | --- |
| 对外模型名 | `models` 字符串列表 | `model_name`，一个名字对应多个 deployment |
| 实际后端 | 渠道本身 | deployment 的 `litellm_params.model` |
| 配置来源 | 始终数据库 | `db_model=true` 为数据库，否则 `config.yaml` |
| 写能力 | 渠道读写 | 仅数据库模型可写，`config.yaml` 模型需重启 |

因此 LiteLLM 的 `Resource` 是 deployment，`Models` 是它服务的 `model_name`；`Fields` 带 `litellm_model`、`provider`、`api_base`、`db_model`、`input_cost_per_token`、`output_cost_per_token`。`db_model` 让运营直接看出哪些条目在本平台不可写，不必再跳转 LiteLLM 前端确认。

## 契约

- 新增 `channel_kind='litellm'`，`integration_mode='external_relay'`。迁移追加 CHECK，不改既有行。
- `Kind()` 返回 `litellm`，注册到 `AdminConnectors`。
- `ReadSnapshot` 调用 `GET /model/info`，与 LiteLLM 自带管理界面同源。使用 Bearer 管理令牌。
- 快照只保留白名单字段。`litellm_params` 里除 `model`、`api_base`、`custom_llm_provider` 外一律丢弃；`api_base` 只保留规范化 HTTP(S) 站点，省略路径、参数与片段。历史地址在读取时同样处理，详见[同源边界](p2-admin-same-origin.md)。
- 连接配置沿用服务端文件，字段为 `name`、`service_url`、`admin_url`、`token`。令牌格式不做 `sk-` 前缀假设，只做长度、字符集与控制字符检查。
- 快照持久化到 `litellm_model_observations`，语义与 `new_api_observations` 一致：按尝试追加、失败也记录、最新两次成功快照用于差异对比、不可变。
- 刷新端点 `POST /api/platform/channels/:id/litellm/refresh`，要求 `admin`，校验 `expected_version` 与 `expected_observation`，与 New API 刷新同构。
- 通用端点 `GET /api/platform/channels/:id/admin-connector` 去掉 `target.Kind == "new_api"` 分支，改为按 `Kind` 查已存快照。
- 读取权限为 `admin` 与 `platform_observer`，财务角色 403。

## 验收

1. 单元：`/model/info` 响应解析覆盖 `db_model` 真假、`api_key` 脱敏、多 deployment 同名、缺失 `model_info.id` 拒绝、分页截断拒绝。
2. PostgreSQL + HTTP：`admin` 与 `platform_observer` 读 200，`finance_*` 读 403，`direct` 渠道 404，未注册种类 422。
3. 刷新：错误 `expected_observation` 返回 409 且不发出下游请求；失败刷新保留上一份成功快照与差异；观察记录不含令牌与原始响应。
4. 真实本地 LiteLLM：`proxy_admin_viewer` 令牌读 `/model/info` 成功，`POST /model/new` 被 403；`db_model` 与 `config.yaml` 来源模型在界面上区分。
5. 同一提交完整 029 与 GitHub 检查通过后合并。
