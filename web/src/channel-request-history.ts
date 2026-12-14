import { commerceObject, commerceUUID } from './commerce.ts'
import { createChannelVersionHistory, getHistory, historyCursor, historyPager, historyTime, parseHistoryPage } from './gateway-probe-history.ts'
import type { HistoryNavigation, HistoryTransport, ProbeHistoryChannel } from './gateway-probe-history.ts'

const day = 24 * 60 * 60 * 1000
export interface ChannelAttemptFilters {
  from: string | null
  to: string | null
  model: string
  status: '' | 'failed' | 'quality_failed' | 'pending'
}
interface AttemptQuery extends ChannelAttemptFilters { from: string; to: string }
export interface ChannelAttempt {
  id: string; request_id: string; tenant_id: string; channel_id: string; channel_version_id: string
  sequence: number; model_name: string; upstream_model: string; created_at: string
  delivery_state: string; protocol_outcome: string | null; supplier_usage_status: string | null
  request_status: string; billing_status: string; cost_status: string
}

export function channelRequestHistoryTarget(row: Record<string, unknown>): ProbeHistoryChannel {
  if (typeof row.name !== 'string') throw new Error('渠道名称缺失。')
  return { id: commerceUUID(row.id), currentVersion: commerceUUID(row.current_version), name: row.name }
}

export function defaultChannelAttemptFilters(now = new Date()): ChannelAttemptFilters {
  return { from: new Date(now.getTime() - day).toISOString(), to: now.toISOString(), model: '', status: '' }
}

export function channelAttemptQuery(draft: ChannelAttemptFilters): AttemptQuery {
  let from: string, to: string
  try {
    from = historyTime(draft.from)
    to = historyTime(draft.to)
  } catch { throw new Error('请选择完整的开始和结束时间。') }
  if (from >= to) throw new Error('结束时间必须晚于开始时间。')
  if (Date.parse(to) - Date.parse(from) > 31 * day ||
      (Date.parse(to) - Date.parse(from) === 31 * day && to.slice(23) > from.slice(23))) {
    throw new Error('一次最多查询 31 天，请缩短时间窗口。')
  }
  const model = draft.model
  if (new TextEncoder().encode(model).length > 200 || /\p{Cc}/u.test(model)) throw new Error('请输入 200 字节以内的有效上游模型。')
  const status = draft.status
  if (status !== '' && status !== 'failed' && status !== 'quality_failed' && status !== 'pending') throw new Error('尝试状态筛选无效。')
  return { from, to, model, status }
}

export function channelRequestVersionsPath(channel: string, cursor = '') {
  const page = historyCursor(cursor)
  return `/platform/channels/${commerceUUID(channel)}/request-versions${page ? `?cursor=${page}` : ''}`
}

export function channelAttemptsPath(channel: string, version: string, filters: AttemptQuery, cursor = '') {
  const query = new URLSearchParams({ version_id: commerceUUID(version), from: filters.from, to: filters.to })
  if (filters.model) query.set('model', filters.model)
  if (filters.status) query.set('status', filters.status)
  if (cursor) query.set('cursor', historyCursor(cursor))
  return `/platform/channels/${commerceUUID(channel)}/request-attempts?${query}`
}

const attemptFields = ['id', 'request_id', 'tenant_id', 'channel_id', 'channel_version_id', 'sequence', 'model_name', 'upstream_model',
  'created_at', 'delivery_state', 'protocol_outcome', 'supplier_usage_status', 'request_status', 'billing_status', 'cost_status'] as const

function attemptText(value: unknown): string {
  if (typeof value !== 'string' || !value || /\p{Cc}/u.test(value)) throw new Error('调用记录字段无效。')
  return value
}

export function parseChannelAttempts(data: unknown, cursor: unknown, channel: string, version: string, filters: AttemptQuery) {
  return parseHistoryPage(data, cursor, value => {
    const row = commerceObject(value, attemptFields)
    if (row.channel_id !== channel || row.channel_version_id !== version) throw new Error('调用记录与所选渠道版本不符。')
    const sequence = row.sequence, created_at = historyTime(row.created_at), upstream_model = attemptText(row.upstream_model)
    if (typeof sequence !== 'number' || !Number.isSafeInteger(sequence) || sequence < 1 ||
        created_at < filters.from || created_at >= filters.to || filters.model && upstream_model !== filters.model) {
      throw new Error('调用记录与所选时间或模型不符。')
    }
    return {
      id: commerceUUID(row.id), request_id: commerceUUID(row.request_id), tenant_id: commerceUUID(row.tenant_id),
      channel_id: channel, channel_version_id: version, sequence, created_at, upstream_model,
      model_name: attemptText(row.model_name), delivery_state: attemptText(row.delivery_state),
      protocol_outcome: row.protocol_outcome === null ? null : attemptText(row.protocol_outcome),
      supplier_usage_status: row.supplier_usage_status === null ? null : attemptText(row.supplier_usage_status),
      request_status: attemptText(row.request_status), billing_status: attemptText(row.billing_status), cost_status: attemptText(row.cost_status),
    } satisfies ChannelAttempt
  })
}

export function createChannelRequestHistoryReader(transport: HistoryTransport = getHistory) {
  const history = createChannelVersionHistory(channelRequestVersionsPath, transport), records = historyPager<ChannelAttempt>()
  let applied: AttemptQuery | null = null

  async function read(navigation: HistoryNavigation) {
    const target = history.selectedTarget(), filters = applied
    if (!target || !filters) return
    await records.read(navigation, async (cursor, active) => {
      const page = await transport(channelAttemptsPath(target.channel, target.version, filters, cursor), active)
      return parseChannelAttempts(page.data, page.next_cursor, target.channel, target.version, filters)
    })
  }
  function invalidate() { applied = null; records.reset() }

  return {
    loadVersions: history.loadVersions,
    chooseVersion(id: string) {
      if (!history.chooseVersion(id)) return false
      invalidate()
      return true
    },
    submit(filters: ChannelAttemptFilters) {
      invalidate()
      applied = channelAttemptQuery(filters)
      return read('refresh')
    },
    read, invalidate,
    snapshot: () => ({ ...history.snapshot(), attempts: records.snapshot(), searched: applied !== null }),
    reset(next: ProbeHistoryChannel | null = null) { history.reset(next); invalidate() },
  }
}
