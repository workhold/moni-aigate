import assert from 'node:assert/strict'
import test from 'node:test'
import { channelAttemptQuery, channelAttemptsPath, channelRequestHistoryTarget, channelRequestVersionsPath, createChannelRequestHistoryReader, defaultChannelAttemptFilters, parseChannelAttempts } from '../src/channel-request-history.ts'
import { textRequestLookupLink } from '../src/request-reconciliation.ts'

const uuid = n => `ba000000-1234-1234-1234-${String(n).padStart(12, '0')}`
const channel = { id: uuid(1), name: 'Direct or gateway', currentVersion: uuid(2) }
const at = new Date('2026-12-10T03:40:12.123Z')
const draft = defaultChannelAttemptFilters(at), filter = channelAttemptQuery(draft)
const version = (n, is_current) => ({ id: uuid(n), channel_id: channel.id, created_at: filter.from, is_current })
const attempt = (n, selected = channel.currentVersion) => ({
  id: uuid(n), request_id: uuid(4), tenant_id: uuid(5), channel_id: channel.id, channel_version_id: selected,
  sequence: 1, model_name: 'Gateway demo', upstream_model: 'general/chat + V2', created_at: filter.from,
  delivery_state: 'failed', protocol_outcome: 'incomplete', supplier_usage_status: 'missing',
  request_status: 'succeeded', billing_status: 'settled', cost_status: 'unknown',
})
const page = (data, next_cursor = '') => ({ data, next_cursor, request_id: uuid(6) })

test('the initial 24h window, local offset and 31-day limit use explicit RFC3339 bounds', () => {
  assert.equal(Date.parse(draft.to) - Date.parse(draft.from), 86400000)
  assert.equal(filter.to, '2026-12-10T03:40:12.123000Z')
  const offset = channelAttemptQuery({ ...draft, from: '2026-12-09T11:40:12.123+08:00', to: '2026-12-10T11:40:12.123+08:00' })
  assert.deepEqual(offset, filter)
  const from = '2026-10-10T00:00:00.000001Z', to = '2026-11-10T00:00:00.000001Z'
  assert.doesNotThrow(() => channelAttemptQuery({ ...draft, from, to }))
  for (const bad of [{ from, to: '2026-11-10T00:00:00.000002Z' }, { from: draft.to, to: draft.from }, { from: null },
    { to: '2026-02-31T01:01:01Z' }, { to: '2026-12-10T03:40:12' }, { model: '界'.repeat(67) }, { model: 'a\nb' }, { status: 'other' }]) {
    assert.throws(() => channelAttemptQuery({ ...draft, ...bad }))
  }
})

test('attempt reads compose escaped exact model, version, status, time, and cursor', () => {
  assert.equal(channelAttemptQuery({ ...draft, status: 'quality_failed' }).status, 'quality_failed')
  const target = channelRequestHistoryTarget({ id: channel.id, name: channel.name, current_version: channel.currentVersion, enabled: false, channel_kind: 'direct' })
  assert.deepEqual(target, channel)
  const filters = channelAttemptQuery({ ...draft, model: '  general/chat & V2 ', status: 'pending' })
  const path = new URL(channelAttemptsPath(target.id, target.currentVersion, filters, 'next_cursor'), 'http://localhost')
  assert.equal(path.pathname, `/platform/channels/${target.id}/request-attempts`)
  assert.deepEqual(Object.fromEntries(path.searchParams), {
    version_id: target.currentVersion, from: filter.from, to: filter.to, model: '  general/chat & V2 ', status: 'pending', cursor: 'next_cursor',
  })
  assert.throws(() => channelAttemptsPath(target.id, target.currentVersion, filter, 'cursor&status=failed'))
})

test('attempt rows preserve separate protocol, request and billing state and keep the original tenant in the lookup link', () => {
  const row = attempt(101)
  assert.deepEqual(parseChannelAttempts([row], '', channel.id, channel.currentVersion, filter).rows, [row])
  assert.deepEqual(textRequestLookupLink(row), { path: '/platform/reports', query: { request_id: row.request_id, tenant_id: row.tenant_id, source: 'text' } })
  const noEvidence = { ...row, protocol_outcome: null, supplier_usage_status: null }
  assert.deepEqual(parseChannelAttempts([noEvidence], '', channel.id, channel.currentVersion, filter).rows, [noEvidence])
  for (const patch of [{ created_at: filter.to }, { channel_version_id: uuid(3) }, { channel_id: uuid(7) }, { request_id: '' }, { sequence: 0 }, { secret: 'unexpected' }]) {
    assert.throws(() => parseChannelAttempts([{ ...row, ...patch }], '', channel.id, channel.currentVersion, filter))
  }
  assert.throws(() => parseChannelAttempts([row], '', channel.id, channel.currentVersion, { ...filter, model: 'other' }))
})

test('a pagination chain keeps its applied filters and version while a fresh submission returns to the first page', async () => {
  const recorded = []
  const reader = createChannelRequestHistoryReader(async path => {
    const url = new URL(path, 'http://localhost')
    recorded.push(url)
    if (path === channelRequestVersionsPath(channel.id)) return page([version(3, false), version(2, true)])
    return url.searchParams.has('cursor') ? page([]) : page(Array.from({ length: 50 }, (_, i) => attempt(199 - i, url.searchParams.get('version_id'))), 'next')
  })
  reader.reset(channel)
  await reader.loadVersions()
  assert.equal(reader.snapshot().version.id, channel.currentVersion)
  assert.equal(reader.chooseVersion(uuid(3)), true)
  const input = { ...draft, model: 'general/chat + V2', status: 'failed' }
  await reader.submit(input)
  input.model = 'ignored form edit'
  await reader.read('next')
  assert.equal(reader.snapshot().attempts.history.length, 1)
  await reader.read('previous')
  const [, first, next, previous] = recorded
  assert.deepEqual(Object.fromEntries(first.searchParams), { version_id: uuid(3), from: filter.from, to: filter.to, model: 'general/chat + V2', status: 'failed' })
  assert.deepEqual(Object.fromEntries(next.searchParams), { ...Object.fromEntries(first.searchParams), cursor: 'next' })
  assert.deepEqual(Object.fromEntries(previous.searchParams), Object.fromEntries(first.searchParams))
  await reader.submit({ ...draft, status: 'pending' })
  assert.equal(reader.snapshot().version.id, uuid(3))
  assert.deepEqual(reader.snapshot().attempts.history, [])
  assert.equal(recorded.at(-1).searchParams.get('status'), 'pending')
})

test('changing filters, selecting another version and closing discard old rows and authentication events', async () => {
  const calls = []
  const reader = createChannelRequestHistoryReader((path, active) => new Promise(resolve => calls.push({ path, active, resolve })))
  reader.reset(channel)
  const versions = reader.loadVersions()
  calls.shift().resolve(page([version(3, false), version(2, true)]))
  await versions
  const stale = reader.submit(draft), first = calls.shift()
  reader.invalidate()
  const byStatus = reader.submit({ ...draft, status: 'pending' }), second = calls.shift()
  assert.equal(reader.chooseVersion(uuid(3)), true)
  const older = reader.submit(draft), third = calls.shift()
  reader.reset()
  assert.equal(first.active(), false)
  assert.equal(second.active(), false)
  assert.equal(third.active(), false)
  first.resolve(page([attempt(101)]))
  second.resolve(page([attempt(102)]))
  third.resolve(page([attempt(103, uuid(3))]))
  await Promise.all([stale, byStatus, older])
  assert.equal(reader.snapshot().version, null)
  assert.deepEqual(reader.snapshot().attempts.rows, [])
})
