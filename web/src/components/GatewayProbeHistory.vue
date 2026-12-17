<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { label, shortId, time } from '../format'
import { createProbeHistoryReader } from '../gateway-probe-history'
import type { HistoryNavigation, ProbeHistoryChannel, ProbeHistoryVersion } from '../gateway-probe-history'
import { isAdmin, isObserver, session } from '../session'

const props = defineProps<{ modelValue: boolean; channel: ProbeHistoryChannel | null }>()
const emit = defineEmits<{ 'update:modelValue': [open: boolean] }>()
const reader = createProbeHistoryReader(), state = shallowRef(reader.snapshot())
const allowed = computed(() => (isAdmin.value || isObserver.value) && !session.mfaPending && !session.enrollmentRequired)
const identity = computed(() => JSON.stringify([session.me?.user.id, session.me?.tenant?.id, session.me?.user.platform_role,
  session.me?.csrf_token, session.mfaPending, session.enrollmentRequired]))
const visible = computed({
  get: () => props.modelValue && allowed.value,
  set: open => { if (!open) reset(); emit('update:modelValue', open) },
})
const options = computed(() => {
  const { versions, version } = state.value
  return version && !versions.rows.some(row => row.id === version.id) ? [version, ...versions.rows] : versions.rows
})
const statusText = { pending: '待核对', passed: '已通过', failed: '未通过' } as const
const statusStyle = { pending: 'warning', passed: 'success', failed: 'danger' } as const

function sync() { state.value = reader.snapshot() }
function reset() { reader.reset(); sync() }
function versionTitle(version: ProbeHistoryVersion) {
  const status = version.is_current ? '当前版本' : version.created_at ? '历史版本' : '渠道列表版本'
  return version.created_at ? `${status} · ${shortId(version.id)} · ${time(version.created_at)}` : `${status} · ${shortId(version.id)}`
}
async function readProbes(navigation: HistoryNavigation = 'refresh') {
  if (!visible.value) return
  const pending = reader.loadProbes(navigation)
  sync()
  await pending
  sync()
}
async function readVersions(navigation: HistoryNavigation = 'refresh') {
  if (!visible.value) return
  const needsInitialProbes = !state.value.version
  const pending = reader.loadVersions(navigation)
  sync()
  const loaded = await pending
  sync()
  if (loaded && needsInitialProbes && state.value.version) await readProbes()
}
function chooseVersion(id: string) {
  if (!visible.value || !reader.chooseVersion(id)) return
  sync()
  void readProbes()
}

watch([() => props.modelValue, () => props.channel?.id, () => props.channel?.initialVersion?.id], () => {
  reset()
  if (!visible.value || !props.channel) return
  reader.reset(props.channel)
  void readVersions()
}, { immediate: true, flush: 'sync' })
watch(identity, () => { reset(); if (props.modelValue) emit('update:modelValue', false) }, { flush: 'sync' })
onBeforeUnmount(reset)
</script>

<template>
  <el-dialog v-model="visible" title="试调历史" width="min(780px, calc(100vw - 24px))" top="5vh" data-testid="gateway-probe-history-dialog" destroy-on-close>
    <div class="history-body">
      <p v-if="channel?.name" class="history-channel">{{ channel.name }}</p>
      <el-alert v-if="state.versions.error" :title="state.versions.error" type="error" :closable="false" show-icon />
      <div v-loading="state.versions.loading" class="history-version">
        <el-select aria-label="试调渠道版本" placeholder="选择渠道版本" :model-value="state.version?.id" :disabled="state.versions.loading || !options.length" @change="chooseVersion">
          <el-option v-for="version in options" :key="version.id" :value="version.id" :label="versionTitle(version)" :title="version.id" />
        </el-select>
        <p v-if="state.version" class="field-hint mono history-id">{{ state.version.id }}</p>
        <div v-if="state.versions.history.length || state.versions.next" class="history-pagination">
          <span class="muted small-text">渠道版本</span>
          <el-button size="small" aria-label="渠道版本上一页" :disabled="state.versions.loading || !state.versions.history.length" @click="readVersions('previous')">上一页</el-button>
          <el-button size="small" aria-label="渠道版本下一页" :disabled="state.versions.loading || !state.versions.next" @click="readVersions('next')">下一页</el-button>
        </div>
        <el-button v-if="state.versions.error" text type="primary" :disabled="state.versions.loading" @click="readVersions()">重新读取版本</el-button>
        <p v-else-if="!state.version && !state.versions.loading" class="muted small-text">暂无可查看的渠道版本。</p>
      </div>
      <section v-if="state.version" aria-label="试调记录" v-loading="state.probes.loading" class="history-results">
        <el-alert v-if="state.probes.error" :title="state.probes.error" type="error" :closable="false" show-icon />
        <article v-for="probe in state.probes.rows" :key="probe.id" class="history-row" data-testid="gateway-probe-history-row">
          <div class="history-row-title">
            <strong>{{ probe.upstream_model }}</strong>
            <el-tag size="small" :type="statusStyle[probe.status]">{{ statusText[probe.status] }}</el-tag>
          </div>
          <dl class="detail-list">
            <dt>试调 ID</dt><dd class="mono">{{ probe.id }}</dd>
            <dt>发起时间</dt><dd>{{ time(probe.created_at) }}</dd>
            <template v-if="probe.completed_at"><dt>完成时间</dt><dd>{{ time(probe.completed_at) }}</dd></template>
            <dt>协议结果</dt><dd>{{ probe.protocol_success === null ? '待确认' : probe.protocol_success ? '已收到终态' : '未通过' }}</dd>
            <dt>用量状态</dt><dd>{{ probe.usage_status === null ? '用量待确认' : label(probe.usage_status) }}</dd>
            <template v-if="probe.latency_ms !== null"><dt>耗时</dt><dd>{{ probe.latency_ms }} ms</dd></template>
            <template v-if="probe.error_code"><dt>错误代码</dt><dd class="mono">{{ probe.error_code }}</dd></template>
            <dt>采购成本</dt><dd>待核对</dd>
          </dl>
        </article>
        <el-empty v-if="!state.probes.loading && !state.probes.error && !state.probes.rows.length" :image-size="60" description="此版本暂无试调记录" />
        <div v-if="state.probes.history.length || state.probes.next" class="history-pagination">
          <span class="muted small-text">试调记录</span>
          <el-button size="small" aria-label="试调记录上一页" :disabled="state.probes.loading || !state.probes.history.length" @click="readProbes('previous')">上一页</el-button>
          <el-button size="small" aria-label="试调记录下一页" :disabled="state.probes.loading || !state.probes.next" @click="readProbes('next')">下一页</el-button>
        </div>
      </section>
    </div>
    <template #footer>
      <div class="history-footer">
        <el-button @click="visible = false">关闭</el-button>
        <el-button type="primary" :icon="Refresh" :disabled="!state.version" :loading="state.probes.loading" @click="readProbes()">刷新试调历史</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.history-body { max-height: min(65vh, calc(100dvh - 170px)); overflow-y: auto; padding: 0 3px; }
.history-channel { margin: 0 0 12px; overflow-wrap: anywhere; font-weight: 600; }
.history-version { max-width: 430px; margin: 12px 0 16px; }
.history-version .el-select { width: 100%; }
.history-id { overflow-wrap: anywhere; margin: 8px 0 0; }
.history-results { min-height: 60px; }
.history-row { min-width: 0; margin: 10px 0; padding: 13px; border: 1px solid #e4eaf0; border-radius: 8px; }
.history-row-title, .history-pagination, .history-footer { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.history-row-title strong { overflow-wrap: anywhere; }
.history-row .detail-list { margin: 8px 0 0; grid-template-columns: 78px minmax(0, 1fr); gap: 9px 10px; }
.history-pagination { margin-top: 12px; }
.history-footer { justify-content: flex-end; }
.history-pagination .el-button, .history-footer .el-button { margin: 0; }
</style>
