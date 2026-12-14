import { commerceDecimal, commerceObject, commerceUUID } from './commerce.ts'
import { channelRequestVersionsPath } from './channel-request-history.ts'
import { getHistory, historyPager, parseChannelHistoryVersions, parseVersion } from './gateway-probe-history.ts'
import type { HistoryNavigation, HistoryTransport, ProbeHistoryVersion } from './gateway-probe-history.ts'

export const changeLabels = {
  address: '接入地址', path: '接口路径', region: '数据地域', allowed_cidrs: '允许网段',
  pool_size: '凭据池成员数', credentials: '凭据', pool_settings: '凭据池设置',
}

interface OlderBinding {
  id: string
  model_name: string
  model_enabled: boolean
  upstream_model: string
  route_revision: string
  channel_version_id: string
}

function parseChange(value: unknown) {
  const { field, before, after } = commerceObject(value, ['field', 'before', 'after'])
  if (typeof field !== 'string' || !Object.hasOwn(changeLabels, field) || typeof before !== 'string' || typeof after !== 'string') {
    throw new Error('渠道配置差异无效。')
  }
  if (!['address', 'region', 'pool_size'].includes(field) && (before || after)) throw new Error('渠道差异含有额外信息。')
  return { field: field as keyof typeof changeLabels, before, after }
}

function parseImpact(value: unknown, channel: string, version: string, expectedCurrent: string) {
  const raw = commerceObject(value, ['current', 'previous', 'changes', 'published_bindings', 'older_version_bindings', 'bindings'])
  const current = parseVersion(raw.current, channel)
  const previous = raw.previous === null ? null : parseVersion(raw.previous, channel)
  if (!current.is_current || expectedCurrent && current.id !== expectedCurrent || previous?.is_current ||
      previous?.id === current.id || version && previous?.id !== version) throw new Error('对比版本已变化，请刷新对比。')
  const published = raw.published_bindings, older = raw.older_version_bindings
  if (typeof published !== 'number' || !Number.isSafeInteger(published) || typeof older !== 'number' ||
      !Number.isSafeInteger(older) || older < 0 || published < older || !Array.isArray(raw.changes) ||
      !Array.isArray(raw.bindings) || raw.bindings.length > Math.min(50, older) || !previous && (older || raw.changes.length)) {
    throw new Error('渠道路由影响数据无效。')
  }
  const changes = raw.changes.map(parseChange)
  const rows = raw.bindings.map((item): OlderBinding => {
    const binding = commerceObject(item, ['id', 'model_name', 'model_enabled', 'upstream_model', 'route_revision', 'channel_version_id'])
    if (typeof binding.model_name !== 'string' || typeof binding.upstream_model !== 'string' ||
        typeof binding.model_enabled !== 'boolean' || binding.channel_version_id === current.id) throw new Error('旧版本路由绑定无效。')
    return {
      id: commerceUUID(binding.id), model_name: binding.model_name, model_enabled: binding.model_enabled,
      upstream_model: binding.upstream_model, route_revision: commerceDecimal(binding.route_revision, true),
      channel_version_id: commerceUUID(binding.channel_version_id),
    }
  })
  return { summary: { current, previous, changes, published, older }, rows }
}

export function createChannelImpactReader(transport: HistoryTransport = getHistory) {
  const versions = historyPager<ProbeHistoryVersion>()
  const bindings = historyPager<OlderBinding>()
  let channel = '', previous = '', current = ''
  let summary: ReturnType<typeof parseImpact>['summary'] | null = null

  async function loadVersions(navigation: HistoryNavigation = 'refresh') {
    const target = channel
    if (!target) return
    await versions.read(navigation, async (cursor, active) => {
      const result = await transport(channelRequestVersionsPath(target, cursor), active)
      return parseChannelHistoryVersions(result.data, result.next_cursor, target)
    })
  }

  async function loadImpact(navigation: HistoryNavigation = 'refresh') {
    if (!channel) return
    const target = channel, baseline = previous, expected = current
    await bindings.read(navigation, async (cursor, active) => {
      const params = new URLSearchParams()
      if (baseline) params.set('version_id', commerceUUID(baseline))
      if (expected) params.set('current_version_id', commerceUUID(expected))
      if (cursor) params.set('cursor', commerceUUID(cursor))
      const path = `/platform/channels/${commerceUUID(target)}/version-impact`
      const result = await transport(params.size ? `${path}?${params}` : path, active)
      const page = parseImpact(result.data, target, baseline, expected)
      const next = result.next_cursor === '' ? '' : commerceUUID(result.next_cursor)
      if (next && (page.rows.length !== 50 || next !== page.rows.at(-1)?.id) ||
          page.rows.some((row, index) => row.id <= (page.rows[index - 1]?.id ?? cursor))) {
        throw new Error('旧版本绑定分页无效。')
      }
      if (active()) {
        summary = page.summary
        current = summary.current.id
        previous = summary.previous?.id ?? ''
      }
      return { rows: page.rows, next }
    })
  }

  return {
    loadVersions, loadImpact,
    compare(version: string) {
      previous = commerceUUID(version)
      bindings.reset()
      summary = null
      return loadImpact()
    },
    reset(next = '') {
      versions.reset()
      bindings.reset()
      channel = next
      previous = ''
      current = ''
      summary = null
    },
    snapshot: () => ({ summary, versions: versions.snapshot(), bindings: bindings.snapshot() }),
  }
}
