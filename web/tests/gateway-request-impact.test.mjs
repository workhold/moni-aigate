import assert from 'node:assert/strict'
import test from 'node:test'
import { platformGroupForPath } from '../src/navigation.ts'
import {
  gatewayImpactPath,
  parseGatewayImpact,
  serviceCompletion,
  createGatewayImpactReader,
  gatewayImpactWindows,
} from '../src/gateway-request-impact.ts'

const id = 'ba000000-1234-1234-1234-000000000001'
const observed = '2026-12-14T03:40:12.123456Z'
const bucket = {
  from: '2026-12-14T03:20:00.000000Z',
  to: observed,
  total: 3,
  in_progress: 0,
  completed: 1,
  rejected: 1,
  failed: 1,
  cancelled: 0,
  unknown: 0,
}

const response = {
  window: '24h',
  observed_at: observed,
  started_at: '2026-12-14T03:20:00.000000Z',
  from: '2026-12-14T03:20:00.000000Z',
  bucket_seconds: 3600,
  summary: {
    total: 3,
    in_progress: 0,
    completed: 1,
    rejected: 1,
    failed: 1,
    cancelled: 0,
    unknown: 0,
    auth_rejected: 1,
    limited: 0,
    budget_rejected: 0,
    invalid_request: 0,
    no_channel: 1,
    timeout: 0,
    write_failed: 0,
    stream_failed: 0,
    billing_pending: 0,
    upstream_failed: 0,
    platform_failed: 0,
    without_attempt: 2,
    not_sent: 0,
    cache_hits: 0,
    fallback_completed: 0,
    protocol_completed: 1,
  },
  series: [bucket],
}

test('builds the exact read path for the four supported windows', () => {
  assert.equal(platformGroupForPath('/platform/gateway-monitor'), 'operations')
  assert.deepEqual(gatewayImpactWindows, ['15m', '1h', '24h', '7d'])
  assert.equal(gatewayImpactPath('15m'), '/platform/gateway-monitor/requests?window=15m')
  assert.equal(gatewayImpactPath('7d'), '/platform/gateway-monitor/requests?window=7d')
  assert.throws(() => gatewayImpactPath('31d'), /窗口/)
  assert.throws(() => gatewayImpactPath('24h&window=7d'), /窗口/)
})

test('parses only the declared impact projection and preserves real coverage', () => {
  const parsed = parseGatewayImpact(response)
  assert.equal(parsed.window, '24h')
  assert.equal(parsed.started_at, response.started_at)
  assert.equal(parsed.from, response.from)
  assert.equal(parsed.observed_at, observed)
  assert.equal(parsed.summary.total, 3)
  assert.equal(parsed.series.length, 1)
  assert.equal(parsed.series[0].completed, 1)
  assert.throws(() => parseGatewayImpact({ ...response, stale_history: [] }), /响应/)
  assert.throws(() => parseGatewayImpact({ ...response, from: '2026-12-13T03:20:00.000000Z' }), /覆盖/)
  assert.throws(() => parseGatewayImpact({ ...response, bucket_seconds: 1 }), /粒度/)
  assert.throws(() => parseGatewayImpact({ ...response, series: [{ ...bucket, total: 4 }] }), /总数/)
  assert.throws(() => parseGatewayImpact({ ...response, series: [{ ...bucket, completed: 0, total: 2 }] }), /总数/)
  assert.throws(() => parseGatewayImpact({ ...response, summary: { ...response.summary, no_channel: 0 } }), /总数/)
  assert.throws(() => parseGatewayImpact({ ...response, series: [{ ...bucket, to: '2026-12-14T03:39:00Z' }] }), /覆盖/)
})

test('calculates completion only from decided local outcomes and exposes zero denominator', () => {
  assert.equal(serviceCompletion({ total: 100, completed: 10, rejected: 0, failed: 90 }).percentage, 10)
  assert.deepEqual(serviceCompletion(response.summary), { completed: 1, denominator: 3, percentage: 33.33333333333333 })
  assert.deepEqual(serviceCompletion({ ...response.summary, completed: 0, rejected: 0, failed: 0 }), { completed: 0, denominator: 0, percentage: null })
  assert.throws(() => serviceCompletion({ ...response.summary, completed: 5 }), /完成/)
})

test('reader drops stale responses after identity, window, retry, or disposal changes', async () => {
  const pending = []
  const reader = createGatewayImpactReader((path, isCurrent) => new Promise(resolve => pending.push({ path, isCurrent, resolve })))
  reader.reset()
  const first = reader.load('24h')
  assert.equal(pending.length, 1)
  reader.reset()
  assert.equal(pending[0].isCurrent(), false)
  pending[0].resolve({ data: response, request_id: id })
  await first
  assert.equal(reader.snapshot().data, null)

  const second = reader.load('15m')
  assert.equal(pending.length, 2)
  pending[1].resolve({ data: response, request_id: id })
  await second
  assert.equal(reader.snapshot().data, null)
  assert.ok(reader.snapshot().error)
  const third = reader.load('7d')
  assert.equal(pending.length, 3)
  reader.dispose()
  assert.equal(pending[2].isCurrent(), false)
  pending[2].resolve({ data: response, request_id: id })
  await third
  assert.equal(reader.snapshot().data, null)
})

test('a window switch clears the previous data even when the new request fails', async () => {
  const reader = createGatewayImpactReader(async path => {
    if (path.endsWith('7d')) throw new Error('unavailable')
    return { data: response, request_id: id }
  })
  await reader.load()
  assert.equal(reader.snapshot().data.summary.total, 3)
  const switched = reader.load('7d')
  assert.equal(reader.snapshot().data, null)
  await switched
  assert.equal(reader.snapshot().data, null)
  assert.ok(reader.snapshot().error)
})
