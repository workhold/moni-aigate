const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/
const TIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/
const MAX_CHANNEL_PAGE = 200

function invalid(message = '供应与执行响应格式无效。'): never { throw new Error(message) }

function object(value: unknown, fields: readonly string[]): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return invalid()
  const row = value as Record<string, unknown>
  if (Object.keys(row).length !== fields.length || fields.some(field => !Object.hasOwn(row, field))) return invalid('供应与执行响应字段与合同不一致。')
  return row
}

function text(value: unknown): string {
  if (typeof value !== 'string' || !value || /\p{Cc}/u.test(value)) return invalid('供应与执行响应文本无效。')
  return value
}

function uuid(value: unknown): string {
  const result = text(value)
  if (!UUID.test(result)) return invalid('供应与执行响应标识无效。')
  return result
}

function nullableText(value: unknown): string | null { return value === null || value === '' ? null : text(value) }

function timestamp(value: unknown): string {
  const result = text(value)
  if (!TIME.test(result) || !Number.isFinite(Date.parse(result))) return invalid('供应与执行响应时间无效。')
  return result
}

function nullableTime(value: unknown): string | null { return value === null ? null : timestamp(value) }

function count(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) return invalid('供应与执行响应计数无效。')
  return value
}

function nullableCount(value: unknown): number | null { return value === null ? null : count(value) }

function bool(value: unknown): boolean {
  if (typeof value !== 'boolean') return invalid('供应与执行响应布尔值无效。')
  return value
}

const channelFields = ['id', 'name', 'status', 'channel_type', 'current_version', 'version_created_at', 'credential_pool', 'discovery_status', 'trial_status', 'last_execution_at', 'pending_reconciliation'] as const
const versionFields = ['id', 'current', 'status', 'protocol', 'region', 'created_at'] as const
const attemptFields = ['request_id', 'tenant_id', 'channel_version', 'sequence', 'upstream_model', 'created_at', 'delivery_state', 'protocol_outcome', 'usage_status', 'cost_status', 'evidence_phase_count', 'conflict', 'downstream_request_id_recorded', 'drilldown_url'] as const

export interface SupplyChannel {
  id: string
  name: string
  status: string
  channel_type: string
  current_version: string
  version_created_at: string
  credential_pool: string
  discovery_status: string
  trial_status: string
  last_execution_at: string | null
  pending_reconciliation: number
}

export interface SupplyExecutionPage { channels: SupplyChannel[]; next_cursor: string }

export interface SupplyExecutionVersion {
  id: string
  current: boolean
  status: string
  protocol: string
  region: string
  created_at: string
}

export interface SupplyExecutionObservation {
  status: string
  created_at: string | null
  model_count: number
  usage_status: string
  error_code: string | null
}

export interface SupplyExecutionAttempt {
  request_id: string
  tenant_id: string
  channel_version_id: string
  sequence: number
  upstream_model: string
  created_at: string
  delivery_state: string
  protocol_outcome: string
  usage_status: string
  cost_status: string
  evidence_stage_count: number
  conflict: boolean
  downstream_request_exists: boolean
  lookup_url: string
}

export interface SupplyExecutionDetail {
  channel: { id: string; name: string; kind: string; status: string }
  versions: SupplyExecutionVersion[]
  credential_pool: { total: number; active: number; revoked: number }
  discovery: SupplyExecutionObservation | null
  trial: SupplyExecutionObservation | null
  connector: {
    kind: string
    read_snapshot: boolean
    build_change_plan: boolean
    write: false
    blocked_reason: string | null
    observed_at: string | null
    resource_count: number | null
    diff_count: number | null
  }
  execution: { attempts: number; completed: number; failed: number; pending: number; unknown: number; conflicts: number }
  attempts: SupplyExecutionAttempt[]
}

function parseChannel(value: unknown): SupplyChannel {
  const row = object(value, channelFields)
  return {
    id: uuid(row.id),
    name: text(row.name),
    status: text(row.status),
    channel_type: text(row.channel_type),
    current_version: uuid(row.current_version),
    version_created_at: timestamp(row.version_created_at),
    credential_pool: text(row.credential_pool),
    discovery_status: text(row.discovery_status),
    trial_status: text(row.trial_status),
    last_execution_at: nullableTime(row.last_execution_at),
    pending_reconciliation: count(row.pending_reconciliation),
  }
}

function parseCursor(value: unknown): string {
  if (typeof value !== 'string' || value.length > 512 || /\p{Cc}/u.test(value)) return invalid('供应与执行分页游标无效。')
  if (!value) return ''
  return uuid(value)
}

export function parseSupplyExecutionPage(value: unknown, nextCursor: unknown): SupplyExecutionPage {
  if (!Array.isArray(value) || value.length > MAX_CHANNEL_PAGE) return invalid('供应与执行渠道列表每页最多 200 条。')
  const channels = value.map(parseChannel)
  if (new Set(channels.map(row => row.id)).size !== channels.length) return invalid('供应与执行渠道列表包含重复渠道。')
  return { channels, next_cursor: parseCursor(nextCursor) }
}

export function parseSupplyExecutionChannels(value: unknown) {
  return { channels: parseSupplyExecutionPage(value, '').channels }
}

function parseVersion(value: unknown): SupplyExecutionVersion {
  const row = object(value, versionFields)
  return {
    id: uuid(row.id),
    created_at: timestamp(row.created_at),
    current: bool(row.current),
    status: text(row.status),
    protocol: text(row.protocol),
    region: text(row.region),
  }
}

function parseAttempt(value: unknown): SupplyExecutionAttempt {
  const row = object(value, attemptFields)
  const requestID = uuid(row.request_id), tenantID = uuid(row.tenant_id), lookupURL = text(row.drilldown_url)
  if (lookupURL !== requestLookupPath(requestID, tenantID)) return invalid('供应与执行请求下钻链接与租户来源不一致。')
  return {
    request_id: requestID,
    tenant_id: tenantID,
    channel_version_id: uuid(row.channel_version),
    sequence: count(row.sequence),
    upstream_model: text(row.upstream_model),
    created_at: timestamp(row.created_at),
    delivery_state: text(row.delivery_state),
    protocol_outcome: text(row.protocol_outcome),
    usage_status: text(row.usage_status),
    cost_status: text(row.cost_status),
    evidence_stage_count: count(row.evidence_phase_count),
    conflict: bool(row.conflict),
    downstream_request_exists: bool(row.downstream_request_id_recorded),
    lookup_url: lookupURL,
  }
}

function parseObservation(value: unknown): SupplyExecutionObservation | null {
  if (value === null) return null
  const row = object(value, ['status', 'created_at', 'model_count', 'usage_status', 'error_code'])
  return {
    status: text(row.status),
    created_at: nullableTime(row.created_at),
    model_count: count(row.model_count),
    usage_status: text(row.usage_status),
    error_code: nullableText(row.error_code),
  }
}

export function parseSupplyExecutionDetail(value: unknown): SupplyExecutionDetail {
  const row = object(value, ['id', 'name', 'status', 'channel_type', 'versions', 'credential_pool', 'discovery', 'trial', 'connector', 'execution_24h', 'recent_attempts'])
  const pool = object(row.credential_pool, ['total', 'active', 'revoked'])
  const connector = object(row.connector, ['kind', 'read_snapshot', 'build_change_plan', 'write', 'blocked_reason', 'observed_at', 'resource_count', 'diff_count'])
  const execution = object(row.execution_24h, ['attempts', 'completed', 'failed', 'pending', 'unknown', 'conflicts'])
  if (!Array.isArray(row.versions) || row.versions.length > 20 || !Array.isArray(row.recent_attempts) || row.recent_attempts.length > 50 || connector.write !== false) {
    return invalid('供应与执行详情边界无效。')
  }
  const versions = row.versions.map(parseVersion)
  if (versions.filter(version => version.current).length !== 1 || new Set(versions.map(version => version.id)).size !== versions.length) return invalid('供应与执行详情必须包含唯一的当前版本。')
  const attempts = row.recent_attempts.map(parseAttempt)
  if (new Set(attempts.map(attempt => `${attempt.tenant_id}:${attempt.request_id}:${attempt.sequence}`)).size !== attempts.length) return invalid('供应与执行详情包含重复尝试。')
  return {
    channel: { id: uuid(row.id), name: text(row.name), kind: text(row.channel_type), status: text(row.status) },
    versions,
    credential_pool: { total: count(pool.total), active: count(pool.active), revoked: count(pool.revoked) },
    discovery: parseObservation(row.discovery),
    trial: parseObservation(row.trial),
    connector: {
      kind: text(connector.kind),
      read_snapshot: bool(connector.read_snapshot),
      build_change_plan: bool(connector.build_change_plan),
      write: false,
      blocked_reason: nullableText(connector.blocked_reason),
      observed_at: nullableTime(connector.observed_at),
      resource_count: nullableCount(connector.resource_count),
      diff_count: nullableCount(connector.diff_count),
    },
    execution: {
      attempts: count(execution.attempts),
      completed: count(execution.completed),
      failed: count(execution.failed),
      pending: count(execution.pending),
      unknown: count(execution.unknown),
      conflicts: count(execution.conflicts),
    },
    attempts,
  }
}

const channelTypeLabels: Record<string, string> = {
  direct: '直连供应商',
  new_api: 'New API',
  litellm: 'LiteLLM',
  sub2api: 'Sub2API',
  openai_compatible_gateway: 'OpenAI 兼容网关',
}
const statusLabels: Record<string, string> = {
  incomplete: '未完整结束', estimated: '估算', derived: '推算', progress: '进度量',
  active: '启用', disabled: '停用', quarantined: '已隔离', current: '当前版本', historical: '历史版本', published: '已发布',
  pending: '待确认', completed: '已完成', failed: '失败', success: '成功', succeeded: '成功', unknown: '未知',
  prepared: '已准备', sending: '派发中', streaming: '生成中', cancelled: '已取消', conflicting: '用量冲突',
  confirmed_final: '最终量已确认', provisional: '临时累计量', missing: '缺证 / 未知', contract: '合同依据', invoice: '账单依据',
}
const blockedReasonLabels: Record<string, string> = {
  channel_disabled: '渠道停用或已隔离', config_invalid: '管理连接配置无效', no_connection: '未配置管理连接',
  observer_only: '当前身份只读', unsupported_kind: '渠道类型暂不支持', snapshot_unavailable: '没有管理快照',
}

export function supplyStatusLabel(value: unknown): string { return value === null || value === undefined || value === '' ? '缺少对应数据' : statusLabels[String(value)] || String(value) }
export function channelTypeLabel(value: unknown): string { return channelTypeLabels[String(value)] || supplyStatusLabel(value) }
export function blockedReasonLabel(value: unknown): string { return value === null || value === undefined || value === '' ? '缺少对应数据' : blockedReasonLabels[String(value)] || String(value) }
export function observationStatusLabel(value: unknown): string { return supplyStatusLabel(value) }
export function usageStatusLabel(value: unknown): string { return value === null || value === undefined || value === '' || value === 'unknown' ? '缺证 / 未知' : supplyStatusLabel(value) }
export function deliveryStateLabel(value: unknown): string { return value === null || value === undefined || value === '' ? '缺少对应数据' : statusLabels[String(value)] || String(value) }
export function nullableDisplay(value: unknown): string { return value === null || value === undefined || value === '' ? '缺少对应数据' : String(value) }

export function requestLookupPath(requestID: string, tenantID: string) {
  return `/platform/request-profit?request_id=${encodeURIComponent(uuid(requestID))}&tenant_id=${encodeURIComponent(uuid(tenantID))}&source=text`
}
