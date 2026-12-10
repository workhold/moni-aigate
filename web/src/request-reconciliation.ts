import { commerceTime, commerceUUID } from './commerce.ts'

export type RequestSource = 'text' | 'media'
export interface RequestTarget { request_id: string; tenant_id: string }

export function reconciliationScope(query: Record<string, unknown>) {
  const keys = Object.keys(query)
  if (keys.length === 0) return { kind: 'list' } as const
  try {
    if (keys.length !== 2) throw new Error()
    const target = { request_id: commerceUUID(query.request_id), tenant_id: commerceUUID(query.tenant_id) }
    return { kind: 'exact', target } as const
  } catch {
    return { kind: 'invalid', message: '核对链接无效。请提供完整的请求 ID 和客户 ID。' } as const
  }
}

export function lookupRouteTarget(query: Record<string, unknown>): { request: string; tenant: string; source?: RequestSource } | null {
  const fields = ['request_id', 'tenant_id', 'source']
  const keys = Object.keys(query)
  if (!keys.some(key => fields.includes(key))) return null
  try {
    if (keys.some(key => !fields.includes(key))) throw new Error()
    const request = commerceUUID(query.request_id)
    const tenant = Object.hasOwn(query, 'tenant_id') ? commerceUUID(query.tenant_id) : ''
    if (!Object.hasOwn(query, 'source')) return { request, tenant, source: undefined }
    const source = query.source
    if (!tenant || source !== 'text' && source !== 'media') throw new Error()
    return { request, tenant, source }
  } catch {
    throw new Error('查单链接无效。请检查请求 ID、客户 ID 和来源。')
  }
}

export function reconciliationLink(target: RequestTarget) {
  try {
    return { path: '/platform/reconciliations', query: { request_id: commerceUUID(target.request_id), tenant_id: commerceUUID(target.tenant_id) } }
  } catch { return null }
}

export function reconciliationRequestLink(row: Record<string, unknown>) {
  try {
    return { path: '/platform/reports', query: { request_id: commerceUUID(row.request_id), tenant_id: commerceUUID(row.tenant_id), source: 'text' } }
  } catch { return null }
}

export function parseExactReconciliationRows(value: unknown, cursor: unknown, target: RequestTarget): Record<string, unknown>[] {
  if (!Array.isArray(value) || value.length > 1 || (cursor !== undefined && cursor !== '')) {
    throw new Error('收费核对响应与当前精准范围不符。')
  }
  if (!value.length) return []
  const row: unknown = value[0]
  if (!row || typeof row !== 'object' || Array.isArray(row)) throw new Error('收费核对记录无效。')
  const record = row as Record<string, unknown>
  if (record.request_id !== target.request_id || record.tenant_id !== target.tenant_id) {
    throw new Error('收费核对响应与当前精准范围不符。')
  }
  commerceUUID(record.id)
  if (!isReconciliationState(record.state) || record.status !== record.state ||
      typeof record.reservation_status !== 'string' ||
      !['reserved', 'pending_reconciliation', 'settled', 'released'].includes(record.reservation_status)) {
    throw new Error('收费核对记录状态或截止时间无效。')
  }
  commerceTime(record.deadline, false)
  return [record]
}

export function isReconciliationState(state: unknown): state is 'open' | 'proposed' | 'approved' | 'closed' {
  return state === 'open' || state === 'proposed' || state === 'approved' || state === 'closed'
}

export function reconciliationActions(row: Record<string, unknown>, role?: string, actor?: string) {
  const state = row.state ?? row.status
  const pending = row.reservation_status === 'pending_reconciliation'
  const approver = role === 'finance_approver'
  return {
    settle: pending && state === 'open' && role === 'finance_operator',
    release: pending && (state === 'open' || state === 'proposed' || state === 'approved') && approver,
    approve: pending && state === 'proposed' && approver && !!actor && typeof row.requester === 'string' && row.requester !== '' && row.requester !== actor,
  }
}

export function reconciliationStateLabel(state: unknown) {
  if (state === 'open') return '待核对'
  if (state === 'proposed') return '待复核'
  if (state === 'approved') return '已批准'
  if (state === 'closed') return '已关闭'
  return '—'
}
