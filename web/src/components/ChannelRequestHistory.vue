<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { errorText } from '../api'
import { createChannelRequestHistoryReader, defaultChannelAttemptFilters } from '../channel-request-history'
import type { ChannelAttemptFilters } from '../channel-request-history'
import { label, shortId, tagType, time } from '../format'
import type { HistoryNavigation, ProbeHistoryChannel, ProbeHistoryVersion } from '../gateway-probe-history'
import { textRequestLookupLink } from '../request-reconciliation'
import { isAdmin, isObserver, session } from '../session'

const props = defineProps<{ modelValue: boolean; channel: ProbeHistoryChannel | null; initialFilters?: ChannelAttemptFilters }>()
const emit = defineEmits<{ 'update:modelValue': [open: boolean] }>()
const reader = createChannelRequestHistoryReader(), state = shallowRef(reader.snapshot())
const filters = ref(defaultChannelAttemptFilters()), filterError = ref('')
const allowed = computed(() => (isAdmin.value || isObserver.value) && !session.mfaPending && !session.enrollmentRequired)
const identity = computed(() => JSON.stringify([session.me?.user.id, session.me?.tenant?.id, session.me?.user.platform_role,
  session.me?.csrf_token, session.mfaPending, session.enrollmentRequired]))
const visible = computed({
  get: () => props.modelValue && allowed.value,
  set: open => { if (!open) reset(); emit('update:modelValue', open) },
})
const options = computed(() => {
  const { version, versions } = state.value
  return version && !versions.rows.some(row => row.id === version.id) ? [version, ...versions.rows] : versions.rows
})
const attempts = computed(() => state.value.attempts.rows.map(row => ({
  ...row, lookup: textRequestLookupLink({ request_id: row.request_id, tenant_id: row.tenant_id }),
})))
const attemptLabel: Record<string, string> = { prepared: '已准备', sending: '派发中', unknown: '结果未知', incomplete: '未完成' }

function sync() { state.value = reader.snapshot() }
function reset() { reader.reset(); filterError.value = ''; sync() }
function versionTitle(version: ProbeHistoryVersion) {
  const status = version.is_current ? '当前版本' : version.created_at ? '历史版本' : '渠道列表版本'
  return version.created_at ? `${status} · ${shortId(version.id)} · ${time(version.created_at)}` : `${status} · ${shortId(version.id)}`
}
async function submit() {
  if (!visible.value || !state.value.version) return
  filterError.value = ''
  try {
    const pending = reader.submit(filters.value)
    sync()
    await pending
    sync()
  } catch (cause) { sync(); filterError.value = errorText(cause) }
}
async function readAttempts(navigation: HistoryNavigation) {
  if (!visible.value) return
  const pending = reader.read(navigation)
  sync()
  await pending
  sync()
}
async function readVersions(navigation: HistoryNavigation = 'refresh') {
  if (!visible.value) return
  const initiallyUnselected = !state.value.version
  const pending = reader.loadVersions(navigation)
  sync()
  const loaded = await pending
  sync()
  if (loaded && initiallyUnselected && state.value.version) await submit()
}
function chooseVersion(id: string) {
  if (!visible.value || !reader.chooseVersion(id)) return
  sync()
  void submit()
}
function setStatus(value: ChannelAttemptFilters['status']) {
  filters.value.status = value
  void submit()
}
function useRecentWindow() {
  const recent = defaultChannelAttemptFilters()
  filters.value.from = recent.from
  filters.value.to = recent.to
  void submit()
}

watch(filters, () => { reader.invalidate(); filterError.value = ''; sync() }, { deep: true, flush: 'sync' })
watch([() => props.modelValue, () => props.channel?.id, () => props.channel?.initialVersion?.id, () => props.initialFilters], () => {
  reset()
  if (!visible.value || !props.channel) return
  filters.value = props.initialFilters ? { ...props.initialFilters } : defaultChannelAttemptFilters()
  reader.reset(props.channel)
  void readVersions()
}, { immediate: true })
watch(identity, () => { reset(); if (props.modelValue) emit('update:modelValue', false) }, { flush: 'sync' })
onBeforeUnmount(reset)
</script>

<template>
  <el-dialog v-model="visible" title="调用记录" width="min(900px, calc(100vw - 24px))" top="5vh" data-testid="channel-request-history-dialog" destroy-on-close>
    <div class="history-body">
      <p v-if="channel?.name" class="history-channel">{{ channel.name }}</p>
      <el-alert v-if="state.versions.error" :title="state.versions.error" type="error" :closable="false" show-icon />
      <section v-loading="state.versions.loading" class="history-version" aria-label="渠道版本">
        <el-select aria-label="调用渠道版本" placeholder="选择渠道版本" :model-value="state.version?.id" :disabled="state.versions.loading || !options.length" @change="chooseVersion">
          <el-option v-for="version in options" :key="version.id" :value="version.id" :label="versionTitle(version)" :title="version.id" />
        </el-select>
        <p v-if="state.version" class="muted mono history-id">{{ state.version.id }}</p>
        <div v-if="state.versions.history.length || state.versions.next" class="history-pagination">
          <span class="muted small-text">渠道版本</span>
          <el-button size="small" aria-label="渠道版本上一页" :disabled="state.versions.loading || !state.versions.history.length" @click="readVersions('previous')">上一页</el-button>
          <el-button size="small" aria-label="渠道版本下一页" :disabled="state.versions.loading || !state.versions.next" @click="readVersions('next')">下一页</el-button>
        </div>
        <el-button v-if="state.versions.error" text type="primary" @click="readVersions()">重新读取版本</el-button>
        <p v-else-if="!state.version && !state.versions.loading" class="muted small-text">暂无可查看的渠道版本。</p>
      </section>
      <template v-if="state.version">
        <el-form class="history-filters" label-position="top" @submit.prevent="submit">
          <el-form-item label="开始时间（含，本地）">
            <el-date-picker v-model="filters.from" type="datetime" value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" format="YYYY-MM-DD HH:mm:ss" aria-label="调用开始时间" />
          </el-form-item>
          <el-form-item label="结束时间（不含，本地）">
            <el-date-picker v-model="filters.to" type="datetime" value-format="YYYY-MM-DDTHH:mm:ss.SSSZ" format="YYYY-MM-DD HH:mm:ss" aria-label="调用结束时间" />
          </el-form-item>
          <el-form-item label="上游模型">
            <el-input v-model="filters.model" aria-label="上游模型" placeholder="完整模型名，留空查看全部" clearable />
          </el-form-item>
          <el-form-item label="记录状态">
            <el-select :model-value="filters.status" aria-label="调用记录状态" @change="setStatus">
              <el-option label="全部状态" value="" />
              <el-option label="失败" value="failed" data-testid="channel-history-status-failed" />
              <el-option label="质量统计失败" value="quality_failed" data-testid="channel-history-status-quality-failed" />
              <el-option label="待核对" value="pending" data-testid="channel-history-status-pending" />
            </el-select>
          </el-form-item>
          <div class="history-actions">
            <el-button type="primary" native-type="submit" :icon="Search" :loading="state.attempts.loading">查询调用记录</el-button>
            <el-button @click="useRecentWindow">最近 24 小时</el-button>
          </div>
        </el-form>
        <el-alert v-if="filterError || state.attempts.error" :title="filterError || state.attempts.error" type="error" :closable="false" show-icon />
        <section v-if="state.searched" class="history-records" aria-label="渠道尝试记录" v-loading="state.attempts.loading">
          <article v-for="attempt in attempts" :key="attempt.id" class="history-row" data-testid="channel-request-history-row">
            <div class="history-row-title">
              <strong>{{ attempt.model_name }}</strong>
              <span class="muted small-text">尝试 {{ attempt.sequence }} · {{ time(attempt.created_at) }}</span>
            </div>
            <dl class="detail-list">
              <dt>请求 ID</dt>
              <dd class="mono"><router-link v-if="attempt.lookup" :to="attempt.lookup" :target="initialFilters ? '_blank' : undefined" rel="noopener">{{ attempt.request_id }}</router-link></dd>
              <dt>尝试 ID</dt><dd class="mono">{{ attempt.id }}</dd>
              <dt>上游模型</dt><dd>{{ attempt.upstream_model }}</dd>
              <dt>派发状态</dt><dd>{{ attemptLabel[attempt.delivery_state] || label(attempt.delivery_state) }}</dd>
              <dt>协议结果</dt><dd>{{ attemptLabel[attempt.protocol_outcome || ''] || label(attempt.protocol_outcome) }}</dd>
              <dt>供应商用量</dt><dd>{{ attempt.supplier_usage_status ? label(attempt.supplier_usage_status) : '用量待确认' }}</dd>
              <dt>采购成本</dt><dd>{{ label(attempt.cost_status) }}</dd>
              <dt>请求状态</dt><dd>{{ label(attempt.request_status) }}</dd>
              <dt>收费状态</dt><dd><el-tag size="small" :type="tagType(attempt.billing_status)">{{ label(attempt.billing_status) }}</el-tag></dd>
            </dl>
          </article>
          <el-empty v-if="!state.attempts.loading && !state.attempts.error && !attempts.length" :image-size="55" description="此范围暂无调用记录" />
          <div v-if="state.attempts.history.length || state.attempts.next" class="history-pagination">
            <span class="muted small-text">调用记录</span>
            <el-button size="small" aria-label="调用记录上一页" :disabled="state.attempts.loading || !state.attempts.history.length" @click="readAttempts('previous')">上一页</el-button>
            <el-button size="small" aria-label="调用记录下一页" :disabled="state.attempts.loading || !state.attempts.next" @click="readAttempts('next')">下一页</el-button>
          </div>
        </section>
      </template>
    </div>
    <template #footer><el-button @click="visible = false">关闭</el-button></template>
  </el-dialog>
</template>

<style scoped>
.history-body { max-height: min(72vh, calc(100dvh - 156px)); overflow-y: auto; padding: 0 3px; }
.history-channel { margin: 0 0 12px; overflow-wrap: anywhere; font-weight: 600; }
.history-version { max-width: 450px; margin: 0 0 16px; }
.history-version .el-select { width: 100%; }
.history-id { overflow-wrap: anywhere; margin: 7px 0 0; font-size: 11px; }
.history-filters { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px 16px; margin-bottom: 16px; }
.history-filters .el-form-item { min-width: 0; margin: 0; }
.history-filters :deep(.el-date-editor), .history-filters .el-select { width: 100%; }
.history-records { min-height: 58px; }
.history-row { min-width: 0; margin: 10px 0; padding: 13px; border: 1px solid #e4eaf0; border-radius: 8px; }
.history-row-title, .history-actions, .history-pagination { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.history-row-title strong { overflow-wrap: anywhere; }
.history-row .detail-list { margin: 8px 0 0; grid-template-columns: 82px minmax(0, 1fr); gap: 8px 10px; }
.history-row a { display: block; overflow-wrap: anywhere; line-height: 1.6; color: var(--el-color-primary); text-decoration: underline; text-underline-offset: 3px; }
.history-actions { grid-column: 1 / -1; }
.history-pagination { margin-top: 12px; }
.history-actions .el-button, .history-pagination .el-button { margin: 0; }
@media (max-width: 520px) {
  .history-filters { grid-template-columns: minmax(0, 1fr); }
}
</style>
