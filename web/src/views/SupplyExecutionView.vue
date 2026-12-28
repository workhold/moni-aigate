<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import PageHeader from '../components/PageHeader.vue'
import ErrorNotice from '../components/ErrorNotice.vue'
import ChannelRequestHistory from '../components/ChannelRequestHistory.vue'
import GatewayProbeHistory from '../components/GatewayProbeHistory.vue'
import { request, errorText } from '../api'
import { canReadPlatformHistory, isAdmin, session } from '../session'
import { createKeyAccessScope } from '../key-access-policy'
import { integer, shortId, tagType, time } from '../format'
import {
  blockedReasonLabel,
  channelTypeLabel,
  deliveryStateLabel,
  observationStatusLabel,
  parseSupplyExecutionDetail,
  parseSupplyExecutionPage,
  requestLookupPath,
  supplyStatusLabel,
  usageStatusLabel,
} from '../supply-execution'
import type { SupplyChannel, SupplyExecutionDetail, SupplyExecutionVersion } from '../supply-execution'
import type { ProbeHistoryChannel, ProbeHistoryVersion } from '../gateway-probe-history'

const MAX_CHANNEL_PAGES = 1000
const externalChannelKinds = new Set(['new_api', 'sub2api', 'openai_compatible_gateway', 'litellm'])
const executionStats = [
  ['attempts', '总尝试'],
  ['completed', '已完成'],
  ['failed', '失败'],
  ['pending', '进行中'],
  ['unknown', '结果未知'],
  ['conflicts', '证据冲突'],
] as const

const scope = createKeyAccessScope()
const channels = shallowRef<SupplyChannel[]>([])
const selected = ref('')
const detail = shallowRef<SupplyExecutionDetail | null>(null)
const listLoading = ref(false), detailLoading = ref(false), error = ref('')
const historyOpen = ref(false), probeOpen = ref(false)
const historyChannel = shallowRef<ProbeHistoryChannel | null>(null)
const probeChannel = shallowRef<ProbeHistoryChannel | null>(null)
const loading = computed(() => listLoading.value || detailLoading.value)
const selectedChannel = computed(() => channels.value.find(row => row.id === selected.value) || null)
const canOpenProbeHistory = computed(() => !!detail.value && externalChannelKinds.has(detail.value.channel.kind))
const currentVersion = computed(() => detail.value?.versions.find(version => version.current) || null)
const context = computed(() => JSON.stringify([
  session.me?.user.id || '', session.me?.tenant?.id || '', session.me?.user.platform_role || '',
  session.me?.csrf_token || '', session.mfaPending, session.enrollmentRequired, canReadPlatformHistory.value,
]))

function historyVersion(version: SupplyExecutionVersion): ProbeHistoryVersion {
  return { id: version.id, channel_id: detail.value!.channel.id, created_at: version.created_at, is_current: version.current }
}

function historyTarget(version: SupplyExecutionVersion): ProbeHistoryChannel {
  const current = currentVersion.value || version
  return {
    id: detail.value!.channel.id,
    name: detail.value!.channel.name,
    currentVersion: current.id,
    initialVersion: historyVersion(version),
  }
}

function openHistory(version: SupplyExecutionVersion) {
  if (!detail.value) return
  historyChannel.value = historyTarget(version)
  historyOpen.value = true
}

function openProbe(version: SupplyExecutionVersion) {
  if (!detail.value || !canOpenProbeHistory.value) return
  probeChannel.value = historyTarget(version)
  probeOpen.value = true
}

async function loadDetail(channelID: string, parentCurrent: () => boolean = () => true) {
  if (!channelID || !canReadPlatformHistory.value) {
    detail.value = null
    return
  }
  const ticket = scope.ticket('detail')
  const current = () => parentCurrent() && scope.accepts(ticket)
  detailLoading.value = true
  detail.value = null
  try {
    const response = await request<unknown>(`/platform/supply-execution/channels/${encodeURIComponent(channelID)}`, 'GET', undefined, undefined, current)
    if (!current()) return
    const next = parseSupplyExecutionDetail(response.data)
    if (next.channel.id !== channelID) throw new Error('返回的渠道与当前选择不一致，请刷新。')
    detail.value = next
  } catch (cause) {
    if (current()) error.value = errorText(cause)
  } finally {
    if (current()) detailLoading.value = false
  }
}

async function loadAll() {
  if (!canReadPlatformHistory.value) return
  const ticket = scope.ticket('list')
  const current = () => scope.accepts(ticket)
  scope.invalidate('detail')
  listLoading.value = true
  detailLoading.value = false
  detail.value = null
  error.value = ''
  try {
    const rows: SupplyChannel[] = []
    const seenCursors = new Set<string>([''])
    let cursor = ''
    for (let page = 0; page < MAX_CHANNEL_PAGES; page += 1) {
      const query = cursor ? `?cursor=${encodeURIComponent(cursor)}` : ''
      const response = await request<unknown[]>(`/platform/supply-execution/channels${query}`, 'GET', undefined, undefined, current)
      if (!current()) return
      const parsed = parseSupplyExecutionPage(response.data, response.next_cursor)
      rows.push(...parsed.channels)
      if (!parsed.next_cursor) break
      if (seenCursors.has(parsed.next_cursor)) throw new Error('供应与执行渠道分页没有向前推进，请刷新重试。')
      seenCursors.add(parsed.next_cursor)
      cursor = parsed.next_cursor
      if (page === MAX_CHANNEL_PAGES - 1) throw new Error('供应与执行渠道分页超过安全上限，请缩小数据范围。')
    }
    if (new Set(rows.map(row => row.id)).size !== rows.length) throw new Error('供应与执行渠道列表包含重复渠道。')
    if (!current()) return
    rows.sort((a, b) => a.name.localeCompare(b.name, 'zh-CN') || a.id.localeCompare(b.id))
    channels.value = rows
    const nextSelection = rows.some(row => row.id === selected.value) ? selected.value : rows[0]?.id || ''
    selected.value = nextSelection
    if (nextSelection) await loadDetail(nextSelection, current)
  } catch (cause) {
    if (current()) {
      channels.value = []
      selected.value = ''
      detail.value = null
      error.value = errorText(cause)
    }
  } finally {
    if (current()) listLoading.value = false
  }
}

function onSelectionChange(channelID: string) {
  if (!channelID || channelID === detail.value?.channel.id && detail.value) return
  error.value = ''
  void loadDetail(channelID)
}

function refresh() { void loadAll() }

watch(context, () => {
  scope.reset(context.value)
  channels.value = []
  selected.value = ''
  detail.value = null
  listLoading.value = false
  detailLoading.value = false
  error.value = ''
  historyOpen.value = false
  probeOpen.value = false
  if (canReadPlatformHistory.value) void loadAll()
}, { immediate: true, flush: 'sync' })

onBeforeUnmount(() => scope.reset())
</script>

<template>
  <div
    v-if="canReadPlatformHistory"
    class="supply-execution"
    data-testid="supply-execution-workbench"
    :aria-busy="loading ? 'true' : 'false'"
  >
    <PageHeader
      eyebrow="SUPPLY & EXECUTION"
      title="供应与执行工作台"
      description="只读查看渠道版本、凭据池、发现与试调状态、管理快照摘要和近期上游尝试。"
    >
      <el-button data-testid="supply-execution-refresh" :icon="Refresh" :loading="loading" @click="refresh">刷新</el-button>
      <el-button v-if="isAdmin" data-testid="supply-execution-admin-link" @click="$router.push('/platform/channels')">渠道配置</el-button>
    </PageHeader>

    <ErrorNotice :message="error" @retry="refresh" />

    <section class="panel supply-picker" aria-labelledby="supply-picker-title">
      <div class="panel-header">
        <div>
          <h2 id="supply-picker-title" class="panel-title">选择渠道</h2>
          <p class="panel-subtitle">刷新只读取已有记录。</p>
        </div>
        <span v-if="channels.length" class="muted">已加载 {{ channels.length }} 个渠道</span>
      </div>
      <div class="panel-body picker-body">
        <el-select
          v-model="selected"
          data-testid="supply-execution-channel-select"
          placeholder="选择渠道"
          filterable
          fit-input-width
          :disabled="listLoading"
          @change="onSelectionChange"
        >
          <el-option
            v-for="row in channels"
            :key="row.id"
            :label="`${row.name} · ${channelTypeLabel(row.channel_type)}`"
            :value="row.id"
            :data-value="row.id"
          />
        </el-select>
        <div v-if="selectedChannel" class="picker-summary">
          <span>最近尝试 {{ time(selectedChannel.last_execution_at) }}</span>
          <span v-if="selectedChannel.channel_type !== 'direct'">近 24 小时待核对 {{ integer(selectedChannel.pending_reconciliation) }} 次</span>
        </div>
      </div>
    </section>

    <el-skeleton v-if="loading && !detail" :rows="8" animated />
    <el-empty
      v-else-if="!detail && !error"
      :image-size="90"
      description="暂无可查看的供应渠道"
    />

    <template v-if="detail">
      <section
        class="detail-stack"
        data-testid="supply-execution-detail"
        :data-channel-id="detail.channel.id"
      >
        <section class="panel channel-heading">
          <div>
            <h2>{{ detail.channel.name }}</h2>
            <p class="muted">{{ channelTypeLabel(detail.channel.kind) }} · 当前版本 {{ shortId(currentVersion?.id) }}</p>
          </div>
          <div class="heading-badges">
            <span class="mono">{{ detail.channel.id }}</span>
          </div>
        </section>

        <section class="metric-grid summary-grid" aria-label="供应与执行摘要">
          <article class="metric-card">
            <span>渠道状态</span>
            <strong>{{ supplyStatusLabel(detail.channel.status) }}</strong>
            <small>{{ channelTypeLabel(detail.channel.kind) }}</small>
          </article>
          <article class="metric-card">
            <span>当前版本凭据</span>
            <strong>{{ detail.credential_pool.active }} / {{ detail.credential_pool.total }}</strong>
            <small>未撤销 / 全部 · 已撤销 {{ detail.credential_pool.revoked }}</small>
          </article>
          <article class="metric-card">
            <span>发现模型</span>
            <strong>{{ detail.discovery?.status === 'completed' ? integer(detail.discovery.model_count) : '—' }}</strong>
            <small>{{ detail.discovery ? observationStatusLabel(detail.discovery.status) : '暂无发现记录' }}</small>
          </article>
          <article v-if="canOpenProbeHistory" class="metric-card">
            <span>最近试调</span>
            <strong>{{ detail.trial ? observationStatusLabel(detail.trial.status) : '—' }}</strong>
            <small>{{ detail.trial ? usageStatusLabel(detail.trial.usage_status) : '暂无试调记录' }}</small>
          </article>
          <article v-else class="metric-card">
            <span>近 24 小时待核对</span>
            <strong>{{ integer(selectedChannel?.pending_reconciliation) }}</strong>
            <small>按上游尝试计数</small>
          </article>
        </section>

        <section class="panel">
          <div class="panel-header">
            <div>
              <h2 class="panel-title">执行统计</h2>
              <p class="panel-subtitle">近 24 小时 · 全部版本。证据冲突可与任一派发状态重叠。</p>
            </div>
          </div>
          <div class="stat-grid">
            <article v-for="[field, title] in executionStats" :key="field" class="stat-card" :data-testid="`supply-execution-stat-${field}`">
              <span>{{ title }}</span>
              <strong>{{ integer(detail.execution[field]) }}</strong>
            </article>
          </div>
        </section>

        <section v-if="canOpenProbeHistory || detail.discovery" class="panel observations-panel">
          <div class="panel-header">
            <div>
              <h2 class="panel-title">{{ canOpenProbeHistory ? '发现、试调与管理快照' : '模型发现' }}</h2>
              <p v-if="canOpenProbeHistory" class="panel-subtitle">只看当前版本。管理快照按同一连接和管理站点比较最近两次成功观测。</p>
            </div>
            <el-button
              v-if="canOpenProbeHistory"
              data-testid="supply-execution-history-link"
              type="primary"
              link
              @click="openProbe(currentVersion || detail.versions[0])"
            >查看试调历史</el-button>
          </div>
          <div class="observation-grid" :class="{ direct: !canOpenProbeHistory }">
            <article class="fact-card">
              <h3>发现</h3>
              <p v-if="!detail.discovery" class="empty-note">当前版本暂无发现记录</p>
              <dl v-else class="fact-list">
                <div><dt>状态</dt><dd>{{ observationStatusLabel(detail.discovery?.status) }}</dd></div>
                <div><dt>观察时间</dt><dd>{{ time(detail.discovery?.created_at) }}</dd></div>
                <div><dt>模型数量</dt><dd>{{ detail.discovery ? integer(detail.discovery.model_count) : '缺少对应数据' }}</dd></div>
                <div v-if="detail.discovery.error_code"><dt>错误代码</dt><dd class="mono">{{ detail.discovery.error_code }}</dd></div>
              </dl>
            </article>
            <article v-if="canOpenProbeHistory" class="fact-card">
              <h3>试调</h3>
              <p v-if="!detail.trial" class="empty-note">当前版本暂无试调记录</p>
              <dl v-else class="fact-list">
                <div><dt>状态</dt><dd>{{ observationStatusLabel(detail.trial?.status) }}</dd></div>
                <div><dt>观察时间</dt><dd>{{ time(detail.trial?.created_at) }}</dd></div>
                <div><dt>试调用量</dt><dd>{{ usageStatusLabel(detail.trial?.usage_status) }}</dd></div>
                <div v-if="detail.trial.error_code"><dt>错误代码</dt><dd class="mono">{{ detail.trial.error_code }}</dd></div>
              </dl>
            </article>
            <article v-if="canOpenProbeHistory" class="fact-card">
              <h3>管理快照</h3>
              <p v-if="!detail.connector.read_snapshot" class="empty-note">该渠道未接入管理连接器</p>
              <dl v-else class="fact-list">
                <div><dt>连接器</dt><dd>{{ channelTypeLabel(detail.connector.kind) }}</dd></div>
                <div><dt>支持读取</dt><dd>{{ detail.connector.read_snapshot ? '是' : '否' }}</dd></div>
                <div><dt>支持生成计划</dt><dd>{{ detail.connector.build_change_plan ? '是' : '否' }}</dd></div>
                <div><dt>写操作</dt><dd>否</dd></div>
                <div><dt>观察时间</dt><dd>{{ time(detail.connector.observed_at) }}</dd></div>
                <div><dt>资源数</dt><dd>{{ detail.connector.resource_count ?? '暂无快照' }}</dd></div>
                <div><dt>差异资源数</dt><dd>{{ detail.connector.diff_count ?? (detail.connector.observed_at ? '无可比基线' : '暂无快照') }}</dd></div>
                <div><dt>读取条件</dt><dd>{{ detail.connector.blocked_reason ? blockedReasonLabel(detail.connector.blocked_reason) : '已配置' }}</dd></div>
              </dl>
            </article>
          </div>
        </section>

        <section class="panel">
          <div class="panel-header">
            <div>
              <h2 class="panel-title">渠道版本</h2>
              <p class="panel-subtitle">当前版本和最近 19 个历史版本。选择版本查看该版调用记录。</p>
            </div>
          </div>
          <div class="version-list" data-testid="supply-execution-version">
            <article
              v-for="version in detail.versions"
              :key="version.id"
              class="version-row"
              :data-version="version.id"
              :data-current="version.current ? 'true' : 'false'"
            >
              <div class="version-main">
                <div class="version-title">
                  <el-tag size="small" :type="version.current ? 'success' : 'info'">{{ version.current ? '当前版本' : '历史版本' }}</el-tag>
                  <span class="mono version-id">{{ version.id }}</span>
                </div>
                <p class="muted">{{ version.protocol }} · {{ version.region }} · {{ time(version.created_at) }}</p>
              </div>
              <div class="version-actions">
                <el-button data-testid="supply-execution-version-link" :data-version="version.id" :aria-label="`查看版本 ${version.id} 的调用记录`" type="primary" link @click="openHistory(version)">查看调用记录</el-button>
                <el-button v-if="canOpenProbeHistory" type="primary" link @click="openProbe(version)">查看试调</el-button>
              </div>
            </article>
            <p v-if="!detail.versions.length" class="empty-note">暂无渠道版本。</p>
          </div>
        </section>

        <section class="panel" data-testid="supply-execution-attempt">
          <div class="panel-header">
            <div>
              <h2 class="panel-title">最近上游尝试</h2>
              <p class="panel-subtitle">跨版本显示最近 50 次文本尝试。点击请求 ID 查看执行明细和利润。</p>
            </div>
            <span class="muted attempt-total">已显示 {{ detail.attempts.length }} 条</span>
          </div>
          <div v-if="detail.attempts.length" class="attempt-list">
            <article v-for="attempt in detail.attempts" :key="`${attempt.tenant_id}:${attempt.request_id}:${attempt.sequence}`" class="attempt-card">
              <div class="attempt-heading">
                <div>
                  <strong>尝试 {{ attempt.sequence }}</strong>
                  <span class="muted">{{ time(attempt.created_at) }}</span>
                </div>
                <el-tag :type="tagType(attempt.delivery_state)">{{ deliveryStateLabel(attempt.delivery_state) }}</el-tag>
              </div>
              <dl class="attempt-facts">
                <div><dt>请求 ID</dt><dd><router-link data-testid="supply-execution-request-link" :to="requestLookupPath(attempt.request_id, attempt.tenant_id)" class="mono">{{ attempt.request_id }}</router-link></dd></div>
                <div><dt>渠道版本</dt><dd class="mono">{{ attempt.channel_version_id }}</dd></div>
                <div><dt>上游模型</dt><dd>{{ attempt.upstream_model }}</dd></div>
                <div><dt>协议结果</dt><dd>{{ deliveryStateLabel(attempt.protocol_outcome) }}</dd></div>
                <div><dt>供应商用量</dt><dd>{{ usageStatusLabel(attempt.usage_status) }}</dd></div>
                <div><dt>采购成本</dt><dd>{{ supplyStatusLabel(attempt.cost_status) }}</dd></div>
                <div><dt>证据阶段</dt><dd>{{ attempt.evidence_stage_count ? `${attempt.evidence_stage_count} 个` : '未知' }}{{ attempt.conflict ? ' · 证据冲突' : '' }}</dd></div>
                <div><dt>下游请求标识</dt><dd>{{ attempt.downstream_request_exists ? '存在' : '缺证 / 未记录' }}</dd></div>
              </dl>
            </article>
          </div>
          <el-empty v-else :image-size="70" description="暂无上游尝试" />
        </section>
      </section>
    </template>

    <ChannelRequestHistory v-model="historyOpen" :channel="historyChannel" />
    <GatewayProbeHistory v-model="probeOpen" :channel="probeChannel" />
  </div>
  <el-alert v-else type="warning" :closable="false" title="需要平台管理员或只读值班权限" />
</template>

<style scoped>
.supply-execution { min-width: 0; color: #2e4357; font-size: 14px; line-height: 1.65; }
.supply-execution :deep(.el-button) { margin: 0; }
.supply-execution :deep(.el-select) { width: min(100%, 480px); }
.supply-picker { margin-bottom: 18px; }
.supply-execution :is(.panel, .picker-body, .version-list, .attempt-list, .channel-heading > div, .heading-badges, .attempt-heading > div) { min-width: 0; }
.supply-execution :deep(.el-select) { min-width: 0; max-width: 100%; }
.attempt-heading strong, .channel-heading p { overflow-wrap: anywhere; }
.picker-body { display: flex; align-items: center; justify-content: space-between; gap: 16px; flex-wrap: wrap; }
.picker-summary, .heading-badges, .version-title, .version-actions, .attempt-heading { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.picker-summary { color: #64798e; font-size: 12px; }
.detail-stack { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; min-width: 0; }
.channel-heading { padding: 20px 24px; display: flex; align-items: flex-start; justify-content: space-between; gap: 16px; flex-wrap: wrap; }
.channel-heading h2 { margin: 2px 0 3px; font-size: 24px; letter-spacing: -.3px; overflow-wrap: anywhere; }
.detail-stack > .panel, .detail-stack > .metric-grid { margin-bottom: 0; }
.observation-grid.direct { grid-template-columns: 1fr; }
.stat-grid, .observation-grid { padding: 16px 20px 20px; }
.stat-card { background: #f7fafc; }
.supply-picker .panel-header .muted, .attempt-total { flex-shrink: 0; }
.heading-badges .mono { color: #64798e; font-size: 11px; overflow-wrap: anywhere; }
.metric-grid, .observation-grid, .stat-grid { display: grid; gap: 14px; }
.summary-grid { grid-template-columns: repeat(4, minmax(0, 1fr)); }
.metric-card, .stat-card, .fact-card { min-width: 0; padding: 17px; border: 1px solid #e2e9ef; border-radius: 10px; background: #fff; }
.metric-card { display: grid; gap: 5px; }
.metric-card > span, .stat-card > span { color: #6a7f91; font-size: 12px; }
.metric-card strong { font-size: 22px; font-weight: 650; overflow-wrap: anywhere; }
.metric-card small { color: #657a8f; font-size: 12px; }
.observation-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.fact-card h3 { margin: 0 0 12px; font-size: 16px; }
.fact-list, .attempt-facts { display: grid; gap: 9px; margin: 0; }
.fact-list > div, .attempt-facts > div { display: grid; grid-template-columns: 96px minmax(0, 1fr); gap: 10px; align-items: start; }
.fact-list dt, .attempt-facts dt { color: #6a7f91; font-size: 12px; }
.fact-list dd, .attempt-facts dd { min-width: 0; margin: 0; overflow-wrap: anywhere; }
.stat-grid { grid-template-columns: repeat(6, minmax(0, 1fr)); }
.stat-card { display: grid; gap: 4px; }
.stat-card strong { font-size: 22px; font-weight: 650; }
.version-list, .attempt-list { display: grid; gap: 10px; padding: 0 20px 20px; }
.version-row, .attempt-card { min-width: 0; padding: 15px; border: 1px solid #e2e9ef; border-radius: 9px; background: #fbfdfe; }
.version-row { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
.version-main { min-width: 0; flex: 1 1 520px; }
.version-id { font-size: 12px; overflow-wrap: anywhere; }
.version-main p { margin: 6px 0 0; font-size: 12px; }
.version-actions { justify-content: flex-end; }
.version-actions .el-button { white-space: nowrap; }
.attempt-card { background: #fff; }
.attempt-heading { justify-content: space-between; margin-bottom: 12px; }
.attempt-heading > div { display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap; }
.attempt-heading strong { font-size: 16px; }
.attempt-heading .muted { font-size: 12px; }
.attempt-facts a { display: block; width: fit-content; max-width: 100%; min-height: 24px; color: #0b7a7a; text-decoration: underline; text-underline-offset: 3px; }
.attempt-facts .mono, .fact-list .mono { overflow-wrap: anywhere; word-break: break-word; }
.empty-note { margin: 0; padding: 8px 0; color: #6a7f91; }
.supply-execution :deep(.el-empty) { padding: 28px 0; }
@media (max-width: 1100px) {
  .summary-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .observation-grid { grid-template-columns: 1fr; }
  .stat-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
@media (max-width: 640px) {
  .channel-heading, .fact-card, .metric-card, .stat-card { padding: 15px; }
  .summary-grid, .stat-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .observation-grid, .stat-grid { padding: 12px; }
  .version-list, .attempt-list { padding: 0 15px 15px; }
  .version-row, .attempt-card { padding: 13px; }
  .fact-list > div, .attempt-facts > div { grid-template-columns: minmax(82px, 34%) minmax(0, 1fr); }
  .heading-badges { width: 100%; }
  .version-actions { width: 100%; justify-content: flex-start; }
}
</style>
