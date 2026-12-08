<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { errorText, request } from '../api'
import { commerceDeadline } from '../commerce-state'
import { label } from '../format'
import { createKeyAccessScope, keyAccessContext } from '../key-access-policy'
import { platformAccountRoles, platformRoleAccount, platformRoleCommand, platformRoleReadback, platformRoleReceipt } from '../platform-account-role'
import type { PlatformAccountRole, PlatformRoleAccount } from '../platform-account-role'
import { clearSession, session } from '../session'

const props = defineProps<{
  modelValue: boolean
  account: PlatformRoleAccount | null
  refreshUsers: () => Promise<Record<string, unknown>[] | undefined>
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean] }>()
const router = useRouter()
const open = computed({ get: () => props.modelValue, set: value => emit('update:modelValue', value) })
const context = computed(() => keyAccessContext(session.me?.user.id, session.me?.tenant?.id, session.me?.user.platform_role))
const admin = computed(() => session.me?.user.platform_role === 'admin')
const current = shallowRef<PlatformRoleAccount | null>(null)
const self = computed(() => current.value?.id === session.me?.user.id)
const nextRole = ref<PlatformAccountRole>()
const busy = ref(false), mode = ref<'editing' | 'needs-read' | 'observed'>('editing')
const error = ref(''), notice = ref('')
const scope = createKeyAccessScope()
const needingReadback = new Set<string>()
const accountKey = (actor: string, target: string) => actor + ':' + target

function roleLabel(role: PlatformAccountRole) { return role === 'none' ? '无平台角色' : label(role) }

async function readCurrent() {
  const target = current.value?.id, actor = session.me?.user.id
  if (!open.value || !admin.value || !target || !actor || busy.value) return
  const ticket = scope.ticket('role')
  busy.value = true; error.value = ''
  try {
    const rows = await props.refreshUsers()
    if (!scope.accepts(ticket)) return
    if (!rows) throw new Error('账号列表读取失败，请重新读取。')
    const row = rows.find(item => item.id === target)
    if (!row) throw new Error('本页已无该账号，请在账号列表重新定位。')
    current.value = platformRoleAccount(row)
    nextRole.value = undefined
    mode.value = 'observed'
    needingReadback.delete(accountKey(actor, target))
  } catch (cause) {
    if (scope.accepts(ticket)) error.value = errorText(cause)
  } finally {
    if (scope.accepts(ticket)) busy.value = false
  }
}

function resumeEditing() {
  if (mode.value !== 'observed' || busy.value || !current.value) return
  nextRole.value = current.value.platform_role
  mode.value = 'editing'; error.value = ''; notice.value = ''
}

async function save() {
  const me = session.me, account = current.value, proposed = nextRole.value
  if (!me || !admin.value || !open.value || !account || !proposed || account.platform_role === proposed || busy.value || mode.value !== 'editing') return
  const command = platformRoleCommand(account, proposed), actor = me.user.id, csrf = me.csrf_token
  const key = accountKey(actor, account.id)
  const ticket = scope.ticket('role'), active = () => scope.accepts(ticket)
  if (needingReadback.has(key)) {
    mode.value = 'needs-read'
    await readCurrent()
    return
  }
  needingReadback.add(key)
  busy.value = true; error.value = ''
  let readback = false
  try {
    const response = await commerceDeadline(request<unknown>(command.path, 'PATCH', command.body, undefined, active))
    const receipt = platformRoleReceipt(response.data, account, proposed)
    needingReadback.delete(key)
    if (receipt.changed && actor === account.id && session.me?.user.id === actor && session.me.csrf_token === csrf) {
      clearSession()
      ElMessage.success('你的平台角色已修改，请重新登录。')
      await router.replace('/login')
      return
    }
    if (!active()) return
    open.value = false
    ElMessage.success('平台角色已修改。')
    void props.refreshUsers()
  } catch (cause) {
    const reason = platformRoleReadback(cause)
    if (!reason) needingReadback.delete(key)
    if (!active()) return
    if (reason) {
      mode.value = 'needs-read'
      notice.value = reason === 'conflict' ? '该账号的平台角色已变化。请核对列表中的当前角色。' : '原修改结果待核查。列表只显示当前角色。'
      readback = true
    } else {
      error.value = errorText(cause)
    }
  } finally {
    if (active()) busy.value = false
  }
  if (readback && active()) await readCurrent()
}

watch([() => props.modelValue, () => props.account?.id, context], () => {
  scope.reset(context.value)
  const account = props.account, actor = session.me?.user.id
  current.value = open.value && admin.value ? account : null
  nextRole.value = current.value?.platform_role
  mode.value = 'editing'; error.value = ''; notice.value = ''; busy.value = false
  if (current.value && actor && needingReadback.has(accountKey(actor, current.value.id))) {
    mode.value = 'needs-read'
    notice.value = '原修改待核查，请重新读取账号列表。'
    void readCurrent()
  }
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => scope.reset())
</script>

<template>
  <el-dialog v-if="admin" v-model="open" title="修改平台角色" width="min(520px, calc(100vw - 24px))" data-testid="platform-role-dialog" destroy-on-close :close-on-click-modal="false" :close-on-press-escape="!busy" :show-close="!busy">
    <template v-if="current">
      <dl class="role-summary">
        <dt>账号</dt><dd>{{ current.email }}</dd>
        <dt>当前平台角色</dt><dd>{{ roleLabel(current.platform_role) }}</dd>
        <dt>账号状态</dt><dd>{{ label(current.status) }}</dd>
      </dl>
      <el-alert v-if="notice" :title="notice" type="warning" :closable="false" show-icon />
      <el-alert v-if="error" :title="error" type="error" :closable="false" show-icon />
      <el-form v-if="mode === 'editing'" label-position="top" @submit.prevent="save">
        <el-form-item label="新平台角色">
          <el-select v-model="nextRole" aria-label="新平台角色" :disabled="busy" style="width:100%">
            <el-option v-for="role in platformAccountRoles" :key="role" :label="roleLabel(role)" :value="role" />
          </el-select>
        </el-form-item>
        <p class="field-hint">{{ self ? '修改自己的平台角色后，你需要重新登录。' : '保存后，该账号的现有登录会话将结束。' }}</p>
      </el-form>
    </template>
    <template #footer>
      <div class="role-actions">
        <el-button :disabled="busy" @click="open = false">关闭</el-button>
        <el-button v-if="mode === 'needs-read'" :loading="busy" @click="readCurrent">重新读取账号</el-button>
        <el-button v-else-if="mode === 'observed'" type="primary" @click="resumeEditing">继续修改角色</el-button>
        <el-button v-else type="primary" :loading="busy" :disabled="!nextRole || nextRole === current?.platform_role" @click="save">确认修改</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.role-summary { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 8px 16px; margin: 0 0 16px; }
.role-summary dd { margin: 0; overflow-wrap: anywhere; }
.role-actions { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.role-actions .el-button { margin: 0; }
.el-alert { margin-bottom: 12px; }
</style>
