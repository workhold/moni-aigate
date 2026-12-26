import { commerceObject, commerceUUID } from './commerce.ts'
import { parseTextRetailRates } from './pricing.ts'
import { parseDynamicOffer, publicTaskClasses } from './public-catalog.ts'

const invalid = (): never => { throw new Error('商品与路由数据不完整或版本不匹配，请重新读取。') }
const object = (raw: unknown, keys: string) => commerceObject(raw, keys.split(' '))
const text = (v: unknown) => typeof v === 'string' && !!v && !/\p{Cc}/u.test(v) ? v : invalid()
const bool = (v: unknown) => typeof v === 'boolean' ? v : invalid()
const number = (v: unknown, min = 0) => typeof v === 'number' && Number.isSafeInteger(v) && v >= min ? v : invalid()
const timestamp = (v: unknown) => Number.isFinite(Date.parse(text(v))) ? text(v) : invalid()
function list<T>(raw: unknown, max: number, parse: (row: unknown) => T) {
  return Array.isArray(raw) && raw.length <= max ? raw.map(parse) : invalid()
}
function choice<T extends string>(v: unknown, allowed: readonly T[]): T {
  return typeof v === 'string' && allowed.includes(v as T) ? v as T : invalid()
}

export function offerSelection(query: Record<string, unknown>) {
  const keys = Object.keys(query)
  if (!keys.length) return ''
  if (keys.length !== 1 || keys[0] !== 'model_id') return invalid()
  return commerceUUID(query.model_id)
}
export function offerRoutingPath(model: string) { return `/platform/models/${commerceUUID(model)}/offer-routing` }
export function parseOfferHits(raw: unknown) {
  const hits = object(raw, 'items more')
  const items = list(hits.items, 50, r => {
    const row = object(r, 'id public_name')
    return { id: commerceUUID(row.id), public_name: text(row.public_name) }
  })
  if (new Set(items.map(r => r.id)).size !== items.length) return invalid()
  return { items, more: bool(hits.more) }
}

const tiers = ['', 'economy', 'standard', 'premium'] as const
function parsePolicy(raw: unknown) {
  const p = object(raw, 'id revision created_at release_intent current_profile cost_mode unknown_cost quality_floor margin_bps scoring stickiness failure_threshold open_ms half_open_tokens cache_ttl_seconds')
  const scoring = object(p.scoring, 'auto allow_degradation')
  const sticky = p.stickiness === null ? null : object(p.stickiness, 'enabled max_age_s break_on')
  return {
    id: commerceUUID(p.id), revision: number(p.revision, 1), created_at: timestamp(p.created_at),
    release_intent: choice(p.release_intent, ['commercial', 'test_only']), current_profile: bool(p.current_profile),
    cost_mode: choice(p.cost_mode, ['manual', 'cost_first']), unknown_cost: choice(p.unknown_cost, ['allow', 'deny']),
    quality_floor: choice(p.quality_floor, tiers), margin_bps: p.margin_bps === null ? null : number(p.margin_bps),
    auto: bool(scoring.auto), degradation: bool(scoring.allow_degradation),
    stickiness: sticky && { enabled: bool(sticky.enabled), max_age_s: number(sticky.max_age_s),
      break_on: list(sticky.break_on ?? [], 3, r => choice(r, ['quality','cost','health'] as const)) },
    failure_threshold: number(p.failure_threshold), open_ms: number(p.open_ms),
    half_open_tokens: number(p.half_open_tokens), cache_ttl_seconds: number(p.cache_ttl_seconds),
  }
}
function parseContract(raw: unknown, name: string) {
  const o = object(raw, 'id state kind task price_version_id price_source price_current suite metric direction threshold_micro minimum_samples minimum_lower_micro max_age_seconds settlement max_attempts max_relay_depth margin_bps disclosure')
  const disclosure = o.disclosure === null ? null : parseDynamicOffer(o.disclosure, name)
  if (Boolean(disclosure) !== (o.kind === 'branded_dynamic' && o.state === 'test_active')) return invalid()
  return {
    id: commerceUUID(o.id), state: text(o.state), kind: text(o.kind), task: choice(o.task, publicTaskClasses),
    price_version_id: commerceUUID(o.price_version_id), price_source: choice(o.price_source, ['default','group']),
    price_current: bool(o.price_current), suite: text(o.suite), metric: text(o.metric),
    direction: choice(o.direction, ['higher_is_better', 'lower_is_better']),
    threshold: number(o.threshold_micro), minSamples: number(o.minimum_samples), minLower: number(o.minimum_lower_micro),
    maxAge: number(o.max_age_seconds), settlement: choice(o.settlement, ['fixed_full_reservation']),
    maxAttempts: number(o.max_attempts, 1), relayDepth: number(o.max_relay_depth), margin: number(o.margin_bps), disclosure,
  }
}
function parseCandidate(raw: unknown) {
  const b = object(raw, 'id channel channel_id kind version_id current upstream_model tier enabled isolated priority weight max_inflight release quality score bound samples valid_until')
  return {
    id: commerceUUID(b.id), channel: text(b.channel), channel_id: commerceUUID(b.channel_id),
    version_id: commerceUUID(b.version_id), current: bool(b.current), kind: text(b.kind), upstream_model: text(b.upstream_model),
    tier: choice(b.tier, tiers), enabled: bool(b.enabled), isolated: bool(b.isolated), priority: number(b.priority, -2147483648),
    weight: number(b.weight), max_inflight: number(b.max_inflight),
    release: choice(b.release, ['external_blocked', 'not_attached', 'withdrawn', 'coverage_changed', 'attached']),
    quality: choice(b.quality, ['not_required','meets_policy','offer_inactive','quality_evidence_missing','quality_evidence_withdrawn','quality_scope_mismatch','quality_evidence_expired','quality_below_floor']),
    score: b.score === null ? null : number(b.score), bound: b.bound === null ? null : number(b.bound),
    samples: b.samples === null ? null : number(b.samples),
    valid_until: b.valid_until === null ? null : timestamp(b.valid_until),
  }
}
function parseSample(raw: unknown) {
  const s = object(raw, 'id tenant_id created_at status billing_status attempts sticky degraded')
  return {
    id: commerceUUID(s.id), tenant_id: commerceUUID(s.tenant_id), created_at: timestamp(s.created_at),
    status: text(s.status), billing_status: text(s.billing_status), attempts: list(s.attempts, 2, text),
    sticky: bool(s.sticky), degraded: bool(s.degraded),
  }
}
export function parseOfferRouting(raw: unknown, expectedModel: string) {
  const r = object(raw, 'id public_name enabled public_visible managed protocol profile_version as_of price policy offer candidates samples')
  const id = commerceUUID(r.id), name = text(r.public_name), managed = bool(r.managed)
  const policy = r.policy === null ? null : parsePolicy(r.policy)
  const price = r.price === null ? null : object(r.price, 'id schema_id rates')
  const offer = r.offer === null ? null : parseContract(r.offer, name)
  const candidates = list(r.candidates, 1000, parseCandidate)
  const samples = list(r.samples, 50, parseSample)
  if (id !== expectedModel || offer && !managed || !policy && (offer || candidates.length || samples.length)) return invalid()
  return {
    id, public_name: name, enabled: bool(r.enabled), public_visible: bool(r.public_visible), managed, protocol: text(r.protocol),
    profile_version: commerceUUID(r.profile_version), as_of: timestamp(r.as_of),
    price: price && { id: commerceUUID(price.id), rates: parseTextRetailRates(price.rates, commerceUUID(price.schema_id)) },
    policy, offer, candidates, samples,
  }
}
export type OfferRouting = ReturnType<typeof parseOfferRouting>
export type OfferSample = ReturnType<typeof parseSample>

export function offerGaps(view: OfferRouting) {
  const gaps: ('contract' | 'route' | 'price' | 'profile' | 'disabled' | 'candidates' | 'price_changed' | 'release')[] = []
  if (!view.enabled) gaps.push('disabled')
  if (view.managed && view.offer?.state !== 'test_active') gaps.push('contract')
  if (!view.managed && !view.policy) gaps.push('route')
  if (!view.price) gaps.push('price')
  if (view.offer && !view.offer.price_current) gaps.push('price_changed')
  if (view.policy && !view.policy.current_profile) gaps.push('profile')
  if (view.policy?.release_intent === 'commercial' && view.candidates.some(b => b.release !== 'attached')) gaps.push('release')
  if (view.policy && !view.candidates.some(b => b.enabled && !b.isolated &&
      (view.managed ? b.quality === 'meets_policy' : b.quality === 'not_required'))) gaps.push('candidates')
  return gaps
}

export function sampleStats(rows: OfferSample[]) {
  return {
    succeeded: rows.filter(r => r.status === 'succeeded').length, failed: rows.filter(r => r.status === 'failed').length,
    pending: rows.filter(r => r.billing_status === 'pending_reconciliation').length, multi: rows.filter(r => r.attempts.length > 1).length,
    sticky: rows.filter(r => r.sticky).length, degraded: rows.filter(r => r.degraded).length, none: rows.filter(r => !r.attempts.length).length,
  }
}

type ReplayTarget = Pick<OfferSample, 'id' | 'tenant_id'>
export function offerReplayPath(model: string, revision: number, sample: ReplayTarget) {
  return `${offerRoutingPath(model)}/${commerceUUID(sample.id)}?tenant_id=${commerceUUID(sample.tenant_id)}&revision=${number(revision,1)}`
}
export function parseOfferReplay(raw: unknown, model: string, revision: number, sample: ReplayTarget) {
  const d = object(raw, 'id tenant_id model_id revision steps')
  if (d.id !== sample.id || d.tenant_id !== sample.tenant_id || d.model_id !== model || d.revision !== revision) return invalid()
  return list(d.steps, 2, value => {
    const step = object(value, 'sequence algorithm verdict selected_binding_id sticky degradation candidates')
    return { sequence: number(step.sequence,1), algorithm: text(step.algorithm),
      verdict: choice(step.verdict, ['matched','mismatch','recorded','insufficient']), sticky: text(step.sticky || 'none'),
      degradation: text(step.degradation),
      candidates: list(step.candidates, 1000, value => {
        const c = object(value, 'binding_id channel_id channel_version_id physical_model_id upstream_model priority weight quality_tier filter_reason reason')
        // The 015 legacy conversion used a left join on the chosen upstream model.
        // For an unresolved alternate even its model and reason may describe the winner.
        const bindingUnknown = step.algorithm === 'legacy-v1' && step.verdict === 'recorded' && c.binding_id === ''
        return { bindingUnknown, selected: !bindingUnknown && commerceUUID(c.binding_id) === step.selected_binding_id,
          upstream: text(c.upstream_model), version: commerceUUID(c.channel_version_id),
          reason: bindingUnknown ? 'unknown' : text(c.filter_reason || c.reason || 'unknown') }
      }) }
  })
}
