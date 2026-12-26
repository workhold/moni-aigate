# 041-P1：direct-only、test-only 的 K3-Dynamic 商品

2026-11-27；状态：**实施合同已冻结，实现与验收按本文与台账记录**。基线为 main `bfa42434a41b0b46e79e18010341ed293380bc4c`。本文把 041 R0/P0 合同拆成 P1 可实现的发布约束、披露合同、严格拒绝规则、公开读取与验收边界；不批准真实供应商资格、正式支付、external commercial、生产流量或管理写 HTTP。P0 的 `PublishServiceOffer` 内部发布接缝、Reserve 经济快照、`profit_offer_dispatch_guard` sending 复核、`fixed_full_reservation` 结算与统一报表扩展全部复用；本片零新增表、零列变更，迁移集合不变。

## 1. 商品定义与范围边界

1. K3-Dynamic 是一个独立逻辑商品（`models` 行，`public_name='k3-dynamic'`，`openai_chat` profile），发布为 `branded_dynamic` `ServiceOfferVersion`。它不是固定 K3 别名：响应 `model` 恒等于客户请求的 `k3-dynamic`（现有 `RequestedName` 回显机制），实际承载来自公开候选集。
2. P1 商品固定：`coding_non_reasoning`、`max_outer_attempts=1`、`inner_max_attempts=1`、`max_relay_depth=0`、`settlement_mode=fixed_full_reservation`、`cache_mode=disabled`、`unknown_cost_policy=deny`、`cost_mode=cost_first`、无 auto、无降档。P0 的执行政策 CHECK 已只接受该组合，本片不放宽。
3. `branded_dynamic` 发布必须满足：所有候选 physical model 同一 `quality_tier`（结构上排除 `tier_changed`）；`DynamicPolicy.Scoring.Auto=false` 且 `AllowDegradation=false`；候选 ≥2 且全部 direct 渠道（既有 offer 直连约束）；每个候选绑定同一场景、同一 suite/metric 的未撤回质量证据（既有 offer 逐绑定证据约束）。跨档位、降档与 external 候选均拒绝发布。
4. 客户请求优先级：SKU 默认类唯一。`task_policy_versions.allowed_hints='{}'`、`unknown_action='deny'`、`class_candidates` 只含 `coding_non_reasoning`（全部候选）与 `unknown`（空）。任务分类不读正文、不联网（P0 `classifier_version='none'` 不变）。
5. 首批 direct 候选全部为本地 deterministic mock/fixture（DeepSeek 为首选代表），带已知 CNY `contract` 成本与同场景质量证据。mock、测试夹具与真实 main 部署中的数据库 fixture 都不构成真实供应商资格、商业资格或管理 API 证据；`release_external_commercial_unsupported` 与 external commercial 拒绝不变。
6. test-only 不商用：offer 只能处于 `test_active`；commercial 状态迁移仍无生产写入口。租户隔离、硬预占、唯一结算、未知消费不重放、后台恢复不重发生成全部沿用既有不变量，本片不新增资金事实。

## 2. 不可变披露：规则行（magpie B1 表达）

`service_offer_documents(kind='disclosure')` 对 `branded_dynamic` 使用规范 JSON 闭集格式 `k3_dynamic_rules_v1`；发布接缝在 model 锁/CAS 事务内校验披露与真实路由、政策一致，任何不一致 `ErrInvalid` 回滚：

```json
{
  "format": "k3_dynamic_rules_v1",
  "product": "k3-dynamic",
  "statement": "多模型动态服务：并非固定 K3；请求由下列已公布候选实际承载。",
  "scenario": "coding_non_reasoning",
  "candidates": [
    {"upstream_model": "deepseek-chat", "label": "DeepSeek Chat", "note": "首选", "primary": true},
    {"upstream_model": "…", "label": "…", "note": "…", "primary": false}
  ],
  "rules": [
    {"when": "任务是「编码（非推理）」", "target": "deepseek-chat"},
    {"when": "首选候选熔断或不可用", "target": "…"}
  ],
  "quality_floor": {"suite_version": "…", "metric": "…", "direction": "higher_is_better", "threshold_micro": 800000},
  "settlement": "fixed_full_reservation",
  "cache": "disabled",
  "max_outer_attempts": 1,
  "degradation": "none",
  "reasoning": "rejected"
}
```

约束（发布时与公开读取时同样校验）：

- `product` 等于逻辑模型 `public_name`；`statement` 非空（≤500 字节）且必须包含「并非固定」（041 R0 §4.3 的诚实披露硬要求）；`scenario` 等于 task policy 的 `default_task_class`。
- `candidates[].upstream_model` 与该 route revision 的全部绑定 upstream model 集合精确相等（不多、不少、不重复）；`primary` 恰好一个；`label` 非空 ≤60 字节；`note` 可空 ≤120 字节。
- `rules` ≥1 条；`when` 非空 ≤120 字节；`target` 必须是候选之一；规则行只描述已公开候选之间的承载顺序，不引入未披露候选。
- `quality_floor` 四字段与 `quality_policy_versions` 对应值精确相等；`settlement/cache/max_outer_attempts` 与 `execution_policy_versions` 对应值精确相等；`degradation='none'`、`reasoning='rejected'` 固定。
- `kind='transparency'` 文档沿用 P0（不含 URL、秘密、正文样本）。披露与透明文档不可 UPDATE/DELETE（既有触发器）。

## 3. 严格 reasoning 拒绝与无降档

1. 绑定 offer 的请求若携带 reasoning 参数且任务解析结果的 class 不是 `coding_reasoning`/`reasoning`，Reserve 在写入任何快照/资金事实前失败 `reasoning_not_supported`（HTTP 400，事务回滚、零请求/预占/快照行）。这是协议无关的 offer 权威拒绝点，覆盖未来把 reasoning 参数列入 profile 白名单的协议；现行 chat 白名单（`provider.Profile.Validate`）本身不允许 reasoning 参数名，因此该类请求先在协议解析层以 `unsupported_parameter`（HTTP 400，准入前、零事实）拒绝。两层都满足「不支持的 reasoning 参数直接拒绝、零资金事实」；网关不复制第二份 offer 判断。
2. 无降档由发布约束结构化保证（同档候选 + 单 attempt + `AllowDegradation=false`），运行时 `degradation` 恒为 `none`；不依赖客户端 `allow_fallbacks=false`。
3. offer 请求缓存仍禁用（P0 `cache_disabled` 路径不变）。

## 4. 公开披露读取（商品页）

1. 现有匿名公开目录 `GET /api/public/models`（路径、游标、ACL、缓存语义不变）只对逻辑模型和当前活动路由都匹配 `test_active` `branded_dynamic` offer 的模型追加可选字段 `dynamic_offer`：`{product, statement, scenario, candidates[{upstream_model,label,note,primary}], rules[{when,target}], quality_floor{suite_version,metric,direction,threshold_micro}, settlement, cache, max_outer_attempts, degradation, reasoning}`。字段值读披露文档原文字段；`scenario/quality_floor/settlement/cache/max_outer_attempts` 读取时与政策表复核，披露内容与政策不一致时返回目录不可用。已撤回或不再匹配当前路由的 offer 不参与披露。
2. 没有 offer 的模型不出现该字段（现有 ABI 不变）；有 offer 但披露格式非法按第 2 节拒绝发布，公开读取再复核一次。公开页不展示采购价、成本、证据内部字段或非公开渠道信息。
3. 前端严格解析新可选字段（旧前端配新后端不出现该字段，不破坏；新前端配旧后端缺失时按无 offer 渲染）。商品卡片在目录卡片内以规则行渲染披露：一句话声明 + 「当 {when} → 先发给/由 {label} 承载」行 + 质量下限行 + 固定标签（无降档 / 缓存关闭 / reasoning 拒绝 / 固定全额结算），桌面与 390px 均不得横向溢出。
4. P1 不注册 `GET/POST /api/platform/service-offers` 等管理写路由（P0 §7.3 继续冻结到 P2 控制台）。

## 5. 路由、回显与请求详情

[商品路由保护](p1-offer-route-guard.md)约束普通路由维护、历史切换和预占。受管模型的历史始终可查，重新发布走商品专用流程。

1. 候选选择复用 033：`attachOfferCandidates` 路由前过滤（缺证/撤回/过期/低于阈值/scope 不符/offer 非活动 fail closed），成本、质量、毛利硬过滤先于排序；排序 `cost_first` + `X-Moni-Session` 粘性 + `route_decisions` 确定性回放不变。快照路径毛利准入走 Reserve 冻结经济快照（`marginExclusionForRequest` 单一权威）。
2. sending 复核沿用 `profit_offer_dispatch_guard`（offer `test_active`、证据 scope/有效期/撤回、direct-only、单 attempt）。external pool 原子 fencing 本片不做，guard 以 `channel_kind='direct'` 预留合同；external 发布被第 1 节拒绝。
3. 响应 `model` 回显 `k3-dynamic`（含流式 chunk 与非流式，由现有 `RequestedName` 机制保证）；缓存对该商品关闭，不存在缓存响应改写路径。
4. 客户请求详情（`GET /api/requests/:id`）在 K3 候选 `expose_to_customer=true` 时显示实际服务物理模型与服务档位（既有字段）；`degradation` 恒为 `none`，`tier_changed` 标签不会出现。K3 候选必须以 `ExposeToCustomer=true` 发布——公开候选集本身就是披露事实。

## 6. 验收矩阵（专用 PostgreSQL、race、真实 main）

- 发布：`k3_dynamic_rules_v1` 各字段与路由/政策不一致逐项拒绝（候选集、primary、target、statement、scenario、floor、execution、auto/degradation、非 direct、单候选）；合法发布成功且 route/offer/document 原子可见。
- 严格拒绝：绑定 offer 的 reasoning 请求返回 `reasoning_not_supported` 且零资金事实（无 request_record/reservation/快照）；同请求去掉 reasoning 参数可正常 Reserve。
- 链路：双候选夹具按 cost_first 选中首选；质量低于阈值候选在更便宜时仍被过滤（硬过滤先于排序）；粘性命中保持首选；`route_decisions` 回放一致；fixed_full 唯一结算；证据撤回/offer 撤回后 dispatch 与新 Reserve 拒绝；未知成本拒绝。
- 披露读取：`/api/public/models` 对 K3 返回完整 `dynamic_offer` 并与政策复核；撤回 offer 后字段消失；无 offer 模型无该字段；前端 TypeScript 与浏览器桌面/390px 渲染断言。
- 回显：真实 Server/HTTP fixture 请求 `k3-dynamic`，非流式与流式响应 `model=='k3-dynamic'`，请求详情含实际服务物理模型与服务档位。
- 回归：完整默认 serial-v1 029（41/41、0 FAIL、0 新增 SKIP）适用于最终提交；浏览器证据同提交；架构 refresh/check 与 `make check`。

## 7. 非验收声明

P1 不授予 DeepSeek 或任何候选真实供应商、生产、commercial 或支付资格；披露页可见性不是商业上架；数据库 fixture 与 mock 部署不是管理 API 或资格证据；`margin_admission_status=pass` 不是 realized margin；不修改默认 serial-v1/workers=2 决策或既有验收语义。
