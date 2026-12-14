import { errorText, request } from './api.ts'

export const gatewayImpactWindows = ['15m', '1h', '24h', '7d'] as const
export type GatewayImpactWindow = typeof gatewayImpactWindows[number]
export interface GatewayImpactCounts {
  total: number
  in_progress: number
  completed: number
  rejected: number
  failed: number
  cancelled: number
  unknown: number
  without_attempt: number
  not_sent: number
  cache_hits: number
  fallback_completed: number
  protocol_completed: number
  auth_rejected: number
  limited: number
  budget_rejected: number
  invalid_request: number
  no_channel: number
  timeout: number
  write_failed: number
  stream_failed: number
  billing_pending: number
  upstream_failed: number
  platform_failed: number
}
export interface GatewayImpactBucket {
  from: string
  to: string
  total: number
  in_progress: number
  completed: number
  rejected: number
  failed: number
  cancelled: number
  unknown: number
}
export interface GatewayImpact {
  window: GatewayImpactWindow
  observed_at: string
  started_at: string
  from: string
  bucket_seconds: number
  summary: GatewayImpactCounts
  series: GatewayImpactBucket[]
}

const countFields = ['total', 'in_progress', 'completed', 'rejected', 'failed', 'cancelled', 'unknown'] as const
const summaryFields = [...countFields, 'auth_rejected', 'limited', 'budget_rejected', 'invalid_request', 'no_channel', 'timeout', 'write_failed', 'stream_failed', 'billing_pending', 'upstream_failed', 'platform_failed', 'without_attempt', 'not_sent', 'cache_hits', 'fallback_completed', 'protocol_completed'] as const
const bucketSeconds: Record<GatewayImpactWindow, number> = { '15m': 60, '1h': 300, '24h': 3600, '7d': 21600 }

function invalid(message = '网关监控响应无效，请刷新重试。'): never { throw new Error(message) }
function object(value: unknown, fields: readonly string[]): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return invalid()
  const raw = value as Record<string, unknown>
  if (Object.keys(raw).length !== fields.length || fields.some(field => !Object.hasOwn(raw, field))) return invalid()
  return raw
}
function time(value: unknown): string {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(value) || !Number.isFinite(Date.parse(value))) return invalid()
  return value
}
function count(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) return invalid()
  return value
}
function counts(value: unknown, fields: readonly string[]): Record<string, number> {
  const raw = object(value, fields)
  return Object.fromEntries(fields.map(field => [field, count(raw[field])]))
}
function resultTotal(value: Pick<GatewayImpactCounts, typeof countFields[number]>) {
  return countFields.slice(1).reduce((total, field) => total + value[field], 0)
}
function bucket(value: unknown): GatewayImpactBucket {
  const raw = object(value, ['from', 'to', ...countFields])
  const from = time(raw.from), to = time(raw.to)
  if (Date.parse(to) < Date.parse(from)) return invalid()
  return { from, to, ...Object.fromEntries(countFields.map(field => [field, count(raw[field])])) } as GatewayImpactBucket
}

export function gatewayImpactPath(window: string): string {
  if (!gatewayImpactWindows.includes(window as GatewayImpactWindow)) throw new Error('网关监控窗口无效。')
  return '/platform/gateway-monitor/requests?window=' + encodeURIComponent(window)
}

export function parseGatewayImpact(value: unknown): GatewayImpact {
  const raw = object(value, ['window', 'observed_at', 'started_at', 'from', 'bucket_seconds', 'summary', 'series'])
  if (!gatewayImpactWindows.includes(raw.window as GatewayImpactWindow)) return invalid()
  const window = raw.window as GatewayImpactWindow
  const observed_at = time(raw.observed_at), started_at = time(raw.started_at), from = time(raw.from)
  const observed = Date.parse(observed_at), started = Date.parse(started_at), coverage = Date.parse(from)
  if (started > observed || coverage < started || coverage > observed) return invalid('网关监控覆盖范围无效，请刷新重试。')
  if (raw.bucket_seconds !== bucketSeconds[window]) return invalid('网关监控粒度无效，请刷新重试。')
  if (!Array.isArray(raw.series) || !raw.series.length || raw.series.length > 28) return invalid()
  const summary = counts(raw.summary, summaryFields) as unknown as GatewayImpactCounts
  const rejected = summary.auth_rejected + summary.limited + summary.invalid_request + summary.budget_rejected
  const failed = summary.no_channel + summary.timeout + summary.write_failed + summary.stream_failed + summary.billing_pending + summary.upstream_failed + summary.platform_failed
  if (summary.total !== resultTotal(summary) || summary.rejected !== rejected || summary.failed !== failed) return invalid('网关监控总数无效，请刷新重试。')
  const series = raw.series.map(bucket)
  if (series.some((item, index) => item.from !== (index ? series[index - 1].to : from)) || series.at(-1)?.to !== observed_at) return invalid('网关监控覆盖范围无效，请刷新重试。')
  if (series.some(item => item.total !== resultTotal(item)) || countFields.some(field => series.reduce((sum, item) => sum + item[field], 0) !== summary[field])) return invalid('网关监控分段总数无效，请刷新重试。')
  return { window, observed_at, started_at, from, bucket_seconds: raw.bucket_seconds, summary, series }
}

export function serviceCompletion(summary: GatewayImpactCounts) {
  const denominator = summary.completed + summary.rejected + summary.failed
  if (denominator > summary.total) throw new Error('完成率分母超过入口总数。')
  return { completed: summary.completed, denominator, percentage: denominator ? summary.completed / denominator * 100 : null }
}

export function createGatewayImpactReader(transport: (path: string, active: () => boolean) => Promise<{ data: unknown; request_id: string }> = (path, active) => request<unknown>(path, 'GET', undefined, undefined, active)) {
  let generation = 0, disposed = false
  let state: { data: GatewayImpact | null; loading: boolean; error: string; window: GatewayImpactWindow } = { data: null, loading: false, error: '', window: '24h' }
  const snapshot = () => ({ ...state, data: state.data && { ...state.data, summary: { ...state.data.summary }, series: state.data.series.map(item => ({ ...item })) } })
  async function load(window: string = state.window) {
    if (disposed || !gatewayImpactWindows.includes(window as GatewayImpactWindow)) throw new Error('网关监控窗口无效。')
    const current = ++generation, selected = window as GatewayImpactWindow
    state = { data: state.window === selected ? state.data : null, loading: true, error: '', window: selected }
    try {
      const response = await transport(gatewayImpactPath(selected), () => !disposed && current === generation)
      if (disposed || current !== generation) return
      const data = parseGatewayImpact(response.data)
      if (data.window !== selected) return invalid()
      state = { data, loading: false, error: '', window: selected }
    } catch (cause) {
      if (!disposed && current === generation) state = { ...state, loading: false, error: errorText(cause) }
    }
  }
  return {
    snapshot,
    load,
    reset() { generation++; state = { data: null, loading: false, error: '', window: '24h' } },
    dispose() { disposed = true; generation++; state = { data: null, loading: false, error: '', window: '24h' } },
  }
}
