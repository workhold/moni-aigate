import { commerceDecimal, commerceObject, commerceText, commerceUUID } from './commerce.ts'
import { historyTime } from './gateway-probe-history.ts'

export interface GatewayChannel {
  id: string
  name: string
  status: number
  models: string[]
  mapping: Record<string, string>
  priority: string
  weight: string
}
export interface GatewaySnapshot { connection: string; admin_url: string; observed_at: string; channels: GatewayChannel[] }
export interface GatewayBinding { model_name: string; upstream_model: string; version_id: string; revision: string; enabled: boolean }
export interface GatewayConfig {
  channel_id: string; version_id: string; enabled: boolean; observation_id: string
  last_connection: string; last_attempt: string | null; error_code: string
  current: GatewaySnapshot | null; previous: GatewaySnapshot | null
  connections: { name: string; admin_url: string }[]; config_valid: boolean
  bindings: GatewayBinding[]; truncated: boolean
}

function invalid(): never { throw new Error('网关配置数据无效，请重新读取。') }
function flag(value: unknown) { return typeof value === 'boolean' ? value : invalid() }
function address(value: unknown) {
  const raw = commerceText(value, 512)
  const url = new URL(raw)
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash || url.pathname !== '/') invalid()
  return raw
}
function setting(value: unknown) {
  if (typeof value !== 'string' || value !== '' && !/^-?\d{1,19}$/.test(value)) invalid()
  return value
}

function optionalText(value: unknown, max: number) {
  return value === '' ? '' : commerceText(value, max)
}

function parseGatewayChannel(value: unknown): GatewayChannel {
  const row = commerceObject(value, ['id', 'name', 'status', 'models', 'mapping', 'priority', 'weight'])
  if (typeof row.status !== 'number' || ![1, 2, 3].includes(row.status) || !Array.isArray(row.models) ||
    !row.mapping || typeof row.mapping !== 'object' || Array.isArray(row.mapping)) invalid()
  const mapping = Object.entries(row.mapping).map(([from, to]) => [commerceText(from, 256), commerceText(to, 256)])
  return {
    id: commerceDecimal(row.id, true), name: commerceText(row.name, 256), status: row.status,
    models: row.models.map(model => commerceText(model, 256)), mapping: Object.fromEntries(mapping),
    priority: setting(row.priority), weight: setting(row.weight),
  }
}

function parseSnapshot(value: unknown): GatewaySnapshot | null {
  if (value === null) return null
  const snapshot = commerceObject(value, ['connection', 'admin_url', 'observed_at', 'channels'])
  if (!Array.isArray(snapshot.channels) || snapshot.channels.length > 500) invalid()
  const channels = snapshot.channels.map(parseGatewayChannel)
  if (new Set(channels.map(row => row.id)).size !== channels.length) invalid()
  return { connection: commerceText(snapshot.connection, 80), admin_url: address(snapshot.admin_url), observed_at: historyTime(snapshot.observed_at), channels }
}

export function parseGatewayConfig(value: unknown, channel: string): GatewayConfig {
  const view = commerceObject(value, ['channel_id', 'version_id', 'enabled', 'observation_id', 'last_connection', 'last_attempt',
    'error_code', 'current', 'previous', 'bindings', 'truncated', 'connections', 'config_valid'])
  const current = parseSnapshot(view.current), previous = parseSnapshot(view.previous)
  if (view.channel_id !== channel || !Array.isArray(view.connections) || !Array.isArray(view.bindings) ||
      typeof view.error_code !== 'string' || !['', 'read_failed', 'incomplete', 'access_denied'].includes(view.error_code) ||
      previous && (current?.admin_url !== previous.admin_url || current.connection !== previous.connection)) invalid()
  const connections = view.connections.map(item => {
    const row = commerceObject(item, ['name', 'admin_url'])
    return { name: commerceText(row.name, 80), admin_url: address(row.admin_url) }
  })
  const bindings = view.bindings.map(item => {
    const row = commerceObject(item, ['model_name', 'upstream_model', 'version_id', 'revision', 'enabled'])
    return { model_name: commerceText(row.model_name), upstream_model: commerceText(row.upstream_model, 256),
      version_id: commerceUUID(row.version_id), revision: commerceDecimal(row.revision, true), enabled: flag(row.enabled) }
  })
  return {
    channel_id: channel, version_id: commerceUUID(view.version_id), enabled: flag(view.enabled),
    observation_id: view.observation_id === '' ? '' : commerceUUID(view.observation_id),
    last_connection: view.last_connection === '' ? '' : commerceText(view.last_connection, 80),
    last_attempt: view.last_attempt === null ? null : historyTime(view.last_attempt), error_code: view.error_code,
    current, previous, connections, bindings, truncated: flag(view.truncated), config_valid: flag(view.config_valid),
  }
}

export function channelStatus(status: number) {
  return status === 1 ? '启用' : status === 2 ? '手动停用' : '自动停用'
}
export function mappedModel(row: GatewayChannel, model: string) {
  return Object.hasOwn(row.mapping, model) ? row.mapping[model] : model
}
export function modelLines(row: GatewayChannel) {
  return [...new Set([...row.models, ...Object.keys(row.mapping)])].sort().map(model => {
    const mapped = mappedModel(row, model)
    return mapped === model ? model : `${model} → ${mapped}`
  })
}

export function gatewayChanges(current: GatewaySnapshot, previous: GatewaySnapshot | null) {
  if (!previous) return []
  const before = new Map(previous.channels.map(row => [row.id, row]))
  const after = new Map(current.channels.map(row => [row.id, row]))
  const changes = []
  for (const id of new Set([...after.keys(), ...before.keys()])) {
    const old = before.get(id), next = after.get(id)
    if (!old || !next) {
      changes.push({ id, name: (old ?? next)!.name, kind: next ? '新增' : '移除', lines: modelLines((old ?? next)!) })
      continue
    }
    const lines: string[] = []
    function diff(label: string, left: string, right: string) {
      if (left !== right) lines.push(`${label} ${left || '未设置'} → ${right || '未设置'}`)
    }
    diff('名称', old.name, next.name)
    diff('状态', channelStatus(old.status), channelStatus(next.status))
    diff('优先级', old.priority, next.priority)
    diff('权重', old.weight, next.weight)
    const priorModels = new Set(old.models), nextModels = new Set(next.models)
    for (const model of nextModels) if (!priorModels.has(model)) lines.push(`新增模型 ${model}`)
    for (const model of priorModels) if (!nextModels.has(model)) lines.push(`移除模型 ${model}`)
    for (const model of new Set([...Object.keys(old.mapping), ...Object.keys(next.mapping)])) {
      diff(`映射 ${model}`, mappedModel(old, model), mappedModel(next, model))
    }
    if (lines.length) changes.push({ id, name: next.name, kind: '变更', lines })
  }
  return changes
}

function candidates(snapshot: GatewaySnapshot | null) {
  const index = new Map<string, GatewayChannel[]>()
  for (const channel of snapshot?.channels ?? []) {
    for (const model of channel.models) {
      const list = index.get(model) ?? []
      list.push(channel)
      index.set(model, list)
    }
  }
  return index
}

export function gatewayImpact(view: GatewayConfig) {
  const current = candidates(view.current), previous = candidates(view.previous)
  return view.bindings.map(binding => {
    const model = binding.upstream_model
    if (binding.version_id !== view.version_id) return { ...binding, status: '旧版本待核查', changed: false, targets: [] }
    const now = current.get(model) ?? [], before = previous.get(model) ?? []
    const available = now.filter(channel => channel.status === 1)
    const signature = (rows: GatewayChannel[]) => rows.map(row => JSON.stringify([row.id, row.status, mappedModel(row, model), row.priority, row.weight])).sort()
    const changed = !!view.previous && JSON.stringify(signature(now)) !== JSON.stringify(signature(before))
    const status = !now.length ? '目录缺失' : !available.length ? '全部停用' : `${available.length} 个启用渠道`
    return { ...binding, status, changed, targets: available.map(row => `${row.name} → ${mappedModel(row, model)}`) }
  })
}

export interface AdminCapabilities {
  kind: string
  read_snapshot: boolean
  build_change_plan: boolean
  write: boolean
  blocked_reason: string
  connections: string[]
}
export interface AdminChangePlan {
  kind: string
  summary: { add: number; remove: number; change: number }
}
export interface AdminConnectorView {
  capabilities: AdminCapabilities
  observed_at: string | null
  error_code: string
  change_plan: AdminChangePlan | null
}

export function parseAdminConnector(value: unknown): AdminConnectorView {
  const view = commerceObject(value, ['capabilities', 'observed_at', 'error_code', 'current', 'previous', 'change_plan'])
  const caps = commerceObject(view.capabilities, ['kind', 'read_snapshot', 'build_change_plan', 'write', 'blocked_reason', 'connections'])
  if (!Array.isArray(caps.connections) || caps.connections.length > 256) invalid()
  const capabilities: AdminCapabilities = {
    kind: commerceText(caps.kind, 32), read_snapshot: flag(caps.read_snapshot), build_change_plan: flag(caps.build_change_plan),
    write: flag(caps.write), blocked_reason: optionalText(caps.blocked_reason, 64),
    connections: caps.connections.map(name => commerceText(name, 80)),
  }
  if (capabilities.write) invalid()
  let change_plan: AdminChangePlan | null = null
  if (view.change_plan !== null) {
    const plan = commerceObject(view.change_plan, ['kind', 'changes', 'summary'])
    const summary = commerceObject(plan.summary, ['add', 'remove', 'change'])
    const count = (raw: unknown) => { if (typeof raw !== 'number' || !Number.isSafeInteger(raw) || raw < 0) invalid(); return raw }
    change_plan = { kind: commerceText(plan.kind, 32), summary: { add: count(summary.add), remove: count(summary.remove), change: count(summary.change) } }
    if (change_plan.kind !== capabilities.kind) invalid()
  }
  return {
    capabilities,
    observed_at: view.observed_at === null ? null : historyTime(view.observed_at),
    error_code: optionalText(view.error_code, 64),
    change_plan,
  }
}
