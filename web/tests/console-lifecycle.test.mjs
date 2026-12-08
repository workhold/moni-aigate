import assert from 'node:assert/strict'
import test from 'node:test'
import { createLifecycleJournal, ownershipPaths, ownershipTarget, verifyOwnershipReceipt, verifyWalletOrderReceipt, walletOrderActionAllowed, walletOrderActionBody, walletOrderPaths, walletOrderReasonDigest } from '../src/console-lifecycle.ts'

const actor = '45129864-0bd7-4c79-9ea6-e2a0e7cc70c4'
const target = '0d50100c-67ea-4a44-8c71-134aee9572f5'
const tenant = '1951d793-ecd2-4bfe-a8ff-1c438e15c521'
const operation = 'a6afdd3a-2c89-489f-b669-7130e65927ac'
const otherOperation = 'f7916410-950c-46b9-8beb-ada39e5b260b'
const transfer = { kind: 'ownership', operation_id: operation, target_id: target }
const rejectCredit = {
  kind: 'credits.reject', operation_id: operation, target_id: target, tenant_id: tenant,
  reason_digest: await walletOrderReasonDigest(operation, '凭证不符'),
}
const withdrawCredit = { ...rejectCredit, kind: 'credits.withdraw', operation_id: otherOperation }

test('ownership is offered only for an active eligible target in the current member list', () => {
  const member = { user_id: target, status: 'active', role: 'member' }
  assert.equal(ownershipTarget(member, actor), true)
  assert.equal(ownershipTarget({ ...member, role: 'billing_viewer' }, actor), true)
  for (const patch of [{ role: 'owner' }, { status: 'suspended' }, { user_status: 'suspended' }, { user_id: actor }]) {
    assert.equal(ownershipTarget({ ...member, ...patch }, actor), false)
  }
})

test('ownership reads and verifies the original operation after the sender role changes', () => {
  const receipt = { operation_id: operation, tenant_id: tenant, from_user_id: actor, to_user_id: target }
  assert.deepEqual(ownershipPaths(transfer), {
    submit: `/members/${target}/transfer-ownership`,
    read: `/members/ownership-transfers/${operation}`,
  })
  assert.doesNotThrow(() => verifyOwnershipReceipt(receipt, transfer, actor, tenant))
  for (const field of Object.keys(receipt)) {
    assert.throws(() => verifyOwnershipReceipt({ ...receipt, [field]: otherOperation }, transfer, actor, tenant))
  }
})

test('pending-order actions require the current finance role and distinct maker and applicant where applicable', () => {
  const pending = { state: 'pending', requester: target, requested_by: tenant }
  assert.equal(walletOrderActionAllowed(pending, actor, 'finance_approver', false, 'reject'), true)
  assert.equal(walletOrderActionAllowed({ ...pending, requester: actor }, actor, 'finance_approver', false, 'reject'), false)
  assert.equal(walletOrderActionAllowed({ ...pending, requested_by: actor }, actor, 'finance_approver', false, 'reject'), false)
  assert.equal(walletOrderActionAllowed({ ...pending, requested_by: undefined }, actor, 'finance_approver', false, 'reject'), false)
  assert.equal(walletOrderActionAllowed(pending, actor, 'admin', true, 'reject'), false)
  assert.equal(walletOrderActionAllowed(pending, target, 'finance_operator', false, 'withdraw'), true)
  assert.equal(walletOrderActionAllowed(pending, actor, 'finance_operator', false, 'withdraw'), false)
  assert.equal(walletOrderActionAllowed(pending, target, 'admin', true, 'withdraw'), true)
  assert.equal(walletOrderActionAllowed(pending, target, 'admin', false, 'withdraw'), false)
  assert.equal(walletOrderActionAllowed(pending, target, 'finance_approver', true, 'withdraw'), false)
  for (const state of ['approved', 'rejected', 'withdrawn']) {
    assert.equal(walletOrderActionAllowed({ ...pending, state }, actor, 'finance_approver', false, 'reject'), false)
    assert.equal(walletOrderActionAllowed({ ...pending, state }, target, 'finance_operator', false, 'withdraw'), false)
  }
})

test('termination trims Unicode whitespace and applies the UTF-8 reason limit', () => {
  assert.deepEqual(walletOrderActionBody('\u0085  缺少付款凭证  \u00a0'), { reason: '缺少付款凭证' })
  assert.deepEqual(walletOrderActionBody('界'.repeat(66) + 'ab'), { reason: '界'.repeat(66) + 'ab' })
  for (const reason of ['\u0085', '界'.repeat(67), 'bad\nreason', 'bad\x7freason']) {
    assert.throws(() => walletOrderActionBody(reason))
  }
})

test('termination readback keeps the original order and verifies the requested terminal result', () => {
  const receipt = { id: target, tenant_id: tenant, state: 'rejected', terminal_actor: actor, terminal_reason: '凭证不符', terminal_at: '2026-12-08T13:10:00.123456+08:00' }
  assert.deepEqual(walletOrderPaths(rejectCredit), { submit: `/platform/credits/${target}/reject`, read: `/platform/credits/${target}/termination`, state: 'rejected' })
  assert.deepEqual(walletOrderPaths({ ...withdrawCredit, kind: 'refunds.withdraw' }), { submit: `/platform/refunds/${target}/withdraw`, read: `/platform/refunds/${target}/termination`, state: 'withdrawn' })
  assert.equal(verifyWalletOrderReceipt(receipt, rejectCredit, actor).terminal_at, receipt.terminal_at)
  for (const patch of [{ id: otherOperation }, { tenant_id: target }, { state: 'withdrawn' }, { terminal_actor: target }, { terminal_reason: ' 不符 ' }, { terminal_at: '2026-02-31T00:00:00Z' }]) {
    assert.throws(() => verifyWalletOrderReceipt({ ...receipt, ...patch }, rejectCredit, actor))
  }
})

test('re-entering the original normalized reason matches its operation digest without storing the text', async () => {
  assert.equal(await walletOrderReasonDigest(operation, '  凭证不符  '), rejectCredit.reason_digest)
  assert.notEqual(await walletOrderReasonDigest(operation, '凭证遗失'), rejectCredit.reason_digest)
  assert.notEqual(await walletOrderReasonDigest(otherOperation, '凭证不符'), rejectCredit.reason_digest)
})

test('pending originals survive view reload and lock retries in the same actor and scope', () => {
  const stored = new Map()
  const storage = { getItem: key => stored.get(key) ?? null, setItem: (key, value) => stored.set(key, value) }
  const journal = createLifecycleJournal(() => storage)
  journal.begin(actor, tenant, transfer)
  journal.begin(actor, 'platform', rejectCredit)
  const reloaded = createLifecycleJournal(() => storage)
  assert.ok([...stored.values()].every(value => !value.includes('凭证不符')))
  assert.deepEqual(reloaded.list(actor, tenant), [transfer])
  assert.deepEqual(reloaded.list(actor, 'platform'), [rejectCredit])
  assert.deepEqual(reloaded.list(target, tenant), [])
  assert.throws(() => reloaded.begin(actor, tenant, { ...transfer, operation_id: otherOperation, target_id: actor }), /原操作/)
  assert.throws(() => reloaded.begin(actor, 'platform', withdrawCredit), /原操作/)
  assert.throws(() => reloaded.begin(actor, tenant, rejectCredit), /原操作/)
  reloaded.finish(actor, 'platform', withdrawCredit)
  assert.deepEqual(reloaded.list(actor, 'platform'), [rejectCredit])
  reloaded.finish(actor, 'platform', rejectCredit)
  assert.deepEqual(reloaded.list(actor, 'platform'), [])
  assert.deepEqual(reloaded.list(actor, tenant), [transfer])
  assert.deepEqual(Object.keys(JSON.parse(stored.values().next().value)[0]), ['kind', 'operation_id', 'target_id'])
})
