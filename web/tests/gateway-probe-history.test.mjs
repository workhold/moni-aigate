import assert from 'node:assert/strict'
import test from 'node:test'
import { createProbeHistoryReader, externalProbeHistoryChannel, parseProbeHistory, parseChannelHistoryVersions, probeHistoryChannel, probeHistoryPath, probeHistoryVersionsPath } from '../src/gateway-probe-history.ts'

const uuid = n => `ba000000-1234-1234-1234-${String(n).padStart(12, '0')}`
const channel = { id: uuid(1), name: 'Gateway', currentVersion: uuid(2) }
const time = '2026-12-10T03:40:12.123456Z'
const version = (n, is_current = false, target = channel) => ({ id: uuid(n), channel_id: target.id, created_at: time, is_current })
const probe = (n, selected = channel.currentVersion, target = channel) => ({
  id: uuid(n), channel_id: target.id, channel_version_id: selected, upstream_model: 'mock-chat', created_at: time,
  completed_at: null, status: 'pending', protocol_success: null, usage_status: null, latency_ms: null, error_code: null, cost_status: 'unknown',
})
const page = (data, next_cursor = '') => ({ data, next_cursor, request_id: uuid(3) })

test('history eligibility is independent of health and current write availability', () => {
  const raw = { id: channel.id, name: channel.name, current_version: channel.currentVersion,
    enabled: false, quarantined: true, integration_mode: 'external_relay' }
  for (const kind of ['new_api', 'sub2api', 'openai_compatible_gateway', 'litellm']) {
    assert.equal(externalProbeHistoryChannel({ ...raw, channel_kind: kind }), true)
    assert.deepEqual(probeHistoryChannel({ ...raw, channel_kind: kind }), { ...channel, channelKind: kind })
  }
  assert.equal(externalProbeHistoryChannel({ ...raw, channel_kind: 'direct' }), false)
  assert.equal(externalProbeHistoryChannel({ ...raw, channel_kind: 'new_api', integration_mode: 'embedded_adapter' }), false)
  assert.equal(probeHistoryVersionsPath(channel.id, 'versions_2'), `/platform/channels/${channel.id}/onboarding-probe-versions?cursor=versions_2`)
  assert.equal(probeHistoryPath(channel.id, channel.currentVersion, 'probes-2'), `/platform/channels/${channel.id}/onboarding-probes?version_id=${channel.currentVersion}&cursor=probes-2`)
  assert.throws(() => probeHistoryPath(channel.id, channel.currentVersion, 'x&version_id=y'))
  assert.throws(() => probeHistoryVersionsPath('not a UUID'))
})

test('pending intent data differs from both terminal outcomes and cannot carry terminal fields', () => {
  const pending = probe(70)
  const passed = { ...probe(69), status: 'passed', completed_at: time, protocol_success: true, usage_status: 'confirmed_final', latency_ms: 0 }
  const failed = { ...probe(68), status: 'failed', completed_at: time, protocol_success: true, usage_status: 'missing', latency_ms: 18, error_code: 'usage_missing' }
  const values = [pending, passed, failed]
  assert.deepEqual(parseProbeHistory(values, '', channel.id, channel.currentVersion).rows, values)
  for (const patch of [{ latency_ms: 0 }, { protocol_success: false }, { usage_status: 'missing' }, { completed_at: time }, { error_code: '' }, { cost_status: 'confirmed' }, { channel_id: uuid(99) }, { version_id: 'unexpected' }]) {
    assert.throws(() => parseProbeHistory([{ ...pending, ...patch }], '', channel.id, channel.currentVersion))
  }
  assert.throws(() => parseProbeHistory([{ ...passed, usage_status: 'provisional' }], '', channel.id, channel.currentVersion))
  assert.throws(() => parseProbeHistory([{ ...failed, error_code: 'raw provider text' }], '', channel.id, channel.currentVersion))
  assert.throws(() => parseProbeHistory([pending, pending], '', channel.id, channel.currentVersion))
  assert.throws(() => parseProbeHistory([passed, pending], '', channel.id, channel.currentVersion))
  assert.throws(() => parseChannelHistoryVersions([version(3, true), version(2, true)], '', channel.id))
  assert.throws(() => parseChannelHistoryVersions([version(2)], 'continuation', channel.id))
  assert.equal(parseProbeHistory([{ ...passed, completed_at: '2026-12-10T11:40:12.123456+08:00' }], '', channel.id, channel.currentVersion).rows[0].completed_at, time)
})

test('versions and probes paginate separately, and records refresh for the selected old version', async () => {
  const older = version(20)
  const versionFirst = Array.from({ length: 50 }, (_, i) => version(110 - i, i === 0))
  const seen = []
  let oldReads = 0
  const reader = createProbeHistoryReader(async path => {
    seen.push(path)
    if (path === probeHistoryVersionsPath(channel.id)) return page(versionFirst, 'versions_2')
    if (path === probeHistoryVersionsPath(channel.id, 'versions_2')) return page([older])
    if (path === probeHistoryPath(channel.id, older.id, 'probe_2')) return page([probe(141, older.id)])
    if (path === probeHistoryPath(channel.id, older.id)) {
      oldReads++
      return oldReads === 1 ? page(Array.from({ length: 50 }, (_, i) => probe(199 - i, older.id)), 'probe_2') : page([])
    }
    throw new Error('unexpected path: ' + path)
  })
  reader.reset(channel)
  await reader.loadVersions()
  assert.equal(reader.snapshot().version.id, versionFirst[0].id)
  assert.equal(reader.snapshot().version.is_current, true)
  await reader.loadVersions('next')
  assert.equal(reader.snapshot().version.id, versionFirst[0].id)
  assert.equal(reader.chooseVersion(older.id), true)
  await reader.loadProbes()
  await reader.loadProbes('next')
  assert.deepEqual(reader.snapshot().probes.rows, [probe(141, older.id)])
  assert.deepEqual(reader.snapshot().versions.history, [''])
  await reader.loadProbes()
  assert.equal(reader.snapshot().version.id, older.id)
  assert.deepEqual(reader.snapshot().probes.history, [])
  assert.deepEqual(reader.snapshot().probes.rows, [])
  assert.deepEqual(seen, [probeHistoryVersionsPath(channel.id), probeHistoryVersionsPath(channel.id, 'versions_2'),
    probeHistoryPath(channel.id, older.id), probeHistoryPath(channel.id, older.id, 'probe_2'), probeHistoryPath(channel.id, older.id)])
})

test('a version change, a close, and opening another channel invalidate earlier responses', async () => {
  const calls = []
  const reader = createProbeHistoryReader((path, active) => new Promise(resolve => calls.push({ path, active, resolve })))
  reader.reset(channel)
  const first = reader.loadVersions()
  calls.shift().resolve(page([version(5, true), version(4)]))
  await first
  const stale = reader.loadProbes(), original = calls.shift()
  assert.equal(reader.chooseVersion(uuid(4)), true)
  assert.equal(original.active(), false)
  const current = reader.loadProbes(), selected = calls.shift()
  selected.resolve(page([probe(99, uuid(4))]))
  await current
  original.resolve(page([probe(98, uuid(5))]))
  await stale
  assert.equal(reader.snapshot().probes.rows[0].id, uuid(99))

  const closing = reader.loadProbes(), beforeClose = calls.shift()
  reader.reset()
  assert.equal(beforeClose.active(), false)
  const other = { id: uuid(7), name: 'Other Gateway', currentVersion: uuid(8) }
  reader.reset(other)
  const reopening = reader.loadVersions()
  const fresh = calls.shift()
  fresh.resolve(page([version(8, true, other)]))
  await reopening
  beforeClose.resolve(page([probe(100, uuid(4))]))
  await closing
  assert.equal(reader.snapshot().version.id, uuid(8))
  assert.deepEqual(reader.snapshot().probes.rows, [])
})
