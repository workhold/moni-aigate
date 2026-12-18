import { errorText, request } from './api.ts'
import type { ChannelAttemptFilters } from './channel-request-history.ts'

export type QualityWindow = '15m' | '1h' | '24h' | '7d'
export type QualityKind = 'direct' | 'new_api' | 'sub2api' | 'openai_compatible_gateway' | 'litellm'
export type QualitySortKey = 'attempts' | 'failed' | 'success_rate' | 'p95_ms' | 'pending'
export interface UpstreamQualityFilters {
  window: QualityWindow
  to?: string
  channel_id?: string
  channel_kind?: QualityKind
  model?: string
}
export interface QualityStats {
  attempts: number
  requests: number
  completed: number
  failed: number
  cancelled: number
  not_sent: number
  unknown: number
  pending: number
  fallback_requests: number
  streams: number
  latency_samples: number
  p95_ms: number | null
  usage_samples: number
  input_tokens: string | null
  output_tokens: string | null
  usage_gaps: number
  costs: Record<string, string>
  unknown_costs: number
}
export interface QualityChannel { channel_id: string; channel_name: string; channel_kind: QualityKind; current_version: string; version_id: string; version_created_at: string; stats: QualityStats }
export interface QualityModel { upstream_model: string; stats: QualityStats }
export interface UpstreamQuality {
  window: QualityWindow
  observed_at: string
  from: string
  to: string
  summary: QualityStats
  channels: QualityChannel[]
  models: QualityModel[]
}

const windows: QualityWindow[] = ['15m', '1h', '24h', '7d']
const kinds: QualityKind[] = ['direct', 'new_api', 'sub2api', 'openai_compatible_gateway', 'litellm']
const minutes: Record<QualityWindow, number> = { '15m': 15, '1h': 60, '24h': 1440, '7d': 10080 }
const statsFields = ['attempts', 'requests', 'completed', 'failed', 'cancelled', 'not_sent', 'unknown', 'pending', 'fallback_requests', 'streams', 'latency_samples', 'p95_ms', 'usage_samples', 'input_tokens', 'output_tokens', 'usage_gaps', 'costs', 'unknown_costs'] as const
const topFields = ['window', 'observed_at', 'from', 'to', 'summary', 'channels', 'models'] as const
function invalid(message = '上游质量响应无效，请刷新重试。'): never { throw new Error(message) }
function object(value: unknown, fields: readonly string[]): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return invalid()
  const raw = value as Record<string, unknown>
  if (Object.keys(raw).length !== fields.length || fields.some(field => !Object.hasOwn(raw, field))) return invalid()
  return raw
}
function time(value: unknown): string {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(value) || !Number.isFinite(Date.parse(value))) return invalid('上游质量时间无效。')
  return value
}
function uuid(value: unknown): string {
  if (typeof value !== 'string' || !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(value) || value === '00000000-0000-0000-0000-000000000000') return invalid('上游质量标识无效。')
  return value
}
function count(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) return invalid('上游质量计数无效。')
  return value
}
function integerString(value: unknown, nullable = true): string | null {
  if (value === null && nullable) return null
  if (typeof value !== 'string' || !/^(0|[1-9][0-9]*)$/.test(value)) return invalid('上游质量用量无效。')
  return value
}
function parseStats(value: unknown): QualityStats {
  const raw = object(value, statsFields)
  const stats = {
    attempts: count(raw.attempts), requests: count(raw.requests), completed: count(raw.completed), failed: count(raw.failed),
    cancelled: count(raw.cancelled), not_sent: count(raw.not_sent), unknown: count(raw.unknown), pending: count(raw.pending),
    fallback_requests: count(raw.fallback_requests), streams: count(raw.streams), latency_samples: count(raw.latency_samples),
    p95_ms: raw.p95_ms === null ? null : typeof raw.p95_ms === 'number' && Number.isFinite(raw.p95_ms) && raw.p95_ms >= 0 ? raw.p95_ms : invalid('上游质量延迟无效。'),
    usage_samples: count(raw.usage_samples), input_tokens: integerString(raw.input_tokens), output_tokens: integerString(raw.output_tokens),
    usage_gaps: count(raw.usage_gaps), costs: parseCosts(raw.costs), unknown_costs: count(raw.unknown_costs),
  }
  if (stats.attempts !== stats.completed + stats.failed + stats.cancelled + stats.not_sent + stats.unknown ||
      stats.requests > stats.attempts || stats.fallback_requests > stats.requests || stats.streams > stats.attempts ||
      stats.latency_samples > stats.streams || stats.usage_samples + stats.usage_gaps > stats.attempts ||
      stats.pending > stats.attempts || (stats.latency_samples < 50) !== (stats.p95_ms === null)) {
    return invalid('上游质量统计关系无效。')
  }
  return stats
}
function parseCosts(value: unknown): Record<string, string> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return invalid('上游质量成本无效。')
  const raw = value as Record<string, unknown>
  if (Object.keys(raw).some(key => key !== 'CNY' && key !== 'USD')) return invalid('上游质量币种无效。')
  return Object.fromEntries(Object.entries(raw).map(([key, amount]) => [key, integerString(amount, false)!]))
}
function parseChannel(value: unknown): QualityChannel {
  const raw = object(value, ['channel_id', 'channel_name', 'channel_kind', 'current_version', 'version_id', 'version_created_at', 'stats'])
  if (typeof raw.channel_name !== 'string' || !kinds.includes(raw.channel_kind as QualityKind)) return invalid('上游质量渠道无效。')
  return { channel_id: uuid(raw.channel_id), channel_name: raw.channel_name, channel_kind: raw.channel_kind as QualityKind, current_version: uuid(raw.current_version), version_id: uuid(raw.version_id), version_created_at: time(raw.version_created_at), stats: parseStats(raw.stats) }
}
function parseModel(value: unknown): QualityModel {
  const raw = object(value, ['upstream_model', 'stats'])
  if (typeof raw.upstream_model !== 'string' || !raw.upstream_model) return invalid('上游质量模型无效。')
  return { upstream_model: raw.upstream_model, stats: parseStats(raw.stats) }
}
export function parseUpstreamQuality(value: unknown): UpstreamQuality {
  const raw = object(value, topFields)
  if (!windows.includes(raw.window as QualityWindow)) return invalid('上游质量窗口无效。')
  const parsed: UpstreamQuality = { window: raw.window as QualityWindow, observed_at: time(raw.observed_at), from: time(raw.from), to: time(raw.to), summary: parseStats(raw.summary), channels: Array.isArray(raw.channels) ? raw.channels.map(parseChannel) : invalid(), models: Array.isArray(raw.models) ? raw.models.map(parseModel) : invalid() }
  if (Date.parse(parsed.to) - Date.parse(parsed.from) !== minutes[parsed.window] * 60000 || Date.parse(parsed.to) > Date.parse(parsed.observed_at) || parsed.channels.length > 1000 || parsed.models.length > 1000) return invalid('上游质量覆盖范围无效。')
  if (new Set(parsed.channels.map(row => row.version_id)).size !== parsed.channels.length ||
      new Set(parsed.models.map(row => row.upstream_model)).size !== parsed.models.length ||
      [parsed.channels, parsed.models].some(rows => rows.reduce((total, row) => total + row.stats.attempts, 0) !== parsed.summary.attempts)) {
    return invalid('上游质量排行不完整。')
  }
  return parsed
}
export function upstreamQualityPath(filters: UpstreamQualityFilters): string {
  if (!windows.includes(filters.window) || filters.channel_kind && !kinds.includes(filters.channel_kind)) throw new Error('上游质量窗口或渠道类型无效。')
  if (filters.channel_id) uuid(filters.channel_id)
  const params = new URLSearchParams({ window: filters.window })
  if (filters.to) { const end = time(filters.to); params.set('to', end) }
  if (filters.channel_id) params.set('channel_id', filters.channel_id)
  if (filters.channel_kind) params.set('channel_kind', filters.channel_kind)
  if (filters.model) { if (!filters.model.trim() || new TextEncoder().encode(filters.model).length > 200 || /\p{Cc}/u.test(filters.model)) throw new Error('上游质量模型无效。'); params.set('model', filters.model) }
  return '/platform/gateway-monitor/upstream?' + params
}
export function qualityRate(stats: Pick<QualityStats, 'completed' | 'failed'>) {
  const denominator = stats.completed + stats.failed
  return { numerator: stats.completed, denominator, percentage: denominator ? stats.completed / denominator * 100 : null }
}
export function formatQualityMoney(value: string | null, currency: string): string {
  if (value === null) return '—'
  if (currency !== 'CNY' && currency !== 'USD' || !/^(0|[1-9][0-9]*)$/.test(value)) throw new Error('金额或币种无效。')
  const symbol = currency === 'CNY' ? '¥' : '$', padded = value.padStart(7, '0')
  return symbol + padded.slice(0, -6).replace(/\B(?=(\d{3})+(?!\d))/g, ',') + '.' + padded.slice(-6)
}
function metric(row: { stats: QualityStats }, key: QualitySortKey): number | null {
  return key === 'success_rate' ? qualityRate(row.stats).percentage : row.stats[key]
}
export function sortQualityRows<T extends { channel_id?: string; version_id?: string; upstream_model?: string; stats: QualityStats }>(rows: T[], key: QualitySortKey, direction: 'asc' | 'desc' = 'desc'): T[] {
  return [...rows].sort((left, right) => {
    const first = metric(left, key), second = metric(right, key)
    if (first === null && second !== null) return 1
    if (first !== null && second === null) return -1
    if (first !== null && second !== null && first !== second) return (first - second) * (direction === 'asc' ? 1 : -1)
    return (left.upstream_model || left.channel_id || '').localeCompare(right.upstream_model || right.channel_id || '') ||
      (left.version_id || '').localeCompare(right.version_id || '')
  })
}
export function qualityAttemptTarget(row: QualityChannel, reading: UpstreamQuality, model: string, status: ChannelAttemptFilters['status']) {
  const initialVersion = { id: row.version_id, created_at: row.version_created_at, channel_id: row.channel_id, is_current: row.version_id === row.current_version }
  return {
    channel: { id: row.channel_id, name: row.channel_name, currentVersion: row.current_version, initialVersion },
    filters: { from: reading.from, to: reading.to, model, status },
  }
}
export function createUpstreamQualityReader(transport: (path: string, active: () => boolean) => Promise<{ data: unknown; request_id: string }> = (path, active) => request<unknown>(path, 'GET', undefined, undefined, active)) {
  let generation = 0, disposed = false
  let state: { data: UpstreamQuality | null; error: string; loading: boolean; filters: UpstreamQualityFilters | null } = { data: null, error: '', loading: false, filters: null }
  const snapshot = () => ({ ...state })
  async function load(filters: UpstreamQualityFilters) {
    if (disposed) return
    const current = ++generation
    state = { data: null, error: '', loading: true, filters: { ...filters } }
    try {
      const response = await transport(upstreamQualityPath(filters), () => !disposed && current === generation)
      if (disposed || current !== generation) return
      const data = parseUpstreamQuality(response.data)
      if (filters.window !== data.window || filters.to && filters.to !== data.to ||
          data.channels.some(row => filters.channel_id && row.channel_id !== filters.channel_id || filters.channel_kind && row.channel_kind !== filters.channel_kind) ||
          data.models.some(row => filters.model && row.upstream_model !== filters.model)) return invalid('上游质量筛选条件与结果不符。')
      state = { data, error: '', loading: false, filters: { ...filters } }
    } catch (cause) { if (!disposed && current === generation) state = { data: null, error: errorText(cause), loading: false, filters: { ...filters } } }
  }
  return { snapshot, load, reset() { generation++; state = { data: null, error: '', loading: false, filters: null } }, dispose() { disposed = true; generation++; state = { data: null, error: '', loading: false, filters: null } } }
}
