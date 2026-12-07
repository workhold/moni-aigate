import { identityPassword } from './identity-public.ts'

export type MemberAccountMode = 'existing' | 'new'

export function memberAccountInput(mode: MemberAccountMode, emailInput: string, initialPassword = '') {
  const email = emailInput.trim()
  if (!/^[^@\s\p{Cc}]+@[^@\s\p{Cc}]+$/u.test(email) || new TextEncoder().encode(email).length > 254) {
    throw new Error('请输入有效的成员邮箱地址，最多 254 字节。')
  }
  return mode === 'existing' ? { email } : { email, password: identityPassword(initialPassword) }
}

export interface TenantGrantDraft {
  model_ids: string[]
  allowed_regions: string[]
}

function sameValues(before: string[], after: string[]) {
  return before.length === after.length && before.every((value, index) => after[index] === value)
}

export function tenantGrantPatch(before: TenantGrantDraft, after: TenantGrantDraft): Partial<TenantGrantDraft> {
  const patch: Partial<TenantGrantDraft> = {}
  if (!sameValues(before.model_ids, after.model_ids)) patch.model_ids = [...after.model_ids]
  if (!sameValues(before.allowed_regions, after.allowed_regions)) {
    const existing = new Set(before.allowed_regions)
    const regions = after.allowed_regions.map(tag => {
      if (existing.has(tag)) return tag
      const trimmed = tag.trim()
      if (!trimmed || new TextEncoder().encode(trimmed).length > 80 || /[\p{Cc}\p{Cs}]/u.test(trimmed)) {
        throw new Error('地域标签须为 1 至 80 UTF-8 字节，且不能包含控制字符。')
      }
      return trimmed
    })
    if (regions.some(tag => tag.includes('*') && (tag !== '*' || regions.length !== 1))) {
      throw new Error('全部地域的 * 须单独填写。其他地域请填写与渠道一致的完整标签。')
    }
    patch.allowed_regions = [...new Set(regions)]
  }
  return patch
}
