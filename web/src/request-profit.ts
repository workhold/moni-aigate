import { parseZQCredit } from './zq-credit.ts'
import { commerceObject, commerceTime, commerceUUID } from './commerce.ts'
import { operatingRequestSource, parseOperatingRequest } from './operating-report.ts'
import type { OperatingRequest } from './operating-report.ts'
import { knownLookupCost, parsePlatformRequestLookup } from './platform-request-lookup.ts'
import type { PlatformRequestLookup } from './platform-request-lookup.ts'
import type { RequestSource } from './request-reconciliation.ts'

export function requestProfitLink(target: Pick<OperatingRequest, 'request_id' | 'tenant_id' | 'protocol'> | PlatformRequestLookup) {
  try {
    const source = 'source' in target ? target.source : operatingRequestSource(target.protocol)
    const query = { request_id: commerceUUID(target.request_id), tenant_id: commerceUUID(target.tenant_id), source }
    return { path: '/platform/request-profit', query }
  } catch { return null }
}

function invalid(): never { throw new Error('请求、执行证据或报表金额不一致，请重新查单。') }

export function profitCostCoverage(lookup: PlatformRequestLookup) {
  const counts = { invoice: 0, contract: 0 }
  for (const attempt of lookup.attempts) {
    for (const cost of [attempt.cost, ...attempt.cost_components]) {
      if (cost && knownLookupCost(cost) && (cost.status === 'invoice' || cost.status === 'contract')) counts[cost.status]++
    }
  }
  return counts
}

export function parseRequestProfit(value: unknown, id: string, tenant = '', source?: RequestSource) {
  const fields = ['lookup', 'report', 'as_of', 'observations']
  const hasCredit = !!value && Object.hasOwn(value, 'zq_credit')
  const data = commerceObject(value, hasCredit ? [...fields, 'zq_credit'] : fields)
  const lookup = parsePlatformRequestLookup(data.lookup, id, tenant, source)
  if (hasCredit && (lookup.source !== 'text' || lookup.protocol !== 'openai_chat' || lookup.attempts.length !== 1 ||
      lookup.attempts[0].channel_kind !== 'direct' || lookup.attempts[0].upstream_model !== 'deepseek-flash')) return invalid()
  const as_of = commerceTime(data.as_of, false)
  if (!Array.isArray(data.observations) || lookup.source === 'media' && data.observations.length) return invalid()
  if (lookup.source === 'media' && lookup.attempts.length > 1) {
    if (data.report !== null) return invalid()
    return { lookup, report: null, as_of, observations: [] }
  }
  const report = parseOperatingRequest(data.report)
  const settlement = lookup.settlement
  const coverage = profitCostCoverage(lookup)
  const items = lookup.attempts.reduce((n, attempt) => n + 1 + attempt.cost_components.length, 0)
  // An empty attempt set can still carry one missing-cost marker. When
  // attempts exist each outer cost and latest inner component counts once.
  if (report.request_id !== lookup.request_id || report.tenant_id !== lookup.tenant_id ||
      report.model_id !== lookup.model_id || report.created_at !== lookup.created_at ||
      report.status !== lookup.status || report.billing_status !== lookup.billing_status ||
      report.protocol !== (lookup.protocol ?? '') || operatingRequestSource(report.protocol) !== lookup.source ||
      report.request_count !== 1 || report.attempt_count !== lookup.attempts.length ||
      report.unsettled_requests !== (settlement ? 0 : 1) || Object.keys(report.cash_refunded).length ||
      report.charged !== (settlement?.charged_amount ?? '0') || report.refunded !== (settlement?.refunded_amount ?? '0') ||
      BigInt(report.charged) - BigInt(report.refunded) !== BigInt(report.net_revenue) ||
      (report.gross_margin !== null && (report.unsettled_requests || report.unknown_provider_costs)) ||
      (items > 0 && items !== coverage.invoice + coverage.contract + report.unknown_provider_costs) ||
      (report.bill_confirmed_gross_margin !== null && coverage.contract)) return invalid()

  const attempts = new Set(lookup.attempts.map(attempt => attempt.id)), seen = new Set<string>()
  const observations = data.observations.map(value => {
    const item = commerceObject(value, ['attempt_id', 'phase', 'observed_at', 'conflict', 'downstream_id_recorded'])
    const attempt_id = commerceUUID(item.attempt_id), phase = item.phase
    if (!attempts.has(attempt_id) || (phase !== 'execution' && phase !== 'finalization') ||
        typeof item.conflict !== 'boolean' || seen.has(`${attempt_id}:${phase}`)) return invalid()
    if (phase === 'execution' ? typeof item.downstream_id_recorded !== 'boolean' : item.downstream_id_recorded !== null) return invalid()
    seen.add(`${attempt_id}:${phase}`)
    return { attempt_id, phase, observed_at: commerceTime(item.observed_at, false), conflict: item.conflict,
      downstream_id_recorded: item.downstream_id_recorded as boolean | null }
  })
  const zq_credit = hasCredit ? parseZQCredit(data.zq_credit, lookup.attempts[0].id) : undefined
  return { lookup, report, as_of, observations, zq_credit }
}

export type RequestProfit = Extract<ReturnType<typeof parseRequestProfit>, { report: OperatingRequest }>

export function profitPendingReasons({ report }: RequestProfit) {
  const reasons: string[] = []
  if (report.unsettled_requests) reasons.push('客户尚未结算')
  if (report.unknown_provider_costs) reasons.push(`${report.unknown_provider_costs} 项采购成本未知`)
  if (report.provisional_gross_margin === null && !reasons.length) reasons.push('请核对付款基准及跨币种估值依据')
  return reasons
}
