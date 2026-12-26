import { protocolInfo } from './inference.ts'

export function modelGenerationSettings(protocol: unknown, output: unknown, defaultOutput: unknown, tools: unknown): { output_limit: number; default_output_limit: number; supports_tools: boolean } {
  const info = protocolInfo(protocol)
  if (!info) throw new Error('请选择受支持的调用协议。')
  if (info.inputOnly) return { output_limit: 0, default_output_limit: 0, supports_tools: false }
  const maximum = Number(output); const initial = Number(defaultOutput)
  if (!Number.isSafeInteger(maximum) || maximum < 1 || !Number.isSafeInteger(initial) || initial < 1 || initial > maximum) throw new Error('生成模型的输出上限须为正整数，默认输出不能超过最大输出。')
  return { output_limit: maximum, default_output_limit: initial, supports_tools: info.id === 'gemini_generate_content' ? false : !!tools }
}

// A retrieval model forces zero, but that automatic zero is not a deliberate
// price for a generation model selected afterward. Require a fresh entry.
export function outputPriceAfterProtocolChange(current: string, wasInputOnly: boolean, inputOnly: boolean): string {
  if (inputOnly) return '0'
  return wasInputOnly ? '' : current
}

type ModelFieldMap = Record<string, unknown>

export function chatUsageOptions(channels: ModelFieldMap[]) {
  return [
    { label: '标准严格校验', value: '' },
    ...channels.filter(c => c.channel_kind === 'direct' && typeof c.id === 'string' && c.id)
      .map(c => ({ label: 'ZQ · ' + String(c.name) + ' · ' + String(c.id).slice(0, 8), value: String(c.id) })),
  ]
}

export function withChatUsage(body: ModelFieldMap, channel: unknown, channels: ModelFieldMap[]): ModelFieldMap {
  if (body.protocol !== 'openai_chat' || !channel) return body
  if (!chatUsageOptions(channels).some(c => c.value === channel)) throw new Error('请选择有效的 ZQ 直连渠道。')
  const { public_name, ...profile } = body
  return {
    public_name, protocol: body.protocol,
    profile: { ...profile, chat_usage_contract: 'zq_deepseek_flash_v1', chat_usage_channel_id: channel, usage_semantics: 'final' },
  }
}
