import assert from 'node:assert/strict'
import test from 'node:test'
import { gatewayConfigKind, liteLLMChanges, liteLLMImpact, parseLiteLLMConfig } from '../src/gateway-config.ts'

const channel = 'ba000000-1234-1234-1234-000000000001'
const version = 'ba000000-1234-1234-1234-000000000002'
const observation = 'ba000000-1234-1234-1234-000000000003'
const adminURL = 'https://litellm.example'
const deployment = (id, overrides = {}) => ({
  id, model_name: 'public', litellm_model: `openai/${id}`, custom_llm_provider: 'openai', api_base: 'https://upstream.invalid',
  db_model: true, input_cost_per_token: '0.000001', output_cost_per_token: '0.000002', ...overrides,
})
const snapshot = (deployments, observedAt) => ({ connection: 'reader', admin_url: adminURL, observed_at: observedAt, deployments })
const previous = snapshot([deployment('a'), deployment('b', { db_model: false, input_cost_per_token: null, output_cost_per_token: null })], '2026-12-18T01:00:00Z')
const current = snapshot([
  deployment('a', { input_cost_per_token: '0.000009' }),
  deployment('b', { db_model: false, input_cost_per_token: null, output_cost_per_token: null, litellm_model: 'anthropic/changed' }),
  deployment('c'),
], '2026-12-18T02:00:00Z')
const config = {
  channel_id: channel, version_id: version, enabled: true, observation_id: observation,
  last_connection: 'reader', last_attempt: '2026-12-18T02:00:00Z', error_code: '', current, previous,
  connections: [{ name: 'reader', admin_url: adminURL }], config_valid: true,
}
const binding = model => ({ model_name: 'customer', upstream_model: model, version_id: version, revision: '2', enabled: true })

test('LiteLLM config parses deployments, keeps config.yaml distinct and rejects extra or missing fields', () => {
  const view = parseLiteLLMConfig(config, channel)
  assert.equal(view.current.deployments.length, 3)
  assert.equal(view.current.deployments[0].db_model, true)
  assert.equal(view.current.deployments[1].db_model, false)
  assert.equal(view.current.deployments[1].input_cost_per_token, null)
  assert.equal(view.config_valid, true)
  assert.throws(() => parseLiteLLMConfig({ ...config, channel_id: version }, channel))
  assert.throws(() => parseLiteLLMConfig({ ...config, extra: 1 }, channel))
  assert.throws(() => parseLiteLLMConfig({ ...config, current: { ...current, deployments: [{ ...deployment('a'), api_key: 'leaked' }] } }, channel))
  assert.throws(() => parseLiteLLMConfig({ ...config, current: { ...current, deployments: [deployment('a'), deployment('a')] } }, channel))
  assert.throws(() => parseLiteLLMConfig({ ...config, current: { ...current, deployments: [{ ...deployment('a'), db_model: 'yes' }] } }, channel))
})

test('LiteLLM config diff reports added, removed and changed deployments with field detail', () => {
  const changes = liteLLMChanges(current, previous)
  assert.deepEqual(changes.map(row => row.kind), ['变更', '变更', '新增'])
  assert.equal(changes[0].id, 'a')
  assert.deepEqual(changes[0].lines, ['输入单价 0.000001 → 0.000009'])
  assert.equal(changes[1].id, 'b')
  assert.deepEqual(changes[1].lines, ['上游模型 openai/b → anthropic/changed'])
  const removed = liteLLMChanges(snapshot([deployment('a')], current.observed_at), previous)
  assert.deepEqual(removed.map(row => [row.id, row.kind]), [['b', '移除']])
  assert.deepEqual(liteLLMChanges(current, null), [])
  const renamed = liteLLMChanges(snapshot([deployment('b', { db_model: false, input_cost_per_token: null, output_cost_per_token: null, litellm_model: 'anthropic/changed' })], 'x'), snapshot([deployment('b')], 'y'))
  assert.deepEqual(renamed[0].lines, ['上游模型 openai/b → anthropic/changed', '配置来源 数据库 → config.yaml', '输入单价 0.000001 → 未定价', '输出单价 0.000002 → 未定价'])
})

test('LiteLLM route impact matches public model names and flags config-source drift', () => {
  const view = parseLiteLLMConfig(config, channel)
  const routes = liteLLMImpact(view, [binding('public'), binding('missing'), { ...binding('public'), version_id: channel }])
  assert.equal(routes[0].status, '3 个 deployment')
  assert.equal(routes[0].changed, true)
  assert.deepEqual(routes[0].targets, ['openai/a', 'anthropic/changed · config.yaml', 'openai/c'])
  assert.deepEqual(routes.slice(1).map(row => row.status), ['目录缺失', '旧版本待核查'])
  assert.deepEqual(routes[1].targets, [])
})

test('gateway config kind guard only admits connectors with a management surface', () => {
  assert.equal(gatewayConfigKind('new_api'), true)
  assert.equal(gatewayConfigKind('litellm'), true)
  assert.equal(gatewayConfigKind('sub2api'), false)
  assert.equal(gatewayConfigKind('direct'), false)
})

test('LiteLLM rejects unprojected deployment addresses in either snapshot', () => {
  for (const key of ['current', 'previous']) {
    const parse = api_base => parseLiteLLMConfig({ ...config, [key]: { ...config[key], deployments: [deployment('a', { api_base })] } }, channel)
    for (const address of ['https://upstream.invalid/v1', 'https://upstream.invalid?key=private', 'https://upstream.invalid#private',
      'https://user@upstream.invalid', 'file:///private', 'https://upstream.invalid?', 'https://upstream.invalid#', 'https://upstream.invalid/a/..']) {
      assert.throws(() => parse(address))
    }
    for (const origin of ['', 'https://upstream.invalid', 'http://[::1]:1234']) {
      assert.equal(parse(origin)[key].deployments[0].api_base, origin)
    }
  }
})
