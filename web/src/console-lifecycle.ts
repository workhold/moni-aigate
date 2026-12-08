import { commerceObject, commerceText, commerceTime, commerceUUID } from './commerce.ts'
import type { CommerceStorage } from './commerce-state.ts'

export type WalletOrderResource = 'credits' | 'refunds'
export type WalletOrderAction = 'reject' | 'withdraw'
type LifecycleKind = 'ownership' | `${WalletOrderResource}.${WalletOrderAction}`
interface OwnershipPending { kind: 'ownership'; operation_id: string; target_id: string }
export interface WalletOrderPending { kind: Exclude<LifecycleKind, 'ownership'>; operation_id: string; target_id: string; tenant_id: string; reason_digest: string }
export type LifecyclePending = OwnershipPending | WalletOrderPending

export function walletOrderResource(value: unknown): value is WalletOrderResource { return value === 'credits' || value === 'refunds' }

export function walletOrderActionAllowed(row: Record<string, unknown>, actor: string, role: string, singleOperator: boolean, action: WalletOrderAction): boolean {
  if (!actor || row.state !== 'pending' || typeof row.requester !== 'string' || !row.requester) return false
  if (action === 'reject') return role === 'finance_approver' && typeof row.requested_by === 'string' && row.requester !== actor && row.requested_by !== actor
  return row.requester === actor && (role === 'finance_operator' || role === 'admin' && singleOperator)
}

export function ownershipTarget(row: { user_id?: string; status: string; role: string; user_status?: string }, actor: string): boolean {
  return !!row.user_id && row.user_id !== actor && row.status === 'active' && (row.user_status === undefined || row.user_status === 'active') &&
    (row.role === 'member' || row.role === 'billing_viewer')
}

function lifecycleEntry(value: unknown): LifecyclePending {
  if (value && typeof value === 'object' && 'kind' in value && value.kind === 'ownership') {
    const raw = commerceObject(value, ['kind', 'operation_id', 'target_id'])
    return { kind: 'ownership', operation_id: commerceUUID(raw.operation_id), target_id: commerceUUID(raw.target_id) }
  }
  const raw = commerceObject(value, ['kind', 'operation_id', 'target_id', 'tenant_id', 'reason_digest'])
  if (raw.kind !== 'credits.reject' && raw.kind !== 'credits.withdraw' && raw.kind !== 'refunds.reject' && raw.kind !== 'refunds.withdraw') throw new Error('待核查操作类型无效。')
  if (typeof raw.reason_digest !== 'string' || !/^[a-f0-9]{64}$/.test(raw.reason_digest)) throw new Error('待核查的原终止原因摘要无效。')
  return {
    kind: raw.kind, operation_id: commerceUUID(raw.operation_id), target_id: commerceUUID(raw.target_id),
    tenant_id: commerceUUID(raw.tenant_id), reason_digest: raw.reason_digest,
  }
}

function lifecycleTarget(item: LifecyclePending): string {
  return item.kind === 'ownership' ? 'ownership' : `${item.kind.split('.')[0]}:${item.target_id}`
}

export function createLifecycleJournal(storage: () => CommerceStorage = () => window.sessionStorage) {
  function key(actor: string, scope: string) { return `moni-console-lifecycle-v1:${commerceUUID(actor)}:${scope === 'platform' ? scope : commerceUUID(scope)}` }
  function list(actor: string, scope: string): LifecyclePending[] {
    const stored = storage().getItem(key(actor, scope))
    if (stored === null) return []
    if (stored.length > 65536) throw new Error('待核查操作记录超出范围。')
    const value: unknown = JSON.parse(stored)
    if (!Array.isArray(value) || value.length > 128) throw new Error('待核查操作记录无效。')
    const entries = value.map(lifecycleEntry)
    if (entries.some(entry => (entry.kind === 'ownership') !== (scope !== 'platform')) ||
        new Set(entries.map(lifecycleTarget)).size !== entries.length || new Set(entries.map(item => item.operation_id)).size !== entries.length) throw new Error('待核查操作作用域无效。')
    return entries
  }
  return {
    list,
    begin(actor: string, scope: string, value: LifecyclePending) {
      const item = lifecycleEntry(value), entries = list(actor, scope)
      if ((item.kind === 'ownership') !== (scope !== 'platform') || entries.length >= 128 ||
          entries.some(entry => lifecycleTarget(entry) === lifecycleTarget(item) || entry.operation_id === item.operation_id)) {
        throw new Error('原操作待核查，请先查询原回执。')
      }
      storage().setItem(key(actor, scope), JSON.stringify([...entries, item]))
      return item
    },
    finish(actor: string, scope: string, value: LifecyclePending) {
      const item = lifecycleEntry(value), entries = list(actor, scope)
      storage().setItem(key(actor, scope), JSON.stringify(entries.filter(entry =>
        entry.operation_id !== item.operation_id || entry.target_id !== item.target_id || entry.kind !== item.kind)))
    },
  }
}

export const lifecycleJournal = createLifecycleJournal()

export function pendingOwnership(actor?: string, tenant?: string): boolean {
  if (!actor || !tenant) return false
  try { return lifecycleJournal.list(actor, tenant).length > 0 } catch { return false }
}

export function ownershipPaths(command: LifecyclePending) {
  if (command.kind !== 'ownership') throw new Error('交接命令类型无效。')
  return { submit: `/members/${commerceUUID(command.target_id)}/transfer-ownership`, read: `/members/ownership-transfers/${commerceUUID(command.operation_id)}` }
}

export function verifyOwnershipReceipt(value: unknown, pending: LifecyclePending, actor: string, tenant: string) {
  const data = commerceObject(value, ['operation_id', 'tenant_id', 'from_user_id', 'to_user_id'])
  if (pending.kind !== 'ownership' || data.operation_id !== pending.operation_id || data.tenant_id !== tenant || data.from_user_id !== actor || data.to_user_id !== pending.target_id) {
    throw new Error('交接回执与原操作不符。')
  }
}

export function walletOrderActionBody(value: string): { reason: string } {
  return { reason: commerceText(value.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, ''), 200) }
}

export async function walletOrderReasonDigest(operationID: string, reason: string): Promise<string> {
  const bytes = new TextEncoder().encode(commerceUUID(operationID) + '\0' + walletOrderActionBody(reason).reason)
  const digest = await crypto.subtle.digest('SHA-256', bytes)
  return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
}

export function walletOrderPaths(command: LifecyclePending) {
  if (command.kind === 'ownership') throw new Error('财务命令类型无效。')
  const [resource, action] = command.kind.split('.')
  const base = `/platform/${resource}/${commerceUUID(command.target_id)}`
  return { submit: `${base}/${action}`, read: `${base}/termination`, state: action === 'reject' ? 'rejected' as const : 'withdrawn' as const }
}

export function verifyWalletOrderReceipt(value: unknown, pending: WalletOrderPending, actor: string) {
  const data = commerceObject(value, ['id', 'tenant_id', 'state', 'terminal_actor', 'terminal_reason', 'terminal_at'])
  const state = walletOrderPaths(pending).state
  const tenantID = commerceUUID(data.tenant_id)
  if (data.id !== pending.target_id || data.state !== state || data.terminal_actor !== actor ||
      tenantID !== pending.tenant_id || typeof data.terminal_reason !== 'string' ||
      data.terminal_reason !== walletOrderActionBody(data.terminal_reason).reason) throw new Error('单据终止回执与原操作不符。')
  const timestamp = data.terminal_at
  if (typeof timestamp !== 'string' || !Number.isFinite(Date.parse(timestamp))) throw new Error('单据终止时间无效。')
  commerceTime(timestamp.replace(/[+-]\d{2}:\d{2}$/, 'Z'), false)
  return { id: pending.target_id, state, terminal_actor: actor, terminal_reason: data.terminal_reason, terminal_at: timestamp }
}
