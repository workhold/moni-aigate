import { commerceObject, commerceUUID } from './commerce.ts'
import { isReconciliationState } from './request-reconciliation.ts'
import type { RequestSource } from './request-reconciliation.ts'

export function platformRequestLookupPath(requestInput: string, tenantInput = '', source?: RequestSource, view: 'lookup' | 'profit' = 'lookup'): string {
  const requestID = lookupID(requestInput, '请求 ID')
  const tenantID = tenantInput.trim()
  const path = `/platform/requests/${requestID}${view === 'profit' ? '/profit' : ''}`
  if (source && (!tenantID || source !== 'text' && source !== 'media')) throw new Error('指定请求来源时须提供完整客户 ID。')
  return tenantID ? `${path}?tenant_id=${lookupID(tenantID, '客户 ID')}${source ? `&source=${source}` : ''}` : path
}

function lookupID(value: string, field: string) {
  try { return commerceUUID(value.trim()) }
  catch { throw new Error(`请输入完整、规范的${field}（小写 UUID）。`) }
}

// The generic user-role label for "none" would incorrectly show 客户账号
// as the local delivery stage. Keep request lifecycle labels scoped here.
const requestFacts: Record<string, string> = {
  none: '未记录本地写出', committed: '已提交响应', content: '已写出内容', incomplete: '未完整结束',
  done: '正常结束', eof: '连接结束', provider_error: '上游错误', platform_error: '平台错误',
  platform_timeout: '平台超时', client_cancelled: '客户取消', connection_error: '连接错误',
  not_sent: '未派发', rejected_no_consumption: '已拒绝且确认无消费', unknown: '待核对',
  adapter: '协议适配器', retrieval: '结果查询', gateway: '网关', approved_reconciliation: '核对单已批准',
  cache: '同租户精确缓存', charged_fixed_full_reservation: '按预占全额收费', charged_usage: '按用量收费',
  released_deadline: '到期释放', released_no_delivery: '未交付释放', released_reconciliation: '核对后释放',
  released_not_sent: '未派发释放', released_rejected_no_consumption: '确认无消费后释放',
  released_no_capacity: '无可用容量释放', released_authorization_revoked: '授权撤销释放',
  released_platform_failure: '平台故障释放', released_provider_failure: '上游故障释放',
}
export function lookupFactLabel(value: string | null) {
  return value && Object.hasOwn(requestFacts, value) ? requestFacts[value] : value || '—'
}

const lookupFields = ['request_id', 'source', 'tenant_id', 'tenant_name', 'model_id', 'model_name',
  'protocol', 'execution_kind', 'profile_version', 'status', 'billing_status', 'created_at', 'route_revision',
  'protocol_outcome', 'transport_end_reason', 'delivery_stage', 'finalization_source', 'reservation',
  'settlement', 'usage', 'attempts', 'route_decisions', 'reconciliation'] as const
const attemptFields = ['id', 'sequence', 'channel_id', 'channel_name', 'channel_version_id', 'channel_kind',
  'integration_mode', 'physical_model_id', 'upstream_model', 'delivery_state', 'created_at',
  'protocol_outcome', 'transport_end_reason', 'delivery_stage', 'usage', 'cost', 'cost_components'] as const

function invalid(): never { throw new Error('请求明细响应格式无效，请重新查单。') }
function text(value: unknown): string { return typeof value === 'string' ? value : invalid() }
function nullableText(value: unknown): string | null { return value === null ? null : text(value) }
function timestamp(value: unknown): string {
  const date = text(value)
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/.test(date) || !Number.isFinite(Date.parse(date))) return invalid()
  return date
}
function count(value: unknown, min = 0): number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= min ? value : invalid()
}
function decimal(value: unknown): string {
  return typeof value === 'string' && /^(0|[1-9][0-9]{0,99})$/.test(value) ? value : invalid()
}
function nullableDecimal(value: unknown): string | null { return value === null ? null : decimal(value) }

function parseLookupReservation(value: unknown) {
  if (value === null) return null
  const row = commerceObject(value, ['id', 'status', 'amount', 'deadline'])
  return { id: text(row.id), status: text(row.status), amount: decimal(row.amount), deadline: timestamp(row.deadline) }
}

function parseLookupSettlement(value: unknown) {
  if (value === null) return null
  const row = commerceObject(value, ['id', 'status', 'reason', 'charged_amount', 'refunded_amount', 'raw_amount', 'waived_amount', 'released_amount', 'created_at'])
  return {
    id: text(row.id), status: text(row.status), reason: nullableText(row.reason), created_at: timestamp(row.created_at),
    charged_amount: nullableDecimal(row.charged_amount), refunded_amount: nullableDecimal(row.refunded_amount),
    raw_amount: nullableDecimal(row.raw_amount), waived_amount: nullableDecimal(row.waived_amount),
    released_amount: nullableDecimal(row.released_amount),
  }
}

function parseLookupUsage(value: unknown) {
  if (value === null) return null
  const raw = commerceObject(value, ['status', 'quantities'])
  const status = text(raw.status)
  const quantities = raw.quantities
  if (quantities !== null && !Array.isArray(quantities)) return invalid()
  return {
    status,
    quantities: quantities === null ? null : quantities.map(value => {
      const line = commerceObject(value, ['dimension', 'unit', 'quantity'])
      return { dimension: text(line.dimension), unit: text(line.unit), quantity: decimal(line.quantity) }
    }),
  }
}

function parseLookupCost(value: unknown) {
  if (value === null) return null
  const row = commerceObject(value, ['status', 'amount', 'currency', 'source'])
  return {
    status: text(row.status), amount: nullableDecimal(row.amount),
    currency: nullableText(row.currency), source: nullableText(row.source),
  }
}

function parseCostComponents(value: unknown) {
  if (!Array.isArray(value)) return invalid()
  return value.map(item => {
    const row = commerceObject(item, ['id', 'currency', 'status', 'amount', 'revision', 'as_of'])
    return {
      id: text(row.id), currency: text(row.currency),
      status: text(row.status), amount: nullableDecimal(row.amount), revision: decimal(row.revision),
      as_of: timestamp(row.as_of),
    }
  })
}

export function knownLookupCost(cost: { amount: string | null; currency: string | null; status: string } | null): { amount: string; currency: 'CNY' | 'USD' } | null {
  if (!cost || cost.amount === null || (cost.currency !== 'CNY' && cost.currency !== 'USD') ||
      (cost.status !== 'contract' && cost.status !== 'invoice')) return null
  return { amount: cost.amount, currency: cost.currency }
}

function parseRouteDecision(value: unknown) {
  const row = commerceObject(value, ['id', 'attempt_id', 'sequence', 'policy_version_id', 'selected_binding_id',
    'selected_physical_model_id', 'draw', 'sticky', 'degradation', 'algorithm_version', 'created_at', 'candidates'])
  if (!Array.isArray(row.candidates)) return invalid()
  return {
    id: text(row.id), attempt_id: nullableText(row.attempt_id), sequence: count(row.sequence),
    policy_version_id: text(row.policy_version_id), selected_binding_id: nullableText(row.selected_binding_id),
    selected_physical_model_id: nullableText(row.selected_physical_model_id), draw: nullableText(row.draw),
    sticky: nullableText(row.sticky), degradation: text(row.degradation), algorithm_version: text(row.algorithm_version),
    created_at: timestamp(row.created_at),
    candidates: row.candidates.map(value => {
      const candidate = commerceObject(value, ['binding_id', 'channel_id', 'channel_version_id', 'physical_model_id',
        'upstream_model', 'priority', 'weight', 'quality_tier', 'filter_reason', 'reason'])
      return {
        binding_id: text(candidate.binding_id), channel_id: text(candidate.channel_id),
        channel_version_id: text(candidate.channel_version_id), physical_model_id: text(candidate.physical_model_id),
        upstream_model: text(candidate.upstream_model), priority: count(candidate.priority, -2147483648), weight: count(candidate.weight),
        quality_tier: text(candidate.quality_tier), filter_reason: text(candidate.filter_reason), reason: text(candidate.reason),
      }
    }),
  }
}
function outcome(row: Record<string, unknown>) {
  return {
    protocol_outcome: nullableText(row.protocol_outcome),
    transport_end_reason: nullableText(row.transport_end_reason),
    delivery_stage: nullableText(row.delivery_stage),
  }
}

function parseAttempt(value: unknown) {
  const row = commerceObject(value, attemptFields)
  return {
    id: text(row.id), sequence: count(row.sequence), channel_id: nullableText(row.channel_id),
    channel_name: nullableText(row.channel_name), channel_version_id: nullableText(row.channel_version_id),
    channel_kind: nullableText(row.channel_kind), integration_mode: nullableText(row.integration_mode),
    physical_model_id: nullableText(row.physical_model_id), upstream_model: nullableText(row.upstream_model),
    delivery_state: text(row.delivery_state), created_at: timestamp(row.created_at),
    ...outcome(row), usage: parseLookupUsage(row.usage), cost: parseLookupCost(row.cost),
    cost_components: parseCostComponents(row.cost_components),
  }
}

function parseLookupReconciliation(value: unknown) {
  if (value === null) return null
  const row = commerceObject(value, ['id', 'state', 'deadline'])
  const state = row.state
  if (!isReconciliationState(state)) return invalid()
  return { id: commerceUUID(row.id), state, deadline: timestamp(row.deadline) }
}

export function parsePlatformRequestLookup(value: unknown, requestID: string, tenantID = '', sourceFilter?: RequestSource) {
  const row = commerceObject(value, lookupFields)
  const source = row.source
  if (source !== 'text' && source !== 'media' || sourceFilter && sourceFilter !== source ||
      row.request_id !== requestID || tenantID && row.tenant_id !== tenantID ||
      !Array.isArray(row.attempts) || !Array.isArray(row.route_decisions) ||
      source === 'media' && (row.route_decisions.length > 0 || row.reconciliation !== null)) return invalid()
  const attempts = row.attempts.map(parseAttempt)
  const byID = new Set(attempts.map(attempt => attempt.id))
  if (byID.size !== attempts.length || attempts.some((attempt, index) => index > 0 && attempt.sequence <= attempts[index - 1]!.sequence)) return invalid()
  const route_decisions = row.route_decisions.map(parseRouteDecision)
  if (route_decisions.some(decision => decision.attempt_id !== null && !byID.has(decision.attempt_id))) return invalid()
  return {
    source, request_id: requestID, tenant_id: text(row.tenant_id), tenant_name: text(row.tenant_name),
    model_id: text(row.model_id), model_name: text(row.model_name), protocol: nullableText(row.protocol),
    execution_kind: nullableText(row.execution_kind), profile_version: text(row.profile_version),
    status: text(row.status), billing_status: text(row.billing_status), created_at: timestamp(row.created_at),
    route_revision: nullableDecimal(row.route_revision),
    ...outcome(row), finalization_source: nullableText(row.finalization_source),
    reservation: parseLookupReservation(row.reservation), settlement: parseLookupSettlement(row.settlement),
    usage: parseLookupUsage(row.usage), attempts, route_decisions, reconciliation: parseLookupReconciliation(row.reconciliation),
  }
}

export type PlatformRequestLookup = ReturnType<typeof parsePlatformRequestLookup>

export function platformLookupRouteEvidence(result: PlatformRequestLookup) {
  const decisions = result.route_decisions
  const attached = new Map(decisions.filter(decision => decision.attempt_id !== null).map(decision => [decision.attempt_id!, decision]))
  return {
    decisions,
    attempts: result.attempts.map(attempt => {
      const decision = attached.get(attempt.id)
      return {
        id: attempt.id, sequence: attempt.sequence, channel_id: attempt.channel_id ?? '', channel_version_id: attempt.channel_version_id ?? '',
        upstream_model: attempt.upstream_model ?? '', delivery_state: attempt.delivery_state, created_at: attempt.created_at,
        route_revision: result.route_revision, route_decisions: decision?.candidates,
        degradation: decision?.degradation, draw: decision?.draw, sticky: decision?.sticky,
      }
    }),
  }
}
