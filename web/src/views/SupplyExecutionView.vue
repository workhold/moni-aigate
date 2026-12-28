<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import PageHeader from '../components/PageHeader.vue'
import ErrorNotice from '../components/ErrorNotice.vue'
import { request, errorText } from '../api'
import { canReadPlatformHistory, isAdmin, session } from '../session'
import { parseSupplyExecutionChannels, parseSupplyExecutionDetail, requestLookupPath } from '../supply-execution'
import type { SupplyChannel } from '../supply-execution'
import ChannelRequestHistory from '../components/ChannelRequestHistory.vue'
import GatewayProbeHistory from '../components/GatewayProbeHistory.vue'
const executionFields = ['attempts', 'completed', 'failed', 'pending', 'unknown', 'conflicts'] as const
const channels = ref<SupplyChannel[]>([]), selected = ref(''), detail = ref<ReturnType<typeof parseSupplyExecutionDetail> | null>(null)
const loading = ref(false), error = ref('')
const historyOpen = ref(false), probeOpen = ref(false), historyChannel = ref<any>(null), probeChannel = ref<any>(null)
async function loadChannels() { if (!canReadPlatformHistory.value) return; loading.value=true; error.value=''; try { const response=await request('/platform/supply-execution/channels'); channels.value=parseSupplyExecutionChannels(response.data).channels; if (!selected.value || !channels.value.some(row=>row.id===selected.value)) selected.value=channels.value[0]?.id || '' } catch (e) { error.value=errorText(e) } finally { loading.value=false } }
async function loadDetail() { if (!selected.value || !canReadPlatformHistory.value) { detail.value=null; return }; loading.value=true; error.value=''; try { const response=await request(`/platform/supply-execution/channels/${selected.value}`); detail.value=parseSupplyExecutionDetail(response.data) } catch (e) { error.value=errorText(e); detail.value=null } finally { loading.value=false } }
function refresh() { void loadChannels().then(() => loadDetail()) }
watch([canReadPlatformHistory, () => session.me?.user.id, () => session.me?.csrf_token], () => { if (canReadPlatformHistory.value) refresh() }, { immediate:true })
watch(selected, () => { if (selected.value) void loadDetail() })
const selectedChannel = computed(() => channels.value.find(row=>row.id===selected.value))
function openHistory(version: any) { if (!detail.value) return; historyChannel.value = { id: detail.value.channel.id, name: detail.value.channel.name, currentVersion: detail.value.versions.find(row => row.current)?.id || version.id, initialVersion: { id: version.id, channel_id: detail.value.channel.id, created_at: version.created_at, is_current: version.current } }; historyOpen.value = true }
function openProbe(version: any) { if (!detail.value) return; probeChannel.value = { id: detail.value.channel.id, name: detail.value.channel.name, currentVersion: detail.value.versions.find(row => row.current)?.id || version.id, initialVersion: { id: version.id, channel_id: detail.value.channel.id, created_at: version.created_at, is_current: version.current } }; probeOpen.value = true }
</script>
<template>
  <div v-if="canReadPlatformHistory" class="supply-execution" data-testid="supply-execution-workbench">
    <PageHeader eyebrow="SUPPLY & EXECUTION" title="供应与执行工作台" description="只读查看渠道版本、凭据池状态、发现与试调结果、下游快照摘要和执行证据。">
      <el-button data-testid="supply-execution-refresh" :icon="Refresh" :loading="loading" @click="refresh">刷新</el-button>
      <el-button v-if="isAdmin" data-testid="supply-execution-admin-link" @click="$router.push('/platform/channels')">渠道配置</el-button>
    </PageHeader>
    <ErrorNotice :message="error" @retry="refresh" />
    <section class="panel supply-picker"><div class="panel-header"><div><div class="panel-title">选择渠道</div><div class="panel-subtitle">页面只读取平台同源接口，不执行探测、发现、回放或下游刷新。</div></div></div><div class="panel-body"><el-select v-model="selected" data-testid="supply-execution-channel-select" placeholder="选择渠道" filterable style="width:min(100%, 420px)"><el-option v-for="row in channels" :key="row.id" :label="`${row.name} · ${row.channel_type}`" :value="row.id" /></el-select><span v-if="selectedChannel" class="muted">{{ selectedChannel.status }} · 凭据池 {{ selectedChannel.credential_pool }}</span></div></section>
    <template v-if="detail">
      <section class="metric-grid" data-testid="supply-execution-detail"><div class="metric-card"><span>渠道状态</span><strong>{{ detail.channel.status }}</strong><small>{{ detail.channel.kind }}</small></div><div class="metric-card"><span>凭据池</span><strong>{{ detail.credential_pool.active }} / {{ detail.credential_pool.total }}</strong><small>已撤销 {{ detail.credential_pool.revoked }}</small></div><div class="metric-card"><span>最近发现 / 试调</span><strong>{{ detail.discovery?.status || 'unknown' }}</strong><small>发现 {{ detail.discovery?.status || 'unknown' }} · 试调 {{ detail.trial?.status || 'unknown' }} · {{ detail.discovery?.model_count || 0 }} 个模型 · {{ detail.discovery?.usage_status || 'unknown' }} · <button data-testid="supply-execution-history-link" class="inline-link" @click="openProbe(detail.versions.find(row => row.current) || detail.versions[0])">查看试调历史</button></small></div><div class="metric-card"><span>下游连接器</span><strong>{{ detail.connector.read_snapshot ? '可读取' : '不可读取' }}</strong><small>差异 {{ detail.connector.diff_count }} · {{ detail.connector.blocked_reason || '只读' }}</small></div></section>
      <section class="panel"><div class="panel-header"><div><div class="panel-title">版本与凭据池</div><div class="panel-subtitle">历史版本保持只读，点击版本进入既有调用记录。</div></div></div><el-table :data="detail.versions" data-testid="supply-execution-version"><el-table-column label="版本"><template #default="{row}"><span :data-current="row.current ? 'true' : 'false'"><button data-testid="supply-execution-version-link" class="inline-link" @click="openHistory(row)">{{ row.id }}</button></span></template></el-table-column><el-table-column prop="status" label="状态" /><el-table-column prop="protocol" label="协议" /><el-table-column prop="region" label="区域" /><el-table-column prop="created_at" label="创建时间" /></el-table></section>
      <section class="panel"><div class="panel-header"><div><div class="panel-title">执行质量聚合</div><div class="panel-subtitle">最近 24 小时，缺失证据保留为 unknown。</div></div></div><dl class="panel-body execution-summary"><div v-for="field in executionFields" :key="field"><dt>{{ field }}</dt><dd>{{ detail.execution[field] }}</dd></div></dl></section>
      <section class="panel"><div class="panel-header"><div><div class="panel-title">最近上游尝试</div><div class="panel-subtitle">请求 ID 可下钻查单，渠道版本进入调用记录。</div></div></div><el-table :data="detail.attempts" data-testid="supply-execution-attempt" empty-text="暂无最近尝试"><el-table-column label="请求 ID" min-width="220"><template #default="{row}"><router-link data-testid="supply-execution-request-link" :to="requestLookupPath(row.request_id, row.tenant_id)">{{ row.request_id }}</router-link></template></el-table-column><el-table-column prop="upstream_model" label="上游模型" /><el-table-column prop="delivery_state" label="交付" /><el-table-column prop="protocol_outcome" label="协议" /><el-table-column prop="usage_status" label="供应商用量" /><el-table-column prop="cost_status" label="成本" /><el-table-column label="证据"><template #default="{row}">{{ row.evidence_stage_count }} 阶段 · {{ row.conflict ? '冲突' : '无冲突' }}</template></el-table-column></el-table></section>
      <ChannelRequestHistory v-model="historyOpen" :channel="historyChannel" />
      <GatewayProbeHistory v-model="probeOpen" :channel="probeChannel" />
    </template>
  </div>
  <el-alert v-else type="warning" :closable="false" title="需要平台只读权限" />
</template>
<style scoped>.supply-picker{margin-bottom:24px}.supply-picker .panel-body{display:flex;gap:18px;align-items:center;flex-wrap:wrap}.execution-summary{display:grid;grid-template-columns:repeat(6,minmax(0,1fr));gap:16px}.execution-summary dt{color:#8793a4;font-size:11px}.execution-summary dd{margin:6px 0 0;font-size:20px;font-weight:600}@media(max-width:700px){.execution-summary{grid-template-columns:repeat(2,minmax(0,1fr))}}</style>
