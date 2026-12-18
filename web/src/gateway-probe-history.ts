import { errorText, request } from './api.ts'
import type { Envelope } from './api.ts'
import { commerceObject, commerceTime, commerceUUID } from './commerce.ts'
import { createCommerceScope } from './commerce-state.ts'

export type ExternalChannelKind = 'new_api' | 'sub2api' | 'openai_compatible_gateway' | 'litellm'
export interface ProbeHistoryChannel { id: string; name: string; currentVersion: string; channelKind?: ExternalChannelKind; initialVersion?: ProbeHistoryVersion }
export interface ProbeHistoryVersion { id: string; channel_id: string; created_at: string; is_current: boolean }
type ProbeUsage = 'confirmed_final' | 'provisional' | 'missing' | 'conflicting'
export interface ProbeHistoryRow {
  id: string
  channel_id: string
  channel_version_id: string
  upstream_model: string
  created_at: string
  completed_at: string | null
  status: 'pending' | 'passed' | 'failed'
  protocol_success: boolean | null
  usage_status: ProbeUsage | null
  latency_ms: number | null
  error_code: string | null
  cost_status: 'unknown'
}

export function externalProbeHistoryChannel(row: Record<string, unknown>) {
  return row.integration_mode === 'external_relay' && externalChannelKind(row.channel_kind)
}

export function externalChannelKind(value: unknown): value is ExternalChannelKind {
  return value === 'new_api' || value === 'sub2api' || value === 'openai_compatible_gateway' || value === 'litellm'
}

export function probeHistoryChannel(row: Record<string, unknown>): ProbeHistoryChannel {
  if (!externalProbeHistoryChannel(row) || typeof row.name !== 'string') throw new Error('该渠道未登记为外部转发网关。')
  return { id: commerceUUID(row.id), name: row.name, currentVersion: commerceUUID(row.current_version), channelKind: row.channel_kind as ExternalChannelKind }
}

export function historyCursor(value: unknown): string {
  if (typeof value !== 'string' || value.length > 512 || !/^[-_a-zA-Z0-9]*$/.test(value)) {
    throw new Error('历史分页游标无效。')
  }
  return value
}

export function probeHistoryVersionsPath(channel: string, cursor = '') {
  const page = historyCursor(cursor)
  return `/platform/channels/${commerceUUID(channel)}/onboarding-probe-versions${page ? `?cursor=${page}` : ''}`
}

export function probeHistoryPath(channel: string, version: string, cursor = '') {
  const page = historyCursor(cursor)
  return `/platform/channels/${commerceUUID(channel)}/onboarding-probes?version_id=${commerceUUID(version)}${page ? `&cursor=${page}` : ''}`
}

export function historyTime(value: unknown) {
  if (typeof value !== 'string') throw new Error('历史记录时间无效。')
  const local = commerceTime(value.replace(/[+-]\d{2}:\d{2}$/, 'Z'), false)
  if (value.endsWith('Z')) return local
  const utc = new Date(value)
  if (!Number.isFinite(utc.getTime())) throw new Error('历史记录时间无效。')
  return utc.toISOString().slice(0, -1) + local.slice(23)
}

export function parseVersion(value: unknown, channel: string): ProbeHistoryVersion {
  const row = commerceObject(value, ['id', 'channel_id', 'created_at', 'is_current'])
  if (row.channel_id !== channel || typeof row.is_current !== 'boolean') throw new Error('历史版本与渠道不符。')
  return { id: commerceUUID(row.id), channel_id: channel, created_at: historyTime(row.created_at), is_current: row.is_current }
}

function parseProbe(value: unknown, channel: string, version: string): ProbeHistoryRow {
  const row = commerceObject(value, ['id', 'channel_id', 'channel_version_id', 'upstream_model', 'created_at', 'completed_at',
    'status', 'protocol_success', 'usage_status', 'latency_ms', 'error_code', 'cost_status'])
  const status = row.status, model = row.upstream_model
  if (row.channel_id !== channel || row.channel_version_id !== version || row.cost_status !== 'unknown' ||
      typeof model !== 'string' || !model || new TextEncoder().encode(model).length > 200 || /\p{Cc}/u.test(model) ||
      status !== 'pending' && status !== 'passed' && status !== 'failed') throw new Error('试调历史记录与所选渠道版本不符。')
  const base = { id: commerceUUID(row.id), channel_id: channel, channel_version_id: version, upstream_model: model,
    created_at: historyTime(row.created_at), cost_status: 'unknown' as const }
  if (status === 'pending') {
    if ([row.completed_at, row.protocol_success, row.usage_status, row.latency_ms, row.error_code].some(value => value !== null)) {
      throw new Error('待核对试调包含终态字段。')
    }
    return { ...base, status, completed_at: null, protocol_success: null, usage_status: null, latency_ms: null, error_code: null }
  }
  const protocol = row.protocol_success, usage = row.usage_status, latency = row.latency_ms, code = row.error_code
  if (typeof protocol !== 'boolean' || usage !== 'confirmed_final' && usage !== 'provisional' && usage !== 'missing' && usage !== 'conflicting' ||
      typeof latency !== 'number' || !Number.isSafeInteger(latency) || latency < 0 ||
      (status === 'passed') !== (protocol && usage === 'confirmed_final') ||
      (status === 'passed' ? code !== null && code !== '' : typeof code !== 'string' || !/^[a-z][a-z0-9_]{0,79}$/.test(code))) {
    throw new Error('已完成试调的协议、用量或耗时状态无效。')
  }
  return { ...base, status, completed_at: historyTime(row.completed_at), protocol_success: protocol,
    usage_status: usage, latency_ms: latency, error_code: typeof code === 'string' && code ? code : null }
}

interface HistoryPage<T> { rows: T[]; next: string }
export function parseHistoryPage<T extends { id: string; created_at: string }>(data: unknown, cursor: unknown, parse: (value: unknown) => T): HistoryPage<T> {
  if (!Array.isArray(data) || data.length > 50) throw new Error('历史分页响应无效。')
  const rows = data.map(parse), next = historyCursor(cursor)
  if (new Set(rows.map(row => row.id)).size !== rows.length || next && rows.length !== 50 ||
      rows.some((row, index) => {
        const previous = rows[index - 1]
        return previous && (row.created_at > previous.created_at || row.created_at === previous.created_at && row.id >= previous.id)
      })) throw new Error('历史记录顺序或分页不完整。')
  return { rows, next }
}

export function parseChannelHistoryVersions(data: unknown, cursor: unknown, channel: string) {
  const page = parseHistoryPage(data, cursor, value => parseVersion(value, commerceUUID(channel)))
  if (page.rows.filter(row => row.is_current).length > 1) throw new Error('查到多个当前渠道版本。')
  return page
}

export function parseProbeHistory(data: unknown, cursor: unknown, channel: string, version: string) {
  return parseHistoryPage(data, cursor, value => parseProbe(value, commerceUUID(channel), commerceUUID(version)))
}

export type HistoryNavigation = 'refresh' | 'next' | 'previous'
export type HistoryTransport = (path: string, active: () => boolean) => Promise<Envelope<unknown>>
export const getHistory: HistoryTransport = (path, active) => request<unknown>(path, 'GET', undefined, undefined, active)
type HistoryState<T> = HistoryPage<T> & { cursor: string; history: string[]; loading: boolean; error: string }

export function historyPager<T extends { id: string }>() {
  const scope = createCommerceScope()
  const empty = (): HistoryState<T> => ({ rows: [], next: '', cursor: '', history: [], loading: false, error: '' })
  let state = empty()
  async function read(navigation: HistoryNavigation, fetchPage: (cursor: string, active: () => boolean) => Promise<HistoryPage<T>>) {
    const before = state
    if (before.loading || navigation === 'next' && !before.next || navigation === 'previous' && !before.history.length) return false
    const cursor = navigation === 'next' ? before.next : navigation === 'previous' ? before.history.at(-1)! : ''
    const history = navigation === 'next' ? [...before.history, before.cursor] : navigation === 'previous' ? before.history.slice(0, -1) : []
    const ticket = scope.ticket('read'), active = () => scope.accepts(ticket)
    state = { ...before, loading: true, error: '' }
    try {
      const page = await fetchPage(cursor, active)
      if (!active()) return false
      if (page.next && (page.next === cursor || history.includes(page.next))) throw new Error('历史分页没有向前推进。')
      state = { ...page, cursor, history, loading: false, error: '' }
      return true
    } catch (cause) {
      if (active()) state = { ...before, loading: false, error: errorText(cause) }
      return false
    }
  }
  return {
    read,
    snapshot: () => ({ ...state, rows: state.rows.map(row => ({ ...row })), history: [...state.history] }),
    reset() { scope.reset(); state = empty() },
  }
}

export function createChannelVersionHistory(path: (channel: string, cursor: string) => string, transport: HistoryTransport) {
  const versions = historyPager<ProbeHistoryVersion>()
  let channel: ProbeHistoryChannel | null = null, selected: ProbeHistoryVersion | null = null

  async function loadVersions(navigation: HistoryNavigation = 'refresh') {
    const target = channel
    if (!target) return false
    const loaded = await versions.read(navigation, async (cursor, active) => {
      const result = await transport(path(target.id, cursor), active)
      return parseChannelHistoryVersions(result.data, result.next_cursor, target.id)
    })
    if (!loaded || channel !== target) return false
    const rows = versions.snapshot().rows
    const current = rows.find(row => row.is_current)
    const preferred = selected ?? target.initialVersion
    if (preferred) selected = rows.find(row => row.id === preferred.id) ?? (current ? { ...preferred, is_current: false } : preferred)
    else if (rows.length) {
      selected = current ?? rows.find(row => row.id === target.currentVersion) ?? {
        id: target.currentVersion, channel_id: target.id, created_at: '', is_current: false,
      }
    }
    return true
  }

  return {
    loadVersions,
    selectedTarget: () => channel && selected ? { channel: channel.id, version: selected.id } : null,
    chooseVersion(id: string) {
      const version = versions.snapshot().rows.find(row => row.id === id)
      if (!version || selected?.id === id) return false
      selected = version
      return true
    },
    snapshot: () => ({ version: selected && { ...selected }, versions: versions.snapshot() }),
    reset(next: ProbeHistoryChannel | null = null) {
      if (next?.initialVersion && next.initialVersion.channel_id !== next.id) throw new Error('历史版本与渠道不符。')
      channel = next && { ...next }; selected = null
      versions.reset()
    },
  }
}

export function createProbeHistoryReader(transport: HistoryTransport = getHistory) {
  const history = createChannelVersionHistory(probeHistoryVersionsPath, transport), probes = historyPager<ProbeHistoryRow>()
  return {
    loadVersions: history.loadVersions,
    async loadProbes(navigation: HistoryNavigation = 'refresh') {
      const target = history.selectedTarget()
      if (!target) return false
      return probes.read(navigation, async (cursor, active) => {
        const result = await transport(probeHistoryPath(target.channel, target.version, cursor), active)
        return parseProbeHistory(result.data, result.next_cursor, target.channel, target.version)
      })
    },
    chooseVersion(id: string) {
      if (!history.chooseVersion(id)) return false
      probes.reset()
      return true
    },
    snapshot: () => ({ ...history.snapshot(), probes: probes.snapshot() }),
    reset(next: ProbeHistoryChannel | null = null) { history.reset(next); probes.reset() },
  }
}
