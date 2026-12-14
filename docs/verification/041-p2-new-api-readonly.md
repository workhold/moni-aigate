# New API 只读管理接入

## 配置

1. 在 New API 的管理账号安全设置中单独创建访问令牌，授权范围仅选 `channel:read`。aigate 的业务转发 Key 和管理凭据各有独立用途。当前连接器支持 `nap_` 作用域令牌，权限由 New API 签发时设置。
2. 在 aigate app 进程可读的私有位置保存 JSON 数组，替换示例中的占位值。`service_url` 与上游渠道保存的完整业务基础地址匹配，`admin_url` 填管理站点根地址。每个业务地址下的连接名称唯一，管理员可在界面选择。私网连接沿用对应渠道允许的 CIDR 和端口校验。

```json
[
  {
    "name": "华东只读",
    "service_url": "https://relay.example.org/v1",
    "admin_url": "https://admin.example.org",
    "token": "<New API 渠道只读访问令牌>"
  }
]
```

3. 将 `NEW_API_ADMIN_CONNECTIONS_FILE` 设为 app 内的文件绝对路径。使用 Compose 时在本地 `compose.override.yaml` 中指定只读挂载，并将 `NEW_API_ADMIN_CONNECTIONS_FILE` 设为 `/run/secrets/new-api-connections.json`。确保 app 运行用户有读取权限。升级按既有流程应用 `current_025` 迁移并重新执行角色授权。

```yaml
services:
  app:
    volumes:
      - /etc/moni/new-api-connections.json:/run/secrets/new-api-connections.json:ro
```

4. 在「上游渠道」选择 New API 外部转发渠道，打开「网关配置」，选择连接后点「刷新网关配置」。首次成功后可看渠道列表和路由影响，再次成功后显示配置差异。打开页面或点击「重读已存记录」只读本地快照。读取失败时可根据页面中的时间和站点判断上次成功结果的来源。

## 本地实测

2026-12-14 使用 New API `v1.0.0-rc.52`，镜像 `calciumion/new-api@sha256:3015ce453f9a0cc1b4f332e145b5006a813f0b9a03e7c7573fde9a6ae528f015`、独立测试账号、aigate 实际应用进程与专用 PostgreSQL 16。数据均为本地测试配置。

- 仅有 `channel:read` 的访问令牌读取 `/api/channel/` 返回 200。独立验证程序以该令牌尝试调整权重，收到 403 与 `ACCESS_TOKEN_SCOPE_DENIED`，复查两条渠道内容一致。连接器发出的请求为分页 GET。
- 在独立管理会话移除 Reserve、新增 Hangzhou、调整 Shanghai 的映射、优先级和权重。桌面与 390px 均显示三条差异，其中 `provider-model` 从 `legacy-v1` 映射到 `next-v2`，优先级由 2 改为 7，权重由 8 改为 4。
- 四条活动绑定中，`spare` 标记目录缺失，`extra` 关联 Hangzhou，`provider-model` 关联新的目标，`chat` 受共享渠道的优先级和权重变更影响。影响范围来自配置匹配，实际派发结果以调用记录为准。
- 令牌失效后显示读取被拒绝。重开页面可读到原先两次成功快照，浏览器只访问 aigate 同源。测试覆盖管理接口及其配置关联，供应商出口使用本地测试地址。
