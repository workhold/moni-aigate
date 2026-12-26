<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { hasQualityPreset } from '../upstream-quality'
import { Refresh } from '@element-plus/icons-vue'
import PageHeader from '../components/PageHeader.vue'
import ErrorNotice from '../components/ErrorNotice.vue'
import UpstreamQuality from '../components/UpstreamQuality.vue'
import { createGatewayImpactReader, gatewayImpactWindows, serviceCompletion } from '../gateway-request-impact'
import type { GatewayImpactWindow } from '../gateway-request-impact'
import { integer, time } from '../format'
import { canReadPlatformHistory as allowed, session } from '../session'

const windows = { '15m': '15 分钟', '1h': '1 小时', '24h': '24 小时', '7d': '7 天' }
const outcomes = [
  ['completed', '完整写出', '#15847c'], ['rejected', '入口拒绝', '#d59531'], ['failed', '处理失败', '#d35757'],
  ['cancelled', '已取消', '#8295b3'], ['in_progress', '进行中', '#4288ce'], ['unknown', '未判定', '#a98aac'],
] as const
const breakdowns = [
  { label: '入口拒绝', count: 'rejected', fields: [['auth_rejected', '鉴权与权限'], ['limited', '速率或并发限制'], ['budget_rejected', '余额或预算不足'], ['invalid_request', '其他请求错误']] },
  { label: '处理失败', count: 'failed', fields: [['no_channel', '无可用渠道'], ['timeout', '超时'], ['write_failed', '本地写出失败'], ['stream_failed', '流式中断'], ['billing_pending', '收费待核对中断'], ['upstream_failed', '上游调用失败'], ['platform_failed', '平台处理失败']] },
  { label: '处理路径', count: null, fields: [['without_attempt', '无上游尝试（不含缓存）'], ['not_sent', '已建尝试但确认未发出'], ['cache_hits', '缓存命中'], ['protocol_completed', '上游协议完成'], ['fallback_completed', '回退后完整写出']] },
] as const
const reader = createGatewayImpactReader()
const route = useRoute(), router = useRouter()
const page = computed(() => route.query.tab === 'upstream' || hasQualityPreset(route.query) ? 'upstream' : 'entry')
function selectPage(next: 'entry' | 'upstream') {
  if (next !== page.value) void router.replace({ path: route.path, query: next === 'upstream' ? { tab: next } : {} })
}
const upstream = ref<InstanceType<typeof UpstreamQuality>>()
const state = shallowRef(reader.snapshot())
const data = computed(() => state.value.data)
const selected = ref<number | null>(null)
const point = computed(() => selected.value === null ? null : data.value?.series[selected.value])
const peak = computed(() => Math.max(1, ...data.value?.series.map(row => row.total) ?? []))
const completion = computed(() => data.value && serviceCompletion(data.value.summary))
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const shortTime = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false })

async function load(window: GatewayImpactWindow = state.value.window) {
  if (!allowed.value) return
  selected.value = null
  const pending = reader.load(window)
  state.value = reader.snapshot()
  await pending
  state.value = reader.snapshot()
}
watch([allowed, () => session.me?.user.id, () => session.me?.tenant?.id, () => session.me?.csrf_token], () => {
  reader.reset()
  state.value = reader.snapshot()
  if (allowed.value && page.value === 'entry') void load('24h')
}, { immediate: true, flush: 'sync' })
watch(page, next => {
  if (route.path === '/platform/gateway-monitor' && next === 'entry') void load()
})
onBeforeUnmount(() => reader.dispose())
</script>

<template>
  <div v-if="allowed" class="gateway-monitor">
    <PageHeader eyebrow="GATEWAY MONITOR" title="网关监控" :description="page === 'entry' ? '查看文本请求从进入网关到本地响应写出的处理结果。每次请求只计一次，包含鉴权前拒绝。' : '按实际渠道版本和上游模型查看文本尝试。每次回退单独计数，外部网关仅统计 aigate 发出的这一跳。'">
      <el-button v-if="page === 'entry'" data-testid="gateway-impact-refresh" :icon="Refresh" :loading="state.loading" @click="load()">刷新</el-button>
      <el-button v-else data-testid="quality-refresh" :icon="Refresh" :loading="upstream?.loading" @click="upstream?.refresh()">刷新</el-button>
    </PageHeader>
    <div role="group" class="monitor-pages" aria-label="监控视角">
      <button :aria-pressed="page === 'entry'" @click="selectPage('entry')">请求入口</button>
      <button data-testid="quality-tab" :aria-pressed="page === 'upstream'" @click="selectPage('upstream')">上游质量</button>
    </div>
    <UpstreamQuality v-if="page === 'upstream'" :key="route.fullPath" ref="upstream" :initial-window="state.window" />
    <template v-else>
    <div class="controls">
      <div class="ranges" role="group" aria-label="统计窗口">
        <button v-for="window in gatewayImpactWindows" :key="window" :aria-pressed="state.window === window"
          :data-testid="`gateway-impact-${window}`" @click="load(window)">{{ windows[window] }}</button>
      </div>
      <span>本实例重启后重新累计 · {{ timezone }}</span>
    </div>
    <ErrorNotice :message="state.error" @retry="load()" />
    <el-skeleton v-if="state.loading && !data" :rows="6" animated />
    <section v-if="data && completion" data-testid="gateway-impact" :data-window="data.window" :data-observed-at="data.observed_at" :aria-busy="state.loading">
      <div class="coverage">{{ state.error ? '上次成功读取' : '实际覆盖' }}　{{ time(data.from) }} 至 {{ time(data.observed_at) }}</div>
      <div class="metric-grid">
        <div class="metric-card"><span>入口请求</span><strong data-testid="gateway-impact-total">{{ integer(data.summary.total) }}</strong><small>进行中 {{ integer(data.summary.in_progress) }} · 已取消 {{ integer(data.summary.cancelled) }}</small></div>
        <div class="metric-card"><span>本地完整写出率</span><strong class="success">{{ completion.percentage === null ? '—' : completion.percentage.toFixed(2) + '%' }}</strong><small>写完 {{ integer(completion.completed) }} / 已判定 {{ integer(completion.denominator) }}</small></div>
        <div class="metric-card"><span>入口拒绝</span><strong :class="{ warn: data.summary.rejected }">{{ integer(data.summary.rejected) }}</strong><small>其中限流 {{ integer(data.summary.limited) }}</small></div>
        <div class="metric-card"><span>处理失败</span><strong :class="{ danger: data.summary.failed }">{{ integer(data.summary.failed) }}</strong><small>无可用渠道 {{ integer(data.summary.no_channel) }}</small></div>
      </div>
      <section class="panel">
        <header class="panel-header">
          <h2 class="panel-title">入口请求趋势</h2>
          <span class="muted">每 {{ data.bucket_seconds / 60 }} 分钟汇总</span>
        </header>
        <div class="panel-body">
          <div v-if="data.summary.total" class="plot" aria-label="按到达时间统计，选择时间段查看明细">
            <button v-for="(row, index) in data.series" :key="row.from" :aria-pressed="selected === index" :title="`${time(row.from)} 至 ${time(row.to)} · ${row.total} 次`"
              :aria-label="`${time(row.from)} 起 ${row.total} 次请求`" @click="selected = selected === index ? null : index">
              <span v-for="[field, , color] in outcomes" :key="field" :style="{ background: color, height: `${row[field] / peak * 100}%` }" />
            </button>
          </div>
          <div v-if="data.summary.total" class="axis"><span>{{ shortTime.format(new Date(data.from)) }}</span><span>{{ shortTime.format(new Date(data.observed_at)) }}</span></div>
          <p v-else class="empty">实际覆盖时段内暂无文本请求</p>
          <div class="selection"><span>{{ point ? `${time(point.from)} 至 ${time(point.to)}` : '全部时段' }} · {{ integer((point || data.summary).total) }} 次</span>
            <el-button v-if="point" link type="primary" @click="selected = null">全部时段</el-button>
          </div>
          <div class="legend" aria-live="polite"><span v-for="[field, title, color] in outcomes" :key="field"><i :style="{ background: color }" />{{ title }} <b>{{ integer((point || data.summary)[field]) }}</b></span></div>
          <p class="note">写出率按完整写出、入口拒绝和处理失败计算。流式响应需完整写出终帧。本地写完无法确认客户端已收到。</p>
        </div>
      </section>
      <div class="breakdowns">
        <section v-for="group in breakdowns" :key="group.label" class="panel">
          <header class="panel-header"><h2 class="panel-title">{{ group.label }}</h2><span>{{ group.count ? integer(data.summary[group.count]) + ' 次' : '可重叠' }}</span></header>
          <dl class="panel-body"><div v-for="[field, title] in group.fields" :key="field"><dt>{{ title }}</dt><dd>{{ integer(data.summary[field]) }}</dd></div></dl>
        </section>
      </div>
      <p class="note">原因与路径按全部时段统计。收费待核对中断记录响应时的结果，最新结算状态可在运营与成本报表中查单。实例开始统计于 {{ time(data.started_at) }}。</p>
    </section>
    </template>
  </div>
</template>

<style scoped>
.gateway-monitor { font-size: 13px; font-variant-numeric: tabular-nums; }
.monitor-pages { display: flex; gap: 22px; margin-bottom: 18px; border-bottom: 1px solid #dce5ea; }
.monitor-pages button { padding: 4px 2px 11px; color: #5d7286; background: transparent; border: 0; border-bottom: 2px solid transparent; }
.monitor-pages button[aria-pressed=true] { color: #116f70; font-weight: 600; border-color: currentColor; }
.controls,.axis,.selection,dl div { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.controls,.selection,.legend { flex-wrap: wrap; }
.controls,.coverage,.axis,.note,.panel-header span,small { font-size: 12px; color: #62768c; line-height: 1.7; }
.ranges { display: flex; padding: 3px; border: 1px solid #dce5ea; background: white; border-radius: 9px; }
.ranges button { border: 0; background: transparent; border-radius: 6px; padding: 8px 15px; color: #475d70; }
.ranges button[aria-pressed=true] { background: #116f70; color: white; }
.coverage { margin: 12px 0 18px; }
.metric-card { display: flex; flex-direction: column; justify-content: space-between; gap: 10px; overflow-wrap: anywhere; }
strong { font-size: clamp(23px, 2.2vw, 32px); font-weight: 600; }
.success { color: #11776e; }.warn { color: #a2640c; }.danger { color: #bf4343; }
.plot { height: 146px; display: flex; gap: 4px; border-bottom: 1px solid #d9e4ee; background: repeating-linear-gradient(to bottom,#ecf1f6 0 1px,transparent 1px 25%); }
.plot button { flex: 1; display: flex; flex-direction: column-reverse; align-items: center; background: transparent; padding: 0; border: 0; min-width: 0; }
.plot button:hover,.plot button[aria-pressed=true] { background: #eaf4f6; outline: 1px solid #87bbc1; }
.plot button span { width: min(88%, 56px); }
.axis { margin-top: 7px; }.selection { margin: 18px 0 12px; }.empty { text-align: center; color: #6b7d90; padding: 32px 0; }
.legend,.legend span { display: flex; gap: 7px; align-items: center; }.legend { gap: 12px 25px; }
.legend i { width: 9px; height: 9px; border-radius: 2px; }.legend b { font-weight: 600; }
.note { margin-top: 16px; }.breakdowns { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 15px; }
.breakdowns .panel { margin: 0; }dl { margin: 0; }dl div + div { margin-top: 16px; }dt { color: #51677e; }dd { margin: 0; font-weight: 600; overflow-wrap: anywhere; }
@media(max-width: 1050px) { .breakdowns { grid-template-columns: 1fr; } }
@media(max-width: 600px) { .ranges { width: 100%; }.ranges button { padding: 9px 0; flex: 1; }.plot { gap: 2px; }.panel-body { padding: 16px; }.legend { display: grid; grid-template-columns: 1fr 1fr; gap: 12px 5px; } }
</style>
