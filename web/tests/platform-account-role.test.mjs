import test from 'node:test'
import assert from 'node:assert/strict'
import { ApiError } from '../src/api.ts'
import { platformAccountRoles, platformRoleAccount, platformRoleCommand, platformRoleReadback, platformRoleReceipt } from '../src/platform-account-role.ts'

const id = 'fc2c4eac-1077-4d27-b6a3-890ff9a42b15'
const raw = { id, email: 'billing@example.test', platform_role: 'finance_operator', status: 'suspended', mfa_enabled: true }

test('role commands use a canonical target and the original role for both active and suspended accounts', () => {
  for (const status of ['active', 'suspended']) {
    const account = platformRoleAccount({ ...raw, status })
    for (const role of platformAccountRoles) {
      assert.deepEqual(platformRoleCommand(account, role), {
        path: `/platform/users/${id}/role`,
        body: { expected_platform_role: 'finance_operator', platform_role: role },
      })
    }
  }
  const account = platformRoleAccount(raw)
  for (const invalid of [null, '', 'platform_admin', ['admin'], 'ADMIN']) assert.throws(() => platformRoleCommand(account, invalid))
  assert.throws(() => platformRoleAccount({ ...raw, id: 'a/../b' }))
  assert.throws(() => platformRoleAccount({ ...raw, status: 'archived' }))
})

test('keep editing blocked after a mismatched reply and distinguish a real change from a no-op', () => {
  const account = platformRoleAccount(raw)
  assert.deepEqual(platformRoleReceipt({ id, changed: true, platform_role: 'admin' }, account, 'admin'), { changed: true })
  assert.deepEqual(platformRoleReceipt({ id, changed: false, platform_role: 'finance_operator' }, account, 'finance_operator'), { changed: false })
  for (const patch of [{ id: 'other' }, { changed: false }, { changed: 'true' }, { platform_role: 'none' }]) {
    assert.throws(() => platformRoleReceipt({ id, changed: true, platform_role: 'admin', ...patch }, account, 'admin'))
  }
})

test('role conflicts and uncertain writes require a read while explicit refusals keep the existing draft', () => {
  const err = (code, status) => new ApiError(code, '', '', status)
  assert.equal(platformRoleReadback(err('platform_role_conflict', 409)), 'conflict')
  for (const cause of [err('network_error', 0), err('invalid_response', 200), err('timeout', 408), err('unavailable', 503), new Error()]) {
    assert.equal(platformRoleReadback(cause), 'unknown')
  }
  for (const cause of [err('last_platform_admin', 409), err('reauth_required', 403), err('not_found', 404), err('invalid_platform_role', 400)]) {
    assert.equal(platformRoleReadback(cause), null)
  }
})
