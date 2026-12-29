import assert from 'node:assert/strict'
import test from 'node:test'
import { parseSub2APIConfig, sub2APIChanges } from '../src/sub2api-admin.ts'

const channel = 'ba000000-1234-4234-8234-000000000001'
const version = 'ba000000-1234-4234-8234-000000000002'
const observation = 'ba000000-1234-4234-8234-000000000003'
const url = 'https://sub2api.example'
const account = (id = '7', name = 'account') => ({ type: 'account', id, name, fields: [
  { name: 'platform', value: 'openai' }, { name: 'status', value: 'active' },
  { name: 'oauth_status', value: 'not_readable' }, { name: 'session_status', value: 'not_readable' },
], models: [] })
const group = (id = '4', models = ['qa-model']) => ({ type: 'group', id, name: 'group', fields: [
  { name: 'platform', value: 'openai' }, { name: 'status', value: 'active' },
], models })
const proxy = { type: 'proxy', id: '9', name: 'proxy', fields: [
  { name: 'protocol', value: 'http' }, { name: 'host', value: 'proxy.invalid' },
  { name: 'port', value: '8080' }, { name: 'status', value: 'active' },
], models: [] }
const snapshot = (resources, observed_at = '2026-12-29T01:00:00Z') => ({ connection: 'reader', admin_url: url, observed_at, resources })
const config = {
  channel_id: channel, version_id: version, enabled: true, observation_id: observation,
  last_connection: 'reader', last_attempt: '2026-12-29T01:00:00Z', error_code: '',
  current: snapshot([account(), group(), proxy]), previous: snapshot([account(), group('4', ['old-model']), proxy], '2026-12-29T00:00:00Z'),
  connections: [{ name: 'reader', admin_url: url }], config_valid: true,
}

test('Sub2API config keeps account/group/proxy projections and explicit OAuth/session unreadable state', () => {
  const view = parseSub2APIConfig(config, channel)
  assert.equal(view.current.resources.length, 3)
  assert.equal(view.current.resources[0].fields.find(field => field.name === 'oauth_status').value, 'not_readable')
  assert.equal(view.current.resources[0].fields.find(field => field.name === 'session_status').value, 'not_readable')
  assert.deepEqual(sub2APIChanges(view.current, view.previous).map(row => row.id), ['group:4'])
})

test('Sub2API parser rejects malformed IDs, duplicate fields/models, unknown fields and secrets', () => {
  const mutate = (resource, patch) => ({ ...config, current: snapshot([{ ...resource, ...patch }, group(), proxy]) })
  assert.throws(() => parseSub2APIConfig({ ...config, current: snapshot([{ ...account(), credentials: 'secret' }, group(), proxy]) }, channel))
  assert.throws(() => parseSub2APIConfig(mutate(account(), { id: '07' }), channel))
  assert.throws(() => parseSub2APIConfig(mutate(account(), { fields: [...account().fields, { name: 'status', value: 'active' }] }), channel))
  assert.throws(() => parseSub2APIConfig(mutate(account(), { fields: [...account().fields, { name: 'token', value: 'secret' }] }), channel))
  assert.throws(() => parseSub2APIConfig({ ...config, current: snapshot([group('4', ['qa-model', 'qa-model']), account(), proxy]) }, channel))
  assert.throws(() => parseSub2APIConfig({ ...config, current: snapshot([{ ...account(), models: ['unexpected'] }, group(), proxy]) }, channel))
  assert.throws(() => parseSub2APIConfig({ ...config, version_id: 'not-a-uuid' }, channel))
})

test('Sub2API parser rejects cross-connection baselines and duplicate connection names', () => {
  assert.throws(() => parseSub2APIConfig({ ...config, previous: { ...config.previous, admin_url: 'https://other.example' } }, channel))
  assert.throws(() => parseSub2APIConfig({ ...config, connections: [{ name: 'reader', admin_url: url }, { name: 'reader', admin_url: url }] }, channel))
})
