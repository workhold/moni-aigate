import { commerceDecimal, commerceObject, commerceTime, commerceUUID } from './commerce.ts'

function invalid(): never { throw new Error('ZQ 账单与尝试或计价明细不一致，请重新查单。') }
function oneOf<const T extends string>(value: unknown, values: readonly T[]): T {
  if (!values.includes(value as T)) return invalid()
  return value as T
}
function comparison(value: unknown) { return oneOf(value, ['consistent', 'mismatch', 'unverified']) }

function micro(value: unknown): bigint {
  if (typeof value !== 'string' || !/^-?(?:0|[1-9]\d{0,38})(?:\.\d{1,6})?$/.test(value)) return invalid()
  const [whole, fraction = ''] = value.split('.')
  return BigInt(whole + fraction.padEnd(6, '0'))
}

function parseStatement(value: unknown) {
  const s = commerceObject(value, ['observed_at', 'billed_at', 'recorded_credits', 'linear_credits', 'delta_credits', 'peak',
    'rate_status', 'window_status', 'rates', 'prompt_tokens', 'completion_tokens', 'cache_read_tokens', 'cache_write_tokens', 'reasoning_tokens'])
  const recorded_credits = commerceDecimal(s.recorded_credits)
  const prompt_tokens = commerceDecimal(s.prompt_tokens), completion_tokens = commerceDecimal(s.completion_tokens)
  const cache_read_tokens = commerceDecimal(s.cache_read_tokens), cache_write_tokens = commerceDecimal(s.cache_write_tokens)
  const reasoning_tokens = commerceDecimal(s.reasoning_tokens)
  const uncached = BigInt(prompt_tokens) - BigInt(cache_read_tokens) - BigInt(cache_write_tokens)
  if (uncached < 0n || BigInt(reasoning_tokens) > BigInt(completion_tokens) ||
      (s.peak !== null && typeof s.peak !== 'boolean')) return invalid()
  const rate_status = comparison(s.rate_status), window_status = comparison(s.window_status)
  const base = { observed_at: commerceTime(s.observed_at, false), billed_at: commerceTime(s.billed_at, false),
    recorded_credits, peak: s.peak, rate_status, window_status, prompt_tokens, completion_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens }
  if (s.rates === null) {
    if (s.linear_credits !== null || s.delta_credits !== null || rate_status !== 'unverified') return invalid()
    return { ...base, rates: null, linear_credits: null, delta_credits: null }
  }
  const r = commerceObject(s.rates, ['input', 'output', 'read', 'write'])
  const rates = { input: commerceDecimal(r.input), output: commerceDecimal(r.output), read: commerceDecimal(r.read), write: commerceDecimal(r.write) }
  const total = uncached * BigInt(rates.input) + BigInt(cache_read_tokens) * BigInt(rates.read) +
    BigInt(cache_write_tokens) * BigInt(rates.write) + BigInt(completion_tokens) * BigInt(rates.output)
  if (typeof s.linear_credits !== 'string' || typeof s.delta_credits !== 'string' ||
      micro(s.linear_credits) !== total || micro(s.delta_credits) !== BigInt(recorded_credits) * 1_000_000n - total) return invalid()
  return { ...base, rates, linear_credits: s.linear_credits, delta_credits: s.delta_credits }
}

export function parseZQCredit(value: unknown, attempt: string) {
  const v = commerceObject(value, ['attempt_id', 'can_fetch', 'cancelled', 'status', 'usage_status', 'customer_status',
    'statement', 'minimum_status', 'rounding_status'])
  const attempt_id = commerceUUID(v.attempt_id), status = oneOf(v.status, ['unread', 'blocked', 'hold'])
  const usage_status = oneOf(v.usage_status, ['unconfirmed', 'match', 'mismatch', 'conflict'])
  const customer_status = oneOf(v.customer_status, ['pending', 'charged', 'released', 'refunded', 'uncharged', 'unknown'])
  if (attempt_id !== attempt || typeof v.can_fetch !== 'boolean' || typeof v.cancelled !== 'boolean' ||
      (v.can_fetch && status !== 'unread') || (status === 'hold') !== (v.statement !== null) ||
      (status !== 'hold' && (usage_status === 'match' || usage_status === 'mismatch'))) return invalid()
  return { attempt_id, can_fetch: v.can_fetch, cancelled: v.cancelled, status, usage_status, customer_status,
    statement: v.statement === null ? null : parseStatement(v.statement),
    minimum_status: oneOf(v.minimum_status, ['unverified']), rounding_status: oneOf(v.rounding_status, ['unverified']) }
}
export type ZQCredit = ReturnType<typeof parseZQCredit>
