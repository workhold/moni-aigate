<script setup lang="ts">
import { computed, onBeforeUnmount, shallowRef, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { changeLabels, createChannelImpactReader } from '../channel-version-impact'
import type { HistoryNavigation, ProbeHistoryChannel, ProbeHistoryVersion } from '../gateway-probe-history'
import { shortId, time } from '../format'

const props = defineProps<{ channel: ProbeHistoryChannel; external: boolean }>()
const emit = defineEmits<{
  close: []
  history: [kind: 'calls' | 'probes', version: ProbeHistoryVersion]
}>()
const reader = createChannelImpactReader()
const state = shallowRef(reader.snapshot())
const summary = computed(() => state.value.summary)
const options = computed(() => {
  const selected = summary.value?.previous
  const rows = state.value.versions.rows.filter(row => row.id !== summary.value?.current.id && !row.is_current)
  return selected && !rows.some(row => row.id === selected.id) ? [selected, ...rows] : rows
})
const sides = computed(() => {
  const data = summary.value
  if (!data) return []
  return data.previous ? [data.previous, data.current] : [data.current]
})

async function observe(pending: Promise<void>) {
  state.value = reader.snapshot()
  await pending
  state.value = reader.snapshot()
}
function navigate(kind: 'versions' | 'bindings', direction: HistoryNavigation) {
  void observe(kind === 'versions' ? reader.loadVersions(direction) : reader.loadImpact(direction))
}
function refresh() {
  reader.reset(props.channel.id)
  navigate('versions', 'refresh')
  navigate('bindings', 'refresh')
}
function compare(version: string) {
  if (version !== summary.value?.previous?.id) void observe(reader.compare(version))
}
watch(() => props.channel.id, refresh, { immediate: true })
onBeforeUnmount(() => reader.reset())
</script>

<template>
  <el-dialog :model-value="true" title="版本对比与路由影响" width="min(840px, calc(100vw - 24px))" top="5vh"
    data-testid="channel-impact-dialog" @closed="emit('close')">
    <div class="impact-body" v-loading="state.bindings.loading">
      <strong>{{ channel.name }}</strong>
      <el-alert v-if="state.bindings.error || state.versions.error" type="error" :closable="false" show-icon
        :title="state.bindings.error || state.versions.error" />
      <template v-if="summary && !state.bindings.error">
        <div class="versions">
          <section v-for="version in sides" :key="version.id" :data-side="version.is_current ? 'current' : 'previous'">
            <strong>{{ version.is_current ? '当前版本' : '历史版本' }}</strong>
            <div v-if="version.is_current" class="current-time">{{ time(version.created_at) }}</div>
            <template v-else>
              <el-select aria-label="选择对比的历史版本" :model-value="version.id" :disabled="state.versions.loading" @change="compare">
                <el-option v-for="row in options" :key="row.id" :value="row.id" :title="row.id" :label="`${time(row.created_at)} · ${shortId(row.id)}`" />
              </el-select>
              <div v-if="state.versions.history.length || state.versions.next" class="actions">
                <el-button size="small" :disabled="state.versions.loading || !state.versions.history.length" @click="navigate('versions', 'previous')">上一页版本</el-button>
                <el-button size="small" :disabled="state.versions.loading || !state.versions.next" @click="navigate('versions', 'next')">下一页版本</el-button>
              </div>
            </template>
            <div class="mono muted small-text version-id">{{ version.id }}</div>
            <div class="actions">
              <el-button link type="primary" @click="emit('history', 'calls', version)">调用记录</el-button>
              <el-button v-if="external" link type="primary" @click="emit('history', 'probes', version)">试调历史</el-button>
            </div>
          </section>
        </div>
        <p v-if="!summary.previous" class="muted">该渠道只有当前版本。</p>
        <p v-else-if="!summary.changes.length" class="muted">两个版本的对比项相同。</p>
        <dl v-else class="changes" aria-label="配置差异">
          <template v-for="change in summary.changes" :key="change.field">
            <dt>{{ changeLabels[change.field] }}</dt>
            <dd v-if="change.before || change.after"><span>{{ change.before || '未设置' }}</span><span class="muted"> → </span><strong>{{ change.after || '未设置' }}</strong></dd>
            <dd v-else>{{ change.field === 'credentials' ? '已轮换' : '已变更' }}</dd>
          </template>
        </dl>
        <h3>路由影响</h3>
        <p v-if="!summary.published" class="muted">该渠道暂无已发布的路由绑定。</p>
        <p v-else-if="!summary.older" class="muted">全部 {{ summary.published }} 条已发布绑定均使用当前版本。</p>
        <template v-else>
          <p>共 {{ summary.published }} 条已发布绑定，<strong>{{ summary.older }} 条仍引用旧版本</strong>。</p>
          <article v-for="binding in state.bindings.rows" :key="binding.id" data-testid="older-channel-binding">
            <div>
              <strong>{{ binding.model_name }}</strong>
              <el-tag v-if="!binding.model_enabled" size="small" type="info">模型已暂停</el-tag>
              <div>上游模型 {{ binding.upstream_model }} · 路由 r{{ binding.route_revision }}</div>
              <div class="mono muted small-text">{{ binding.channel_version_id }}</div>
            </div>
            <el-tag v-if="binding.channel_version_id === summary.previous?.id" size="small" type="warning">对比中</el-tag>
            <el-button v-else link type="primary" @click="compare(binding.channel_version_id)">对比此版</el-button>
          </article>
          <div v-if="state.bindings.history.length || state.bindings.next" class="actions">
            <el-button size="small" :disabled="!state.bindings.history.length" @click="navigate('bindings', 'previous')">上一页绑定</el-button>
            <el-button size="small" :disabled="!state.bindings.next" @click="navigate('bindings', 'next')">下一页绑定</el-button>
          </div>
        </template>
      </template>
    </div>
    <template #footer>
      <el-button @click="emit('close')">关闭</el-button>
      <el-button :icon="Refresh" :disabled="state.bindings.loading" @click="refresh">刷新对比</el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.impact-body { min-height: 120px; max-height: min(72vh, calc(100dvh - 160px)); overflow-y: auto; overflow-wrap: anywhere; padding: 0 4px; }
.versions { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(295px, 100%), 1fr)); gap: 12px; margin: 14px 0; }
.versions section { min-width: 0; padding: 12px; border: 1px solid var(--el-border-color); border-radius: 8px; }
.versions .el-select, .current-time { width: 100%; min-height: 32px; margin: 8px 0; }
.current-time { display: flex; align-items: center; }
.actions, article { display: flex; gap: 8px 12px; align-items: center; flex-wrap: wrap; margin-top: 10px; }
.actions .el-button { margin: 0; }
.changes { display: grid; grid-template-columns: 108px minmax(0, 1fr); gap: 10px; padding: 12px; background: var(--el-fill-color-light); border-radius: 8px; }
.changes dt { color: var(--el-text-color-secondary); }
.changes dd { margin: 0; }
h3 { font-size: 15px; margin: 20px 0 8px; }
article { border-top: 1px solid var(--el-border-color-lighter); padding: 10px 0 0; justify-content: space-between; line-height: 1.7; }
article > div { min-width: 0; }
article strong { margin-right: 6px; }
</style>
