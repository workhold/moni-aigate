import assert from 'node:assert/strict'
import test from 'node:test'
import { gatewayChanges, gatewayImpact, parseAdminConnector, parseGatewayConfig } from '../src/new-api-admin.ts'

const channel = 'f84442b4-ba6c-422e-bb7f-a4da3df97a05'
const version = '05704647-6a02-499a-90af-95ffbfc063cc'
const previous = { connection: 'reader', admin_url: 'https://gateway.example', observed_at: '2026-12-14T06:15:00Z', channels: [
  { id: '1', name: 'A', models: ['chat', 'other'], mapping: { chat: 'a1' }, status: 1, weight: '1', priority: '2' },
  { id: '2', name: 'B', models: ['spare'], mapping: {}, status: 1, weight: '1', priority: '2' },
] }
const current = { ...previous, observed_at: '2026-12-14T06:20:00Z', channels: [
  { ...previous.channels[0], mapping: { chat: 'a2' } },
  { ...previous.channels[1], id: '3', name: 'C', models: ['extra'], status: 2 },
] }
const binding = model => ({ model_name: 'customer', upstream_model: model, version_id: version, revision: '2', enabled: true })
const data = { channel_id: channel, version_id: version, enabled: true, observation_id: '3de122cf-35eb-4322-b0dd-b363fe7eab00',
  last_connection: 'reader', last_attempt: '2026-12-14T06:21:00Z', error_code: 'access_denied', current, previous,
  connections: [{ name: 'reader', admin_url: previous.admin_url }], config_valid: true, truncated: false,
  bindings: ['chat', 'other', 'spare', 'extra'].map(binding) }

test('a failed refresh preserves both success snapshots with stable channel identities', () => {
  const view = parseGatewayConfig(data, channel)
  const changes = gatewayChanges(view.current, view.previous)
  assert.deepEqual(changes.map(row => row.kind), ['变更', '新增', '移除'])
  assert.deepEqual(changes[0].lines, ['映射 chat a1 → a2'])
  assert.deepEqual(gatewayChanges(current, null), [])
  assert.deepEqual(gatewayChanges({ ...previous, channels: [...previous.channels].reverse() }, previous), [])
  assert.throws(() => parseGatewayConfig({ ...data, previous: { ...previous, admin_url: 'https://other.example' } }, channel))
  assert.throws(() => parseGatewayConfig({ ...data, connections: [{ ...data.connections[0], token: 'secret' }] }, channel))
})

test('route impact isolates changed model mappings, missing and disabled channels, and older versions', () => {
  const routes = gatewayImpact({ ...data, bindings: [...data.bindings, { ...binding('chat'), version_id: channel }] })
  assert.deepEqual(routes.map(row => row.changed), [true, false, true, true, false])
  assert.deepEqual(routes[0].targets, ['A → a2'])
  assert.deepEqual(routes.slice(2).map(row => row.status), ['目录缺失', '全部停用', '旧版本待核查'])
  assert.deepEqual(routes[4].targets, [])
})

test('admin connector capabilities are read-only and carry a summary-only change plan', () => {
  const base = { capabilities: { kind: 'new_api', read_snapshot: true, build_change_plan: true, write: false, blocked_reason: '', connections: ['reader'] },
    observed_at: '2026-12-18T02:00:00Z', error_code: '', current: null, previous: null,
    change_plan: { kind: 'new_api', changes: [], summary: { add: 1, remove: 0, change: 2 } } }
  const view = parseAdminConnector(base)
  assert.equal(view.capabilities.write, false)
  assert.deepEqual(view.capabilities.connections, ['reader'])
  assert.deepEqual(view.change_plan.summary, { add: 1, remove: 0, change: 2 })
  assert.throws(() => parseAdminConnector({ ...base, capabilities: { ...base.capabilities, write: true } }))
  assert.throws(() => parseAdminConnector({ ...base, change_plan: { ...base.change_plan, kind: 'other' } }))
  assert.equal(parseAdminConnector({ ...base, change_plan: null }).change_plan, null)
})
