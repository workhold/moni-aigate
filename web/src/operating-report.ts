import { ApiError, errorText } from './api.ts'
import { money } from './format.ts'

export type OperatingFiatCurrency = 'CNY' | 'USD'
export type OperatingFiatAmounts = Partial<Record<OperatingFiatCurrency, string>>
export type OperatingMarginValuation = 'original_currency' | 'fx_snapshot'
export type OperatingTaskClass = 'coding_non_reasoning' | 'coding_reasoning' | 'reasoning' | 'tool_use' | 'extraction' | 'summarization' | 'translation' | 'general_chat' | 'unknown'
export interface OperatingTotals {
  request_count: number; unsettled_requests: number; attempt_count: number; unknown_provider_costs: number
  charged: string; refunded: string; net_revenue: string; known_provider_cost: string; gross_margin: string | null
  payment_basis: OperatingFiatAmounts; cash_refunded: OperatingFiatAmounts
  provider_cost: OperatingFiatAmounts; provisional_gross_margin: string | null; bill_confirmed_gross_margin: string | null
  gross_margin_currency: OperatingFiatCurrency | null; margin_valuation: OperatingMarginValuation | null
  cost_as_of: string | null; cost_revision: string; fx_policy_versions: string[]
}
export interface OperatingModel extends OperatingTotals { model_id: string; model_name: string }
export interface OperatingOffer extends OperatingTotals { offer_version_id: string; task_class: OperatingTaskClass }
export interface OperatingChannel { channel_id: string; channel_name: string; request_count: number; attempt_count: number; unknown_provider_costs: number; known_provider_cost: string }
export type OperatingProtocol = 'openai_chat' | 'openai_responses' | 'anthropic_messages' | 'openai_embeddings' | 'jina_rerank' | 'gemini_generate_content' | 'image_generation' | 'tts' | 'video_generation' | 'realtime_turn'
export type OperatingExecutionKind = 'synchronous' | 'asynchronous'
// Response rows may carry explicit absence markers: request_records.protocol is
// nullable and meter metadata is a LEFT JOIN/COALESCE projection. Absence is a
// closed union member, never an alias for a new protocol or a "unknown" value.
export type OperatingResponseProtocol = OperatingProtocol | ''
export type OperatingResponseExecutionKind = OperatingExecutionKind | ''
export interface OperatingRequest extends OperatingTotals { request_id: string; tenant_id: string; tenant_name: string; model_id: string; model_name: string; status: string; billing_status: string; created_at: string; protocol: OperatingResponseProtocol; execution_kind: OperatingResponseExecutionKind; profile_version: string; schema_id: string; schema_digest: string; variant_key: 'default' | ''; offer_version_id: string; task_class: OperatingTaskClass | '' }
export interface OperatingReport {
  from: string; to: string; as_of: string; currency: 'COIN'; amount_unit: 'micro_coin'; scope: 'request_created_window'
  summary: OperatingTotals; models: OperatingModel[]; channels: OperatingChannel[]; requests: OperatingRequest[]; offer_reports: OperatingOffer[]
}

const reportProtocols: OperatingProtocol[] = ['openai_chat', 'openai_responses', 'anthropic_messages', 'openai_embeddings', 'jina_rerank', 'gemini_generate_content', 'image_generation', 'tts', 'video_generation', 'realtime_turn']
const reportMediaProtocols: OperatingProtocol[] = ['image_generation', 'tts', 'video_generation', 'realtime_turn']
const reportTaskClasses: OperatingTaskClass[] = ['coding_non_reasoning', 'coding_reasoning', 'reasoning', 'tool_use', 'extraction', 'summarization', 'translation', 'general_chat', 'unknown']
const reportModelKeys = ['mock-image-generation', 'mock-tts', 'mock-video-generation', 'mock-realtime']
const totalFields = ['request_count', 'unsettled_requests', 'attempt_count', 'unknown_provider_costs', 'charged', 'refunded', 'net_revenue', 'known_provider_cost', 'gross_margin', 'payment_basis', 'cash_refunded', 'provider_cost', 'provisional_gross_margin', 'bill_confirmed_gross_margin', 'gross_margin_currency', 'margin_valuation', 'cost_as_of', 'cost_revision', 'fx_policy_versions'] as const
function reportInvalid(): never { throw new Error('经营报表响应含未定义或旧标量字段。') }
function reportObject(value: unknown, keys: readonly string[]): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return reportInvalid()
  const raw = value as Record<string, unknown>
  if (Object.keys(raw).length !== keys.length || keys.some(key => !Object.hasOwn(raw, key))) return reportInvalid()
  return raw
}
function reportCount(value: unknown): number { if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) return reportInvalid(); return value }
function reportAmount(value: unknown, nullable = false): string | null { if (nullable && value === null) return null; if (typeof value !== 'string' || !/^-?(0|[1-9][0-9]*)$/.test(value)) return reportInvalid(); return value }
function reportText(value: unknown): string { if (typeof value !== 'string' || !value) return reportInvalid(); return value }
function reportString(value: unknown): string { if (typeof value !== 'string') return reportInvalid(); return value }
// Matches the database media_uuid contract: lowercase canonical non-zero UUID.
function reportUUID(value: unknown): value is string { return typeof value === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(value) && value !== '00000000-0000-0000-0000-000000000000' }
// Exactly three metadata states exist on the wire (specs/042):
// complete text snapshot, media empty triple, and the defensive snapshotless
// row. Everything else — partial triples, fabricated media snapshots, half
// snapshots — fails closed for the whole report.
function reportMetadata(row: Record<string, unknown>, protocol: OperatingResponseProtocol): Pick<OperatingRequest, 'profile_version' | 'schema_id' | 'schema_digest' | 'variant_key'> {
  const profile = row.profile_version
  if (profile !== '' && !reportUUID(profile)) return reportInvalid()
  const absent = row.schema_id === '' && row.schema_digest === '' && row.variant_key === ''
  const media = reportMediaProtocols.includes(protocol as OperatingProtocol)
  if (media && (!absent || profile === '')) return reportInvalid()
  if (!media && absent && profile !== '') return reportInvalid()
  if (!media && !absent && profile === '') return reportInvalid()
  if (!absent && (!reportUUID(row.schema_id) || typeof row.schema_digest !== 'string' || !/^[0-9a-f]{64}$/.test(row.schema_digest) || row.variant_key !== 'default')) return reportInvalid()
  return { profile_version: profile as string, schema_id: row.schema_id as string, schema_digest: row.schema_digest as string, variant_key: row.variant_key as 'default' | '' }
}
function reportTimeValue(value: unknown): string { if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/.test(value) || !Number.isFinite(Date.parse(value))) return reportInvalid(); return value }
function reportNullableTime(value: unknown): string | null { return value === null ? null : reportTimeValue(value) }
function reportFiatMap(value: unknown, nonNegative = false): OperatingFiatAmounts {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return reportInvalid()
  const result: OperatingFiatAmounts = {}
  for (const [currency, amount] of Object.entries(value)) {
    if (currency !== 'CNY' && currency !== 'USD') return reportInvalid()
    const parsed = reportAmount(amount)!
    if (nonNegative && parsed.startsWith('-')) return reportInvalid()
    result[currency] = parsed
  }
  return result
}
function reportPolicyIDs(value: unknown): string[] {
  if (!Array.isArray(value)) return reportInvalid()
  const ids = value.map(reportText)
  if (new Set(ids).size !== ids.length) return reportInvalid()
  return ids
}
function parseTotals(value: unknown): OperatingTotals {
  const raw = reportObject(value, totalFields)
  const currency = raw.gross_margin_currency === null ? null : raw.gross_margin_currency === 'CNY' || raw.gross_margin_currency === 'USD' ? raw.gross_margin_currency : reportInvalid()
  const valuation = raw.margin_valuation === null ? null : raw.margin_valuation === 'original_currency' || raw.margin_valuation === 'fx_snapshot' ? raw.margin_valuation : reportInvalid()
  const result: OperatingTotals = { request_count: reportCount(raw.request_count), unsettled_requests: reportCount(raw.unsettled_requests), attempt_count: reportCount(raw.attempt_count), unknown_provider_costs: reportCount(raw.unknown_provider_costs), charged: reportAmount(raw.charged)!, refunded: reportAmount(raw.refunded)!, net_revenue: reportAmount(raw.net_revenue)!, known_provider_cost: reportAmount(raw.known_provider_cost)!, gross_margin: reportAmount(raw.gross_margin, true), payment_basis: reportFiatMap(raw.payment_basis), cash_refunded: reportFiatMap(raw.cash_refunded), provider_cost: reportFiatMap(raw.provider_cost, true), provisional_gross_margin: reportAmount(raw.provisional_gross_margin, true), bill_confirmed_gross_margin: reportAmount(raw.bill_confirmed_gross_margin, true), gross_margin_currency: currency, margin_valuation: valuation, cost_as_of: reportNullableTime(raw.cost_as_of), cost_revision: reportString(raw.cost_revision), fx_policy_versions: reportPolicyIDs(raw.fx_policy_versions) }
  const displayable = result.bill_confirmed_gross_margin ?? result.provisional_gross_margin
  if (result.gross_margin !== displayable || result.bill_confirmed_gross_margin !== null && (result.provisional_gross_margin === null || result.provisional_gross_margin !== result.bill_confirmed_gross_margin)) return reportInvalid()
  if (displayable === null) {
    if (currency !== null || valuation !== null || result.fx_policy_versions.length !== 0) return reportInvalid()
  } else if (currency === null || valuation === null || valuation === 'fx_snapshot' && result.fx_policy_versions.length === 0 || valuation === 'original_currency' && result.fx_policy_versions.length !== 0) return reportInvalid()
  return result
}
export function operatingRequestSource(protocol: OperatingResponseProtocol): 'text' | 'media' {
  return reportMediaProtocols.includes(protocol as OperatingProtocol) ? 'media' : 'text'
}
export function parseOperatingRequest(value: unknown): OperatingRequest {
  const row = reportObject(value, ['request_id', 'tenant_id', 'tenant_name', 'model_id', 'model_name', 'status', 'billing_status', 'created_at', 'protocol', 'execution_kind', 'profile_version', 'schema_id', 'schema_digest', 'variant_key', 'offer_version_id', 'task_class', ...totalFields])
  const protocol = row.protocol, executionKind = row.execution_kind
  if (protocol !== '' && !reportProtocols.includes(protocol as OperatingProtocol) || typeof executionKind !== 'string' || executionKind !== '' && !['synchronous', 'asynchronous'].includes(executionKind)) return reportInvalid()
  if (typeof row.model_id !== 'string' || (!/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(row.model_id) && !reportModelKeys.includes(row.model_id))) return reportInvalid()
  const offer = reportString(row.offer_version_id), task = reportString(row.task_class)
  if (offer === '' && task !== '' || offer !== '' && !reportTaskClasses.includes(task as OperatingTaskClass)) return reportInvalid()
  return {
    request_id: reportText(row.request_id), tenant_id: reportText(row.tenant_id), tenant_name: reportText(row.tenant_name), model_id: reportText(row.model_id), model_name: reportText(row.model_name),
    status: reportText(row.status), billing_status: reportText(row.billing_status), created_at: reportTimeValue(row.created_at),
    protocol: protocol as OperatingResponseProtocol, execution_kind: executionKind as OperatingResponseExecutionKind,
    ...reportMetadata(row, protocol as OperatingResponseProtocol),
    offer_version_id: offer, task_class: task as OperatingTaskClass | '',
    ...parseTotals(Object.fromEntries(totalFields.map(key => [key, row[key]]))),
  }
}
export function parseOperatingReport(value: unknown): OperatingReport {
  const raw = reportObject(value, ['from', 'to', 'as_of', 'currency', 'amount_unit', 'scope', 'summary', 'models', 'channels', 'requests', 'offer_reports'])
  if (raw.currency !== 'COIN' || raw.amount_unit !== 'micro_coin' || raw.scope !== 'request_created_window' || !Array.isArray(raw.models) || !Array.isArray(raw.channels) || !Array.isArray(raw.requests) || !Array.isArray(raw.offer_reports) || raw.requests.length > 5000) return reportInvalid()
  const models = raw.models.map(value => { const row = reportObject(value, ['model_id', 'model_name', ...totalFields]); return { ...parseTotals(Object.fromEntries(totalFields.map(key => [key, row[key]]))), model_id: reportText(row.model_id), model_name: reportText(row.model_name) } })
  const offers = raw.offer_reports.map(value => { const row = reportObject(value, ['offer_version_id', 'task_class', ...totalFields]); if (!reportTaskClasses.includes(row.task_class as OperatingTaskClass)) return reportInvalid(); return { ...parseTotals(Object.fromEntries(totalFields.map(key => [key, row[key]]))), offer_version_id: reportText(row.offer_version_id), task_class: row.task_class as OperatingTaskClass } })
  const channels = raw.channels.map(value => { const row = reportObject(value, ['channel_id', 'channel_name', 'request_count', 'attempt_count', 'unknown_provider_costs', 'known_provider_cost']); return { channel_id: reportText(row.channel_id), channel_name: reportText(row.channel_name), request_count: reportCount(row.request_count), attempt_count: reportCount(row.attempt_count), unknown_provider_costs: reportCount(row.unknown_provider_costs), known_provider_cost: reportAmount(row.known_provider_cost)! } })
  const requests = raw.requests.map(parseOperatingRequest)
  return { from: reportTimeValue(raw.from), to: reportTimeValue(raw.to), as_of: reportTimeValue(raw.as_of), currency: 'COIN', amount_unit: 'micro_coin', scope: 'request_created_window', summary: parseTotals(raw.summary), models, channels, requests, offer_reports: offers }
}
export interface OperatingFilterDraft { from: string | null; to: string | null; tenant_id: string; model_id: string; protocol: OperatingProtocol | ''; execution_kind: OperatingExecutionKind | '' }
export interface OperatingFilter { from: string; to: string; tenant_id?: string; model_id?: string; protocol?: OperatingProtocol; execution_kind?: OperatingExecutionKind }

export function defaultOperatingFilter(now = new Date()): OperatingFilterDraft {
  return { from: new Date(now.getTime() - 7 * 24 * 60 * 60 * 1000).toISOString(), to: now.toISOString(), tenant_id: '', model_id: '', protocol: '', execution_kind: '' }
}

function reportTime(value: string | null): Date {
  const match = typeof value === 'string' && /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.\d{1,9})?(Z|[+-]\d{2}:\d{2})$/.exec(value)
  if (!match) throw new Error('请选择完整的开始与结束时间。时间必须包含时区。')
  const year = Number(match[1]), month = Number(match[2]), day = Number(match[3])
  const days = [31, year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]
  const date = new Date(value!)
  if (year < 1 || month < 1 || month > 12 || day < 1 || day > days[month - 1]! || Number(match[4]) > 23 || Number(match[5]) > 59 || Number(match[6]) > 59 || !Number.isFinite(date.getTime()) || date.getUTCFullYear() < 1 || date.getUTCFullYear() > 9999) throw new Error('报表时间无效，请重新选择。')
  return date
}

export function operatingFilter(draft: OperatingFilterDraft): OperatingFilter {
  const from = reportTime(draft.from), to = reportTime(draft.to)
  if (from >= to) throw new Error('结束时间必须晚于开始时间。')
  if (to.getTime() - from.getTime() > 31 * 24 * 60 * 60 * 1000) throw new Error('一次最多查询 31 天，请缩短时间窗口。')
  const filter: OperatingFilter = { from: from.toISOString(), to: to.toISOString() }
  for (const field of ['tenant_id', 'model_id'] as const) {
    const value = draft[field].trim()
    if (!value) continue
    if (field === 'model_id' ? !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value) && !reportModelKeys.includes(value) : !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(value)) throw new Error(`${field === 'tenant_id' ? '客户' : '模型'} ID 须为 UUID 或当前媒体模型标识。`)
    filter[field] = value
  }
  if (draft.protocol && !reportProtocols.includes(draft.protocol)) throw new Error('协议筛选无效。')
  if (draft.execution_kind && !['synchronous', 'asynchronous'].includes(draft.execution_kind)) throw new Error('执行类型筛选无效。')
  if (draft.protocol) filter.protocol = draft.protocol
  if (draft.execution_kind) filter.execution_kind = draft.execution_kind
  return filter
}

export function operatingReportPath(filter: OperatingFilter, csv = false): string {
  const query = new URLSearchParams({ from: filter.from, to: filter.to })
  if (filter.tenant_id) query.set('tenant_id', filter.tenant_id)
  if (filter.model_id) query.set('model_id', filter.model_id)
  if (filter.protocol) query.set('protocol', filter.protocol)
  if (filter.execution_kind) query.set('execution_kind', filter.execution_kind)
  return `/platform/reports/operations${csv ? '.csv' : ''}?${query}`
}

export function operatingFiatText(value: string, currency: OperatingFiatCurrency): string {
  const formatted = money(value)
  return currency === 'USD' ? formatted.replace('¥', '$') : formatted
}
export function operatingFiatMapText(values: OperatingFiatAmounts): string {
  const parts: string[] = []
  if (values.CNY !== undefined) parts.push(operatingFiatText(values.CNY, 'CNY'))
  if (values.USD !== undefined) parts.push(operatingFiatText(values.USD, 'USD'))
  return parts.length ? parts.join(' · ') : '—'
}
export function operatingMarginKnown(totals: OperatingTotals): boolean {
  return totals.gross_margin !== null && totals.unsettled_requests === 0 && totals.unknown_provider_costs === 0
}
function operatingSpecificMarginText(totals: OperatingTotals, value: string | null): string {
  return operatingMarginKnown(totals) && value !== null && totals.gross_margin_currency !== null ? operatingFiatText(value, totals.gross_margin_currency) : '待核对'
}
export function operatingMarginText(totals: OperatingTotals): string { return operatingSpecificMarginText(totals, totals.gross_margin) }
export function operatingProvisionalMarginText(totals: OperatingTotals): string { return operatingSpecificMarginText(totals, totals.provisional_gross_margin) }
export function operatingBillConfirmedMarginText(totals: OperatingTotals): string { return operatingSpecificMarginText(totals, totals.bill_confirmed_gross_margin) }
export function operatingMarginValuationText(totals: OperatingTotals): string { return totals.margin_valuation === 'fx_snapshot' ? 'FX 快照折算' : totals.margin_valuation === 'original_currency' ? '原币计算' : '' }
export function operatingReportError(error: unknown): string {
  if (error instanceof ApiError && error.code === 'report_range_too_large') return '该范围超过 5,000 个请求，请缩短时间窗口或增加客户 / 模型筛选。'
  return errorText(error)
}

type ReportTicket = Readonly<{ generation: number; sequence: number; kind: 'read' | 'download' }>
export function createOperatingReportState() {
  let generation = 0, disposed = false, readSequence = 0, downloadSequence = 0
  let report: OperatingReport | null = null, loading = false, downloading = false, error = '', downloadError = ''
  const current = (ticket: ReportTicket) => !disposed && ticket.generation === generation && ticket.sequence === (ticket.kind === 'read' ? readSequence : downloadSequence)
  function invalidate(message = '') { generation++; report = null; loading = false; downloading = false; error = message; downloadError = '' }
  return {
    invalidate,
    current,
    beginRead(): ReportTicket | null {
      if (disposed) return null
      report = null; loading = true; error = ''
      return Object.freeze({ generation, sequence: ++readSequence, kind: 'read' })
    },
    accept(ticket: ReportTicket, value: OperatingReport) { if (!current(ticket) || ticket.kind !== 'read') return false; report = value; loading = false; return true },
    fail(ticket: ReportTicket, cause: unknown) { if (!current(ticket) || ticket.kind !== 'read') return false; report = null; loading = false; error = operatingReportError(cause); return true },
    beginDownload(): ReportTicket | null {
      if (disposed || downloading) return null
      downloading = true; downloadError = ''
      return Object.freeze({ generation, sequence: ++downloadSequence, kind: 'download' })
    },
    finishDownload(ticket: ReportTicket, cause?: unknown) { if (!current(ticket) || ticket.kind !== 'download') return false; downloading = false; downloadError = cause === undefined ? '' : operatingReportError(cause); return true },
    snapshot() { return { report, loading, downloading, error, downloadError } },
    dispose() { disposed = true; invalidate() },
  }
}

// The shared JSON request helper cannot consume CSV. Keep its session cookie
// and current-request authentication events for this binary response.
export async function fetchOperatingCSV(filter: OperatingFilter, isCurrent: () => boolean): Promise<Blob | null> {
  const path = operatingReportPath(filter, true)
  let response: Response
  try { response = await fetch(`/api${path}`, { method: 'GET', credentials: 'include', headers: { Accept: 'text/csv' } }) }
  catch { throw new ApiError('network_error', '无法连接服务，报表未下载。请稍后重新查询。', '', 0) }
  if (!isCurrent()) return null
  if (!response.ok) {
    let result: { request_id?: string; error?: { code?: string; message?: string } } = {}
    try { result = (await response.json()) || {} } catch { /* Do not expose proxy HTML or other response bodies. */ }
    const cause = new ApiError(result.error?.code || 'request_failed', result.error?.message || '报表导出未完成，请稍后重试。', result.request_id || response.headers.get('X-Request-ID') || '', response.status)
    if (isCurrent()) {
      if (response.status === 401) window.dispatchEvent(new CustomEvent('moni:unauthenticated'))
      if (cause.code === 'reauth_required') window.dispatchEvent(new CustomEvent('moni:reauth'))
    }
    throw cause
  }
  if (!/^text\/csv(?:\s*;|$)/i.test(response.headers.get('Content-Type') || '')) throw new ApiError('invalid_response', '服务未返回有效的 CSV，未保存文件。', response.headers.get('X-Request-ID') || '', response.status)
  let blob: Blob
  try { blob = await response.blob() }
  catch { throw new ApiError('network_error', '导出传输中断，未保存文件。请重新下载。', response.headers.get('X-Request-ID') || '', response.status) }
  return isCurrent() ? blob : null
}

interface CSVDownloadTarget { createObjectURL(blob: Blob): string; revokeObjectURL(url: string): void; click(url: string, filename: string): void }
export function saveOperatingCSV(blob: Blob, target: CSVDownloadTarget = {
  createObjectURL: value => URL.createObjectURL(value),
  revokeObjectURL: url => URL.revokeObjectURL(url),
  click(url, filename) {
    const anchor = document.createElement('a'); anchor.href = url; anchor.download = filename
    document.body.append(anchor)
    try { anchor.click() } finally { anchor.remove() }
  },
}) {
  const url = target.createObjectURL(blob)
  try { target.click(url, 'moni-aigate-operations.csv') } finally { target.revokeObjectURL(url) }
}
