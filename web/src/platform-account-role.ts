import { ApiError } from './api.ts'
import { commerceObject, commerceUUID } from './commerce.ts'
import { unknownCommerceWrite } from './commerce-state.ts'

export const platformAccountRoles = ['admin', 'finance_operator', 'finance_approver', 'platform_observer', 'none'] as const
export type PlatformAccountRole = typeof platformAccountRoles[number]
export interface PlatformRoleAccount {
  id: string
  email: string
  platform_role: PlatformAccountRole
  status: 'active' | 'suspended'
}

export function platformAccountRole(value: unknown): PlatformAccountRole {
  if (value === 'admin' || value === 'finance_operator' || value === 'finance_approver' || value === 'platform_observer' || value === 'none') return value
  throw new Error('平台角色无效。')
}

export function platformRoleAccount(row: Record<string, unknown>): PlatformRoleAccount {
  const id = commerceUUID(row.id), role = platformAccountRole(row.platform_role)
  if (typeof row.email !== 'string' || !row.email || row.status !== 'active' && row.status !== 'suspended') {
    throw new Error('平台账号信息不完整，请刷新列表。')
  }
  return { id, email: row.email, platform_role: role, status: row.status }
}

export function platformRoleCommand(account: PlatformRoleAccount, proposed: unknown) {
  return {
    path: `/platform/users/${commerceUUID(account.id)}/role`,
    body: {
      expected_platform_role: platformAccountRole(account.platform_role),
      platform_role: platformAccountRole(proposed),
    },
  }
}

export function platformRoleReceipt(value: unknown, account: PlatformRoleAccount, expected: PlatformAccountRole) {
  const receipt = commerceObject(value, ['id', 'platform_role', 'changed'])
  const changed = account.platform_role !== expected
  if (receipt.id !== account.id || receipt.platform_role !== expected || receipt.changed !== changed) {
    throw new Error('保存响应与原角色修改不一致，请重新读取账号列表。')
  }
  return { changed }
}

export function platformRoleReadback(cause: unknown): 'conflict' | 'unknown' | null {
  if (cause instanceof ApiError && cause.status === 409 && cause.code === 'platform_role_conflict') return 'conflict'
  return unknownCommerceWrite(cause) ? 'unknown' : null
}
