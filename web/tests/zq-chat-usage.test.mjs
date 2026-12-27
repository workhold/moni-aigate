import test from 'node:test'
import assert from 'node:assert/strict'
import { chatUsageOptions, withChatUsage } from '../src/model-contract.ts'

const direct = { id: 'd87b13e3-6e36-4f8e-8463-939b731a74ad', name: 'test', channel_kind: 'direct' }
const external = { id: '9136896f-449a-4c58-8b91-efc84e4271ba', name: 'test', channel_kind: 'new_api' }
const channels = [external, direct]
const base = { public_name: 'one', protocol: 'openai_chat', context_limit: 100, input_token_upper_bound: 80, output_limit: 20, default_output_limit: 8, supports_tools: true }

test('strict is the default, external channels are excluded and switching protocol clears the selection', () => {
  assert.deepEqual(chatUsageOptions(channels).map(row => row.value), ['', direct.id])
  assert.equal(chatUsageOptions(channels)[1].label, 'test · d87b13e3')
  assert.deepEqual(withChatUsage(base, '', channels), base)
  const switched = { ...base, protocol: 'openai_responses' }
  assert.deepEqual(withChatUsage(switched, direct.id, channels), switched)
  assert.throws(() => withChatUsage(base, external.id, channels))
  assert.throws(() => withChatUsage(base, direct.id, []))
})

test('only the selected direct channel is bound and all model limits survive', () => {
  const { public_name, ...profile } = base
  assert.deepEqual(withChatUsage(base, direct.id, channels), {
    public_name, protocol: base.protocol,
    profile: { ...profile, chat_usage_channel_id: direct.id, chat_usage_contract: 'zq_deepseek_flash_v1', usage_semantics: 'final' },
  })
})
