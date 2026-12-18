export const gatewayKinds = [
  { id: 'new_api', title: 'New API' },
  { id: 'litellm', title: 'LiteLLM' },
  { id: 'openai_compatible_gateway', title: '通用 OpenAI 兼容网关' },
] as const

type GatewayKind = typeof gatewayKinds[number]['id']

export interface GatewayChannel {
  id: string
  name: string
  current_version: string
  channel_kind: GatewayKind
  enabled: boolean
  quarantined: boolean
}

export interface GatewayRouteTarget { id: string; public_name: string }
export interface GatewayBindingDraft { channel_id: string; channel_version_id: string; upstream_model: string }
export interface GatewayProbe { id: string; status: 'pending' | 'passed' | 'failed'; ok: boolean; terminal: boolean; usage: boolean; summary: string }

function row(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('网关接入响应格式无效。')
  return value as Record<string, unknown>
}

function identity(value: unknown): string {
  if (typeof value !== 'string' || !value || value.trim() !== value || value.length > 200 || /\p{Cc}/u.test(value)) throw new Error('网关接入标识无效。')
  return value
}

export function gatewayKind(value: unknown): value is GatewayKind { return gatewayKinds.some(kind => kind.id === value) }

export function gatewayCreateBody(form: { name: string; baseURL: string; secret: string; region: string; cidrs: string; kind: unknown }) {
  const name = form.name.trim(), baseURL = form.baseURL.trim(), region = form.region.trim()
  if (!gatewayKind(form.kind)) throw new Error('请选择上游网关类型。')
  if (!name || !region || !form.secret) throw new Error('请填写网关名称、服务 Key 和数据地域。')
  const cidrs = form.cidrs.split(/[\n,]+/).map(value => value.trim()).filter(Boolean)
  let url: URL
  try { url = new URL(baseURL) } catch { throw new Error('请输入完整的上游基础 URL。') }
  const authority = /^https?:\/\/([^/?#]+)/i.exec(baseURL)?.[1]
  if (!authority || authority.includes('@') || !url.hostname || /[?#\\\s]/.test(baseURL)) {
    throw new Error('基础 URL 须使用 HTTP(S)，且不能含账号、密钥、查询参数或片段。')
  }
  if (url.protocol === 'http:' && !cidrs.length) throw new Error('HTTP 地址需要显式配置允许的出口 CIDR。')
  return { name, base_url: baseURL.replace(/\/+$/, ''), secret: form.secret, region, allowed_cidrs: cidrs, channel_kind: form.kind }
}

export function gatewayCreated(value: unknown, input: ReturnType<typeof gatewayCreateBody>): GatewayChannel {
  const data = row(value)
  if (data.requires_route_publish !== true) throw new Error('渠道创建回执未确认待发布状态。')
  return { id: identity(data.id), name: input.name, current_version: identity(data.channel_version_id), channel_kind: input.channel_kind, enabled: true, quarantined: false }
}

export function parseGatewayChannel(value: unknown): GatewayChannel {
  const data = row(value)
  if (!gatewayKind(data.channel_kind) || data.integration_mode !== 'external_relay' || typeof data.name !== 'string' ||
      typeof data.enabled !== 'boolean' || typeof data.quarantined !== 'boolean') throw new Error('上游渠道未登记为支持的外部网关。')
  return { id: identity(data.id), name: data.name, current_version: identity(data.current_version), channel_kind: data.channel_kind, enabled: data.enabled, quarantined: data.quarantined }
}

export function gatewayRouteTarget(value: unknown): GatewayRouteTarget | null {
  const data = row(value)
  if (data.protocol !== 'openai_chat' || data.enabled !== false || data.public_visible !== false || !Array.isArray(data.bindings) || data.bindings.length !== 0) return null
  return { id: identity(data.id), public_name: identity(data.public_name) }
}

export function gatewayDraftMatches(current: GatewayChannel, draft: GatewayBindingDraft): boolean {
  return current.id === draft.channel_id && current.current_version === draft.channel_version_id && current.enabled && !current.quarantined
}

export function gatewayProbeRequest(channel: GatewayChannel, model: string, discoveryID: string) {
  return {
    path: `/platform/channels/${encodeURIComponent(identity(channel.id))}/onboarding-probe`,
    body: { expected_version: identity(channel.current_version), discovery_id: identity(discoveryID), upstream_model: identity(model) },
  }
}

export function gatewayProbeReadPath(operation: ReturnType<typeof gatewayProbeRequest>): string {
  return `${operation.path}?${new URLSearchParams(operation.body)}`
}

export function parseGatewayProbe(value: unknown, model: string): GatewayProbe {
  const data = row(value), status = data.status
  if ((status !== 'pending' && status !== 'passed' && status !== 'failed') || data.ok !== (status === 'passed') ||
      data.upstream_model !== model || data.cost_status !== 'unknown' || typeof data.protocol_success !== 'boolean' ||
      !['confirmed_final', 'provisional', 'conflicting', 'missing'].includes(String(data.usage_status))) {
    throw new Error('流式试调回执无效。')
  }
  const terminal = data.protocol_success, usage = data.usage_status === 'confirmed_final'
  if (data.ok && (!terminal || !usage || data.consumption !== 'confirmed' || data.error_code)) throw new Error('试调通过状态与终态或用量不一致。')
  if (data.error_code !== undefined && (typeof data.error_code !== 'string' || !/^[a-z][a-z0-9_]{0,79}$/.test(data.error_code))) throw new Error('试调错误代码无效。')
  const summary = status === 'passed' ? '已收到流式终态和最终用量。' : status === 'pending' ? '试调结果待核对。' :
    `流式试调未通过${data.error_code ? `（${data.error_code}）` : ''}。`
  return { id: identity(data.id), status, ok: status === 'passed', terminal, usage, summary }
}
