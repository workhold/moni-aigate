import assert from 'node:assert/strict'
import test from 'node:test'
import { parseRequestProfit, requestProfitLink, profitCostCoverage, profitPendingReasons } from '../src/request-profit.ts'
import { lookupFactLabel, platformRequestLookupPath } from '../src/platform-request-lookup.ts'

const request_id = '11111111-1111-4111-8111-111111111111', tenant_id = '22222222-2222-4222-8222-222222222222'
const model_id = '33333333-3333-4333-8333-333333333333', at = '2026-12-22T00:12:40.895486Z'
const identity = { request_id, tenant_id, tenant_name: '客户', model_id, model_name: '模型', status: 'succeeded', billing_status: 'settled',
  created_at: at, protocol: 'openai_chat', execution_kind: 'synchronous', profile_version: model_id }
const outcome = { protocol_outcome: 'completed', transport_end_reason: null, delivery_stage: 'completed' }
const attempt = { id: request_id, sequence: 1, channel_id: 'channel', channel_name: '直连', channel_version_id: 'version',
  channel_kind: 'direct', integration_mode: null, physical_model_id: model_id, upstream_model: 'model', delivery_state: 'completed',
  created_at: at, ...outcome, usage: null, cost: { status: 'contract', amount: '0', currency: 'USD', source: 'finalization' }, cost_components: [] }
const lookup = { ...identity, ...outcome, source: 'text', route_revision: '12', finalization_source: 'adapter', reservation: null,
  settlement: { id: model_id, status: 'settled', reason: '', charged_amount: '9', refunded_amount: '2',
    raw_amount: '9', waived_amount: '0', released_amount: '0', created_at: at },
  usage: null, attempts: [attempt], route_decisions: [], reconciliation: null }
const report = { ...identity, schema_id: model_id, schema_digest: 'a'.repeat(64), variant_key: 'default', offer_version_id: model_id, task_class: 'coding_reasoning',
  request_count: 1, unsettled_requests: 0, attempt_count: 1, unknown_provider_costs: 0, charged: '9', refunded: '2', net_revenue: '7',
  known_provider_cost: '0', gross_margin: '7', payment_basis: { CNY: '7' }, cash_refunded: {}, provider_cost: { USD: '0' },
  provisional_gross_margin: '7', bill_confirmed_gross_margin: null, gross_margin_currency: 'CNY', margin_valuation: 'fx_snapshot',
  cost_as_of: at, cost_revision: request_id, fx_policy_versions: [model_id] }
const observation = { attempt_id: request_id, phase: 'execution', observed_at: at, conflict: false, downstream_id_recorded: true }
const payload = { lookup, report, as_of: at, observations: [observation, { ...observation, phase: 'finalization', conflict: true, downstream_id_recorded: null }] }

test('profit links identify the exact text or media request, independently from report dates', () => {
  assert.equal(platformRequestLookupPath(request_id, tenant_id, 'text', 'profit'), `/platform/requests/${request_id}/profit?tenant_id=${tenant_id}&source=text`)
  assert.deepEqual(requestProfitLink(report), { path: '/platform/request-profit', query: { request_id, tenant_id, source: 'text' } })
  for (const protocol of ['realtime_turn', 'video_generation', 'image_generation', 'tts']) {
    const media = requestProfitLink({ ...report, protocol })
    assert.deepEqual(media, { path: '/platform/request-profit', query: { request_id, tenant_id, source: 'media' } })
    assert.notDeepEqual(media, requestProfitLink(report))
    assert.notDeepEqual(media, requestProfitLink({ ...report, protocol, tenant_id: model_id }))
  }
  assert.equal(requestProfitLink({ ...report, tenant_id: '' }), null)
  assert.equal(requestProfitLink({ ...report, request_id: 'partial' }), null)
})

test('cost coverage and observations preserve known zero, contract, invoice and conflicts', () => {
  const data = parseRequestProfit(payload, request_id, tenant_id, 'text')
  assert.equal(data.report.provider_cost.USD, '0')
  assert.equal(data.report.margin_valuation, 'fx_snapshot')
  assert.deepEqual(profitCostCoverage(data.lookup), { invoice: 0, contract: 1 })
  assert.equal(data.observations[1].conflict, true)
  const corrected = parseRequestProfit({ ...payload, lookup: { ...lookup, attempts: [{ ...attempt, cost: { ...attempt.cost, status: 'invoice' } }] },
    report: { ...report, bill_confirmed_gross_margin: '7' }, observations: [] }, request_id)
  assert.deepEqual(profitCostCoverage(corrected.lookup), { invoice: 1, contract: 0 })
  assert.deepEqual(profitPendingReasons(corrected), [])
})

test('absent settlement, unknown costs and absent execution evidence remain distinct', () => {
  const incomplete = { ...report, unsettled_requests: 1, charged: '0', refunded: '0', net_revenue: '0', payment_basis: {},
    unknown_provider_costs: 1, provider_cost: {}, gross_margin: null, provisional_gross_margin: null, gross_margin_currency: null,
    margin_valuation: null, fx_policy_versions: [], billing_status: 'pending_reconciliation' }
  const data = parseRequestProfit({ ...payload, report: incomplete, observations: [], lookup: { ...lookup, settlement: null,
    billing_status: 'pending_reconciliation', attempts: [{ ...attempt, cost: null }] } }, request_id)
  assert.deepEqual(profitPendingReasons(data), ['客户尚未结算', '1 项采购成本未知'])
  assert.deepEqual(profitCostCoverage(data.lookup), { invoice: 0, contract: 0 })
  assert.deepEqual(data.observations, [])
})

test('profit response rejects unrelated facts, unknown fields, invalid evidence and inconsistent margins', () => {
  for (const patch of [{ request_id: tenant_id }, { tenant_id: request_id }, { status: 'failed' }, { model_id: request_id },
    { attempt_count: 0 }, { request_count: 2 }, { charged: '7' }, { net_revenue: '6' }, { cash_refunded: { CNY: '1' } },
    { unknown_provider_costs: 1 }, { unsettled_requests: 1 }, { bill_confirmed_gross_margin: '7' }, { api_key: 'private' }]) {
    assert.throws(() => parseRequestProfit({ ...payload, report: { ...report, ...patch } }, request_id))
  }
  for (const patch of [{ attempt_id: model_id }, { phase: 'other' }, { downstream_request_id: 'raw' }, { conflict: 1 },
    { downstream_id_recorded: null }, { observed_at: 'invalid' }]) {
    assert.throws(() => parseRequestProfit({ ...payload, observations: [{ ...observation, ...patch }] }, request_id))
  }
  assert.throws(() => parseRequestProfit({ ...payload, observations: [observation, observation] }, request_id))
  assert.throws(() => parseRequestProfit({ ...payload, raw: {} }, request_id))
  assert.throws(() => parseRequestProfit({ ...payload, lookup: { ...lookup, attempts: [{ ...attempt, cost: null }] } }, request_id))
  assert.throws(() => parseRequestProfit({ ...payload, lookup: { ...lookup, attempts: [{ ...attempt, cost_components: [
    { id: tenant_id, currency: 'USD', status: 'unknown', amount: null, revision: '1', as_of: at },
  ] }] } }, request_id))
  assert.throws(() => parseRequestProfit(payload, request_id, tenant_id, 'media'))
})

test('multiple media attempts retain the original facts without inheriting a shared supplier amount', () => {
  const media = { ...lookup, source: 'media', protocol: 'tts', attempts: [attempt, { ...attempt, id: tenant_id, sequence: 2 }] }
  const row = { ...payload, lookup: media, report: null, observations: [] }
  const value = parseRequestProfit(row, request_id)
  assert.equal(value.report, null)
  assert.equal(value.lookup.attempts.length, 2)
  assert.throws(() => parseRequestProfit({ ...row, report }, request_id))
  assert.throws(() => parseRequestProfit({ ...payload, report: null }, request_id))
})

test('local delivery and settlement reason labels retain their request meaning', () => {
  assert.equal(lookupFactLabel('none'), '未记录本地写出')
  assert.equal(lookupFactLabel('content'), '已写出内容')
  assert.equal(lookupFactLabel('charged_fixed_full_reservation'), '按预占全额收费')
  assert.equal(lookupFactLabel(null), '—')
})

const zq = { attempt_id: request_id, can_fetch: false, status: 'hold', cancelled: true, usage_status: 'unconfirmed',
  customer_status: 'pending', minimum_status: 'unverified', rounding_status: 'unverified', statement: {
    observed_at: at, billed_at: at, recorded_credits: '1', linear_credits: '1.5', delta_credits: '-0.5',
    peak: true, rate_status: 'consistent', window_status: 'consistent',
    rates: { input: '2000', output: '8000', read: '40', write: '2000' },
    prompt_tokens: '30', completion_tokens: '180', cache_read_tokens: '0', cache_write_tokens: '30', reasoning_tokens: '65',
  } }
const readZQ = zq_credit => parseRequestProfit({ ...payload, zq_credit,
  lookup: { ...lookup, attempts: [{ ...attempt, upstream_model: 'deepseek-flash' }] } }, request_id).zq_credit

test('original supplier units keep the signed gap, zero and unknown distinct, without changing profit', () => {
  assert.throws(() => parseRequestProfit({ ...payload, zq_credit: zq }, request_id))
  assert.deepEqual(readZQ(zq), zq)
  const missing = { ...zq.statement, recorded_credits: '0', linear_credits: null, delta_credits: null, rates: null, rate_status: 'unverified' }
  assert.deepEqual(readZQ({ ...zq, statement: missing }).statement, missing)
  for (const can_fetch of [true, false]) {
    const unread = { ...zq, can_fetch, status: 'unread', statement: null }
    assert.deepEqual(readZQ(unread), unread)
  }
  assert.equal(parseRequestProfit(payload, request_id).zq_credit, undefined)
})

test('credit observations reject foreign attempts, injected fields, unsupported rules and invented amounts', () => {
  for (const changes of [{ attempt_id: model_id }, { credential: 'forbidden' }, { can_fetch: true }, { statement: null },
    { minimum_status: 'confirmed' }, { rounding_status: 'ceil' }, { usage_status: 'provisional' }]) {
    assert.throws(() => readZQ({ ...zq, ...changes }))
  }
  for (const changes of [{ quota: 'forbidden' }, { recorded_credits: 1 }, { delta_credits: '0.5' },
    { cache_read_tokens: '1' }, { reasoning_tokens: '181' }, { rates: null }, { linear_credits: '1e0' },
    { peak: 'true' }, { rates: { ...zq.statement.rates, debug: '' } }]) {
    assert.throws(() => readZQ({ ...zq, statement: { ...zq.statement, ...changes } }))
  }
})
