# DeepSeek direct profile 真实验证记录

本记录对应用户授权的 ZQ `deepseek-flash` 直连 profile。它只证明当前 ZQ 账户、渠道和模型的隔离联调结果，不授予 DeepSeek 官方资格、生产资格或商业发布资格。

## 环境与证据边界

- 使用专用 PostgreSQL、隔离租户和短合成钱包，真实请求只发往 ZQ。
- 凭据、账号、下游请求 ID、原始响应和账单正文没有写入仓库。
- 没有自动重试。每个场景只有一个上游尝试。
- 供应商 credits、客户 COIN 结算和 CNY 采购成本分别保留。

## 四种场景

| 场景 | 结果 | 客户结算 | 供应商观察 |
| --- | --- | --- | --- |
| 普通 JSON | HTTP 200，`confirmed_final` | 唯一结算 1 次 | 唯一匹配，实扣 1 credit |
| SSE | HTTP 200，收到 `[DONE]`，`confirmed_final` | 唯一结算 1 次 | 唯一匹配，实扣 1 credit |
| 函数调用 | HTTP 200，响应实际包含 `tool_calls`，`confirmed_final` | 唯一结算 1 次 | 唯一匹配，实扣 1 credit |
| 首段内容后取消 | HTTP 200，`client_cancelled` | 不结算，预占保持待核对 | 唯一匹配，实扣 1 credit，独立于客户结算 |

取消场景的中间进度没有被当作客户最终用量，也没有生成第二次派发。

## 工作台回读

四笔真实记录均在「请求与利润」中打开并读取供应商账单。首次读取后刷新页面，观察结果被找回，刷新没有新的模型请求。随后在「供应与执行」中看到四条请求记录，按请求 ID 下钻回对应的请求与利润页面。桌面 1440px 和移动 390px 均通过布局检查。

运行时截图保留在本机验证目录中，不随代码提交。该验证使用的脱敏摘要见 `/Users/vchive/Documents/ChatGPT/aigate-verification/20261229-deepseek-direct/reconciliation.json`。

## 计价与未确认项

ZQ 公开价目在北京时间工作日 09:00–12:00、14:00–18:00 报告高峰，输入、输出及缓存读写价格均为非高峰的两倍。供应商没有提供最低收费、取整、半单位、零用量或 credits 到法币的书面合同，因此这些字段仍为 `unverified`。实扣 credits 不会自动写入 CNY 采购成本、客户结算或毛利。
