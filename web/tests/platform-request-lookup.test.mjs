import assert from 'node:assert/strict'
import test from 'node:test'
import { knownLookupCost, parsePlatformRequestLookup, platformLookupRouteEvidence, platformRequestLookupPath } from '../src/platform-request-lookup.ts'

const id = '6025be08-67fc-44c9-a439-63016488ec15'
const tenant = '459c9a66-2c72-40fb-8e99-89dc29b2fd86'

test('lookup uses the complete exact request ID and only the explicitly entered tenant', () => {
  assert.equal(platformRequestLookupPath(' ' + id + '\n'), `/platform/requests/${id}`)
  assert.equal(platformRequestLookupPath(id, ' ' + tenant), `/platform/requests/${id}?tenant_id=${tenant}`)
  for (const invalid of [id.slice(0, -1), 'zero', '00000000-0000-0000-0000-000000000000', id.toUpperCase(), id + '/attempts', id + '?tenant_id=' + tenant]) {
    assert.throws(() => platformRequestLookupPath(invalid), /完整.*请求 ID/)
  }
  assert.throws(() => platformRequestLookupPath(id, tenant + '&status=settled'), /客户 ID/)
})

const created = '2026-12-10T11:22:33.451281Z'
const outcome = { protocol_outcome: 'completed', transport_end_reason: null, delivery_stage: 'completed' }
const unknownCost = { status: 'unknown', amount: null, currency: null, source: null }
const attempt = {
  id: 'attempt-a', sequence: 1, channel_id: 'channel-a', channel_name: 'text relay', channel_version_id: 'version-a',
  channel_kind: 'new_api', integration_mode: 'external_relay', physical_model_id: 'physical-a', upstream_model: 'remote-a',
  delivery_state: 'completed', created_at: created, ...outcome,
  usage: { status: 'missing', quantities: null }, cost: unknownCost, cost_components: [],
}
const candidate = {
  binding_id: 'binding-a', channel_id: 'channel-a', channel_version_id: 'version-a',
  physical_model_id: 'physical-a', upstream_model: 'remote-a', priority: 1, weight: 2,
  reason: 'selected', filter_reason: '', quality_tier: 'standard',
}
const decision = {
  id: 'decision-a', attempt_id: attempt.id, sequence: 1, policy_version_id: 'policy-a', selected_binding_id: candidate.binding_id,
  selected_physical_model_id: candidate.physical_model_id, draw: '0', sticky: null, degradation: '', algorithm_version: 'v1',
  created_at: created, candidates: [candidate],
}
const textLookup = {
  request_id: id, source: 'text', tenant_id: tenant, tenant_name: 'QA', model_id: 'model-a', model_name: 'qa-model',
  protocol: 'openai_chat', execution_kind: 'synchronous', profile_version: 'profile-a', status: 'succeeded', billing_status: 'settled',
  created_at: created, route_revision: '9007199254740995', ...outcome, finalization_source: 'adapter',
  reservation: { id: 'hold-a', status: 'settled', amount: '9007199254740993', deadline: '2026-12-10T12:00:00Z' },
  settlement: {
    id: 'settled-a', status: 'settled', reason: '', charged_amount: '1', refunded_amount: '0', raw_amount: '1',
    waived_amount: '0', released_amount: '9007199254740992', created_at: created,
  },
  usage: { status: 'confirmed_final', quantities: [
    { dimension: 'text_input_token', unit: 'token', quantity: '9007199254740993' },
    { dimension: 'text_output_token', unit: 'token', quantity: '0' },
  ] },
  attempts: [attempt], route_decisions: [decision], reconciliation: null,
}

test('retains the lookup snapshot of amounts, null evidence and candidate details without rounding', () => {
  const parsed = parsePlatformRequestLookup(textLookup, id, tenant)
  assert.equal(parsed.route_revision, '9007199254740995')
  assert.equal(parsed.reservation.amount, '9007199254740993')
  assert.equal(parsed.settlement.released_amount, '9007199254740992')
  assert.equal(parsed.usage.quantities.at(-1).quantity, '0')
  assert.equal(parsed.attempts[0].usage.quantities, null)
  assert.equal(parsed.attempts[0].cost.amount, null)
  const routeEvidence = platformLookupRouteEvidence(parsed)
  assert.equal(routeEvidence.attempts[0].draw, '0')
  assert.deepEqual(routeEvidence.attempts[0].route_decisions, [candidate])
})

test('keeps observed zero cost distinct from unknown or unqualified cost', () => {
  assert.deepEqual(knownLookupCost({ ...unknownCost, status: 'invoice', amount: '0', currency: 'USD' }), { amount: '0', currency: 'USD' })
  assert.equal(knownLookupCost(unknownCost), null)
  assert.equal(knownLookupCost({ ...unknownCost, amount: '0', currency: 'CNY' }), null)
  assert.equal(knownLookupCost({ ...unknownCost, status: 'invoice', amount: '0' }), null)
  const component = { id: 'inner-0', currency: 'USD', status: 'invoice', amount: '0', revision: '2', as_of: created }
  const parsed = parsePlatformRequestLookup({ ...textLookup, attempts: [{ ...attempt, cost_components: [component] }] }, id)
  assert.deepEqual(parsed.attempts[0].cost_components, [component])
})

test('supports no-attempt routing decisions and media lookups with no text-route metadata', () => {
  const noAttempt = { ...decision, attempt_id: null, selected_binding_id: null, selected_physical_model_id: null }
  const parsed = parsePlatformRequestLookup({ ...textLookup, attempts: [], route_decisions: [noAttempt] }, id)
  assert.deepEqual(platformLookupRouteEvidence(parsed).decisions, [noAttempt])
  assert.deepEqual(platformLookupRouteEvidence(parsed).attempts, [])

  const media = { ...textLookup, source: 'media', protocol: 'video_generation', route_revision: null, route_decisions: [],
    settlement: null, usage: null, attempts: [{ ...attempt, channel_id: null, channel_name: null,
      channel_version_id: null, channel_kind: null, integration_mode: null, physical_model_id: null, upstream_model: null }] }
  assert.equal(parsePlatformRequestLookup(media, id).attempts[0].channel_id, null)
  assert.throws(() => parsePlatformRequestLookup({ ...media, route_decisions: [noAttempt] }, id))
})

test('refuses a mismatched request or tenant, unrelated route decision, and undeclared wire fields', () => {
  assert.throws(() => parsePlatformRequestLookup(textLookup, tenant))
  assert.throws(() => parsePlatformRequestLookup(textLookup, id, id))
  assert.throws(() => parsePlatformRequestLookup({ ...textLookup, route_decisions: [{ ...decision, attempt_id: 'different-attempt' }] }, id))
  assert.throws(() => parsePlatformRequestLookup({ ...textLookup, attempts: [{ ...attempt, raw_upstream_response: 'private' }] }, id))
  assert.throws(() => parsePlatformRequestLookup({ ...textLookup, settlement: { ...textLookup.settlement, charged_amount: 1 } }, id))
})

test('source scopes and original case evidence survive the exact lookup round trip', () => {
  const reconciliation = { id: 'ef9ca0c1-7892-47e7-b2b5-b8271eca33e1', state: 'closed', deadline: created }
  assert.equal(platformRequestLookupPath(id, tenant, 'text'), `/platform/requests/${id}?tenant_id=${tenant}&source=text`)
  assert.equal(platformRequestLookupPath(id, tenant, 'media'), `/platform/requests/${id}?tenant_id=${tenant}&source=media`)
  assert.throws(() => platformRequestLookupPath(id, '', 'text'), /客户 ID/)
  assert.throws(() => platformRequestLookupPath(id, tenant, 'other'), /客户 ID/)
  assert.deepEqual(parsePlatformRequestLookup({ ...textLookup, reconciliation }, id, tenant, 'text').reconciliation, reconciliation)
  assert.throws(() => parsePlatformRequestLookup(textLookup, id, tenant, 'media'))
  assert.throws(() => parsePlatformRequestLookup({ ...textLookup, reconciliation: { ...reconciliation, state: 'released' } }, id))
  assert.throws(() => parsePlatformRequestLookup({ ...textLookup, source: 'media', route_decisions: [], reconciliation }, id))
})
