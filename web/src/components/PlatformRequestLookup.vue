<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Search } from '@element-plus/icons-vue'
import RouteAttempts from './RouteAttempts.vue'
import PageHeader from './PageHeader.vue'
import ZQCreditPanel from './ZQCreditPanel.vue'
import RequestProfitSummary from './RequestProfitSummary.vue'
import { ApiError, errorText, request } from '../api'
import { commerceContext, createCommerceScope } from '../commerce-state'
import { coin, integer, label, tagType, time } from '../format'
import { gatewayKinds } from '../gateway-onboarding'
import { protocolInfo } from '../inference'
import { operatingFiatText } from '../operating-report'
import { knownLookupCost, lookupFactLabel, parsePlatformRequestLookup, platformLookupRouteEvidence, platformRequestLookupPath } from '../platform-request-lookup'
import type { PlatformRequestLookup } from '../platform-request-lookup'
import { lookupRouteTarget, reconciliationLink, reconciliationStateLabel } from '../request-reconciliation'
import type { RequestSource } from '../request-reconciliation'
import { isObserver, session } from '../session'
import { parseRequestProfit, requestProfitLink } from '../request-profit'
import type { RequestProfit } from '../request-profit'

const route = useRoute(), router = useRouter(), scope = createCommerceScope()
const props = defineProps<{ workbench?: boolean }>()
const workbench = computed(() => !!props.workbench)
const profit = shallowRef<RequestProfit | null>(null)
const settlementSection = ref<HTMLElement>(), attemptsSection = ref<HTMLElement>(), routeSection = ref<HTMLElement>()
function inspect(section: 'settlement' | 'attempts' | 'route') {
  const target = { settlement: settlementSection, attempts: attemptsSection, route: routeSection }[section].value
  target?.focus({ preventScroll: true })
  target?.scrollIntoView({ block: 'start' })
}
function observations(attemptID: string) {
  return profit.value?.observations.filter(item => item.attempt_id === attemptID) || []
}
const requestID = ref(''), tenantID = ref(''), needsTenant = ref(false)
const source = ref<RequestSource>(), needsSource = ref(false)
const result = shallowRef<PlatformRequestLookup | null>(null)
const profitTarget = computed(() => result.value ? requestProfitLink(result.value) : null)
const reconciliationTarget = computed(() => !isObserver.value && result.value?.reconciliation ? reconciliationLink(result.value) : null)
const routeEvidence = computed(() => result.value?.source === 'text' ? platformLookupRouteEvidence(result.value) : undefined)
const busy = ref(false), error = ref('')
const allowed = computed(() => route.path === (workbench.value ? '/platform/request-profit' : '/platform/reports') &&
  ['admin', 'finance_operator', 'finance_approver', 'platform_observer'].includes(session.me?.user.platform_role || '') &&
  !session.mfaPending && !session.enrollmentRequired)
const context = computed(() => commerceContext(session.me?.user.id, session.me?.tenant?.id,
  JSON.stringify([route.fullPath, session.me?.user.platform_role, session.me?.tenant?.role,
    session.me?.csrf_token, session.mfaPending, session.enrollmentRequired])))

function clearResult() {
  scope.invalidate('lookup')
  result.value = null; profit.value = null; busy.value = false; error.value = ''
}

async function lookup(submitted = false) {
  if (!allowed.value) return
  clearResult()
  let path: string
  const id = requestID.value.trim(), tenant = tenantID.value.trim(), filter = source.value
  try { path = platformRequestLookupPath(id, tenant, filter, workbench.value ? 'profit' : 'lookup') }
  catch (cause) { error.value = errorText(cause); return }
  if (needsTenant.value && !tenant) {
    error.value = '此请求 ID 对应多条记录，请输入完整客户 ID。'
    return
  }
  if (needsSource.value && !filter) {
    error.value = '请选择文本或媒体来源。'
    return
  }
  if (workbench.value && submitted) {
    const query = { request_id: id, tenant_id: tenant || undefined, source: filter }
    const target = { path: route.path, query }
    if (router.resolve(target).fullPath !== route.fullPath) {
      await router.replace(target)
      return // the route watcher reads the exact new target
    }
  }
  const ticket = scope.ticket('lookup')
  const active = () => scope.accepts(ticket)
  busy.value = true
  try {
    const response = await request<unknown>(path, 'GET', undefined, undefined, active)
    if (!active()) return
    if (workbench.value) {
      const parsed = parseRequestProfit(response.data, id, tenant, filter)
      profit.value = parsed.report ? parsed : null
      result.value = parsed.lookup
    } else result.value = parsePlatformRequestLookup(response.data, id, tenant, filter)
  } catch (cause) {
    if (!active()) return
    if (cause instanceof ApiError && cause.status === 409 && cause.code === 'request_id_ambiguous') {
      needsTenant.value = true
      needsSource.value = !!tenant
    }
    error.value = errorText(cause)
  } finally { if (active()) busy.value = false }
}

watch(requestID, () => {
  needsTenant.value = false; tenantID.value = ''; source.value = undefined; needsSource.value = false
  clearResult()
}, { flush: 'sync' })
watch(tenantID, () => { source.value = undefined; needsSource.value = false; clearResult() }, { flush: 'sync' })
watch(source, clearResult, { flush: 'sync' })
watch(context, () => {
  scope.reset(context.value)
  requestID.value = ''; tenantID.value = ''; needsTenant.value = false; source.value = undefined; needsSource.value = false
  clearResult()
  if (!allowed.value) return
  try {
    const target = lookupRouteTarget(route.query)
    if (!target) return
    requestID.value = target.request; tenantID.value = target.tenant; source.value = target.source
    needsTenant.value = !!target.tenant; needsSource.value = !!target.source
    void lookup()
  } catch (cause) { error.value = errorText(cause) }
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => scope.reset())

function channelKind(kind: string | null) {
  if (kind === 'direct') return '直连供应商'
  if (kind === 'sub2api') return 'Sub2API'
  return gatewayKinds.find(item => item.id === kind)?.title || kind || '—'
}
function usageText(usage: PlatformRequestLookup['usage']) {
  return !usage || usage.status === 'unknown' ? '待核对' : label(usage.status)
}
function dimensionText(dimension: string) {
  if (dimension === 'text_input_token') return '输入'
  if (dimension === 'text_output_token') return '输出'
  return dimension
}
function costText(cost: Parameters<typeof knownLookupCost>[0]) {
  const known = knownLookupCost(cost)
  return known ? `${operatingFiatText(known.amount, known.currency)} ${known.currency}` : '待核对'
}
const costSourceLabels: Record<string, string> = { correction: '成本更正', finalization: '收尾记录', settlement: '媒体结算' }
</script>

<template>
  <PageHeader v-if="workbench && allowed" title="请求与利润" description="按单次请求核对付款基准、全部尝试的采购成本和贡献毛利。">
    <router-link class="reconciliation-link" data-testid="profit-back-reports" :to="profitTarget ? { path: '/platform/reports', query: profitTarget.query } : '/platform/reports'">运营与成本报表</router-link>
  </PageHeader>
  <section v-if="allowed" class="panel" aria-label="按请求 ID 查单">
    <div class="panel-header"><h2 class="panel-title">按请求 ID 查单</h2></div>
    <div class="panel-body">
      <form class="lookup-form" @submit.prevent="lookup(true)">
        <el-input v-model="requestID" placeholder="完整请求 ID" aria-label="完整请求 ID" autocomplete="off" clearable />
        <el-input v-if="needsTenant" v-model="tenantID" placeholder="完整客户 ID" aria-label="完整客户 ID" autocomplete="off" clearable />
        <el-select v-if="needsSource" v-model="source" placeholder="请求来源" aria-label="请求来源" class="lookup-source">
          <el-option label="文本" value="text" />
          <el-option label="媒体" value="media" />
        </el-select>
        <el-button type="primary" native-type="submit" :icon="Search" :loading="busy" :disabled="!requestID.trim() || (needsTenant && !tenantID.trim()) || (needsSource && !source)">{{ workbench && result ? '刷新明细' : '查单' }}</el-button>
      </form>
      <el-alert v-if="error" class="lookup-error" :title="error" type="error" :closable="false" show-icon />
      <p v-if="workbench && !busy && !result && !error" class="lookup-hint muted small-text">输入完整请求 ID，或在运营与成本报表的请求明细中选择「请求与利润」。</p>
      <section v-if="result" class="lookup-result" data-testid="platform-request-lookup-result" aria-label="请求明细">
        <RequestProfitSummary v-if="profit" :data="profit" @inspect="inspect" />
        <el-alert v-else-if="workbench" title="这笔媒体请求有多次尝试，结算只关联其中一次。请逐次核查，总成本和贡献毛利暂不可确认。" type="warning" :closable="false" />
        <ZQCreditPanel v-if="profit?.zq_credit" :data="profit.zq_credit" :lookup="profit.lookup" />
        <div class="lookup-title"><h3>请求明细</h3>
          <router-link v-if="!workbench && profitTarget" class="reconciliation-link" data-testid="lookup-open-profit" :to="profitTarget">查看请求与利润</router-link>
        </div>
        <dl class="detail-list">
          <dt>请求 ID</dt><dd class="mono">{{ result.request_id }}</dd>
          <dt>客户</dt><dd>{{ result.tenant_name }} <span class="muted mono">{{ result.tenant_id }}</span></dd>
          <dt>模型</dt><dd>{{ result.model_name || result.model_id }}</dd>
          <dt>协议</dt><dd>{{ result.protocol ? protocolInfo(result.protocol)?.title || result.protocol : '—' }}</dd>
          <dt>执行方式</dt><dd>{{ result.execution_kind === 'synchronous' ? '同步' : result.execution_kind === 'asynchronous' ? '异步' : label(result.execution_kind) }}</dd>
          <dt>能力配置版本</dt><dd class="mono">{{ result.profile_version || '—' }}</dd>
          <dt>路由版本</dt><dd class="mono">{{ result.route_revision ?? '—' }}</dd>
          <dt>请求时间</dt><dd>{{ time(result.created_at) }}</dd>
          <dt>生成结果</dt><dd><el-tag :type="tagType(result.status)">{{ label(result.status) }}</el-tag></dd>
          <dt>收费状态</dt><dd><el-tag :type="tagType(result.billing_status)">{{ label(result.billing_status) }}</el-tag></dd>
          <dt>协议结果</dt><dd>{{ label(result.protocol_outcome) }}</dd>
          <dt>终止原因</dt><dd>{{ lookupFactLabel(result.transport_end_reason) }}</dd>
          <dt>本地交付阶段</dt><dd>{{ lookupFactLabel(result.delivery_stage) }}</dd>
          <dt v-if="result.finalization_source">收尾依据</dt><dd v-if="result.finalization_source">{{ lookupFactLabel(result.finalization_source) }}</dd>
        </dl>
        <section v-if="result.reconciliation" class="lookup-reconciliation" aria-label="收费核对关联">
          <h3>收费核对</h3>
          <dl class="detail-list">
            <dt>核对单 ID</dt><dd class="mono">{{ result.reconciliation.id }}</dd>
            <dt>核对状态</dt><dd>{{ reconciliationStateLabel(result.reconciliation.state) }}</dd>
            <dt>资金截止</dt><dd>{{ time(result.reconciliation.deadline) }}</dd>
          </dl>
          <router-link v-if="reconciliationTarget" :to="reconciliationTarget" class="reconciliation-link">查看收费核对</router-link>
        </section>
        <h3 ref="settlementSection" tabindex="-1">计量与结算</h3>
        <dl class="detail-list">
          <dt>客户计量</dt><dd>
            <div>{{ usageText(result.usage) }}</div>
            <div v-for="line in result.usage?.quantities" :key="line.dimension">{{ dimensionText(line.dimension) }} {{ integer(line.quantity) }} {{ line.unit }}</div>
            <div v-if="result.usage && result.usage.status !== 'unknown' && !result.usage.quantities?.length" class="muted">数量待核对</div>
          </dd>
          <template v-if="result.reservation">
            <dt>预占 ID</dt><dd class="mono">{{ result.reservation.id }}</dd>
            <dt>预占币数</dt><dd>{{ coin(result.reservation.amount) }} · {{ label(result.reservation.status) }}</dd>
            <dt>预占截止</dt><dd>{{ time(result.reservation.deadline) }}</dd>
          </template>
          <template v-if="result.settlement">
            <dt>结算单 ID</dt><dd class="mono">{{ result.settlement.id }}</dd>
            <dt>结算结果</dt><dd>{{ label(result.settlement.status) }} · {{ time(result.settlement.created_at) }}</dd>
            <dt>实际收费</dt><dd>{{ coin(result.settlement.charged_amount) }}</dd>
            <dt>释放币数</dt><dd>{{ coin(result.settlement.released_amount) }}</dd>
            <dt v-if="result.settlement.refunded_amount !== null">消费退回</dt>
            <dd v-if="result.settlement.refunded_amount !== null">{{ coin(result.settlement.refunded_amount) }}</dd>
            <dt v-if="result.settlement.raw_amount !== null">计费原额</dt>
            <dd v-if="result.settlement.raw_amount !== null">{{ coin(result.settlement.raw_amount) }}</dd>
            <dt v-if="result.settlement.waived_amount !== null">免收币数</dt>
            <dd v-if="result.settlement.waived_amount !== null">{{ coin(result.settlement.waived_amount) }}</dd>
            <dt v-if="result.settlement.reason">结算原因</dt>
            <dd v-if="result.settlement.reason">{{ lookupFactLabel(result.settlement.reason) }}</dd>
          </template>
          <template v-else><dt>结算</dt><dd>暂无结算记录</dd></template>
        </dl>
        <h3 ref="attemptsSection" tabindex="-1" data-testid="lookup-attempts-heading">上游尝试</h3>
        <p v-if="!result.attempts.length" class="muted small-text">未记录上游尝试。</p>
        <article v-for="attempt in result.attempts" :key="attempt.id" class="lookup-attempt">
          <div class="attempt-title">
            <strong>尝试 {{ attempt.sequence }}</strong>
            <el-tag :type="tagType(attempt.delivery_state)">{{ label(attempt.delivery_state) }}</el-tag>
            <span class="muted small-text">{{ time(attempt.created_at) }}</span>
          </div>
          <dl class="detail-list">
            <dt>尝试 ID</dt><dd class="mono">{{ attempt.id }}</dd>
            <template v-if="attempt.channel_id">
              <dt>渠道</dt><dd>{{ attempt.channel_name || attempt.channel_id }}</dd>
              <dt>渠道版本</dt><dd class="mono">{{ attempt.channel_version_id || '—' }}</dd>
              <dt>上游类型</dt><dd>{{ channelKind(attempt.channel_kind) }}<span v-if="attempt.integration_mode === 'external_relay'"> · 外部转发</span></dd>
              <dt>物理模型</dt><dd class="mono">{{ attempt.physical_model_id || '—' }}</dd>
              <dt>上游模型</dt><dd>{{ attempt.upstream_model || '—' }}</dd>
            </template>
            <dt>协议结果</dt><dd>{{ label(attempt.protocol_outcome) }}</dd>
            <dt>终止原因</dt><dd>{{ lookupFactLabel(attempt.transport_end_reason) }}</dd>
            <dt>本地交付阶段</dt><dd>{{ lookupFactLabel(attempt.delivery_stage) }}</dd>
            <template v-if="profit && result.source === 'text'">
              <dt>实际服务模型</dt><dd>尚无独立证据确认</dd>
              <dt>执行观察</dt>
              <dd data-testid="profit-observations">
                <span v-if="!observations(attempt.id).length" class="muted">暂无执行观察</span>
                <div v-for="item in observations(attempt.id)" :key="item.phase">
                  {{ item.phase === 'execution' ? '执行' : '收尾' }} · {{ time(item.observed_at) }}
                  <span v-if="item.downstream_id_recorded !== null"> · {{ item.downstream_id_recorded ? '已记录下游 ID' : '未记录下游 ID' }}</span>
                  <el-tag v-if="item.conflict" type="warning" size="small">证据冲突</el-tag>
                </div>
              </dd>
            </template>
            <dt>供应商计量</dt><dd>
              <div>{{ usageText(attempt.usage) }}</div>
              <div v-for="line in attempt.usage?.quantities" :key="line.dimension">{{ dimensionText(line.dimension) }} {{ integer(line.quantity) }} {{ line.unit }}</div>
              <div v-if="attempt.usage && attempt.usage.status !== 'unknown' && !attempt.usage.quantities?.length" class="muted">数量待核对</div>
            </dd>
            <dt>采购成本（原币）</dt><dd>{{ costText(attempt.cost) }}<span v-if="knownLookupCost(attempt.cost)"> · {{ label(attempt.cost?.status) }}</span><span v-if="attempt.cost?.source"> · {{ costSourceLabels[attempt.cost.source] || attempt.cost.source }}</span></dd>
            <template v-if="attempt.cost_components.length">
              <dt>网关内层成本</dt><dd>
                <div v-for="component in attempt.cost_components" :key="component.id" class="cost-component">
                  {{ costText(component) }} · {{ label(component.status) }} · v{{ component.revision }} · {{ time(component.as_of) }}
                </div>
              </dd>
            </template>
          </dl>
        </article>
        <div v-if="routeEvidence" ref="routeSection" tabindex="-1">
          <RouteAttempts :key="result.request_id" :request-id="result.request_id" :evidence="routeEvidence" />
        </div>
      </section>
    </div>
  </section>
</template>

<style scoped>
.lookup-hint { margin: 14px 0 0; line-height: 1.7; }
.lookup-title { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px; justify-content: space-between; margin-bottom: 12px; }
.lookup-result .lookup-title h3 { margin: 0; }
.lookup-result [tabindex="-1"] { scroll-margin-top: 85px; }
.lookup-form { display: flex; align-items: center; gap: 12px; max-width: 850px; }
.lookup-form .el-input { min-width: 0; }
.lookup-source { flex: 0 0 120px; }
.lookup-error { margin-top: 14px; }
.lookup-result { min-width: 0; margin-top: 20px; padding-top: 18px; border-top: 1px solid #e4eaf0; }
.lookup-result h3 { margin: 0 0 12px; font-size: 14px; font-weight: 600; }
.lookup-result .detail-list { gap: 10px 12px; margin: 0 0 16px; }
.lookup-reconciliation { padding: 14px; border: 1px solid #e4eaf0; border-radius: 8px; margin-bottom: 16px; }
.reconciliation-link { color: var(--el-color-primary); font-size: 13px; font-weight: 500; }
.lookup-attempt { min-width: 0; margin: 12px 0; padding: 16px; border: 1px solid #e4eaf0; border-radius: 8px; }
.lookup-attempt .detail-list { margin-bottom: 0; }
.attempt-title { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 10px; }
@media (max-width: 520px) {
  .lookup-form { flex-wrap: wrap; gap: 8px; }
  .lookup-form .el-input { flex: 1 1 200px; }
  .lookup-form .el-button { margin-left: auto; }
  .lookup-result .detail-list { grid-template-columns: 100px minmax(0, 1fr); }
  .lookup-attempt { padding: 12px; }
}
</style>
