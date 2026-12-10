import assert from 'node:assert/strict'
import test from 'node:test'
import { lookupRouteTarget, parseExactReconciliationRows, reconciliationActions, reconciliationLink, reconciliationRequestLink, reconciliationScope, reconciliationStateLabel } from '../src/request-reconciliation.ts'

const request_id = '6025be08-67fc-44c9-a439-63016488ec15'
const tenant_id = '459c9a66-2c72-40fb-8e99-89dc29b2fd86'
const id = 'ef9ca0c1-7892-47e7-b2b5-b8271eca33e1'
const target = { request_id, tenant_id }
const row = { ...target, id, state: 'open', status: 'open', reservation_status: 'pending_reconciliation', deadline: '2026-12-10T07:08:09.123456Z' }
const readOnly = { settle: false, release: false, approve: false }

test('the only exact scope contains one canonical request and one canonical tenant; invalid never broadens', () => {
  assert.deepEqual(reconciliationScope({}), { kind: 'list' })
  assert.deepEqual(reconciliationScope(target), { kind: 'exact', target })
  for (const query of [{ request_id }, { tenant_id }, { ...target, cursor: '' }, { ...target, tenant_id: [tenant_id, tenant_id] },
    { ...target, request_id: '' }, { ...target, request_id: null }, { ...target, request_id: request_id.toUpperCase() }]) {
    assert.equal(reconciliationScope(query).kind, 'invalid')
  }
})

test('links preserve both IDs and pin reconciliation back to its text source', () => {
  assert.deepEqual(reconciliationLink(target), { path: '/platform/reconciliations', query: target })
  const back = reconciliationRequestLink(row)
  assert.deepEqual(back, { path: '/platform/reports', query: { ...target, source: 'text' } })
  assert.deepEqual(lookupRouteTarget(back.query), { request: request_id, tenant: tenant_id, source: 'text' })
  assert.deepEqual(lookupRouteTarget({ request_id }), { request: request_id, tenant: '', source: undefined })
  assert.equal(lookupRouteTarget({}), null)
  assert.equal(reconciliationRequestLink({ ...row, tenant_id: null }), null)
  for (const invalid of [{ source: 'text', request_id }, { ...target, source: ['text', 'media'] }, { ...target, source: '' }]) {
    assert.throws(() => lookupRouteTarget(invalid), /查单链接无效/)
  }
})

test('only the matching original row or an empty exact response can enable the scoped presentation', () => {
  assert.deepEqual(parseExactReconciliationRows([], '', target), [])
  assert.deepEqual(parseExactReconciliationRows([row], '', target), [row])
  assert.throws(() => parseExactReconciliationRows([row], 'cursor', target))
  assert.throws(() => parseExactReconciliationRows([row, row], '', target))
  for (const patch of [{ request_id: tenant_id }, { tenant_id: request_id }, { id: '' }, { deadline: '2026-02-31T00:00:00Z' },
    { state: 'closed' }, { reservation_status: 'unknown' }, { reservation_status: ['pending_reconciliation'] }]) {
    assert.throws(() => parseExactReconciliationRows([{ ...row, ...patch }], '', target))
  }
})

test('operator, reviewer and terminal action rules key on both case and reservation status', () => {
  const self = 'checker'
  assert.deepEqual(reconciliationActions(row, 'admin', self), readOnly)
  assert.deepEqual(reconciliationActions(row, 'finance_operator', self), { ...readOnly, settle: true })
  assert.deepEqual(reconciliationActions(row, 'finance_approver', self), { ...readOnly, release: true })
  const proposed = { ...row, state: 'proposed', requester: 'maker' }
  assert.deepEqual(reconciliationActions(proposed, 'finance_approver', self), { ...readOnly, approve: true, release: true })
  assert.deepEqual(reconciliationActions(proposed, 'finance_approver', 'maker'), { ...readOnly, release: true })
  assert.deepEqual(reconciliationActions({ ...proposed, state: 'approved' }, 'finance_approver', self), { ...readOnly, release: true })
  assert.deepEqual(reconciliationActions({ ...row, state: 'closed', reservation_status: 'released' }, 'finance_approver', self), readOnly)
  assert.deepEqual(reconciliationActions({ ...proposed, reservation_status: 'settled' }, 'finance_approver', self), readOnly)
  assert.equal(reconciliationStateLabel('closed'), '已关闭')
})
