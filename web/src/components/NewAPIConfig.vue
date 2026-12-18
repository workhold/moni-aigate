<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { errorText, request } from '../api'
import { time } from '../format'
import type { ProbeHistoryChannel } from '../gateway-probe-history'
import { channelStatus, gatewayChanges, gatewayImpact, modelLines, parseAdminConnector, parseGatewayConfig } from '../new-api-admin'
import type { AdminConnectorView, GatewayConfig } from '../new-api-admin'

const props = defineProps<{ channel: ProbeHistoryChannel }>()
const emit = defineEmits<{ close: [] }>()
const view = shallowRef<GatewayConfig | null>(null)
const connector = shallowRef<AdminConnectorView | null>(null)
const connection = ref(''), busy = ref(false), error = ref('')
const tab = ref('channels'), page = ref(1), pageSize = 15
const changes = computed(() => view.value?.current ? gatewayChanges(view.value.current, view.value.previous) : [])
const routes = computed(() => view.value?.current ? gatewayImpact(view.value) : [])
const channels = computed(() => view.value?.current?.channels ?? [])
const total = computed(() => tab.value === 'channels' ? channels.value.length : tab.value === 'changes' ? changes.value.length : routes.value.length)
const messages: Record<string, string> = {
  read_failed: '连接失败，请检查管理地址与网络。', incomplete: '渠道列表不完整，请检查网关响应。',
  access_denied: '读取被拒绝，请检查管理凭据及渠道读取权限。',
}
function visibleRows<T>(rows: T[]) { return rows.slice((page.value - 1) * pageSize, page.value * pageSize) }

let generation = 0
async function load(refresh = false) {
  const ticket = ++generation
  const active = () => ticket === generation
  const channel = props.channel.id, path = `/platform/channels/${channel}/new-api`
  busy.value = true
  error.value = ''
  try {
    if (refresh && view.value && connection.value) {
      await request(`${path}/refresh`, 'POST', {
        expected_version: view.value.version_id, expected_observation: view.value.observation_id, connection: connection.value,
      }, undefined, active)
      if (!active()) return
    }
    const result = await request(path, 'GET', undefined, undefined, active)
    if (!active()) return
    const data = parseGatewayConfig(result.data, channel)
    view.value = data
    try {
      connector.value = parseAdminConnector((await request(`/platform/channels/${channel}/admin-connector`, 'GET', undefined, undefined, active)).data)
    } catch { if (active()) connector.value = null }
    connection.value = data.connections.find(item => item.name === data.last_connection)?.name ?? data.connections[0]?.name ?? ''
    page.value = 1
  } catch (cause) {
    if (active()) error.value = errorText(cause)
  } finally {
    if (active()) busy.value = false
  }
}
watch(tab, () => { page.value = 1 })
watch(() => props.channel.id, () => {
  view.value = null
  connector.value = null
  tab.value = 'channels'
  connection.value = ''
  void load()
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { generation++ })
</script>

<template>
  <el-dialog :model-value="true" title="New API 网关配置" width="min(860px, calc(100vw - 24px))" top="5vh" data-testid="new-api-config" @closed="emit('close')">
    <div class="config-body" v-loading="busy">
      <strong>{{ channel.name }}</strong>
      <el-alert v-if="error" :title="error" type="error" :closable="false" />
      <template v-if="view">
        <div v-if="view.connections.length" class="connection">
          <el-select v-model="connection" aria-label="管理连接" :disabled="busy">
            <el-option v-for="item in view.connections" :key="item.name" :value="item.name" :label="`${item.name} · ${item.admin_url}`" />
          </el-select>
          <el-button type="primary" :icon="Refresh" :loading="busy" :disabled="!connection || !view.enabled || !!error" @click="load(true)">刷新网关配置</el-button>
        </div>
        <el-alert v-else :title="view.config_valid ? '请先在服务端为此渠道配置具有渠道读取权限的 New API 管理连接。' : '管理连接配置读取失败，请检查服务端配置。'" type="warning" :closable="false" />
        <p v-if="!view.enabled" class="muted">渠道已停用或隔离，可查看最近保存的配置。</p>
        <div v-if="connector" class="connector-capabilities" data-testid="admin-connector-capabilities">
          <el-tag size="small" type="info">只读连接器 · {{ connector.capabilities.kind }}</el-tag>
          <span class="muted">可读取快照、生成差异草稿；不能写入下游配置。</span>
          <el-tag v-if="connector.change_plan" size="small" :type="connector.change_plan.summary.add + connector.change_plan.summary.remove + connector.change_plan.summary.change ? 'warning' : 'success'">
            差异草稿 新增 {{ connector.change_plan.summary.add }} · 移除 {{ connector.change_plan.summary.remove }} · 变更 {{ connector.change_plan.summary.change }}
          </el-tag>
        </div>
        <el-alert v-if="view.error_code" type="error" :closable="false" :title="`${view.last_connection} · ${time(view.last_attempt)} 刷新失败。${messages[view.error_code]}`" />
        <template v-if="view.current">
          <p class="saved">最近成功读取 {{ time(view.current.observed_at) }} · {{ view.current.connection }} · {{ view.current.admin_url }}</p>
          <el-tabs v-model="tab">
            <el-tab-pane name="channels" :label="`内部渠道 (${channels.length})`">
              <article v-for="row in visibleRows(channels)" :key="row.id" data-testid="new-api-channel">
                <header><strong>{{ row.name }}</strong><el-tag :type="row.status === 1 ? 'success' : 'info'" size="small">{{ channelStatus(row.status) }}</el-tag></header>
                <div class="muted">渠道 #{{ row.id }} · 优先级 {{ row.priority || '未设置' }} · 权重 {{ row.weight || '未设置' }}</div>
                <div v-for="model in modelLines(row)" :key="model" class="mono">{{ model }}</div>
              </article>
              <el-empty v-if="!channels.length" :image-size="55" description="该网关暂无内部渠道" />
            </el-tab-pane>
            <el-tab-pane name="changes" :label="`配置差异 (${changes.length})`">
              <p v-if="view.previous" class="muted">与 {{ time(view.previous.observed_at) }} 的成功快照对比</p>
              <article v-for="change in visibleRows(changes)" :key="change.id" data-testid="new-api-change">
                <header><strong>{{ change.name }} · #{{ change.id }}</strong><el-tag size="small">{{ change.kind }}</el-tag></header>
                <div v-for="line in change.lines" :key="line">{{ line }}</div>
              </article>
              <el-empty v-if="!changes.length" :image-size="55" :description="view.previous ? '两次读取的配置相同' : '首次成功读取，下一次刷新后可对比'" />
            </el-tab-pane>
            <el-tab-pane name="routes" :label="`路由影响 (${routes.length})`">
              <p class="muted">按已发布的上游模型名匹配。实际派发请查看调用记录。</p>
              <el-alert v-if="view.truncated" title="仅展示前 1000 条绑定，影响范围可能更大。" type="warning" :closable="false" />
              <article v-for="route in visibleRows(routes)" :key="JSON.stringify([route.model_name, route.upstream_model])" data-testid="new-api-route">
                <header><strong>{{ route.model_name }} → {{ route.upstream_model }}</strong><el-tag v-if="route.changed" size="small" type="warning">配置有变化</el-tag></header>
                <div>路由 r{{ route.revision }} · {{ route.enabled ? '已启用' : '模型已暂停' }} · {{ route.status }}</div>
                <div v-for="target in route.targets" :key="target" class="muted">{{ target }}</div>
              </article>
              <el-empty v-if="!routes.length" :image-size="55" description="该渠道暂无已发布的绑定" />
            </el-tab-pane>
          </el-tabs>
          <div v-if="total > pageSize" class="pagination">
            <el-button size="small" :disabled="page === 1" @click="page--">上一页</el-button>
            <span>{{ page }} / {{ Math.ceil(total / pageSize) }}</span>
            <el-button size="small" :disabled="page * pageSize >= total" @click="page++">下一页</el-button>
          </div>
        </template>
        <el-empty v-else :image-size="55" description="当前渠道版本暂无成功快照" />
      </template>
    </div>
    <template #footer>
      <el-button :disabled="busy" @click="load()">重读已存记录</el-button>
      <el-button @click="emit('close')">关闭</el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.config-body { min-height: 150px; max-height: min(72vh, calc(100dvh - 156px)); overflow-y: auto; overflow-wrap: anywhere; padding: 0 4px; }
.connection, header, .pagination { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.connection, .el-alert, .pagination { margin-top: 14px; }
.connection .el-select { flex: 1 1 230px; min-width: 0; }
.saved { margin: 14px 0 8px; font-size: 13px; }
.connector-capabilities { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; margin-top: 12px; font-size: 13px; }
article { padding: 12px 4px; border-bottom: 1px solid var(--el-border-color-lighter); line-height: 1.8; }
article .mono, .muted { font-size: 13px; }
.pagination { justify-content: flex-end; }
@media (max-width: 520px) {
  .config-body :deep(.el-tabs__item) { font-size: 12px; padding: 0 5px; }
}
</style>
