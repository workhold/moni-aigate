<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { ApiError, request, stableOperationKey } from '../api'
import { time } from '../format'
import type { PlatformRequestLookup } from '../platform-request-lookup'
import { session } from '../session'
import { parseZQCredit, type ZQCredit } from '../zq-credit'

const props = defineProps<{ data: ZQCredit; lookup: PlatformRequestLookup }>()
const credit = shallowRef(props.data)
const bill = computed(() => credit.value.statement)
const busy = ref(false), error = ref('')
const role = computed(() => session.me?.user.platform_role)
const allowed = computed(() => credit.value.can_fetch && (role.value === 'admin' || role.value === 'finance_operator') &&
  !session.mfaPending && !session.enrollmentRequired)
const usage = { unconfirmed: '终量未确认', match: '终量一致', mismatch: '终量不一致', conflict: '计量或执行证据冲突' }
const customer = { pending: '待核对', charged: '已扣款', released: '预占已释放', refunded: '已全额退款', uncharged: '未扣款', unknown: '未知' }
const checks = { consistent: '一致', mismatch: '不一致', unverified: '未核实' }
let generation = 0
watch([() => props.data, () => props.lookup, role, () => session.me?.user.id, () => session.me?.csrf_token], () => {
  generation++
  credit.value = props.data
  busy.value = false
  error.value = ''
}, { flush: 'sync' })
onBeforeUnmount(() => { generation++ })

async function readDebit() {
  if (busy.value || !allowed.value) return
  const ticket = ++generation
  const current = () => generation === ticket && allowed.value
  const path = '/platform/requests/' + props.lookup.request_id + '/zq-credit'
  const body = { tenant_id: props.lookup.tenant_id, attempt_id: credit.value.attempt_id }
  busy.value = true
  error.value = ''
  try {
    const result = await request<unknown>(path, 'POST', body, stableOperationKey(path, body), current)
    if (!current()) return
    const next = parseZQCredit(result.data, body.attempt_id)
    if (next.status !== 'hold') throw new Error()
    credit.value = next
  } catch (cause) {
    if (!current()) return
    if (cause instanceof ApiError && cause.code === 'reauth_required') error.value = '请完成身份验证，再点击读取账单。'
    else if (cause instanceof ApiError && cause.code === 'zq_statement_unavailable') error.value = '未找到唯一有效的消费记录，仍待核对。'
    else error.value = '读取结果未确认，请刷新明细核实。'
  } finally {
    if (generation === ticket) busy.value = false
  }
}
</script>

<template>
  <section class="zq" aria-label="ZQ 采购核对" data-testid="zq-credit-panel">
    <header>
      <h3>ZQ 采购核对</h3>
      <el-tag type="warning" disable-transitions>待核对</el-tag>
      <el-button v-if="allowed" type="primary" :loading="busy" data-testid="zq-credit-fetch" @click="readDebit">读取供应商账单</el-button>
    </header>
    <p><strong v-if="credit.cancelled">客户已取消 · </strong>客户结算{{ customer[credit.customer_status] }} · {{ usage[credit.usage_status] }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <template v-if="bill">
      <div class="amounts">
        <strong>账单实扣 {{ bill.recorded_credits }} credits</strong>
        <span>按费率计算 {{ bill.linear_credits === null ? '未知' : bill.linear_credits + ' credits' }}</span>
        <span>实扣差额 {{ bill.delta_credits === null ? '未知' : bill.delta_credits + ' credits' }}</span>
      </div>
      <dl>
        <dt>账单时间</dt><dd>{{ time(bill.billed_at) }} · {{ bill.peak === null ? '时段未知' : bill.peak ? '高峰' : '非高峰' }}</dd>
        <dt>价目核验</dt><dd>时段{{ checks[bill.window_status] }} · 费率{{ checks[bill.rate_status] }} · {{ time(bill.observed_at) }} 读取</dd>
        <dt>供应商用量</dt><dd>输入 {{ bill.prompt_tokens }}（缓存读 {{ bill.cache_read_tokens }}，写 {{ bill.cache_write_tokens }}） · 输出 {{ bill.completion_tokens }}（含推理 {{ bill.reasoning_tokens }}）</dd>
        <dt>每百万 Token</dt>
        <dd v-if="bill.rates">输入 {{ bill.rates.input }} · 输出 {{ bill.rates.output }} · 缓存读 {{ bill.rates.read }} · 缓存写 {{ bill.rates.write }} credits</dd>
        <dd v-else>账单费率缺失，无法计算差额。</dd>
      </dl>
      <p class="muted">最低计费未核实，取整规则未核实。差额为实扣减去按费率计算的金额。</p>
    </template>
    <p v-else-if="credit.status === 'blocked'">执行证据不足或渠道不可用，无法安全匹配账单。</p>
    <p v-else>尚未读取供应商账单。{{ allowed ? '仅查询本次尝试，不会重新调用模型。' : '由管理员或财务操作员发起核对。' }}</p>
    <p class="muted">供应商扣费单独记录，不改变客户结算、法币成本或毛利。</p>
  </section>
</template>

<style scoped>
.zq { min-width: 0; padding: 16px; margin: 16px 0; border: 1px solid var(--el-border-color); border-radius: 10px; overflow-wrap: anywhere; font-size: 14px; line-height: 1.65; }
header,.amounts { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
h3,p,dd { margin: 0; }
h3 { font-size: 16px; }
header .el-button { margin-left: auto; }
p { margin-top: 6px; }
.amounts { padding: 10px 12px; margin-top: 10px; background: var(--el-fill-color-light); border-radius: 6px; font-variant-numeric: tabular-nums; }
dl { display: grid; grid-template-columns: auto minmax(0,1fr); gap: 4px 16px; margin: 12px 0; }
dt,.muted { color: var(--el-text-color-secondary); }
.error { color: var(--el-color-danger); }
@media(max-width: 540px) {
  .zq { padding: 12px; }
  dl { grid-template-columns: minmax(0,1fr); }
  dt { font-weight: 600; }
  header .el-button { margin-left: 0; }
}
</style>
