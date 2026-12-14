import assert from 'node:assert/strict'
import test from 'node:test'
import { createChannelImpactReader } from '../src/channel-version-impact.ts'
import { createChannelRequestHistoryReader, defaultChannelAttemptFilters } from '../src/channel-request-history.ts'
import { createProbeHistoryReader } from '../src/gateway-probe-history.ts'

const uuid = index => `aa000000-1234-1234-1234-${String(index).padStart(12, '0')}`
const channel = { id: uuid(1), currentVersion: uuid(100), name: 'Gateway' }
const version = index => ({ id: uuid(index), channel_id: channel.id, is_current: index === 100, created_at: '2026-12-10T03:40:12.123456Z' })
const page = (data, next_cursor = '') => ({ data, next_cursor, request_id: uuid(3) })
const impact = previous => ({ current: version(100), previous, changes: [], published_bindings: 1, older_version_bindings: 0, bindings: [] })

test('both histories open the exact comparison side even when it is outside the first page', async () => {
  const selected = version(2)
  const first = Array.from({ length: 50 }, (_, index) => version(100 - index))
  const reads = []
  const transport = async path => {
    if (path.endsWith('versions')) return page(first, uuid(51))
    reads.push(new URL(path, 'https://console.test').searchParams.get('version_id'))
    return page([])
  }
  const probes = createProbeHistoryReader(transport)
  const calls = createChannelRequestHistoryReader(transport)
  for (const reader of [probes, calls]) {
    reader.reset({ ...channel, initialVersion: selected })
    await reader.loadVersions()
    assert.equal(reader.snapshot().version.id, selected.id)
  }
  await probes.loadProbes()
  await calls.submit(defaultChannelAttemptFilters())
  assert.deepEqual(reads, [selected.id, selected.id])
  probes.reset(channel)
  await probes.loadVersions()
  assert.equal(probes.snapshot().version.id, channel.currentVersion)
})

test('choosing an older version invalidates late impact responses and resets the binding cursor', async () => {
  const pending = []
  const reader = createChannelImpactReader((path, active) => new Promise(resolve => pending.push({ path, active, resolve })))
  reader.reset(channel.id)
  const initial = reader.loadImpact()
  const bindings = Array.from({ length: 50 }, (_, index) => ({ id: uuid(200 + index), model_name: 'model', model_enabled: false,
    upstream_model: `upstream-${index}`, route_revision: '9007199254740993', channel_version_id: uuid(4) }))
  pending.shift().resolve(page({ ...impact(version(99)), bindings, published_bindings: 51, older_version_bindings: 51 }, uuid(249)))
  await initial
  assert.equal(reader.snapshot().bindings.rows[0].route_revision, '9007199254740993')
  const secondPage = reader.loadImpact('next')
  const stale = pending.shift()
  assert.match(stale.path, new RegExp(`current_version_id=${uuid(100)}&cursor=${uuid(249)}`))
  const changed = reader.compare(uuid(4))
  assert.equal(stale.active(), false)
  const current = pending.shift()
  assert.equal(current.path, `/platform/channels/${channel.id}/version-impact?version_id=${uuid(4)}&current_version_id=${uuid(100)}`)
  current.resolve(page(impact(version(4))))
  await changed
  stale.resolve(page(impact(version(99))))
  await secondPage
  assert.equal(reader.snapshot().summary.previous.id, uuid(4))
  assert.equal(reader.snapshot().bindings.history.length, 0)
})

test('mismatched versions and raw credential values never reach the comparison panel', async () => {
  for (const data of [impact({ ...version(8), channel_id: uuid(77) }), impact(version(100)),
    { ...impact(version(8)), changes: [{ field: 'credentials', before: 'private', after: 'hidden' }] }]) {
    const reader = createChannelImpactReader(async () => page(data))
    reader.reset(channel.id)
    await reader.loadImpact()
    assert.ok(reader.snapshot().bindings.error)
    assert.equal(reader.snapshot().summary, null)
  }
})
