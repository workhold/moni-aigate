<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Refresh } from '@element-plus/icons-vue'
import PageHeader from '../components/PageHeader.vue'
import ErrorNotice from '../components/ErrorNotice.vue'
import RouteEditor from '../components/RouteEditor.vue'
import RouteRevisions from '../components/RouteRevisions.vue'
import ReleaseQualification from '../components/ReleaseQualification.vue'
import ModelPublicationEditor from '../components/ModelPublicationEditor.vue'
import { request, errorText } from '../api'
import { canReadPlatformHistory, isAdmin, session } from '../session'
import { createKeyAccessScope } from '../key-access-policy'
import { label, shortId, time } from '../format'
import { protocolInfo } from '../inference'
import { ratePerMillionText } from '../metering-wire'
import { taskClassLabel } from '../public-catalog'
import { textRequestLookupLink } from '../request-reconciliation'
import { reason as routeDecisionReason } from '../components/RouteAttempts.vue'
import { offerSelection, offerGaps, offerRoutingPath, offerReplayPath, parseOfferHits, parseOfferReplay, parseOfferRouting, sampleStats } from '../offer-routing'
import type { OfferRouting, OfferSample } from '../offer-routing'

const route = useRoute(), router = useRouter(), scope = createKeyAccessScope()
const context = computed(() => JSON.stringify([route.fullPath, session.me?.user.id, session.me?.tenant?.id,
  session.me?.user.platform_role, session.me?.csrf_token, canReadPlatformHistory.value]))
const options = shallowRef<ReturnType<typeof parseOfferHits>>({ items: [], more: false })
const view = shallowRef<OfferRouting | null>(null)
const searching = ref(false), loading = ref(false), searchError = ref(''), loadError = ref('')
const editor = ref(false), history = ref(false), publication = ref(false), qualifications = ref(false)
const page = ref(1), candidatePage = ref(1)
const selected = shallowRef<OfferSample>(), replaying = ref(false), replayError = ref('')
const steps = shallowRef<ReturnType<typeof parseOfferReplay>>([])
const policy = computed(() => view.value?.policy)
const contract = computed(() => view.value?.offer)
const gaps = computed(() => view.value ? offerGaps(view.value) : [])
const stats = computed(() => sampleStats(view.value?.samples || []))
const editable = computed(() => isAdmin.value && view.value?.managed === false && canReadPlatformHistory.value)
const model = computed(() => view.value ? { id: view.value.id, public_name: view.value.public_name } : null)
const gapHints = {
  route: '尚未发布路由。先配置渠道、模型和权重，再发布首个版本。',
  price: '无生效的公共默认价，请在「售价版本」配置。价格组单独计价。',
  disabled: '模型已停用，请在「模型与路由」核查启用条件。',
  contract: '当前路由未关联有效商品。请按商品专用流程核查并重新发布。',
  profile: '路由沿用旧能力版本，请核查发布范围。',
  candidates: '没有同时满足启用、隔离与场景证据条件的候选，请检查下方标记。',
  release: '商用绑定的发布证据或凭据覆盖发生变化，请核对发布资格。',
  price_changed: '商品绑定售价已非所属价格范围的当前有效价，请核对合同与定价。',
}
const breakLabels = { quality: '质量', cost: '成本', health: '健康' }
const tier = { '': '未指定', economy: '经济', standard: '标准', premium: '优质' }
const quality = { not_required: '未绑定场景证据', meets_policy: '达到场景门槛', offer_inactive: '商品未生效',
  quality_scope_mismatch: '证据范围不符', quality_evidence_missing: '缺少证据', quality_evidence_withdrawn: '证据已撤回',
  quality_evidence_expired: '证据已过期', quality_below_floor: '未达到门槛' }
const release = { external_blocked: '外部网关未开放商用', not_attached: '未绑定商用证据', withdrawn: '商用证据已撤回',
  coverage_changed: '凭据覆盖已变化', attached: '已绑定商用证据' }
const verdict = { matched: '复算一致', mismatch: '复算不一致', insufficient: '证据不足，无法复算', recorded: '旧版仅有记录' }
const kindLabel: Record<string, string> = { direct: '直连', new_api: 'New API', litellm: 'LiteLLM', sub2api: 'Sub2API', openai_compatible_gateway: '兼容网关' }
const stateLabel: Record<string, string> = { test_active: '测试中', test_candidate: '待测试', withdrawn: '已撤回', retired: '已退役', draft: '草稿', commercial_pending: '商用待审批', commercial_active: '商用生效', rejected: '已拒绝' }
const percent = (bps: number | null) => bps === null ? '未配置' : (bps / 100).toFixed(2) + '%'

async function search(query = '') {
  if (!canReadPlatformHistory.value) return
  const ticket = scope.ticket('search'), current = () => scope.accepts(ticket)
  searching.value = true; searchError.value = ''
  try {
    const result = await request<unknown>('/platform/offer-routing?q=' + encodeURIComponent(query.trim()), 'GET', undefined, undefined, current)
    if (current()) options.value = parseOfferHits(result.data)
  } catch (e) {
    if (current()) { options.value = { items: [], more: false }; searchError.value = errorText(e) }
  } finally { if (current()) searching.value = false }
}
function choose(id: string) {
  if (id !== route.query.model_id) void router.push({ path: '/platform/offer-routing', query: { model_id: id } })
}
async function load() {
  scope.reset(context.value)
  view.value = null; options.value = { items: [], more: false }
  searchError.value = loadError.value = replayError.value = ''
  editor.value = history.value = publication.value = qualifications.value = false
  loading.value = replaying.value = searching.value = false
  page.value = candidatePage.value = 1; selected.value = undefined; steps.value = []
  if (!canReadPlatformHistory.value || route.path !== '/platform/offer-routing') return
  const ticket = scope.ticket('detail'), current = () => scope.accepts(ticket)
  loading.value = true
  try {
    const id = offerSelection(route.query)
    if (!id) {
      await search()
      if (current() && options.value.items.length) {
        await router.replace({ path: route.path, query: { model_id: options.value.items[0].id } })
      }
      return
    }
    void search()
    const data = await request<unknown>(offerRoutingPath(id), 'GET', undefined, undefined, current)
    if (current()) view.value = parseOfferRouting(data.data, id)
  } catch (e) { if (current()) loadError.value = errorText(e) }
  finally { if (current()) loading.value = false }
}
async function replay(row: OfferSample) {
  const active = view.value
  if (!active?.policy || !canReadPlatformHistory.value) return
  const ticket = scope.ticket('replay'), current = () => scope.accepts(ticket)
  selected.value = row; steps.value = []; replaying.value = true; replayError.value = ''
  try {
    const rev = active.policy.revision
    const data = await request<unknown>(offerReplayPath(active.id, rev, row), 'GET', undefined, undefined, current)
    if (current()) steps.value = parseOfferReplay(data.data, active.id, rev, row)
  } catch (e) { if (current()) replayError.value = errorText(e) }
  finally { if (current()) replaying.value = false }
}
watch(context, load, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => scope.reset())
</script>

<template>
  <div class="offer-board" data-testid="offer-routing">
    <PageHeader eyebrow="OFFER & ROUTING" title="商品与路由" description="从客户看到的商品，追溯到当前版本的候选、发布依据和实际选路。">
      <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
    </PageHeader>
    <section v-if="canReadPlatformHistory" class="picker">
      <strong>选择商品</strong>
      <el-select :model-value="view?.id" aria-label="选择商品" filterable remote remote-show-suffix :remote-method="search" :loading="searching"
        placeholder="按模型名称或完整模型 ID 搜索" no-data-text="没有匹配的商品" :teleported="true"
        data-testid="offer-picker" @change="choose" @visible-change="(open: boolean) => { if (open) search() }">
        <el-option v-for="o in options.items" :key="o.id" :value="o.id" :label="o.public_name" />
        <template #label>{{ view?.public_name }}</template>
        <template v-if="options.more" #footer>仅显示前 50 个，请输入更完整的名称</template>
      </el-select>
      <span v-if="view" class="muted">快照于 {{ time(view.as_of) }}</span>
      <router-link to="/platform/catalog">{{ isAdmin ? '管理模型' : '查看模型' }}</router-link>
    </section>
    <ErrorNotice :message="searchError || loadError" @retry="load" />
    <el-alert v-if="!canReadPlatformHistory" type="warning" :closable="false" title="需要平台管理员或只读值班权限" />
    <el-skeleton v-else-if="loading" :rows="6" animated />
    <div v-else-if="view" class="stack" data-testid="offer-detail" :data-model-id="view.id" :data-revision="policy?.revision" :data-managed="view.managed">
      <section class="panel summary">
        <div class="line">
          <div>
            <div class="kicker">{{ contract?.kind === 'branded_dynamic' ? '品牌动态商品' : view.managed ? '受管商品' : '逻辑模型' }} · {{ protocolInfo(view.protocol)?.title }}</div>
            <h2>{{ view.public_name }}</h2>
          </div>
          <div class="actions">
            <el-button v-if="editable" type="primary" data-testid="offer-edit" @click="editor = true">{{ policy ? '编辑候选与路由' : '配置首条路由' }}</el-button>
            <el-button v-if="policy || view.managed" data-testid="offer-history" @click="history = true">路由版本</el-button>
            <el-button v-if="isAdmin" data-testid="offer-publication" @click="publication = true">公开设置</el-button>
          </div>
        </div>
        <div class="metrics">
          <div><span>模型状态</span><strong>{{ view.enabled ? '已启用' : '已停用' }}</strong></div>
          <div><span>公开目录</span><strong>{{ view.public_visible ? (view.enabled ? '公开展示' : '停用隐藏') : '未公开' }}</strong></div>
          <div><span>活动路由</span><strong>{{ policy ? '版本 ' + policy.revision : '未发布' }}</strong></div>
          <div><span>发布意图</span><strong>{{ !policy ? '未设置' : policy.release_intent === 'test_only' ? '仅测试' : '商用发布' }}</strong></div>
        </div>
        <p v-if="view.managed" data-testid="offer-guard" class="guard">路由由商品专用流程管理。普通编辑与历史切换已锁定。{{ contract ? '当前商品状态为' + (stateLabel[contract.state] || contract.state) + '。' : '' }}</p>
        <ul v-if="gaps.length" class="gaps"><li v-for="key in gaps" :key="key">{{ gapHints[key] }}</li></ul>
        <p class="muted note">公开目录、路由发布与供应商资格分别核查。实际派发还需通过客户授权、预算、容量和成本检查。</p>
      </section>

      <div class="pair">
        <section class="panel" data-testid="offer-preview">
          <div class="line"><h3>公开展示预览</h3><router-link to="/platform/prices">售价版本</router-link></div>
          <p class="muted">公共默认售价 · 客户价格组另计</p>
          <div v-if="view.price" class="rates">
            <p>输入 <b>{{ ratePerMillionText(view.price.rates, 'text_input_token') }}</b></p>
            <p>输出 <b>{{ ratePerMillionText(view.price.rates, 'text_output_token') }}</b></p>
          </div>
          <p v-else class="note">暂无生效的公共默认价</p>
          <p v-if="contract" class="note">商品绑定{{ contract.price_source === 'group' ? '价格组' : '公共默认' }}售价 · {{ contract.price_current ? '当前有效' : '待核查' }}</p>
          <div v-if="contract?.disclosure" class="disclosure" data-testid="offer-disclosure">
            <p>{{ contract.disclosure.statement }}</p>
            <p v-for="c in contract.disclosure.candidates" :key="c.upstream_model"><b>{{ c.primary ? '首选' : '备选' }} · {{ c.label }}</b> {{ c.note && !['首选','备选'].includes(c.note) ? c.note : '' }}</p>
            <p v-for="(rule, i) in contract.disclosure.rules" :key="i">{{ rule.when }} → {{ rule.target }}</p>
          </div>
          <p v-else class="muted note">当前版本没有动态商品披露。</p>
          <details>
            <summary>合同版本标识</summary>
            <p>模型 {{ view.id }}</p><p>能力 {{ view.profile_version }}</p>
            <p v-if="view.price">默认价 {{ view.price.id }}</p>
            <p v-if="contract">商品 {{ contract.id }}</p>
            <p v-if="contract">合同售价 {{ contract.price_version_id }}</p>
          </details>
        </section>
        <section class="panel" data-testid="offer-policy">
          <h3>当前策略</h3>
          <template v-if="policy">
            <p class="muted">版本 {{ policy.revision }} · {{ time(policy.created_at) }}</p>
            <dl>
              <dt>选路</dt><dd>{{ policy.auto ? '自动评分' : '优先级与权重' }} · {{ policy.cost_mode === 'cost_first' ? '成本优先' : '人工排序' }}</dd>
              <dt>质量与降档</dt><dd>{{ tier[policy.quality_floor] }} · {{ policy.degradation ? '允许降档' : '禁止降档' }}</dd>
              <dt>会话粘性</dt><dd>{{ policy.stickiness?.enabled ? policy.stickiness.max_age_s + ' 秒' : '关闭' }}</dd>
              <template v-if="policy.stickiness?.enabled && policy.stickiness.break_on.length">
                <dt>粘性解除条件</dt><dd>{{ policy.stickiness.break_on.map(reason => breakLabels[reason]).join('、') }}</dd>
              </template>
              <dt>熔断</dt><dd>{{ policy.failure_threshold ? policy.failure_threshold + ' 次失败 / ' + (policy.open_ms / 1000) + ' 秒，半开 ' + policy.half_open_tokens + ' 个名额' : '未配置' }}</dd>
              <dt>响应缓存</dt><dd>{{ policy.cache_ttl_seconds ? policy.cache_ttl_seconds + ' 秒' : '关闭' }}</dd>
              <dt>成本未知</dt><dd>{{ policy.unknown_cost === 'deny' || contract ? '拒绝' : '允许' }}</dd>
              <dt>路由毛利率下限</dt><dd>{{ percent(policy.margin_bps) }}</dd>
              <template v-if="contract"><dt>商品毛利率下限</dt><dd>{{ percent(contract.margin) }}</dd></template>
            </dl>
            <p v-if="contract" class="guard">{{ taskClassLabel(contract.task) }} · 最多 {{ contract.maxAttempts }} 次外层尝试 · 最大转发深度 {{ contract.relayDepth }} · 按预占全额结算</p>
          </template>
          <p v-else class="muted">发布路由后，这里会显示生效的策略与版本。</p>
        </section>
      </div>
      <section class="panel" data-testid="offer-candidates">
        <div class="line">
          <h3>候选与证据 · {{ view.candidates.length }}</h3>
          <el-button v-if="isAdmin" link type="primary" data-testid="offer-qualification" @click="qualifications = true">查看发布资格</el-button>
        </div>
        <p v-if="contract" class="guard">场景质量 · {{ contract.suite }} / {{ contract.metric }} {{ contract.direction === 'higher_is_better' ? '≥' : '≤' }} {{ contract.threshold / 1000000 }} · 置信下限 {{ contract.minLower / 1000000 }} · 最少 {{ contract.minSamples }} 个样本 · 最长 {{ contract.maxAge % 3600 === 0 ? contract.maxAge / 3600 + ' 小时' : contract.maxAge + ' 秒' }}</p>
        <p v-else class="muted">档位描述模型能力。商用发布需独立资格证据及完整凭据覆盖。</p>
        <div v-for="b in view.candidates.slice((candidatePage-1)*8, candidatePage*8)" :key="b.id" class="candidate" data-testid="offer-candidate">
          <div><b>{{ b.upstream_model }}</b><p>{{ b.channel }} · {{ kindLabel[b.kind] || b.kind }}</p><p :title="b.version_id">{{ b.current ? '当前渠道版本' : '沿用旧版' }} · {{ shortId(b.version_id) }}</p></div>
          <div><b>{{ tier[b.tier] }}档 · 优先级 {{ b.priority }}</b><p>权重 {{ b.weight }} · 并发上限 {{ b.max_inflight }}</p></div>
          <div><b :class="{ attention: b.quality !== 'meets_policy' && b.quality !== 'not_required' }">{{ quality[b.quality] }}</b>
            <p v-if="b.score !== null">得分 {{ b.score / 1000000 }} · {{ b.samples }} 个样本</p>
            <p v-if="b.bound !== null">{{ contract?.direction === 'higher_is_better' ? '置信下界' : '保守上界' }} {{ b.bound / 1000000 }}</p>
            <p v-if="b.valid_until">有效期至 {{ time(b.valid_until) }}</p>
          </div>
          <div><b :class="{ attention: !b.enabled || b.isolated }">{{ b.isolated ? '已隔离' : b.enabled ? '已启用' : '停用或无可用凭据' }}</b><p>{{ release[b.release] }}</p></div>
        </div>
        <el-pagination v-if="view.candidates.length > 8" v-model:current-page="candidatePage" layout="prev, pager, next" :page-size="8" :pager-count="5" :total="view.candidates.length" small />
        <p v-if="!view.candidates.length" class="note">暂无候选。请先在<router-link to="/platform/channels">上游渠道</router-link>准备可用版本，再配置路由。</p>
      </section>
      <section class="panel" data-testid="offer-samples">
        <h3>实际选路 · 最近 24 小时</h3>
        <p class="muted">当前路由版本最近 {{ view.samples.length }} 个已记录文本请求，最多显示 50 个。请求结果与收费状态分别统计。下列模型来自平台尝试记录，外部网关内部选路需另有执行证据。</p>
        <template v-if="view.samples.length">
          <div class="metrics">
            <div><span>成功 / 失败</span><strong>{{ stats.succeeded }} / {{ stats.failed }}</strong></div>
            <div><span>多次尝试 / 无尝试</span><strong>{{ stats.multi }} / {{ stats.none }}</strong></div>
            <div><span>粘性命中 / 降档</span><strong>{{ stats.sticky }} / {{ stats.degraded }}</strong></div>
            <div><span>收费待核对</span><strong>{{ stats.pending }}</strong></div>
          </div>
          <div v-for="s in view.samples.slice((page-1)*8, page*8)" :key="s.tenant_id+s.id" class="sample" :data-request="s.id">
            <div>
              <router-link v-if="isAdmin" :to="textRequestLookupLink({ tenant_id: s.tenant_id, request_id: s.id })!" :title="s.id">{{ shortId(s.id) }}</router-link>
              <span v-else :title="s.id">{{ shortId(s.id) }}</span>
              <p>{{ time(s.created_at) }}</p>
            </div>
            <div><b>{{ s.attempts.join(' → ') || '无上游尝试' }}</b><p v-if="s.sticky || s.degraded">{{ s.sticky ? '命中会话粘性' : '' }} {{ s.degraded ? '发生降档' : '' }}</p></div>
            <span>{{ label(s.status) }} · {{ label(s.billing_status) }}</span>
            <el-button data-testid="offer-replay" @click="replay(s)">只读回放</el-button>
          </div>
          <el-pagination v-if="view.samples.length > 8" v-model:current-page="page" layout="prev, pager, next" :page-size="8" :pager-count="5" :total="view.samples.length" small />
        </template>
        <p v-else class="note">没有符合范围的请求记录。</p>
      </section>
    </div>
    <el-empty v-else-if="!loadError && !searchError" description="还没有可展示的逻辑模型">
      <router-link v-if="isAdmin" to="/platform/catalog">前往发布模型</router-link>
    </el-empty>
    <RouteEditor v-model="editor" :model="model" @saved="load" />
    <RouteRevisions v-model="history" :model="model" @saved="load" />
    <ModelPublicationEditor v-model="publication" :model="model" @saved="load" />
    <ReleaseQualification v-model="qualifications" :model="model" />
    <el-dialog :model-value="!!selected" title="路由决策回放" width="min(660px, 94vw)" destroy-on-close @close="selected = undefined; scope.invalidate('replay')">
      <div v-if="selected" class="replay" data-testid="offer-replay-result">
        <p>{{ selected.id }}</p>
        <p class="muted">使用原请求的策略和候选快照复算，不向上游发送请求。</p>
        <el-skeleton v-if="replaying" animated :rows="3" />
        <ErrorNotice v-else-if="replayError" :message="replayError" @retry="replay(selected)" />
        <p v-else-if="!steps.length" class="note">未记录决策，无法复算。</p>
        <article v-for="s in steps" :key="s.sequence" :data-verdict="s.verdict">
          <div class="line"><b>第 {{ s.sequence }} 次决策 · {{ s.algorithm }}</b>
            <el-tag :type="s.verdict === 'matched' ? 'success' : 'warning'">{{ verdict[s.verdict] }}</el-tag>
          </div>
          <p v-for="c in s.candidates" :key="c.version+c.upstream" class="decision">
            <strong v-if="c.selected">选中 · </strong>{{ c.upstream }} · {{ shortId(c.version) }}<br>{{ routeDecisionReason(c.reason) }}
          </p>
        </article>
      </div>
    </el-dialog>
  </div>
</template>

<style scoped>
.offer-board,.stack,.panel,.pair,.replay { min-width:0; overflow-wrap:anywhere; }
.stack,.pair { display:grid; gap:16px; grid-template-columns:minmax(0,1fr); }
.pair { grid-template-columns:repeat(2,minmax(0,1fr)); }
.panel { margin:0; padding:22px; color:#293e54; font-size:14px; line-height:1.65; }
.line,.actions,.picker { display:flex; flex-wrap:wrap; align-items:center; gap:10px; }
.line { justify-content:space-between; }
.line>div,.candidate>div,.sample>div { min-width:0; }
.actions :deep(.el-button) { margin:0; }
.picker { margin:0 0 18px; gap:14px; font-size:13px; }
.picker .el-select { width:min(100%,390px); }
.picker a { margin-left:auto; }
.offer-board a,.kicker,.decision strong { color:#08787b; font-weight:600; }
.offer-board a:hover { text-decoration:underline; }
h2 { font-size:23px; letter-spacing:-.4px; }
h3 { font-size:17px; margin-bottom:4px; }
.kicker,.muted,.candidate p,.sample p,details { font-size:13px; }
.muted,.candidate p,.sample p,details,dt,.metrics span { color:#5c7084; }
.metrics,.candidate,.sample { display:grid; gap:14px; grid-template-columns:repeat(4,minmax(0,1fr)); }
.metrics { background:#f4f8fa; border-radius:10px; padding:16px; margin-top:16px; }
.metrics span,.metrics strong { display:block; }
.metrics span { font-size:12px; }
.metrics strong { font-size:17px; margin-top:3px; }
.note,.guard,.gaps,details,.rates,.disclosure,dl,.replay article { margin-top:14px; }
.guard,.gaps { padding:12px 15px; border-radius:8px; background:#edf7f6; color:#155c5e; }
.gaps { background:#fff7e9; color:#855315; padding-left:30px; }
.rates p { display:flex; gap:8px; flex-wrap:wrap; justify-content:space-between; }
details summary { cursor:pointer; font-weight:600; }
dl { display:grid; grid-template-columns:auto minmax(0,1fr); gap:6px 14px; margin-bottom:0; }
dd { margin:0; text-align:right; }
.candidate,.sample,.decision { border-top:1px solid #e1e9ee; padding:14px 0; margin-top:10px; }
.sample { grid-template-columns:1fr 1.2fr 1fr auto; align-items:center; }
.attention { color:#96570d; }
.replay { line-height:1.7; }
.replay article { padding:14px; background:#f4f8fa; border-radius:8px; }
.decision { padding:8px 0 0; }
@media(max-width:1060px) {
  .pair { grid-template-columns:minmax(0,1fr); }
  .candidate,.sample { grid-template-columns:repeat(2,minmax(0,1fr)); }
}
@media(max-width:650px) {
  .panel { padding:16px; }
  .metrics { grid-template-columns:repeat(2,minmax(0,1fr)); }
  .candidate,.sample { grid-template-columns:minmax(0,1fr); gap:8px; }
  .picker a { margin:0; }
  .sample button { justify-self:start; }
}
</style>
