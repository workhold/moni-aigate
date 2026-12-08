<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { Plus, Refresh, User } from '@element-plus/icons-vue'
import PageHeader from '../components/PageHeader.vue'
import ErrorNotice from '../components/ErrorNotice.vue'
import { ApiError, errorText, newOperationKey, request } from '../api'
import { commerceDeadline, unknownCommerceWrite } from '../commerce-state'
import { lifecycleJournal, ownershipPaths, ownershipTarget, verifyOwnershipReceipt } from '../console-lifecycle'
import type { LifecyclePending } from '../console-lifecycle'
import { createKeyAccessScope, keyAccessContext } from '../key-access-policy'
import { label, tagType } from '../format'
import { loadMe, session } from '../session'
import { memberAccountInput } from '../tenant-access'
import type { MemberAccountMode } from '../tenant-access'

interface Member { id?: string; user_id: string; email: string; role: string; status: string; user_status?: string; allow_all_models?: boolean; model_ids?: string[] }
const router = useRouter()
const actorID = computed(() => session.me?.user.id || '')
const tenantID = computed(() => session.me?.tenant?.id || '')
const owner = computed(() => session.me?.tenant?.role === 'owner')
const context = computed(() => keyAccessContext(actorID.value, tenantID.value, session.me?.tenant?.role))
const scope = createKeyAccessScope()
const rows = ref<Member[]>([]); const models = ref<{ id: string; public_name: string }[]>([]); const loading = ref(false); const error = ref('')
const open = ref(false); const saving = ref(false); const formError = ref(''); const editing = ref<Member | null>(null)
const accountMode = ref<MemberAccountMode>('new')
const transferPending = ref<LifecyclePending | null>(null)
const transferBusy = ref(false), transferError = ref(''), transferJournalUnavailable = ref(false)
const transferRetry = ref(false)
const transferOpen = ref(false), transferTarget = ref<Member | null>(null)
const form = ref({ email: '', password: '', role: 'member', status: 'active', allow_all_models: false, model_ids: [] as string[] })
async function load() {
  if (!owner.value) return
  const ticket = scope.ticket('read'), active = () => scope.accepts(ticket)
  loading.value = true; error.value = ''
  const results = await Promise.allSettled([request<Member[]>('/members', 'GET', undefined, undefined, active), request<typeof models.value>('/models', 'GET', undefined, undefined, active)])
  if (!active()) return
  if (results[0].status === 'fulfilled') rows.value = results[0].value.data || []; else error.value = errorText(results[0].reason)
  if (results[1].status === 'fulfilled') models.value = results[1].value.data || []; else error.value ||= errorText(results[1].reason)
  loading.value = false
}
function show(row?: Member, mode: MemberAccountMode = 'new') {
  if (!owner.value) return
  accountMode.value = mode
  editing.value = row || null; formError.value = ''
  form.value = row ? { email: row.email, password: '', role: row.role, status: row.status, allow_all_models: !!row.allow_all_models, model_ids: [...(row.model_ids || [])] } : { email: '', password: '', role: 'member', status: 'active', allow_all_models: false, model_ids: [] }
  open.value = true
}
async function save() {
  if (saving.value || !owner.value) return
  saving.value = true; formError.value = ''
  try {
    const grants = { role: form.value.role, allow_all_models: form.value.allow_all_models, model_ids: form.value.model_ids }
    if (editing.value) await request(`/members/${encodeURIComponent(editing.value.user_id || editing.value.id || '')}`, 'PATCH', { ...grants, status: form.value.status })
    else await request('/members', 'POST', { ...memberAccountInput(accountMode.value, form.value.email, form.value.password), ...grants })
    open.value = false; form.value.password = ''; ElMessage.success('成员信息已更新。'); await load()
  } catch (e) { formError.value = errorText(e) } finally { saving.value = false }
}
async function finishTransfer(pending: LifecyclePending, value: unknown, actor: string, tenant: string, active: () => boolean) {
  verifyOwnershipReceipt(value, pending, actor, tenant)
  lifecycleJournal.finish(actor, tenant, pending)
  if (active()) {
    transferPending.value = null
    rows.value = []; models.value = []; open.value = false; transferOpen.value = false
  }
  if (actorID.value !== actor || tenantID.value !== tenant) return
  const refreshed = await loadMe(true)
  if (actorID.value === actor && tenantID.value === tenant && !owner.value) {
    ElMessage.success('所有权已交接，你的角色已改为成员。')
    if (router.currentRoute.value.path === '/members') await router.replace('/')
  } else if (!refreshed && !session.me && router.currentRoute.value.path === '/members') {
    await router.replace('/')
  } else if (active() && actorID.value === actor && tenantID.value === tenant) {
    ElMessage.success('所有权交接已提交。')
    await load()
  }
}

function openTransfer(row: Member) {
  if (!owner.value || !ownershipTarget(row, actorID.value) || transferBusy.value || transferPending.value || transferJournalUnavailable.value) return
  transferTarget.value = row; transferError.value = ''; transferOpen.value = true
}

async function startTransfer() {
  const row = transferTarget.value
  if (!row || !owner.value || !ownershipTarget(row, actorID.value) || transferBusy.value || transferPending.value || transferJournalUnavailable.value) return
  await submitTransfer({ kind: 'ownership', operation_id: newOperationKey(), target_id: row.user_id }, false)
}

async function retryTransfer() {
  const pending = transferPending.value
  if (!pending || transferBusy.value || !transferRetry.value) return
  await submitTransfer(pending, true)
}

async function submitTransfer(command: LifecyclePending, retry: boolean) {
  const actor = actorID.value, tenant = tenantID.value
  const ticket = scope.ticket('transfer'), active = () => scope.accepts(ticket)
  transferBusy.value = true
  transferError.value = ''
  let pending: LifecyclePending | undefined
  try {
    pending = retry ? command : lifecycleJournal.begin(actor, tenant, command)
    transferPending.value = pending
    const result = await commerceDeadline(request<unknown>(ownershipPaths(pending).submit, 'POST', { operation_id: pending.operation_id }, undefined, active))
    await finishTransfer(pending, result.data, actor, tenant, active)
  } catch (cause) {
    if (pending && !retry && !unknownCommerceWrite(cause)) {
      try { lifecycleJournal.finish(actor, tenant, pending); if (active()) transferPending.value = null }
      catch { if (active()) transferJournalUnavailable.value = true }
    }
    if (active()) {
      if (unknownCommerceWrite(cause) && transferPending.value) {
        transferRetry.value = false
        transferError.value = '交接结果待核查。请用原操作编号查询。'
      } else {
        transferError.value = errorText(cause)
      }
      if (transferPending.value) transferOpen.value = false
    }
  } finally { if (active()) transferBusy.value = false }
}

async function readTransfer() {
  const pending = transferPending.value
  if (!pending || transferBusy.value) return
  const actor = actorID.value, tenant = tenantID.value
  const ticket = scope.ticket('transfer'), active = () => scope.accepts(ticket)
  transferBusy.value = true; transferError.value = ''; transferRetry.value = false
  try {
    const result = await request<unknown>(ownershipPaths(pending).read, 'GET', undefined, undefined, active)
    await finishTransfer(pending, result.data, actor, tenant, active)
  } catch (cause) {
    if (active()) {
      transferRetry.value = cause instanceof ApiError && cause.status === 404 && cause.code === 'not_found'
      transferError.value = transferRetry.value ? '暂未查到原交接回执。可用原编号和接收人重试。' : errorText(cause)
    }
  }
  finally { if (active()) transferBusy.value = false }
}

watch(context, value => {
  scope.reset(value)
  rows.value = []; models.value = []; open.value = false; transferOpen.value = false; transferTarget.value = null; loading.value = false
  transferPending.value = null; transferBusy.value = false; transferError.value = ''; transferJournalUnavailable.value = false; transferRetry.value = false
  if (actorID.value && tenantID.value) {
    try { transferPending.value = lifecycleJournal.list(actorID.value, tenantID.value)[0] ?? null }
    catch { transferJournalUnavailable.value = true; transferError.value = '无法读取原交接记录，请恢复当前浏览器会话存储。' }
  }
  void load()
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => scope.reset())
</script>
<template>
  <PageHeader eyebrow="TEAM ACCESS" title="成员与权限" description="为工作空间添加成员，并在自身权限范围内分配模型访问。">
    <el-button v-if="owner" :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
    <el-button v-if="owner" @click="show(undefined, 'existing')">关联已有账号</el-button>
    <el-button v-if="owner" type="primary" :icon="Plus" @click="show()">添加新账号</el-button>
  </PageHeader>
  <ErrorNotice :message="error" @retry="load" />
  <el-alert v-if="transferError" :title="transferError" type="warning" :closable="false" show-icon />
  <section v-if="transferPending" class="panel">
    <div class="panel-body">
      <p class="field-hint">待核的所有权交接 <span class="mono">{{ transferPending.operation_id }}</span></p>
      <el-button :loading="transferBusy" @click="readTransfer">查询原交接回执</el-button>
      <el-button v-if="transferRetry" :disabled="transferBusy" @click="retryTransfer">重试原交接</el-button>
    </div>
  </section>
  <section v-if="owner" class="panel">
    <div class="panel-header"><div class="panel-title"><el-icon><User /></el-icon>{{ session.me?.tenant?.name }} 的成员</div><span class="muted small-text">{{ rows.length }} 位成员</span></div>
    <el-table v-loading="loading" :data="rows" empty-text="暂无成员">
      <el-table-column label="邮箱" min-width="240"><template #default="{ row }"><strong>{{ row.email }}</strong><el-tag v-if="row.user_id === actorID" type="info" style="margin-left:9px">当前账号</el-tag></template></el-table-column>
      <el-table-column label="租户角色" min-width="130"><template #default="{ row }">{{ label(row.role) }}</template></el-table-column>
      <el-table-column label="模型权限" min-width="160"><template #default="{ row }">{{ row.allow_all_models ? '全部租户已授权模型' : `${row.model_ids?.length || 0} 个指定模型` }}</template></el-table-column>
      <el-table-column label="状态" width="100"><template #default="{ row }"><el-tag :type="tagType(row.status)">{{ label(row.status) }}</el-tag></template></el-table-column>
      <el-table-column label="操作" min-width="150">
        <template #default="{ row }">
          <div class="list-action">
            <el-button v-if="row.role !== 'owner' && row.user_id !== actorID" type="primary" link @click="show(row)">管理权限</el-button>
            <span v-else class="muted small-text">平台管理</span>
            <el-button v-if="ownershipTarget(row, actorID)" type="warning" link :disabled="transferBusy || !!transferPending || transferJournalUnavailable" @click="openTransfer(row)">交接所有权</el-button>
          </div>
        </template>
      </el-table-column>
    </el-table>
  </section>
  <p v-if="owner" class="section-note">成员授权受租户和当前所有者的模型权限限制。可将所有权交接给启用的成员或账单查看者。</p>
  <el-dialog v-if="owner" v-model="transferOpen" title="交接所有权" width="min(520px, calc(100vw - 24px))" data-testid="ownership-transfer-dialog" destroy-on-close :close-on-click-modal="false" :close-on-press-escape="!transferBusy" :show-close="!transferBusy">
    <p>接收人 <strong>{{ transferTarget?.email }}</strong> 将成为「{{ session.me?.tenant?.name }}」的所有者，可管理成员并使用租户已授权模型。</p>
    <p class="field-hint">你将转为普通成员，并保留原模型授权与 API 密钥。交接需要近期身份验证。</p>
    <el-alert v-if="transferError" :title="transferError" type="error" :closable="false" show-icon />
    <template #footer>
      <el-button :disabled="transferBusy" @click="transferOpen = false">取消</el-button>
      <el-button type="warning" :loading="transferBusy" :disabled="!!transferPending || transferJournalUnavailable" @click="startTransfer">确认交接</el-button>
    </template>
  </el-dialog>
  <el-dialog v-model="open" :title="editing ? '管理成员权限' : accountMode === 'existing' ? '关联已有账号' : '添加新账号'" width="530px" :close-on-click-modal="false" destroy-on-close @close="form.password = ''">
    <el-alert v-if="formError" :title="formError" type="error" :closable="false" style="margin-bottom:20px" />
    <el-form label-position="top" @submit.prevent="save">
      <el-form-item label="邮箱">
        <el-input v-model="form.email" :disabled="!!editing" type="email" autocomplete="off" />
        <div v-if="!editing && accountMode === 'existing'" class="field-hint">填写成员已注册的邮箱。成员继续使用原账号登录。</div>
      </el-form-item>
      <el-form-item v-if="!editing && accountMode === 'new'" label="初始密码">
        <el-input v-model="form.password" type="password" show-password autocomplete="new-password" />
        <div class="field-hint">12 至 72 字节。仅在邮箱尚无账号时用于创建账号，请通过安全渠道单独交付。</div>
      </el-form-item>
      <div class="form-grid">
        <el-form-item label="成员角色"><el-select v-model="form.role" style="width:100%"><el-option label="成员" value="member" /><el-option label="账单查看者" value="billing_viewer" /></el-select></el-form-item>
        <el-form-item v-if="editing" label="状态"><el-select v-model="form.status" style="width:100%"><el-option label="启用" value="active" /><el-option label="停用" value="suspended" /></el-select></el-form-item>
      </div>
      <el-form-item label="模型授权">
        <el-select v-model="form.model_ids" multiple filterable :disabled="form.allow_all_models" style="width:100%" placeholder="指定模型，空集合表示无调用权限"><el-option v-for="model in models" :key="model.id" :label="model.public_name" :value="model.id" /></el-select>
        <el-checkbox v-model="form.allow_all_models" style="margin-top:9px">允许全部租户已授权模型</el-checkbox>
        <div class="field-hint">只可委派自身有效授权，最终权限仍取各层限制的交集。</div>
      </el-form-item>
    </el-form>
    <template #footer><el-button @click="open = false">取消</el-button><el-button type="primary" :loading="saving" @click="save">保存成员</el-button></template>
  </el-dialog>
</template>
