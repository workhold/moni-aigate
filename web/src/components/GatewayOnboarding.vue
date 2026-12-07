<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ApiError, errorText, request } from '../api'
import { readConfigurationRows, unknownCostWriteResult } from '../cost-aware-routing'
import { discoveryRequest, parseDiscoveryView } from '../discovery'
import { createKeyAccessScope, keyAccessContext } from '../key-access-policy'
import { gatewayCreated, gatewayCreateBody, gatewayKinds, gatewayProbeReadPath, gatewayProbeRequest, gatewayRouteTarget, parseGatewayProbe } from '../gateway-onboarding'
import type { GatewayBindingDraft, GatewayChannel, GatewayProbe, GatewayRouteTarget } from '../gateway-onboarding'
import { isAdmin, session } from '../session'
import channelDefaults from '../channel-defaults.json'

const props = defineProps<{ modelValue: boolean; existing: GatewayChannel | null }>()
const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  changed: []
  review: [target: GatewayRouteTarget, binding: GatewayBindingDraft]
}>()

function initialForm() { return { name: '', baseURL: '', secret: '', region: channelDefaults.region, cidrs: '', kind: 'new_api' } }
const form = ref(initialForm())
const channel = ref<GatewayChannel | null>(null)
const models = ref<string[]>([])
const selected = ref('')
const consent = ref(false)
const directoryRead = ref(false)
const directoryID = ref('')
const probe = ref<GatewayProbe | null>(null)
const probeRequestID = ref('')
const targets = ref<GatewayRouteTarget[]>([])
const targetID = ref('')
const busy = ref<'create' | 'discover' | 'probe' | 'readback' | 'review' | ''>('')
const error = ref('')
const unknownCreate = ref(false)
const unknownProbe = ref(false)
const context = computed(() => keyAccessContext(session.me?.user.id, session.me?.tenant?.id, session.me?.user.platform_role))
const scope = createKeyAccessScope()
const visible = computed({ get: () => props.modelValue, set: value => emit('update:modelValue', value) })
const mayRead = computed(() => !!channel.value?.enabled && !channel.value?.quarantined)
const mayProbe = computed(() => mayRead.value && directoryRead.value && models.value.includes(selected.value) && consent.value && !probe.value && !unknownProbe.value && !busy.value)

function resetObservation() {
  probe.value = null
  probeRequestID.value = ''
  targets.value = []
  targetID.value = ''
  consent.value = false
}

function reset() {
  scope.reset(context.value)
  form.value = initialForm()
  channel.value = null
  models.value = []
  selected.value = ''
  directoryRead.value = false
  directoryID.value = ''
  busy.value = ''
  error.value = ''
  unknownCreate.value = false
  unknownProbe.value = false
  resetObservation()
}

function selectModel() {
  resetObservation()
  error.value = ''
}

async function create() {
  if (!isAdmin.value || !visible.value || busy.value || unknownCreate.value) return
  error.value = ''
  let body: ReturnType<typeof gatewayCreateBody>
  try { body = gatewayCreateBody(form.value) } catch (e) { error.value = errorText(e); return }
  const ticket = scope.ticket('operation'), active = () => scope.accepts(ticket)
  busy.value = 'create'
  let created = false
  try {
    const response = await request<unknown>('/platform/channels', 'POST', body, undefined, active)
    if (!active()) return
    created = true
    form.value.secret = ''
    channel.value = gatewayCreated(response.data, body)
    emit('changed')
  } catch (e) {
    if (!active()) return
    unknownCreate.value = created || unknownCostWriteResult(e)
    if (unknownCreate.value) {
      form.value.secret = ''
      emit('changed')
      error.value = '渠道创建结果待核对。请关闭向导，在列表里检查已有渠道，再决定是否重新提交。'
    } else error.value = errorText(e)
  } finally {
    if (active()) busy.value = ''
  }
  if (active() && channel.value && mayRead.value) await discover()
}

async function discover() {
  if (!isAdmin.value || !visible.value || !mayRead.value || !channel.value || busy.value || unknownProbe.value) return
  const current = channel.value, ticket = scope.ticket('operation'), active = () => scope.accepts(ticket)
  const operation = discoveryRequest(current.id, current.current_version, 'openai')
  busy.value = 'discover'
  error.value = ''
  directoryRead.value = false
  directoryID.value = ''
  models.value = []
  selected.value = ''
  resetObservation()
  try {
    const response = await request<unknown>(operation.path, operation.method, operation.body, undefined, active)
    const result = parseDiscoveryView(response.data)
    if (result.channel_id !== current.id || result.channel_version_id !== current.current_version || result.format !== 'openai' ||
        result.status !== 'completed' || result.stale) throw new Error('目录与当前渠道版本不符，请从渠道列表重新打开向导。')
    if (!active()) return
    models.value = result.models
    directoryID.value = result.id
    directoryRead.value = true
    if (result.models.length === 1) selected.value = result.models[0]!
  } catch (e) {
    if (active()) error.value = errorText(e)
  } finally {
    if (active()) busy.value = ''
  }
}

async function runProbe() {
  if (!isAdmin.value || !visible.value || !mayProbe.value || !channel.value) return
  const current = channel.value, model = selected.value, ticket = scope.ticket('operation'), active = () => scope.accepts(ticket)
  const operation = gatewayProbeRequest(current, model, directoryID.value)
  resetObservation()
  busy.value = 'probe'
  error.value = ''
  try {
    const response = await request<unknown>(operation.path, 'POST', operation.body, undefined, active)
    if (!active()) return
    probeRequestID.value = response.request_id
    probe.value = parseGatewayProbe(response.data, model)
    unknownProbe.value = probe.value.status === 'pending'
  } catch (e) {
    if (!active()) return
    if (e instanceof ApiError) probeRequestID.value = e.requestId
    unknownProbe.value = unknownCostWriteResult(e)
    error.value = unknownProbe.value ? '试调结果待核对，可能已产生上游用量。请根据请求 ID 核查原试调记录。' : errorText(e)
  } finally {
    if (active()) busy.value = ''
  }
}

async function readProbe() {
  if (!isAdmin.value || !visible.value || !unknownProbe.value || !channel.value || busy.value) return
  const model = selected.value, operation = gatewayProbeRequest(channel.value, model, directoryID.value)
  const ticket = scope.ticket('operation'), active = () => scope.accepts(ticket)
  busy.value = 'readback'
  error.value = ''
  try {
    const response = await request<unknown>(gatewayProbeReadPath(operation), 'GET', undefined, undefined, active)
    if (!active()) return
    const result = parseGatewayProbe(response.data, model)
    if (probe.value && probe.value.id !== result.id) throw new Error('核查读到了不同的试调记录。')
    probe.value = result
    unknownProbe.value = result.status === 'pending'
  } catch (e) {
    if (active()) error.value = e instanceof ApiError && e.status === 404
      ? '尚未查到原试调记录。请稍后再次查询。'
      : errorText(e)
  } finally {
    if (active()) busy.value = ''
  }
}

async function loadTargets() {
  if (!isAdmin.value || !visible.value || !probe.value?.ok || busy.value) return
  const ticket = scope.ticket('operation'), active = () => scope.accepts(ticket)
  busy.value = 'review'
  error.value = ''
  try {
    const rows = await readConfigurationRows('/platform/models', active)
    if (active()) targets.value = rows.map(gatewayRouteTarget).filter((target): target is GatewayRouteTarget => target !== null)
  } catch (e) {
    if (active()) error.value = errorText(e)
  } finally {
    if (active()) busy.value = ''
  }
}

function review() {
  const target = targets.value.find(item => item.id === targetID.value)
  if (!isAdmin.value || !visible.value || !target || !channel.value || !probe.value?.ok || busy.value) return
  const draft = { channel_id: channel.value.id, channel_version_id: channel.value.current_version, upstream_model: selected.value }
  visible.value = false
  emit('review', target, draft)
}

watch(() => [props.modelValue, props.existing, context.value], () => {
  reset()
  if (props.modelValue && isAdmin.value) channel.value = props.existing
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(reset)
</script>

<template>
  <el-dialog v-model="visible" title="接入上游网关" width="min(680px, calc(100vw - 24px))" destroy-on-close
    :show-close="!busy" :close-on-press-escape="!busy" :close-on-click-modal="false">
    <div class="gateway-states" aria-label="接入状态">
      <el-tag :type="directoryRead ? 'success' : 'info'">{{ directoryRead ? '已连接 · 目录已读取' : '待验证连接' }}</el-tag>
      <el-tag :type="probe?.ok ? 'success' : 'info'">{{ probe?.ok ? '流式试调通过' : '待验证试调' }}</el-tag>
      <el-tag type="warning">商用发布未开放</el-tag>
    </div>
    <el-alert v-if="error" :title="error" :type="unknownCreate || unknownProbe ? 'warning' : 'error'" :closable="false" show-icon />
    <p v-if="probeRequestID" class="field-hint gateway-break">请求 ID <span class="mono">{{ probeRequestID }}</span></p>

    <el-form v-if="!channel" label-position="top" :disabled="!!busy || unknownCreate" @submit.prevent="create">
      <el-form-item label="网关类型" required>
        <el-select v-model="form.kind" aria-label="网关类型">
          <el-option v-for="kind in gatewayKinds" :key="kind.id" :label="kind.title" :value="kind.id" />
        </el-select>
      </el-form-item>
      <el-form-item label="网关名称" required><el-input v-model="form.name" aria-label="网关名称" maxlength="200" /></el-form-item>
      <el-form-item label="上游基础 URL" required>
        <el-input v-model="form.baseURL" aria-label="上游基础 URL" placeholder="https://gateway.example.com/v1" autocomplete="off" />
        <span class="field-hint">填写推理接口的基础地址。标准 OpenAI 兼容接口通常以 /v1 结尾。</span>
      </el-form-item>
      <el-form-item label="网关服务 Key" required><el-input v-model="form.secret" aria-label="网关服务 Key" type="password" autocomplete="new-password" /></el-form-item>
      <el-form-item label="数据地域" required><el-input v-model="form.region" aria-label="数据地域" maxlength="80" /></el-form-item>
      <el-form-item label="显式允许的出口 CIDR">
        <el-input v-model="form.cidrs" aria-label="显式允许的出口 CIDR" type="textarea" :rows="2" />
        <span class="field-hint">仅在确实需要私网渠道时填写，每行一个 CIDR。</span>
      </el-form-item>
    </el-form>

    <div v-else class="gateway-check">
      <strong class="gateway-break">{{ channel.name }}</strong>
      <p v-if="!mayRead" class="field-hint">请先在渠道列表恢复可用状态，再读取目录。</p>
      <p v-else-if="directoryRead && !models.length" class="field-hint">该服务 Key 的上游目录为空。</p>
      <el-button :loading="busy === 'discover'" :disabled="!mayRead || !!busy || unknownProbe" @click="discover">{{ directoryRead ? '重新读取模型目录' : '读取模型目录' }}</el-button>
      <el-form v-if="models.length" label-position="top">
        <el-form-item label="上游模型" required>
          <el-select v-model="selected" aria-label="上游模型" filterable :disabled="!!busy || unknownProbe" @change="selectModel">
            <el-option v-for="model in models" :key="model" :label="model" :value="model" />
          </el-select>
        </el-form-item>
        <template v-if="!probe">
          <el-checkbox v-model="consent" :disabled="!selected || !!busy || unknownProbe">允许发送一次固定试调，可能产生上游费用</el-checkbox>
          <el-button :loading="busy === 'probe'" :disabled="!mayProbe" @click="runProbe">试调 Chat 流式接口</el-button>
        </template>
      </el-form>
      <template v-if="probe">
        <el-alert :type="probe.ok ? 'success' : 'warning'" :title="probe.summary" :closable="false" show-icon />
        <p class="field-hint gateway-break">试调编号 <span class="mono">{{ probe.id }}</span> · 终态 {{ probe.terminal ? '已收到' : '未确认' }} · 最终用量 {{ probe.usage ? '已确认' : '未确认' }} · 上游成本待核对</p>
      </template>
      <el-button v-if="unknownProbe" :loading="busy === 'readback'" :disabled="!!busy" @click="readProbe">查询原试调</el-button>
      <template v-if="probe?.ok">
        <p class="field-hint">可带入一个尚无绑定、未启用且未公开的 Chat 模型。路由在独立编辑器中审核和发布。</p>
        <el-button :loading="busy === 'review'" :disabled="!!busy" @click="loadTargets">读取可审核的测试模型</el-button>
        <el-select v-if="targets.length" v-model="targetID" aria-label="审核用测试模型" filterable :disabled="!!busy">
          <el-option v-for="target in targets" :key="target.id" :label="target.public_name" :value="target.id" />
        </el-select>
        <router-link v-else to="/platform/catalog">查看模型与路由</router-link>
      </template>
    </div>

    <template #footer>
      <el-button :disabled="!!busy" @click="visible = false">关闭</el-button>
      <el-button v-if="!channel" type="primary" :loading="busy === 'create'" :disabled="!!busy || unknownCreate" @click="create">保存并发现模型</el-button>
      <el-button v-else-if="probe?.ok && targets.length" type="primary" :disabled="!targetID || !!busy" @click="review">带入路由草稿</el-button>
    </template>
  </el-dialog>
</template>

<style scoped>
.gateway-states { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 16px; }
.gateway-check { display: flex; flex-direction: column; align-items: flex-start; gap: 12px; margin-top: 16px; }
.gateway-check form, .gateway-check .el-alert, .el-select { width: 100%; }
.gateway-check .el-checkbox { height: auto; white-space: normal; margin: 0 12px 12px 0; }
.gateway-break { overflow-wrap: anywhere; }
.el-form { margin-top: 14px; }
</style>
