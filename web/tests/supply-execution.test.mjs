import test from 'node:test'
import assert from 'node:assert/strict'
import {
  parseSupplyExecutionChannels,
  parseSupplyExecutionDetail,
  parseSupplyExecutionPage,
  requestLookupPath,
  blockedReasonLabel,
  channelTypeLabel,
  usageStatusLabel,
} from '../src/supply-execution.ts'

const id = '11111111-1111-4111-8111-111111111111'
const other = '22222222-2222-4222-8222-222222222222'
const tenant = '33333333-3333-4333-8333-333333333333'
const request = '44444444-4444-4444-8444-444444444444'
const cursor = '66666666-6666-4666-8666-666666666666'

const channel = {
  id,
  name: 'OpenAI',
  status: 'active',
  channel_type: 'litellm',
  current_version: id,
  version_created_at: '2026-01-01T00:00:00Z',
  credential_pool: 'available',
  discovery_status: 'success',
  trial_status: 'success',
  last_execution_at: null,
  pending_reconciliation: 0,
}

function detail(overrides = {}) {
  return {
    id,
    name: 'OpenAI',
    status: 'active',
    channel_type: 'litellm',
    versions: [{ id, created_at: '2026-01-01T00:00:00Z', current: true, status: 'current', protocol: 'openai', region: 'global' }],
    credential_pool: { total: 1, active: 1, revoked: 0 },
    discovery: { status: 'completed', created_at: '2026-01-01T00:00:00Z', model_count: 2, usage_status: 'unknown', error_code: null },
    trial: null,
    connector: { kind: 'litellm', read_snapshot: true, build_change_plan: false, write: false, blocked_reason: 'observer_only', observed_at: null, resource_count: null, diff_count: null },
    execution_24h: { attempts: 1, completed: 0, failed: 0, pending: 1, unknown: 0, conflicts: 0 },
    recent_attempts: [{
      request_id: request,
      tenant_id: tenant,
      channel_version: id,
      sequence: 1,
      upstream_model: 'gpt-4o-mini',
      created_at: '2026-01-01T00:00:00Z',
      delivery_state: 'sending',
      protocol_outcome: 'unknown',
      usage_status: 'unknown',
      cost_status: 'unknown',
      evidence_phase_count: 0,
      conflict: false,
      downstream_request_id_recorded: false,
      drilldown_url: requestLookupPath(request, tenant),
    }],
    ...overrides,
  }
}

test('strict channel parser accepts a page and rejects secrets or duplicates', () => {
  assert.equal(parseSupplyExecutionChannels([channel]).channels[0].name, 'OpenAI')
  assert.throws(() => parseSupplyExecutionChannels([{ ...channel, base_url: 'https://secret.example' }]))
  assert.throws(() => parseSupplyExecutionPage([channel, channel], ''))
})

test('channel pages enforce 200 rows and validate forward cursors', () => {
  const page = parseSupplyExecutionPage([channel], cursor)
  assert.equal(page.next_cursor, cursor)
  assert.equal(page.channels.length, 1)
  assert.throws(() => parseSupplyExecutionPage(Array.from({ length: 201 }, (_, index) => ({ ...channel, id: `${String(index + 1).padStart(8, '0')}-1111-4111-8111-111111111111` })), ''))
  assert.throws(() => parseSupplyExecutionPage([channel], 'not-a-uuid'))
  assert.throws(() => parseSupplyExecutionPage([channel], null))
})

test('detail parser keeps null observations and management evidence without inventing values', () => {
  const parsed = parseSupplyExecutionDetail(detail())
  assert.equal(parsed.trial, null)
  assert.equal(parsed.connector.resource_count, null)
  assert.equal(parsed.connector.diff_count, null)
  assert.equal(parsed.connector.write, false)
  assert.equal(parsed.attempts[0].downstream_request_exists, false)
  assert.equal(parsed.execution.pending, 1)
})

test('detail parser requires one current version and tenant-scoped drilldown URLs', () => {
  assert.throws(() => parseSupplyExecutionDetail(detail({ versions: [{ id, created_at: '2026-01-01T00:00:00Z', current: true, status: 'current', protocol: 'openai', region: 'global' }, { id: other, created_at: '2026-01-02T00:00:00Z', current: true, status: 'historical', protocol: 'https', region: 'global' }] })))
  assert.throws(() => parseSupplyExecutionDetail(detail({ recent_attempts: [{ ...detail().recent_attempts[0], tenant_id: other }] })))
})

test('same sequence is tenant scoped and zero current versions are invalid', () => {
  const attempt = detail().recent_attempts[0]
  const second = { ...attempt, tenant_id: other, drilldown_url: requestLookupPath(request, other) }
  const both = parseSupplyExecutionDetail(detail({ recent_attempts: [attempt, second] }))
  assert.deepEqual(both.attempts.map(item => item.tenant_id), [tenant, other])
  assert.throws(() => parseSupplyExecutionDetail(detail({ recent_attempts: [attempt, attempt] })))
  assert.throws(() => parseSupplyExecutionDetail(detail({ versions: [] })))
  assert.throws(() => parseSupplyExecutionDetail(detail({ connector: { ...detail().connector, write: true } })))
})

test('request links carry the original tenant and text source', () => {
  assert.equal(requestLookupPath(request, tenant), `/platform/request-profit?request_id=${request}&tenant_id=${tenant}&source=text`)
})

test('display helpers preserve unknown and blocked states in Chinese', () => {
  assert.equal(channelTypeLabel('new_api'), 'New API')
  assert.equal(usageStatusLabel('unknown'), '缺证 / 未知')
  assert.equal(usageStatusLabel(null), '缺证 / 未知')
  assert.equal(blockedReasonLabel('observer_only'), '当前身份只读')
  assert.equal(blockedReasonLabel(null), '缺少对应数据')
})
