<script setup lang="ts">
import { computed } from 'vue'
import { coin, label, tagType, time } from '../format'
import { taskClassLabel } from '../public-catalog'
import { operatingBillConfirmedMarginText, operatingFiatMapText, operatingMarginValuationText, operatingProvisionalMarginText } from '../operating-report'
import { profitCostCoverage, profitPendingReasons } from '../request-profit'
import type { RequestProfit } from '../request-profit'

const props = defineProps<{ data: RequestProfit }>()
defineEmits<{ inspect: [section: 'settlement' | 'attempts' | 'route'] }>()
const row = computed(() => props.data.report)
const coverage = computed(() => profitCostCoverage(props.data.lookup))
const pending = computed(() => profitPendingReasons(props.data))
const cache = computed(() => props.data.lookup.finalization_source === 'cache')
const conflicts = computed(() => props.data.observations.filter(item => item.conflict).length)
const knownCost = computed(() => Object.keys(row.value.provider_cost).length
  ? operatingFiatMapText(row.value.provider_cost)
  : cache.value ? '缓存命中 · 零成本' : row.value.unknown_provider_costs ? '待核对' : '未记录采购成本')
</script>

<template>
  <section class="profit" aria-label="请求贡献毛利" data-testid="request-profit-summary">
    <div class="profit-heading">
      <div class="profit-title">
        <strong>{{ row.model_name || row.model_id }}</strong>
        <el-tag disable-transitions :type="tagType(row.status)">{{ label(row.status) }}</el-tag>
        <el-tag disable-transitions :type="tagType(row.billing_status)">{{ label(row.billing_status) }}</el-tag>
      </div>
      <span class="muted small-text" :title="data.as_of">读取于 {{ time(data.as_of) }}</span>
    </div>
    <div class="profit-values">
      <div>
        <span>净付款基准</span>
        <strong>{{ row.unsettled_requests ? '待结算' : operatingFiatMapText(row.payment_basis) }}</strong>
        <small>{{ row.unsettled_requests ? '暂无客户结算记录' : '净消费 ' + coin(row.net_revenue) }}</small>
      </div>
      <div>
        <span>{{ row.unknown_provider_costs ? '已知采购成本' : '采购成本' }}（原币）</span>
        <strong>{{ knownCost }}</strong>
        <small>合同 {{ coverage.contract }} 项 · 账单 {{ coverage.invoice }} 项<span v-if="row.unknown_provider_costs"> · 未知 {{ row.unknown_provider_costs }} 项</span></small>
      </div>
      <div>
        <span>暂估贡献毛利</span>
        <strong :class="{ loss: row.provisional_gross_margin?.startsWith('-') }">{{ operatingProvisionalMarginText(row) }}</strong>
        <small>{{ operatingMarginValuationText(row) || '待补齐核算依据' }}</small>
      </div>
      <div>
        <span>账单确认贡献毛利</span>
        <strong :class="{ loss: row.bill_confirmed_gross_margin?.startsWith('-') }">{{ operatingBillConfirmedMarginText(row) }}</strong>
        <small>{{ coverage.contract ? '仍含合同成本' : operatingMarginValuationText(row) || '待补齐核算依据' }}</small>
      </div>
    </div>
    <p v-if="pending.length" class="profit-warning" role="status">贡献毛利待核对 · {{ pending.join('，') }}。金额仅列已知部分。</p>
    <p v-if="conflicts" class="profit-warning" role="status">{{ conflicts }} 条执行观察存在冲突，请按尝试核查。客户结算和采购成本仍以原始业务记录为准。</p>
    <div class="profit-notes">
      <span v-if="row.offer_version_id && row.task_class">商品版本 <code>{{ row.offer_version_id }}</code> · 任务 {{ taskClassLabel(row.task_class) }}</span>
      <span v-if="row.fx_policy_versions.length">FX 快照版本 <code>{{ row.fx_policy_versions.join(' · ') }}</code></span>
      <span v-if="row.cost_as_of">成本时点 {{ time(row.cost_as_of) }}</span>
      <span v-if="row.gross_margin_currency">毛利币种 {{ row.gross_margin_currency }}</span>
      <span>客户节省暂无可比依据</span>
    </div>
    <nav aria-label="核查请求事实">
      <el-button text type="primary" @click="$emit('inspect', 'settlement')">查看计量与结算</el-button>
      <el-button text type="primary" data-testid="profit-open-attempts" @click="$emit('inspect', 'attempts')">核查 {{ row.attempt_count }} 次上游尝试</el-button>
      <el-button v-if="data.lookup.source === 'text'" text type="primary" @click="$emit('inspect', 'route')">查看路由决策</el-button>
    </nav>
  </section>
</template>

<style scoped>
.profit { min-width: 0; margin-bottom: 22px; overflow-wrap: anywhere; }
.profit-heading, .profit-title, .profit-notes, nav { display: flex; align-items: center; gap: 8px 12px; flex-wrap: wrap; }
.profit-heading { justify-content: space-between; margin-bottom: 14px; }
.profit-title { min-width: 0; font-size: 16px; }
.profit-values { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 1px; border: 1px solid #e3eaf2; border-radius: 9px; overflow: hidden; background: #e3eaf2; }
.profit-values > div { display: grid; align-content: start; gap: 7px; padding: 16px; background: #f7f9fc; font-size: 12px; color: #465b73; }
.profit-values strong { color: #18324b; font-size: 18px; font-variant-numeric: tabular-nums; }
.profit-values .loss { color: #b83c35; }
.profit-values small, .profit-notes { font-size: 12px; line-height: 1.6; color: #60748a; }
.profit-notes { margin: 12px 0 6px; }
.profit-warning { padding: 10px 12px; margin: 12px 0; border-radius: 6px; color: #82501b; background: #fff7e8; font-size: 13px; line-height: 1.6; }
nav { gap: 4px 10px; }
nav .el-button { margin: 0; padding-inline: 4px; }
@media (max-width: 1180px) { .profit-values { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 520px) {
  .profit-values { grid-template-columns: minmax(0, 1fr); }
  .profit-values > div { padding: 10px; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); align-items: center; gap: 3px 8px; }
  .profit-values strong { font-size: 15px; text-align: right; }
  .profit-values small { grid-column: 1 / -1; }
}
</style>
