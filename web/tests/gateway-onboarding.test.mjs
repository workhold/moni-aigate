import assert from 'node:assert/strict'
import test from 'node:test'
import { gatewayCreated, gatewayCreateBody, gatewayDraftMatches, gatewayKinds, gatewayProbeReadPath, gatewayProbeRequest, gatewayRouteTarget, parseGatewayChannel, parseGatewayProbe } from '../src/gateway-onboarding.ts'

const fixtureKey = 'onboarding-fixture-' + 'key'
const form = { name: ' QA gateway ', baseURL: ' https://gateway.example/v1/ ', secret: fixtureKey, region: 'global', cidrs: '', kind: 'new_api' }
const channel = { id: 'channel-1', name: 'QA gateway', current_version: 'version-1', enabled: true, quarantined: false, channel_kind: 'new_api' }
const model = 'vendor/test-model'
const passed = { id: 'probe-1', status: 'passed', ok: true, upstream_model: model, cost_status: 'unknown', protocol_success: true, usage_status: 'confirmed_final', consumption: 'confirmed' }

test('gateway creation leaves topology explicit, disallows URL credentials and uses the versioned receipt', () => {
  assert.deepEqual(gatewayKinds.map(kind => kind.id), ['new_api', 'litellm', 'openai_compatible_gateway'])
  const input = gatewayCreateBody(form)
  assert.deepEqual(input, { name: 'QA gateway', base_url: 'https://gateway.example/v1', secret: fixtureKey, region: 'global', allowed_cidrs: [], channel_kind: 'new_api' })
  for (const baseURL of ['ftp://gateway.example/v1', 'https://fixture@gateway.example/v1', 'https://gateway.example/v1?key=fixture', 'https://gateway.example/v1#fragment', 'https:\\gateway.example/v1', 'http://gateway.example/v1']) {
    assert.throws(() => gatewayCreateBody({ ...form, baseURL }), /URL|CIDR/)
  }
  assert.throws(() => gatewayCreateBody({ ...form, kind: 'direct' }), /类型/)
  assert.deepEqual(gatewayCreateBody({ ...form, baseURL: 'http://gateway.example/v1', cidrs: '10.0.0.2/32,\n10.0.0.3/32' }).allowed_cidrs, ['10.0.0.2/32', '10.0.0.3/32'])
  assert.deepEqual(gatewayCreated({ id: 'channel-1', channel_version_id: 'version-1', requires_route_publish: true }, input), channel)
  assert.throws(() => gatewayCreated({ id: 'channel-1' }, input), /回执/)
  assert.deepEqual(parseGatewayChannel({ ...channel, integration_mode: 'external_relay', secret: fixtureKey }), channel)
  assert.throws(() => parseGatewayChannel({ ...channel, integration_mode: 'embedded_adapter' }), /网关/)
})

test('probe binds the selected model to the exact discovery and does not accept a partial success', () => {
  assert.deepEqual(gatewayProbeRequest(channel, model, 'discovery-1'), {
    path: '/platform/channels/channel-1/onboarding-probe',
    body: { expected_version: 'version-1', discovery_id: 'discovery-1', upstream_model: model },
  })
  assert.equal(gatewayProbeReadPath(gatewayProbeRequest(channel, model, 'discovery-1')), '/platform/channels/channel-1/onboarding-probe?expected_version=version-1&discovery_id=discovery-1&upstream_model=vendor%2Ftest-model')
  assert.throws(() => gatewayProbeRequest(channel, model, ''), /标识/)
  assert.deepEqual(parseGatewayProbe({ ...passed, supplier_response: 'fixture text' }, model), {
    id: 'probe-1', status: 'passed', ok: true, terminal: true, usage: true, summary: '已收到流式终态和最终用量。',
  })
  for (const update of [{ upstream_model: 'different' }, { usage_status: 'missing' }, { protocol_success: false }, { cost_status: 'known' }, { error_code: 'failed' }]) {
    assert.throws(() => parseGatewayProbe({ ...passed, ...update }, model), /试调/)
  }
  for (const status of ['pending', 'failed']) {
    const receipt = parseGatewayProbe({ ...passed, status, ok: false, protocol_success: false, usage_status: 'missing', consumption: 'unknown' }, model)
    assert.equal(receipt.status, status)
    assert.equal(receipt.ok, false)
  }
})

test('route handoff admits only empty private disabled Chat and checks the observed gateway version', () => {
  const target = { id: 'logical-test', public_name: 'draft-chat', protocol: 'openai_chat', enabled: false, public_visible: false, bindings: [] }
  assert.deepEqual(gatewayRouteTarget(target), { id: 'logical-test', public_name: 'draft-chat' })
  for (const updated of [{ enabled: true }, { public_visible: true }, { protocol: 'openai_responses' }, { bindings: [{}] }]) {
    assert.equal(gatewayRouteTarget({ ...target, ...updated }), null)
  }
  const draft = { channel_id: 'channel-1', channel_version_id: 'version-1', upstream_model: model }
  assert.equal(gatewayDraftMatches(channel, draft), true)
  for (const updated of [{ current_version: 'different' }, { id: 'different' }, { enabled: false }, { quarantined: true }]) {
    assert.equal(gatewayDraftMatches({ ...channel, ...updated }, draft), false)
  }
})
