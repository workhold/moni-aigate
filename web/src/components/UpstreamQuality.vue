<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { integer, shortId, time } from '../format'
import { canReadPlatformHistory as allowed, isAdmin, session } from '../session'
import { gatewayImpactWindows, type GatewayImpactWindow } from '../gateway-request-impact'
import { createUpstreamQualityReader, hasQualityPreset, qualityPreset, type QualityWindow, formatQualityMoney, qualityAttemptTarget, qualityRate, sortQualityRows } from '../upstream-quality'
import type { ChannelAttemptFilters } from '../channel-request-history'
import type { ProbeHistoryChannel } from '../gateway-probe-history'
import ChannelRequestHistory from './ChannelRequestHistory.vue'
import ErrorNotice from './ErrorNotice.vue'
import { useRoute, useRouter } from 'vue-router'

const props = defineProps<{ initialWindow: GatewayImpactWindow }>()
const router = useRouter(), route = useRoute()
const windows = { '5m': '5 分钟', '10m': '10 分钟', '15m': '15 分钟', '1h': '1 小时', '24h': '24 小时', '7d': '7 天' }
const kinds = { direct: '直连', new_api: 'New API', sub2api: 'Sub2API', openai_compatible_gateway: '兼容网关', litellm: 'LiteLLM' }
const sorts = { failed: '失败最多', attempts: '尝试最多', success_rate: '成功率最低', p95_ms: '首内容最慢', pending: '待核对最多' }
const reader = createUpstreamQualityReader()
const state = shallowRef(reader.snapshot())
const reading = computed(() => state.value.data)
type Reading = NonNullable<typeof reading.value>
type Channel = Reading['channels'][number]
type Stats = Reading['summary']
const range = ref<QualityWindow>(props.initialWindow)
const version = ref('')
const pinnedEnd = ref('')
const presetError = ref('')
const kind = ref<keyof typeof kinds | ''>('')
const channel = ref(''), model = ref(''), draftModel = ref(''), until = ref('')
const channels = shallowRef<Channel[]>([])
const selectedList = ref<'channels' | 'models'>('channels')
const sort = ref<keyof typeof sorts>('failed')
const page = ref(1)
const open = ref(false)
const historyChannel = shallowRef<ProbeHistoryChannel | null>(null)
const historyFilters = shallowRef<ChannelAttemptFilters>()
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const choices = computed(() => [...new Map(channels.value.filter(row => !kind.value || row.channel_kind === kind.value).map(row => [row.channel_id, row.channel_name])).entries()])
const rows = computed(() => {
  const data = reading.value
  if (!data) return []
  const order = sort.value === 'success_rate' ? 'asc' : 'desc'
  if (selectedList.value === 'models') return sortQualityRows(data.models, sort.value, order)
  return sortQualityRows(data.channels, sort.value, order)
})
const visible = computed(() => rows.value.slice((page.value - 1) * 50, page.value * 50))
const summary = computed(() => reading.value?.summary)
const loading = computed(() => state.value.loading)

function rate(stats: Stats) {
  const value = qualityRate(stats).percentage
  return value === null ? '—' : `${value.toFixed(2)}%`
}
function latency(stats: Stats) {
  return stats.p95_ms === null ? '—' : `${stats.p95_ms.toLocaleString('zh-CN', { maximumFractionDigits: 2 })} ms`
}
function costs(stats: Stats) {
  return (['CNY', 'USD'] as const).filter(currency => stats.costs[currency] !== undefined)
    .map(currency => `${currency} ${formatQualityMoney(stats.costs[currency], currency)}`)
}
async function load(fresh = false) {
  if (!allowed.value || presetError.value) return
  open.value = false
  page.value = 1
  if (fresh) until.value = pinnedEnd.value
  const pending = reader.load({ window: range.value, ...(until.value && { to: until.value }),
    ...(version.value && { version_id: version.value }), ...(kind.value && { channel_kind: kind.value }), ...(channel.value && { channel_id: channel.value }), ...(model.value && { model: model.value }) })
  state.value = reader.snapshot()
  await pending
  state.value = reader.snapshot()
  if (!reading.value) return
  until.value = reading.value.to
  if (!channels.value.length || (!channel.value && !model.value && !kind.value)) channels.value = reading.value.channels
}
function changeRange(value: GatewayImpactWindow) {
  range.value = value
  void load(true)
}
function filterModel(name: string) {
  selectedList.value = 'channels'
  draftModel.value = name
  model.value = name
  void load()
}
function reset() {
  if (hasQualityPreset(route.query)) {
    void router.replace({ path: route.path, query: { tab: 'upstream' } })
    return
  }
  kind.value = ''
  channel.value = ''
  draftModel.value = ''
  model.value = ''
  selectedList.value = 'channels'
  sort.value = 'failed'
  void load(true)
}
function drill(row: Channel, status: ChannelAttemptFilters['status']) {
  if (!reading.value) return
  const target = qualityAttemptTarget(row, reading.value, model.value, status)
  historyChannel.value = target.channel
  historyFilters.value = target.filters
  open.value = true
}
function alertRule(row: Channel) {
  void router.push({ path: '/platform/alerts', query: { kind: 'upstream_success_low', scope_id: row.version_id, ...(model.value && { model: model.value }) } })
}
watch([sort, selectedList], () => { page.value = 1 })
watch([allowed, () => session.me?.user.id, () => session.me?.tenant?.id, () => session.me?.csrf_token], () => {
  reader.reset()
  state.value = reader.snapshot()
  open.value = false
  historyChannel.value = null
  historyFilters.value = undefined
  channels.value = []
  kind.value = ''
  version.value = ''
  channel.value = ''
  model.value = draftModel.value = ''
  pinnedEnd.value = ''
  presetError.value = ''
  selectedList.value = 'channels'
  sort.value = 'failed'
  if (!allowed.value) return
  range.value = props.initialWindow
  if (hasQualityPreset(route.query)) {
    try {
      const preset = qualityPreset(route.query)
      version.value = preset.version_id ?? ''
      range.value = preset.window
      channel.value = preset.channel_id ?? ''
      draftModel.value = model.value = preset.model ?? ''
      pinnedEnd.value = preset.to ?? ''
    } catch {
      presetError.value = '定位链接无效，请返回告警详情重新打开，或重置筛选。'
      return
    }
  }
  void load(true)
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => reader.dispose())
defineExpose({ loading, refresh: () => load(true) })
</script>

<template>
  <div class="quality" v-if="allowed">
    <div v-if="presetError" role="alert" class="toolbar">
      {{ presetError }} <button class="link" @click="reset">重置筛选</button>
    </div>
    <div v-else-if="version" class="toolbar alert-scope" data-testid="quality-alert-scope">
      <div>
        <strong>{{ pinnedEnd ? '首次触发窗口' : '告警规则' }} · {{ windows[range] }}</strong>
        <span>{{ model }}</span>
        <span class="mono">版本 {{ version }}</span>
        <small v-if="pinnedEnd">按当前记录重算，迟到的用量和结算可能使结果与告警样本有差异。</small>
      </div>
      <button class="link" @click="reset">解除定位</button>
    </div>
    <div v-else class="toolbar">
      <div class="windows" role="group" aria-label="上游质量窗口">
        <button v-for="value in gatewayImpactWindows" :key="value" :aria-pressed="range === value" :data-testid="`quality-${value}`" @click="changeRange(value)">{{ windows[value] }}</button>
      </div>
      <select aria-label="渠道类型" v-model="kind" @change="channel = ''; load()">
        <option value="">全部类型</option><option v-for="(title, key) in kinds" :key="key" :value="key">{{ title }}</option>
      </select>
      <select aria-label="筛选渠道" v-model="channel" @change="load()">
        <option value="">全部渠道</option><option v-for="[id, name] in choices" :key="id" :value="id">{{ name }}</option>
      </select>
      <form class="model-filter" @submit.prevent="filterModel(draftModel)">
        <input name="model" v-model="draftModel" aria-label="精确上游模型" placeholder="完整上游模型名" maxlength="200" />
        <button>筛选</button>
      </form>
      <button class="link" @click="reset">重置</button>
    </div>
    <ErrorNotice :message="state.error" @retry="load()" />
    <el-skeleton v-if="loading" :rows="7" animated />
    <section v-else-if="reading && summary" data-testid="upstream-quality" :data-version="version" :data-window="reading.window" :data-model="model" :data-from="reading.from" :data-to="reading.to">
      <p class="coverage">尝试创建时间 {{ time(reading.from) }} 至 {{ time(reading.to) }} · {{ timezone }} · 读取于 {{ time(reading.observed_at) }}<span v-if="model"> · 模型 {{ model }}</span></p>
      <div class="metric-grid">
        <article class="metric-card"><span>上游尝试</span><strong data-testid="quality-attempts">{{ integer(summary.attempts) }}</strong><small>涉及 {{ integer(summary.requests) }} 个请求 · 回退成功 {{ integer(summary.fallback_requests) }}</small></article>
        <article class="metric-card"><span>协议成功率</span><strong class="success">{{ rate(summary) }}</strong><small>完成 {{ integer(summary.completed) }} / 已判定 {{ integer(qualityRate(summary).denominator) }} · 失败 {{ integer(summary.failed) }}</small></article>
        <article class="metric-card"><span>流式首内容 P95</span><strong>{{ latency(summary) }}</strong><small>{{ integer(summary.latency_samples) }} 个有效样本 / {{ integer(summary.streams) }} 次流式尝试</small></article>
        <article class="metric-card"><span>供应商 Token</span><strong class="token-count">{{ integer(summary.input_tokens) }} 进 · {{ integer(summary.output_tokens) }} 出</strong><small>确认 {{ integer(summary.usage_samples) }} 次 · 用量缺口 {{ integer(summary.usage_gaps) }} 次</small></article>
      </div>
      <div class="totals">
        <span>已知采购成本</span><b v-for="amount in costs(summary)" :key="amount">{{ amount }}</b><b v-if="!costs(summary).length">—</b>
        <span>未知成本 {{ integer(summary.unknown_costs) }} 项</span><span>待核对 {{ integer(summary.pending) }} 次</span>
        <span>取消 {{ integer(summary.cancelled) }} · 未发出 {{ integer(summary.not_sent) }} · 未判定 {{ integer(summary.unknown) }}</span>
      </div>
      <section class="panel">
        <header class="panel-header">
          <div class="ranks" role="group" aria-label="排行维度">
            <button data-testid="quality-channels" :aria-pressed="selectedList === 'channels'" @click="selectedList = 'channels'">渠道版本排行</button>
            <button data-testid="quality-models" :aria-pressed="selectedList === 'models'" @click="selectedList = 'models'">模型成功率</button>
          </div>
          <select v-model="sort" aria-label="排行排序"><option v-for="(title, key) in sorts" :key="key" :value="key">{{ title }}</option></select>
        </header>
        <el-empty v-if="!rows.length" :image-size="60" description="所选范围暂无记录" />
        <div v-else class="ranking">
          <div class="quality-row headings"><span>{{ selectedList === 'channels' ? '渠道 / 版本' : '精确上游模型' }}</span><span>尝试</span><span>成功率</span><span>流式 P95</span><span>失败 / 待核对</span><span>Token 进 / 出</span><span>采购成本</span></div>
          <article v-for="(row, index) in visible" :key="'version_id' in row ? row.version_id : row.upstream_model" class="quality-row"
            :data-version="'version_id' in row ? row.version_id : undefined" :data-model="'upstream_model' in row ? row.upstream_model : undefined"
            :data-testid="'version_id' in row ? 'quality-channel' : 'quality-model'">
            <div class="row-name">
              <span class="rank">{{ (page - 1) * 50 + index + 1 }}</span>
              <div v-if="'version_id' in row"><b>{{ row.channel_name }}</b>
                <small>{{ kinds[row.channel_kind] }} · {{ row.current_version === row.version_id ? '当前' : '历史' }}</small>
                <small class="mono" :title="row.version_id">{{ shortId(row.version_id) }}</small>
              </div>
              <button v-else class="link" data-testid="quality-pick-model" @click="filterModel(row.upstream_model)">{{ row.upstream_model }}</button>
            </div>
            <div data-label="尝试"><button v-if="'version_id' in row" class="link" data-testid="quality-drill-all" @click="drill(row, '')">{{ integer(row.stats.attempts) }} 次</button>
              <span v-else>{{ integer(row.stats.attempts) }}</span><small>回退成功 {{ integer(row.stats.fallback_requests) }}</small></div>
            <div data-label="成功率"><b>{{ rate(row.stats) }}</b><small>{{ integer(row.stats.completed) }} / {{ integer(qualityRate(row.stats).denominator) }}</small></div>
            <div data-label="流式 P95">{{ latency(row.stats) }}<small>{{ integer(row.stats.latency_samples) }} / {{ integer(row.stats.streams) }} 样本</small></div>
            <div data-label="失败 / 待核对" class="problems">
              <template v-if="'version_id' in row">
                <button class="link fail" :disabled="!row.stats.failed" data-testid="quality-drill-failed" @click="drill(row, 'quality_failed')">失败 {{ integer(row.stats.failed) }}</button>
                <button class="link pending" :disabled="!row.stats.pending" data-testid="quality-drill-pending" @click="drill(row, 'pending')">待核对 {{ integer(row.stats.pending) }}</button>
                <button v-if="isAdmin" class="link" data-testid="quality-alert-rule" @click="alertRule(row)">配置告警</button>
              </template>
              <span v-else>{{ integer(row.stats.failed) }} / {{ integer(row.stats.pending) }}</span>
            </div>
            <div data-label="Token 进 / 出">{{ integer(row.stats.input_tokens) }} / {{ integer(row.stats.output_tokens) }}<small>缺口 {{ integer(row.stats.usage_gaps) }} 次</small></div>
            <div data-label="采购成本"><span v-for="amount in costs(row.stats)" :key="amount" class="money">{{ amount }}</span><span v-if="!costs(row.stats).length">—</span><small>未知 {{ integer(row.stats.unknown_costs) }} 项</small></div>
          </article>
        </div>
        <div class="pager" v-if="rows.length > 50"><button :disabled="page === 1" @click="page--">上一页</button>{{ page }} / {{ Math.ceil(rows.length / 50) }}<button :disabled="page * 50 >= rows.length" @click="page++">下一页</button></div>
      </section>
      <p class="note">{{ selectedList === 'channels' ? '点击尝试、失败或待核对数字查看调用记录。' : '点击模型名查看该模型的渠道版本排行。' }}成功率只计已完成与失败的尝试。流式首内容从尝试创建算到首次写出，满 50 个样本显示 P95。</p>
      <p class="note">Token 仅累计供应商确认的数量。采购成本含合同暂估和账单确认值，按原币统计。待核对涵盖收费、派发或成本异常，可能与失败重叠。</p>
    </section>
    <ChannelRequestHistory v-model="open" :channel="historyChannel" :initial-filters="historyFilters" />
  </div>
</template>

<style scoped>
.alert-scope { justify-content:space-between; background:#edf5f6; padding:14px 18px; border-radius:9px; }
.alert-scope > div { display:grid; gap:5px; min-width:0; overflow-wrap:anywhere; }
.alert-scope strong { font-size:15px; }
.alert-scope .mono, .alert-scope small { color:#436068; font-size:13px; }
.quality { font-size: 13px; font-variant-numeric: tabular-nums; }
.toolbar,.windows,.ranks,.totals,.model-filter,.pager,.row-name { display:flex; align-items:center; gap:10px; }
.toolbar,.totals,.panel-header { flex-wrap:wrap; }
.toolbar { margin-bottom:14px; }.windows,.model-filter { background:white; border:1px solid #dce5ea; border-radius:9px; padding:3px; gap:2px; }
button,select,input { color:#415d71; border:0; border-radius:6px; padding:9px 10px; background:white; min-width:0; font:inherit; }
select { border:1px solid #dce5ea; max-width:185px; cursor:pointer; }.model-filter input { width:150px; }.model-filter button { color:#116f70; font-weight:600; }
.windows [aria-pressed=true] { background:#116f70; color:white; }.link { color:#087775; background:transparent; padding:4px 0; text-align:left; overflow-wrap:anywhere; }
.link:hover:not(:disabled) { text-decoration:underline; }.fail { color:#bd3d45; }.pending { color:#975f0b; }button:disabled { color:#758497; cursor:default; }
.ranks button { padding:6px 0; border-radius:0; border-bottom:2px solid transparent; font-weight:600; }.ranks button[aria-pressed=true] { color:#116f70; border-color:currentColor; }
.coverage,.note,small { color:#60768b; line-height:1.7; font-size:12px; }.coverage { margin:0 0 16px; overflow-wrap:anywhere; }
.metric-card { display:flex; flex-direction:column; justify-content:space-between; gap:12px; overflow-wrap:anywhere; }
.metric-grid { margin-bottom:14px; }strong { font-size:clamp(22px,2vw,30px); font-weight:600; }.token-count { font-size:20px; }.success { color:#087775; }
.totals { padding:14px 18px; background:#edf5f6; border-radius:9px; margin-bottom:20px; color:#42606e; gap:12px 20px; overflow-wrap:anywhere; }
.panel-header { padding:14px 18px; }.quality-row { display:grid; align-items:center; gap:12px; padding:16px 18px; grid-template-columns:1.75fr .85fr .95fr 1fr 1fr 1.12fr 1.28fr; }
.quality-row + .quality-row { border-top:1px solid #e9eff4; }.quality-row>div,.row-name>div { min-width:0; overflow-wrap:anywhere; }
.headings { background:#f7f9fb; color:#61758a; font-size:12px; padding-block:11px; }.rank { color:#75899d; }.problems button,small,.money { display:block; }
.money { font-size:12px; }.pager { justify-content:flex-end; padding:12px; }.pager button { border:1px solid #dce5ea; }
@media(max-width:1120px) {
  .quality-row { grid-template-columns:repeat(3,minmax(0,1fr)); align-items:start; gap:14px; }.row-name { grid-column:1/-1; }.headings { display:none; }
  .quality-row [data-label]::before { content:attr(data-label); display:block; color:#61758a; font-size:11px; margin-bottom:4px; }
}
@media(max-width:620px) {
  .quality-row { grid-template-columns:repeat(2,minmax(0,1fr)); }.windows { width:100%; }.windows button { flex:1; padding-inline:2px; }
  .toolbar select { max-width:calc(50% - 5px); width:100%; }.model-filter { flex:1; min-width:0; }.model-filter input { flex:1; width:0; }
  .ranks { gap:16px; }.panel-header select { flex:1; }.token-count {font-size:16px;}.money { font-size:11px; }
}
</style>
