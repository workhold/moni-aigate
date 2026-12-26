const latencyLimit = 10n ** 12n - 1n

export function alertQualityThresholdDisplay(kind: string, wire: string): string {
  if (kind !== 'upstream_latency_high') return wire
  const n = BigInt(wire)
  const whole = n / 100n
  const fraction = (n % 100n).toString().padStart(2, '0').replace(/0+$/, '')
  return fraction ? `${whole}.${fraction}` : `${whole}`
}

export function alertQualityThresholdWire(kind: string, display: string): string {
  if (kind !== 'upstream_latency_high') return display
  if (!/^\d+(?:\.\d{1,2})?$/.test(display)) throw new Error('延迟阈值须为非负毫秒数，最多两位小数。')
  const [whole, fraction = ''] = display.split('.')
  const wire = BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0') || '0')
  if (wire < 1n || wire > latencyLimit) throw new Error('延迟阈值超出可用范围。')
  return wire.toString()
}
