import assert from 'node:assert/strict'
import test from 'node:test'
import { memberAccountInput, tenantGrantPatch } from '../src/tenant-access.ts'

test('associating an existing account sends only its email, even with a stale initial credential', () => {
  assert.deepEqual(memberAccountInput('existing', '  Existing@example.test ', 'stale value'), { email: 'Existing@example.test' })
  assert.deepEqual(memberAccountInput('existing', '用戶@example.test'), { email: '用戶@example.test' })
  for (const email of ['', 'a.example.test', 'a@b@c', 'two addresses@example.test', 'a'.repeat(254) + '@example.test']) {
    assert.throws(() => memberAccountInput('existing', email), /邮箱/)
  }
})

test('new members require an initial credential of 12 to 72 UTF-8 bytes', () => {
  for (const value of ['a'.repeat(12), '界'.repeat(24)]) {
    assert.deepEqual(memberAccountInput('new', 'new@example.test', value), { email: 'new@example.test', password: value })
  }
  for (const value of ['', 'a'.repeat(11), '界'.repeat(25)]) {
    assert.throws(() => memberAccountInput('new', 'new@example.test', value), /12至72字节/)
  }
})

test('grant changes only send edited fields and leave stored existing values intact', () => {
  const original = { model_ids: ['model-a', 'model-b'], allowed_regions: ['global', '  legacy  ', '', 'global'] }
  assert.deepEqual(tenantGrantPatch(original, structuredClone(original)), {})
  assert.deepEqual(tenantGrantPatch(original, { ...original, model_ids: [] }), { model_ids: [] })
  assert.deepEqual(tenantGrantPatch(original, { ...original, allowed_regions: [] }), { allowed_regions: [] })
  assert.deepEqual(tenantGrantPatch(original, { ...original, allowed_regions: ['global', '  legacy  ', '', 'eu'] }), { allowed_regions: ['global', '  legacy  ', '', 'eu'] })
  assert.deepEqual(tenantGrantPatch(original, { ...original, allowed_regions: ['global', ' eu-West ', 'eu-West'] }), { allowed_regions: ['global', 'eu-West'] })
})

test('new region grants accept exact case-sensitive labels or a single wildcard', () => {
  const original = { model_ids: [], allowed_regions: ['global'] }
  const patch = allowed_regions => tenantGrantPatch(original, { ...original, allowed_regions })
  assert.deepEqual(patch(['*']), { allowed_regions: ['*'] })
  assert.deepEqual(patch(['EU', 'eu', '中國', 'a'.repeat(80)]), { allowed_regions: ['EU', 'eu', '中國', 'a'.repeat(80)] })
  for (const invalid of [['global', '*'], ['*', '*'], ['eu-*'], [' '], ['ab\u0000cd'], ['ab\ncd'], ['界'.repeat(27)]]) {
    assert.throws(() => patch(invalid), /地域/)
  }
})
