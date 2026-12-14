import assert from 'node:assert/strict'
import test from 'node:test'
import {
  createUpstreamQualityReader,
  formatQualityMoney,
  parseUpstreamQuality,
  qualityAttemptTarget,
  qualityRate,
  sortQualityRows,
  upstreamQualityPath,
} from '../src/upstream-quality.ts'

const channel = 'ba000000-1234-1234-1234-000000000001'
const version = 'ba000000-1234-1234-1234-000000000002'
const attempt = 'ba000000-1234-1234-1234-000000000003'
const request = 'ba000000-1234-1234-1234-000000000004'
const observed = '2026-12-14T03:40:12.123Z'
const stats = {
  attempts: 60, requests: 50, completed: 40, failed: 10, cancelled: 2, not_sent: 3, unknown: 5,
  fallback_requests: 4, pending: 6, streams: 60, latency_samples: 55, p95_ms: 1234,
  usage_samples: 25, input_tokens: '9007199254740993', output_tokens: null, usage_gaps: 7,
  costs: { CNY: '1234567', USD: '0' }, unknown_costs: 3,
}
const row = { channel_id: channel, channel_name: 'gateway', channel_kind: 'new_api', current_version: version, version_id: version, version_created_at: observed, stats }
const response = {
  window: '24h', observed_at: observed, from: '2026-12-13T03:40:12.123Z', to: observed,
  summary: stats, channels: [row], models: [{ upstream_model: 'deepseek-chat', stats }],
}

test('builds fixed-time upstream quality paths and preserves filters', () => {
  assert.equal(upstreamQualityPath({ window: '15m' }), '/platform/gateway-monitor/upstream?window=15m')
  assert.equal(upstreamQualityPath({ window: '7d' }), '/platform/gateway-monitor/upstream?window=7d')
  const expected = new URLSearchParams({ window: '1h', to: observed, channel_id: channel, channel_kind: 'new_api', model: 'deepseek/chat v2' })
  assert.equal(upstreamQualityPath({ window: '1h', to: observed, channel_id: channel, channel_kind: 'new_api', model: 'deepseek/chat v2' }), '/platform/gateway-monitor/upstream?' + expected)
  assert.throws(() => upstreamQualityPath({ window: '24h', to: '2026-12-14' }), /时间/)
  assert.throws(() => upstreamQualityPath({ window: '31d' }), /窗口/)
  assert.throws(() => upstreamQualityPath({ window: '24h', channel_kind: 'other' }), /渠道类型/)
})

test('parses stats with exact strings, six-decimal costs, old versions, and no extra wire fields', () => {
  const parsed = parseUpstreamQuality(response)
  assert.equal(parsed.observed_at, observed)
  assert.equal(parsed.summary.input_tokens, '9007199254740993')
  assert.equal(parsed.summary.costs.CNY, '1234567')
  assert.equal(parsed.channels[0].version_id, version)
  assert.throws(() => parseUpstreamQuality({ ...response, extra: true }), /响应/)
  assert.throws(() => parseUpstreamQuality({ ...response, channels: [{ ...row, current_version: 1 }] }), /标识/)
  assert.throws(() => parseUpstreamQuality({ ...response, summary: { ...stats, completed: 41 } }), /统计关系/)
  assert.throws(() => parseUpstreamQuality({ ...response, summary: { ...stats, failed: 11 } }), /统计关系/)
  assert.throws(() => parseUpstreamQuality({ ...response, summary: { ...stats, costs: { EUR: '1' } } }), /币种/)
  assert.throws(() => parseUpstreamQuality({ ...response, summary: { ...stats, p95_ms: -1 } }), /延迟/)
  assert.throws(() => parseUpstreamQuality({ ...response, summary: { ...stats, latency_samples: 49 } }), /统计关系/)
  assert.throws(() => parseUpstreamQuality({ ...response, from: '2026-12-13T03:41:12.123Z' }), /覆盖/)
  assert.throws(() => parseUpstreamQuality({ ...response, models: [] }), /排行/)
})

test('calculates the stated protocol success rate and six-decimal currency display', () => {
  assert.deepEqual(qualityRate(stats), { numerator: 40, denominator: 50, percentage: 80 })
  assert.deepEqual(qualityRate({ ...stats, completed: 0, failed: 0 }), { numerator: 0, denominator: 0, percentage: null })
  assert.equal(formatQualityMoney('1234567', 'CNY'), '¥1.234567')
  assert.equal(formatQualityMoney('0', 'USD'), '$0.000000')
  assert.equal(formatQualityMoney(null, 'CNY'), '—')
  assert.throws(() => formatQualityMoney('-1', 'CNY'), /金额/)
  assert.throws(() => formatQualityMoney('1', 'EUR'), /币种/)
})

test('sorts rows with missing values last and keeps stable identity ties', () => {
  const rows = [
    { channel_id: channel, version_id: version, upstream_model: 'b', stats: { ...stats, failed: 2, p95_ms: null } },
    { channel_id: 'ba000000-1234-1234-1234-000000000005', version_id: version, upstream_model: 'a', stats: { ...stats, failed: 1, p95_ms: 20 } },
    { channel_id: 'ba000000-1234-1234-1234-000000000006', version_id: version, upstream_model: 'c', stats: { ...stats, failed: 1, p95_ms: 20 } },
  ]
  assert.deepEqual(sortQualityRows(rows, 'failed', 'desc').map(row => row.upstream_model), ['b', 'a', 'c'])
  assert.deepEqual(sortQualityRows(rows, 'p95_ms', 'asc').map(row => row.upstream_model), ['a', 'c', 'b'])
  assert.deepEqual(sortQualityRows(rows, 'success_rate', 'desc').map(row => row.upstream_model), ['a', 'c', 'b'])
  assert.deepEqual(sortQualityRows([{ ...row, version_id: attempt }, row], 'failed').map(item => item.version_id), [version, attempt])
})

test('assembles version-aware call-record targets for attempts, failures and pending records', () => {
  for (const status of ['', 'quality_failed', 'pending']) {
    const target = qualityAttemptTarget({ ...row, current_version: request }, response, 'deepseek-chat', status)
    assert.deepEqual(target.channel.initialVersion, { id: version, channel_id: channel, created_at: observed, is_current: false })
    assert.deepEqual(target.filters, { from: response.from, to: observed, model: 'deepseek-chat', status })
  }
})

test('rejects a response scoped to a different window or model', async () => {
  const reader = createUpstreamQualityReader(async () => ({ data: response, request_id: request }))
  for (const filter of [{ window: '15m' }, { window: '24h', model: 'other' }]) {
    await reader.load(filter)
    assert.equal(reader.snapshot().data, null)
    assert.ok(reader.snapshot().error)
  }
})

test('reader drops stale success and stale errors after a new filter read', async () => {
  const pending = []
  const reader = createUpstreamQualityReader((path, active) => new Promise((resolve, reject) => pending.push({ path, active, resolve, reject })))
  reader.reset()
  const first = reader.load({ window: '24h' })
  assert.equal(pending.length, 1)
  const second = reader.load({ window: '1h' })
  assert.equal(pending.length, 2)
  assert.equal(pending[0].active(), false)
  pending[0].resolve({ data: response, request_id: attempt })
  pending[1].reject(new Error('new range failed'))
  await Promise.all([first, second])
  assert.equal(reader.snapshot().data, null)
  assert.match(reader.snapshot().error, /new range failed/)
  reader.reset()
  assert.equal(reader.snapshot().data, null)
})
