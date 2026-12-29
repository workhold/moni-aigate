import { commerceObject, commerceText, commerceUUID } from './commerce.ts'
import { historyTime } from './gateway-probe-history.ts'

export interface Sub2APIField { name: string; value: string }
export interface Sub2APIResource { type: 'account' | 'group' | 'proxy'; id: string; name: string; fields: Sub2APIField[]; models: string[] }
export interface Sub2APISnapshot { connection: string; admin_url: string; observed_at: string; resources: Sub2APIResource[] }
export interface Sub2APIConfig {
  channel_id: string; version_id: string; enabled: boolean; observation_id: string
  last_connection: string; last_attempt: string | null; error_code: string
  current: Sub2APISnapshot | null; previous: Sub2APISnapshot | null
  connections: { name: string; admin_url: string }[]; config_valid: boolean
}

function invalid(): never { throw new Error('Sub2API 管理快照格式无效，请重新读取。') }
function flag(value: unknown) { return typeof value === 'boolean' ? value : invalid() }
function text(value: unknown, max: number) { return commerceText(value, max) }
function address(value: unknown) {
  const raw = text(value, 512)
  let url: URL
  try { url = new URL(raw) } catch { return invalid() }
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.pathname !== '/' || url.search || url.hash) invalid()
  return raw
}
function resourceId(value: unknown) {
  const raw = text(value, 64)
  if (!/^[1-9]\d*$/.test(raw)) invalid()
  return raw
}
const fieldContracts: Record<Sub2APIResource['type'], { allowed: string[]; required: string[] }> = {
  account: { allowed: ['platform', 'status', 'account_type', 'schedulable', 'priority', 'proxy_id', 'oauth_status', 'session_status'], required: ['platform', 'status'] },
  group: { allowed: ['platform', 'status', 'model_allowlist_enabled'], required: ['platform', 'status'] },
  proxy: { allowed: ['protocol', 'host', 'port', 'status', 'expires_at'], required: ['protocol', 'host', 'port', 'status'] },
}
function parseResource(value: unknown): Sub2APIResource {
  const row = commerceObject(value, ['type', 'id', 'name', 'fields', 'models'])
  if (!['account', 'group', 'proxy'].includes(String(row.type)) || !Array.isArray(row.fields) || !Array.isArray(row.models) || row.fields.length > 32 || row.models.length > 1000) invalid()
  const type = row.type as Sub2APIResource['type'], contract = fieldContracts[type]
  const fields = row.fields.map(field => {
    const item = commerceObject(field, ['name', 'value'])
    return { name: text(item.name, 64), value: text(item.value, 512) }
  })
  const names = new Set<string>()
  for (const field of fields) {
    if (!contract.allowed.includes(field.name) || names.has(field.name)) invalid()
    names.add(field.name)
  }
  if (contract.required.some(name => !names.has(name))) invalid()
  const models = row.models.map(model => text(model, 256))
  if (type !== 'group' && models.length) invalid()
  if (new Set(models).size !== models.length) invalid()
  return { type, id: resourceId(row.id), name: text(row.name, 256), fields, models }
}
function parseSnapshot(value: unknown): Sub2APISnapshot | null {
  if (value === null) return null
  const row = commerceObject(value, ['connection', 'admin_url', 'observed_at', 'resources'])
  if (!Array.isArray(row.resources) || row.resources.length > 3000) invalid()
  const resources = row.resources.map(parseResource)
  if (new Set(resources.map(resource => `${resource.type}:${resource.id}`)).size !== resources.length) invalid()
  return { connection: text(row.connection, 80), admin_url: address(row.admin_url), observed_at: historyTime(row.observed_at), resources }
}
export function parseSub2APIConfig(value: unknown, channel: string): Sub2APIConfig {
  const row = commerceObject(value, ['channel_id', 'version_id', 'enabled', 'observation_id', 'last_connection', 'last_attempt', 'error_code', 'current', 'previous', 'connections', 'config_valid'])
  const current = parseSnapshot(row.current), previous = parseSnapshot(row.previous)
  if (row.channel_id !== channel || !Array.isArray(row.connections) || typeof row.error_code !== 'string' || !['', 'read_failed', 'incomplete', 'access_denied'].includes(row.error_code) || previous && (current?.connection !== previous.connection || current.admin_url !== previous.admin_url)) invalid()
  const connections = row.connections.map(item => {
    const connection = commerceObject(item, ['name', 'admin_url'])
    return { name: text(connection.name, 80), admin_url: address(connection.admin_url) }
  })
  if (new Set(connections.map(connection => connection.name)).size !== connections.length) invalid()
  return {
    channel_id: channel, version_id: commerceUUID(row.version_id), enabled: flag(row.enabled), observation_id: row.observation_id === '' ? '' : commerceUUID(row.observation_id),
    last_connection: row.last_connection === '' ? '' : text(row.last_connection, 80), last_attempt: row.last_attempt === null ? null : historyTime(row.last_attempt),
    error_code: row.error_code, current, previous, connections, config_valid: flag(row.config_valid),
  }
}
export function sub2APIChanges(current: Sub2APISnapshot, previous: Sub2APISnapshot | null) {
  if (!previous) return []
  const before = new Map(previous.resources.map(resource => [`${resource.type}:${resource.id}`, resource]))
  const after = new Map(current.resources.map(resource => [`${resource.type}:${resource.id}`, resource]))
  const changes: { id: string; name: string; kind: string; lines: string[] }[] = []
  for (const id of new Set([...before.keys(), ...after.keys()])) {
    const old = before.get(id), next = after.get(id)
    if (!old || !next) { changes.push({ id, name: (old ?? next)!.name, kind: next ? '新增' : '移除', lines: [`类型 ${(old ?? next)!.type}`] }); continue }
    const lines: string[] = []
    const oldFields = new Map(old.fields.map(field => [field.name, field.value]))
    const nextFields = new Map(next.fields.map(field => [field.name, field.value]))
    for (const field of new Set([...oldFields.keys(), ...nextFields.keys()])) {
      const left = oldFields.get(field) ?? '未知', right = nextFields.get(field) ?? '未知'
      if (left !== right) lines.push(`${field} ${left} → ${right}`)
    }
    if (JSON.stringify(old.models) !== JSON.stringify(next.models)) lines.push(`模型白名单 ${old.models.length} → ${next.models.length}`)
    if (lines.length) changes.push({ id, name: next.name, kind: '变更', lines })
  }
  return changes
}
