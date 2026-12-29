import { commerceObject, commerceText, commerceUUID } from './commerce.ts'
import { historyTime } from './gateway-probe-history.ts'
import type { GatewayConfig } from './new-api-admin.ts'
import type { Sub2APIConfig } from './sub2api-admin.ts'

export const gatewayConfigKinds = ['new_api', 'litellm', 'sub2api'] as const
export type GatewayConfigKind = typeof gatewayConfigKinds[number]
export function gatewayConfigKind(value: unknown): value is GatewayConfigKind {
  return gatewayConfigKinds.some(kind => kind === value)
}
export const gatewayConfigTitles: Record<GatewayConfigKind, string> = { new_api: 'New API', litellm: 'LiteLLM', sub2api: 'Sub2API' }
export const gatewayConfigPaths: Record<GatewayConfigKind, string> = { new_api: 'new-api', litellm: 'litellm', sub2api: 'sub2api' }

export interface LiteLLMDeployment {
  id: string; model_name: string; litellm_model: string; custom_llm_provider: string; api_base: string; db_model: boolean
  input_cost_per_token: string | null; output_cost_per_token: string | null
}
export interface LiteLLMSnapshot { connection: string; admin_url: string; observed_at: string; deployments: LiteLLMDeployment[] }
export interface LiteLLMConfig {
  channel_id: string; version_id: string; enabled: boolean; observation_id: string
  last_connection: string; last_attempt: string | null; error_code: string
  current: LiteLLMSnapshot | null; previous: LiteLLMSnapshot | null
  connections: { name: string; admin_url: string }[]; config_valid: boolean
}

function invalid(): never { throw new Error('网关配置数据无效，请重新读取。') }
function flag(value: unknown) { return typeof value === 'boolean' ? value : invalid() }
function optionalCost(value: unknown) {
  if (value === null || value === undefined) return null
  if (typeof value !== 'string' || !/^\d{1,30}(\.\d{1,30})?$/.test(value)) invalid()
  return value
}
function address(value: unknown) {
  const raw = commerceText(value, 512)
  const url = new URL(raw)
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash || url.pathname !== '/') invalid()
  return raw
}

function parseDeployment(value: unknown): LiteLLMDeployment {
  const row = commerceObject(value, ['id', 'model_name', 'litellm_model', 'custom_llm_provider', 'api_base', 'db_model', 'input_cost_per_token', 'output_cost_per_token'])
  const apiBase = row.api_base === '' ? '' : (() => {
    const raw = commerceText(row.api_base, 512)
    let url: URL
    try { url = new URL(raw) } catch { return invalid() }
    if (!['http:', 'https:'].includes(url.protocol) || url.origin !== raw) invalid()
    return raw
  })()
  return {
    id: commerceText(row.id, 256), model_name: commerceText(row.model_name, 256), litellm_model: commerceText(row.litellm_model, 256),
    custom_llm_provider: row.custom_llm_provider === '' ? '' : commerceText(row.custom_llm_provider, 64), api_base: apiBase,
    db_model: flag(row.db_model), input_cost_per_token: optionalCost(row.input_cost_per_token), output_cost_per_token: optionalCost(row.output_cost_per_token),
  }
}

function parseLiteLLMSnapshot(value: unknown): LiteLLMSnapshot | null {
  if (value === null) return null
  const snapshot = commerceObject(value, ['connection', 'admin_url', 'observed_at', 'deployments'])
  if (!Array.isArray(snapshot.deployments) || snapshot.deployments.length > 500) invalid()
  const deployments = snapshot.deployments.map(parseDeployment)
  if (new Set(deployments.map(row => row.id)).size !== deployments.length) invalid()
  return { connection: commerceText(snapshot.connection, 80), admin_url: address(snapshot.admin_url), observed_at: historyTime(snapshot.observed_at), deployments }
}

export function parseLiteLLMConfig(value: unknown, channel: string): LiteLLMConfig {
  const view = commerceObject(value, ['channel_id', 'version_id', 'enabled', 'observation_id', 'last_connection', 'last_attempt',
    'error_code', 'current', 'previous', 'connections', 'config_valid'])
  const current = parseLiteLLMSnapshot(view.current), previous = parseLiteLLMSnapshot(view.previous)
  if (view.channel_id !== channel || !Array.isArray(view.connections) || typeof view.error_code !== 'string' ||
    !['', 'read_failed', 'incomplete', 'access_denied'].includes(view.error_code) ||
    previous && (current?.admin_url !== previous.admin_url || current.connection !== previous.connection)) invalid()
  const connections = view.connections.map(item => {
    const row = commerceObject(item, ['name', 'admin_url'])
    return { name: commerceText(row.name, 80), admin_url: address(row.admin_url) }
  })
  return {
    channel_id: channel, version_id: commerceUUID(view.version_id), enabled: flag(view.enabled),
    observation_id: view.observation_id === '' ? '' : commerceUUID(view.observation_id),
    last_connection: view.last_connection === '' ? '' : commerceText(view.last_connection, 80),
    last_attempt: view.last_attempt === null ? null : historyTime(view.last_attempt), error_code: view.error_code,
    current, previous, connections, config_valid: flag(view.config_valid),
  }
}

export function liteLLMCost(value: string | null) { return value === null ? '未定价' : value }

export function liteLLMChanges(current: LiteLLMSnapshot, previous: LiteLLMSnapshot | null) {
  if (!previous) return []
  const before = new Map(previous.deployments.map(row => [row.id, row]))
  const after = new Map(current.deployments.map(row => [row.id, row]))
  const changes = []
  for (const id of new Set([...after.keys(), ...before.keys()])) {
    const old = before.get(id), next = after.get(id)
    if (!old || !next) {
      changes.push({ id, name: (old ?? next)!.model_name, kind: next ? '新增' : '移除', lines: [(old ?? next)!.litellm_model] })
      continue
    }
    const lines: string[] = []
    function diff(label: string, left: string, right: string) {
      if (left !== right) lines.push(`${label} ${left || '未设置'} → ${right || '未设置'}`)
    }
    diff('公开模型名', old.model_name, next.model_name)
    diff('上游模型', old.litellm_model, next.litellm_model)
    diff('供应商', old.custom_llm_provider, next.custom_llm_provider)
    diff('接口地址', old.api_base, next.api_base)
    diff('配置来源', old.db_model ? '数据库' : 'config.yaml', next.db_model ? '数据库' : 'config.yaml')
    diff('输入单价', liteLLMCost(old.input_cost_per_token), liteLLMCost(next.input_cost_per_token))
    diff('输出单价', liteLLMCost(old.output_cost_per_token), liteLLMCost(next.output_cost_per_token))
    if (lines.length) changes.push({ id, name: next.model_name, kind: '变更', lines })
  }
  return changes
}

// The route impact view is kind-neutral: it only needs the public model names
// each gateway currently serves, keyed by upstream model.
export function liteLLMImpact(config: LiteLLMConfig, bindings: { model_name: string; upstream_model: string; version_id: string; revision: string; enabled: boolean }[]) {
  const served = new Map<string, LiteLLMDeployment[]>()
  for (const row of config.current?.deployments ?? []) {
    const list = served.get(row.model_name) ?? []
    list.push(row)
    served.set(row.model_name, list)
  }
  const before = new Map<string, LiteLLMDeployment[]>()
  for (const row of config.previous?.deployments ?? []) {
    const list = before.get(row.model_name) ?? []
    list.push(row)
    before.set(row.model_name, list)
  }
  const signature = (rows: LiteLLMDeployment[]) => rows.map(row => JSON.stringify([row.id, row.litellm_model, row.db_model])).sort()
  return bindings.map(binding => {
    if (binding.version_id !== config.version_id) return { ...binding, status: '旧版本待核查', changed: false, targets: [] }
    const now = served.get(binding.upstream_model) ?? [], prior = before.get(binding.upstream_model) ?? []
    const changed = !!config.previous && JSON.stringify(signature(now)) !== JSON.stringify(signature(prior))
    const status = !now.length ? '目录缺失' : `${now.length} 个 deployment`
    return { ...binding, status, changed, targets: now.map(row => `${row.litellm_model}${row.db_model ? '' : ' · config.yaml'}`) }
  })
}

export type AnyGatewayConfig = { kind: 'new_api'; config: GatewayConfig } | { kind: 'litellm'; config: LiteLLMConfig } | { kind: 'sub2api'; config: Sub2APIConfig }
