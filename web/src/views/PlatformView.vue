<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Refresh, Search, InfoFilled } from '@element-plus/icons-vue'
import PageHeader from '../components/PageHeader.vue'
import ErrorNotice from '../components/ErrorNotice.vue'
import ChannelDiscovery from '../components/ChannelDiscovery.vue'
import GatewayOnboarding from '../components/GatewayOnboarding.vue'
import GatewayProbeHistory from '../components/GatewayProbeHistory.vue'
import ChannelRequestHistory from '../components/ChannelRequestHistory.vue'
import ChannelVersionImpact from '../components/ChannelVersionImpact.vue'
import GatewayConfig from '../components/GatewayConfig.vue'
import { gatewayConfigKind } from '../gateway-config'
import CredentialPool from '../components/CredentialPool.vue'
import ChannelOperations from '../components/ChannelOperations.vue'
import RouteEditor from '../components/RouteEditor.vue'
import RouteRevisions from '../components/RouteRevisions.vue'
import CostEditor from '../components/CostEditor.vue'
import PricingWriter from '../components/PricingWriter.vue'
import ModelPublicationEditor from '../components/ModelPublicationEditor.vue'
import ModelAliases from '../components/ModelAliases.vue'
import ReleaseQualification from '../components/ReleaseQualification.vue'
import PlatformRoleEditor from '../components/PlatformRoleEditor.vue'
import ReconciliationActions from '../components/ReconciliationActions.vue'
import { parsePublication, publicationPath, publicationLabel } from '../public-catalog'
import { keyAccessContext } from '../key-access-policy'
import { ApiError, errorText, newOperationKey, request, stableOperationKey } from '../api'
import { commerceDeadline, unknownCommerceWrite } from '../commerce-state'
import { lifecycleJournal, verifyWalletOrderReceipt, walletOrderActionAllowed, walletOrderActionBody, walletOrderPaths, walletOrderReasonDigest, walletOrderResource } from '../console-lifecycle'
import type { LifecyclePending, WalletOrderAction, WalletOrderPending, WalletOrderResource } from '../console-lifecycle'
import { cnyToMicro, integer, label, coin, money, shortId, tagType, time } from '../format'
import { canReadPlatformHistory, isAdmin, isApprover, isFinance, session } from '../session'
import { protocolInfo, protocols } from '../inference'
import { chatUsageOptions, modelGenerationSettings, withChatUsage } from '../model-contract'
import { parsePriceVersion } from '../pricing'
import { parseCostVersion, readConfigurationRows } from '../cost-aware-routing'
import { parseTextRetailQuantitiesWire } from '../metering-wire'
import type { DiscoveryChannel } from '../discovery'
import { gatewayKind, gatewayKinds, parseGatewayChannel } from '../gateway-onboarding'
import type { GatewayBindingDraft, GatewayChannel, GatewayRouteTarget } from '../gateway-onboarding'
import { externalProbeHistoryChannel, probeHistoryChannel } from '../gateway-probe-history'
import type { ProbeHistoryChannel, ProbeHistoryVersion } from '../gateway-probe-history'
import { channelRequestHistoryTarget } from '../channel-request-history'
import { parseWalletOperatorSettings } from '../wallet-operator-settings'
import { platformRoleAccount } from '../platform-account-role'
import type { PlatformRoleAccount } from '../platform-account-role'
import { parseExactReconciliationRows, reconciliationActions, reconciliationScope, reconciliationStateLabel } from '../request-reconciliation'
import { createChannelOperationsScope, selectedChannelOperationTargets } from '../channel-operations'
import type { ChannelOperationAction, ChannelOperationTarget } from '../channel-operations'
import { memberAccountInput, tenantGrantPatch } from '../tenant-access'
import type { MemberAccountMode, TenantGrantDraft } from '../tenant-access'
import channelDefaults from '../channel-defaults.json'

type Row = Record<string, unknown>
type InputValues = Record<string, string | number | boolean | string[] | null | undefined>
type FieldKind = 'text' | 'password' | 'money' | 'integer' | 'select' | 'multi' | 'date' | 'textarea' | 'check'
interface Field { key: string; title: string; kind?: FieldKind; required?: boolean; hint?: string; placeholder?: string; source?: 'tenants' | 'models' | 'channels'; options?: { label: string; value: string }[]; initial?: string | number | boolean | string[]; min?: number; allowCreate?: boolean }
interface Column { key: string; title: string; type?: 'money' | 'coin' | 'date' | 'status' | 'id' | 'bool' | 'integer'; width?: number; minWidth?: number }
interface Config { title: string; eyebrow: string; description: string; endpoint: string; columns: Column[]; fields?: Field[]; createTitle?: string; note?: string; finance?: boolean }
const route = useRoute(); const resource = computed(() => String(route.params.resource))
const reconciliationView = computed(() => resource.value === 'reconciliations')
const reconciliationRoute = computed(() => reconciliationView.value ? route.fullPath : '')
const reconciliationAllowed = computed(() => !session.mfaPending && !session.enrollmentRequired &&
  ['admin', 'finance_operator', 'finance_approver'].includes(session.me?.user.platform_role || ''))
const reconciliationAddress = computed(() => reconciliationView.value ? reconciliationScope(route.query) : { kind: 'list' } as const)
const canCreateFinance = computed(() => session.me?.user.platform_role === 'finance_operator')
const walletSingleOperator = ref(false)
const canCreateWalletFinance = computed(() => canCreateFinance.value || isAdmin.value && walletSingleOperator.value)
const canCreateCurrentFinance = computed(() => ['credits', 'refunds'].includes(resource.value) ? canCreateWalletFinance.value : canCreateFinance.value)
const modelFields: Field[] = [{ key: 'public_name', title: '对外模型名称', required: true, placeholder: '例如：gpt-team' }, { key: 'protocol', title: '调用协议', kind: 'select', required: true, initial: 'openai_chat', options: protocols.map(p => ({ label: p.title, value: p.id })), hint: '每个模型使用固定协议；路由池中的所有渠道须支持该协议，不进行跨协议转换。' }, { key: 'context_limit', title: '总上下文窗口（Tokens）', kind: 'integer', required: true, initial: 8192, min: 1 }, { key: 'input_token_upper_bound', title: '计费输入硬上界（可选）', kind: 'integer', min: 1, placeholder: '留空使用完整上下文窗口', hint: '没有单独的供应商输入硬界时，使用完整上下文窗口，不要减去输出上限。两个独立上界可能保守过预占；更小输入界须有供应商强制保证，不能填写近似分词估算。' }, { key: 'output_limit', title: '最大计费输出（Tokens）', kind: 'integer', required: true, initial: 2048, min: 1 }, { key: 'default_output_limit', title: '默认输出上限（Tokens）', kind: 'integer', required: true, initial: 512, min: 1 }, { key: 'supports_tools', title: '支持客户端函数工具转发', kind: 'check', initial: false },
  { key: 'zq_usage_channel', title: 'ZQ 计量渠道', kind: 'select', placeholder: '标准严格校验', hint: '列表包含全部直连渠道。仅为 ZQ 的 deepseek-flash 选择对应渠道。创建后不能修改此项，更换供应商请新建渠道。' },
]
const configs: Record<string, Config> = {
  tenants: { title: '客户与成员', eyebrow: 'TENANT MANAGEMENT', description: '邀请客户、分配模型授权与成员角色，数据访问始终限定在租户内。', endpoint: '/platform/tenants', createTitle: '创建客户', columns: [{ key: 'name', title: '客户名称', minWidth: 180 }, { key: 'owner_email', title: '所有者邮箱', minWidth: 210 }, { key: 'status', title: '状态', type: 'status', width: 100 }, { key: 'created_at', title: '创建时间', type: 'date', minWidth: 180 }], fields: [{ key: 'name', title: '客户 / 工作空间名称', required: true }, { key: 'owner_email', title: '所有者邮箱', required: true }, { key: 'owner_password', title: '初始密码', kind: 'password', required: true, hint: '至少 12 位。请通过安全渠道单独交付，不要放在公开聊天或工单。' }, { key: 'model_ids', title: '授权模型', kind: 'multi', source: 'models', initial: [], hint: '空集合表示无模型权限，不会默认为全部。' }] },
  users: { title: '平台账号', eyebrow: 'PLATFORM IDENTITIES', description: '分别授予管理员、财务制单与财务审批职责。', endpoint: '/platform/users', createTitle: '创建平台账号', columns: [{ key: 'email', title: '邮箱', minWidth: 240 }, { key: 'platform_role', title: '平台角色', type: 'status', minWidth: 150 }, { key: 'mfa_enabled', title: 'MFA', type: 'bool', width: 100 }, { key: 'status', title: '状态', type: 'status', width: 100 }, { key: 'created_at', title: '创建时间', type: 'date', minWidth: 180 }], fields: [{ key: 'email', title: '邮箱', required: true }, { key: 'password', title: '初始密码', kind: 'password', required: true }, { key: 'platform_role', title: '平台角色', kind: 'select', required: true, initial: 'finance_operator', options: [{ label: '平台管理员', value: 'admin' }, { label: '财务制单', value: 'finance_operator' }, { label: '财务审批', value: 'finance_approver' }, { label: '平台只读值班', value: 'platform_observer' }] }], note: '默认由不同财务账号制单与审批。admin 只有在钱包单人运营开关开启时才获得钱包财务例外；自批固定记录 single_operator_exception。' },
  channels: { title: '上游渠道', eyebrow: 'PROVIDER CONNECTIONS', description: '安全管理平台共享渠道，凭据加密保存且不会在查询中回显。', endpoint: '/platform/channels', createTitle: '接入渠道', columns: [{ key: 'name', title: '渠道名称', minWidth: 170 }, { key: 'base_url', title: '接口地址', minWidth: 240 }, { key: 'region', title: '数据地域', width: 120 }, { key: 'enabled', title: '启用', type: 'bool', width: 85 }, { key: 'quarantined', title: '隔离', type: 'bool', width: 85 }], fields: [{ key: 'name', title: '渠道名称', required: true }, { key: 'base_url', title: '上游基础 URL', required: true, placeholder: 'https://api.example.com/v1', hint: '填写含版本的基础路径，如 OpenAI/Anthropic 的 /v1 或 Gemini 的 /v1beta；按模型协议追加端点。仅访问受控出口，重定向不会跟随。' }, { key: 'secret', title: '供应商 API 密钥', kind: 'password', required: true }, { key: 'region', title: '数据地域', required: true, initial: channelDefaults.region, hint: 'global 是与新客户和 API Key 默认授权一致的精确地域标签，不是通配符，也不保证数据驻留。使用 cn 等其它标签前，须先配置客户与密钥的对应授权，并核实供应商地域。' }, { key: 'allowed_cidrs', title: '显式允许的私网 CIDR', kind: 'textarea', hint: '可留空。每行一个 CIDR；仅在确实需要私网渠道时填写。', initial: '' }], note: '渠道更新将创建新版本。旧请求保留原配置；撤销或停用凭据会阻止后续尝试准入。探测可能产生真实供应商费用。' },
  catalog: { title: '模型与路由', eyebrow: 'MODEL ROUTING', description: '发布明确的能力合同，为同一逻辑模型配置优先级、权重与容量。', endpoint: '/platform/models', createTitle: '发布模型', columns: [{ key: 'public_name', title: '统一模型名称', minWidth: 190 }, { key: 'protocol', title: '调用协议', minWidth: 170 }, { key: 'billing_mode', title: '计费方式', minWidth: 140 }, { key: 'enabled', title: '启用', type: 'bool', width: 90 }, { key: 'active_revision', title: '路由版本', type: 'integer', width: 110 }, { key: 'context_limit', title: '上下文上界', type: 'integer', minWidth: 120 }, { key: 'output_limit', title: '最大输出', type: 'integer', minWidth: 120 }], fields: modelFields, note: 'Chat、Responses、Messages 支持文本、SSE 与基础函数工具转发；Gemini 当前仅无状态纯文本与 SSE。另支持仅输入计费的 Embeddings 与 Jina Rerank。发布前须验证渠道协议、可信 usage 与整个请求的输入硬上界；托管工具、媒体和有状态会话须另行支持。' },
  prices: { title: '售价版本', eyebrow: 'RETAIL PRICING', description: '客户售价按版本生效，跨渠道回退不改变已接受请求的售价。', endpoint: '/prices', createTitle: '新建售价版本', columns: [{ key: 'model_name', title: '模型', minWidth: 190 }, { key: 'schema_id', title: 'Schema / default', minWidth: 280 }, { key: 'rates', title: '完整费率向量', minWidth: 300 }, { key: 'effective_at', title: '生效时间', type: 'date', minWidth: 190 }], note: '费率列表直接展示不可变完整 RatesWire；页面不从向量重建或隐藏旧标量价格。' },
  'cost-versions': { title: '渠道成本版本', eyebrow: 'PROVIDER COST VERSIONS', description: '按渠道与上游模型维护独立成本依据，新版本追加保存。', endpoint: '/platform/cost-versions', createTitle: '新增成本版本', columns: [{ key: 'channel_name', title: '渠道', minWidth: 180 }, { key: 'upstream_model', title: '上游模型', minWidth: 180 }, { key: 'schema_id', title: 'Schema / default', minWidth: 280 }, { key: 'basis', title: '成本依据', type: 'status', minWidth: 110 }, { key: 'rates', title: '完整费率向量', minWidth: 300 }, { key: 'effective_at', title: '生效时间', type: 'date', minWidth: 180 }], note: '历史成本版本不可原地修改。known 版本显示 supplier RatesWire，unknown 版本明确没有费率；页面不把 unknown 当作免费。' },
  credits: { title: '人工核款', eyebrow: 'FUNDING OPERATIONS', description: '按付款基准录入手动入账；审批前不产生钱包效果，付费与随单赠送分别形成来源。', endpoint: '/platform/credits', createTitle: '录入核款单', finance: true, columns: [{ key: 'business_ref', title: '收款业务号', minWidth: 185 }, { key: 'tenant_id', title: '客户', type: 'id', minWidth: 150 }, { key: 'amount', title: '付费 / 未知币数', type: 'coin', minWidth: 145 }, { key: 'bonus_amount', title: '赠送币数', type: 'coin', minWidth: 125 }, { key: 'fiat_amount', title: '实付金额', type: 'money', minWidth: 130 }, { key: 'basis_kind', title: '付款基准', type: 'status', minWidth: 115 }, { key: 'state', title: '状态', type: 'status', width: 105 }, { key: 'requester', title: '制单人', type: 'id', minWidth: 140 }, { key: 'single_operator_exception', title: '自批例外', type: 'bool', width: 105 }, { key: 'created_at', title: '创建时间', type: 'date', minWidth: 180 }], fields: [{ key: 'tenant_id', title: '客户', kind: 'select', source: 'tenants', required: true }, { key: 'request_id', title: '关联客户申请 ID（可选）', hint: '仅填写该客户 topup/open 申请的规范 UUID；关联与制单同事务完成。' }, { key: 'business_ref', title: '真实收款业务号', required: true, hint: '必须与收款凭证一致；重复业务号不会再次入账。' }, { key: 'basis_kind', title: '付款基准', kind: 'select', required: true, initial: 'paid', options: [{ label: 'paid：已知实付法币', value: 'paid' }, { label: 'grant：纯赠送，无法币事实', value: 'grant' }, { label: 'unknown：付款基准未知', value: 'unknown' }] }, { key: 'amount', title: '付费 / 未知到账币数量（COIN）', kind: 'money', required: true }, { key: 'bonus_amount', title: '随单赠送币数量（COIN）', kind: 'money', initial: '0', hint: 'paid 可留空或填 0；grant 必须大于 0。赠送来源不可现金退款。' }, { key: 'fiat_currency', title: '实付法币币种', kind: 'select', initial: 'CNY', options: [{ label: 'CNY', value: 'CNY' }] }, { key: 'fiat_amount', title: '实付法币金额（CNY）', kind: 'money', hint: '仅 paid 必填；例如付 90、到账 100 时填写 90。' }, { key: 'transfer_ref', title: '付款转账受控引用', hint: 'paid 可填写实际转账编号；不要填写秘密或公开下载链接。' }, { key: 'proof_ref', title: '受控财务凭证引用', required: true, hint: '填写受控存储引用或凭证编号，不要填写公开的秘密下载链接。' }, { key: 'fx_note', title: '人工汇率 / 付款备注', kind: 'textarea', hint: '仅作人工说明，不参与请求路径计费；当前 USD 没有币价版本时会失败关闭。' }], note: 'paid 实付法币与 COIN 分开记录；grant 只有赠送来源，unknown 不伪造法币事实。admin 仅在单人运营开关开启时可制单或审批，自批会显示“自批例外”，这不属于双人审批。' },
  'wallet-requests': { title: '客户钱包申请', eyebrow: 'WALLET REQUESTS', description: '查看客户自助申请及其关联单据；open/linked 均不代表已入账。', endpoint: '/platform/wallet-requests', columns: [{ key: 'id', title: '申请 ID', type: 'id', minWidth: 170 }, { key: 'tenant_id', title: '客户', type: 'id', minWidth: 150 }, { key: 'kind', title: '类型', type: 'status', width: 120 }, { key: 'note', title: '客户说明', minWidth: 240 }, { key: 'state', title: '状态', type: 'status', width: 105 }, { key: 'requested_by', title: '申请人', type: 'id', minWidth: 150 }, { key: 'linked_order_id', title: '关联单据', type: 'id', minWidth: 155 }, { key: 'created_at', title: '创建时间', type: 'date', minWidth: 180 }], note: '财务在人工核款单中填写 request_id 完成关联；充值审批入账时自动关闭申请。现金退款在独立现金退款页关联，完成、取消或失败时自动关闭申请。' },
  refunds: { title: '消费退款', eyebrow: 'WALLET REFUNDS', description: '绑定原消费，追加补偿流水，退款累计不能超过实际收费。', endpoint: '/platform/refunds', createTitle: '申请钱包退款', finance: true, columns: [{ key: 'id', title: '退款单', type: 'id', minWidth: 155 }, { key: 'tenant_id', title: '客户', type: 'id', minWidth: 150 }, { key: 'settlement_id', title: '原消费结算单', type: 'id', minWidth: 160 }, { key: 'amount', title: '退款币数', type: 'coin', minWidth: 145 }, { key: 'state', title: '状态', type: 'status', width: 100 }, { key: 'single_operator_exception', title: '自批例外', type: 'bool', width: 105 }, { key: 'reason', title: '原因', minWidth: 190 }], fields: [{ key: 'tenant_id', title: '客户', kind: 'select', source: 'tenants', required: true }, { key: 'settlement_id', title: '原消费结算单 ID', required: true, hint: '可由客户调用明细中的结算单 ID 确认，不使用请求 ID 代替。' }, { key: 'amount', title: '退回钱包币数（COIN）', kind: 'money', required: true }, { key: 'reason', title: '退款原因', kind: 'textarea', required: true }], note: '此操作只退回平台钱包，不代表现金原路退款。现金退款走线下财务流程，需另行记录并核对。' },
  reconciliations: { title: '收费核对', eyebrow: 'BILLING RECONCILIATION', description: '按可信证据处理异常费用，不按估算或最大预占扣款。', endpoint: '/platform/reconciliations', finance: true, columns: [{ key: 'request_id', title: '请求 ID', type: 'id', minWidth: 170 }, { key: 'tenant_id', title: '客户', type: 'id', minWidth: 150 }, { key: 'reason', title: '核对原因', minWidth: 190 }, { key: 'status', title: '状态', type: 'status', width: 120 }, { key: 'deadline', title: '资金截止', type: 'date', minWidth: 180 }], note: '24 小时截止尚未结算，一律释放客户冻结。可信用量提前保存也不延长截止；迟到证据仅修正平台成本。新增客户收费须由不同财务账号批准。' },
  audit: { title: '操作审计', eyebrow: 'AUDIT TRAIL', description: '查看权限、配置与资金变更的操作者和关联业务。', endpoint: '/platform/audit', columns: [{ key: 'created_at', title: '时间', type: 'date', minWidth: 180 }, { key: 'actor', title: '操作者', type: 'id', minWidth: 160 }, { key: 'action', title: '操作', minWidth: 200 }, { key: 'target', title: '目标', type: 'id', minWidth: 180 }, { key: 'tenant_scope', title: '租户范围', type: 'id', minWidth: 155 }], note: '审计不展示原始模型正文、明文凭据或供应商错误响应。资金与成功敏感变更审计随业务事务持久化。' },
}
const config = computed(() => configs[resource.value])
const rows = ref<Row[]>([]); const loading = ref(false); const error = ref(''); const search = ref(''); const nextCursor = ref(''); const cursors = ref<string[]>([])
const lookups = ref<{ tenants: Row[]; models: Row[]; channels: Row[] }>({ tenants: [], models: [], channels: [] })
const filtered = computed(() => rows.value.filter(row => !search.value || config.value?.columns.some(col => String(cell(row, col.key) ?? '').toLowerCase().includes(search.value.toLowerCase()))))
const listScope = createChannelOperationsScope()
const channelTable = ref<{ clearSelection(): void } | null>(null), selectedChannelIDs = ref<string[]>([]), selectionEpoch = ref(0)
const operationsOpen = ref(false), operationsMode = ref<'preview' | 'history'>('preview'), operationsAction = ref<ChannelOperationAction>('disable')
const operationsTargets = ref<ChannelOperationTarget[]>([]), operationsNames = ref<Record<string, string>>({})
function clearChannelSelection() { selectedChannelIDs.value = []; selectionEpoch.value++; channelTable.value?.clearSelection() }
function channelSelectionChanged(selection: Row[]) {
  if (resource.value !== 'channels' || !isAdmin.value) return
  const visible = new Set(filtered.value.map(row => String(row.id)))
  const selected = [...new Set(selection.map(row => String(row.id)).filter(id => visible.has(id)))].sort()
  if (selected.join(',') !== selectedChannelIDs.value.join(',')) { selectedChannelIDs.value = selected; selectionEpoch.value++ }
}
function openChannelOperation(action: ChannelOperationAction) {
  if (!isAdmin.value || resource.value !== 'channels' || loading.value) return
  try {
    operationsTargets.value = selectedChannelOperationTargets(filtered.value, selectedChannelIDs.value)
    operationsNames.value = Object.fromEntries(filtered.value.filter(row => selectedChannelIDs.value.includes(String(row.id))).map(row => [String(row.id), String(row.name)]))
    operationsAction.value = action; operationsMode.value = 'preview'; operationsOpen.value = true
  } catch (e) { ElMessage.error(errorText(e)) }
}
function openChannelOperationHistory() { operationsTargets.value = []; operationsNames.value = {}; operationsMode.value = 'history'; operationsOpen.value = true }
function channelOperationApplied() { if (resource.value === 'channels') void load() }
watch(search, clearChannelSelection, { flush: 'sync' })
watch(isAdmin, () => { clearChannelSelection(); operationsOpen.value = false })
const dialog = ref(false); const dialogTitle = ref(''); const fields = ref<Field[]>([]); const values = ref<InputValues>({}); const savePath = ref(''); const saveMethod = ref('POST'); const saving = ref(false); const formError = ref('')
const reconciliationSchemaID = ref('')
const reconciliationForm = ref<{ id: unknown; action: 'release' | 'settle' } | null>(null)
const reconciliationApproving = ref(false)
const memberAccountMode = ref<MemberAccountMode | null>(null)
const originalTenantGrant = ref<TenantGrantDraft | null>(null)
const modelForm = computed(() => savePath.value === '/platform/models')
watch(() => values.value.protocol, protocol => {
  if (protocol !== 'openai_chat' && values.value.zq_usage_channel) values.value.zq_usage_channel = ''
}, { flush: 'sync' })
const inputOnlyModel = computed(() => modelForm.value && !!protocolInfo(values.value.protocol)?.inputOnly)
const geminiModel = computed(() => modelForm.value && values.value.protocol === 'gemini_generate_content')
function creditFieldVisible(field: Field, basis: unknown): boolean {
  if (basis === 'grant') return !['amount', 'fiat_currency', 'fiat_amount', 'transfer_ref', 'fx_note'].includes(field.key)
  if (basis === 'unknown') return !['bonus_amount', 'fiat_currency', 'fiat_amount', 'transfer_ref', 'fx_note'].includes(field.key)
  return true
}
const visibleFields = computed(() => fields.value
  .filter(field => field.key !== 'zq_usage_channel' || values.value.protocol === 'openai_chat')
  .filter(field => (!inputOnlyModel.value || !['output_limit', 'default_output_limit', 'supports_tools'].includes(field.key)) && (!geminiModel.value || field.key !== 'supports_tools'))
  .filter(field => resource.value !== 'credits' || creditFieldVisible(field, values.value.basis_kind))
  .map(field => inputOnlyModel.value && field.key === 'context_limit' ? { ...field, title: '整个请求的输入容量（Tokens）', hint: '须覆盖整个文本批次或 query 与全部 documents 的聚合计费 Tokens，不是单条文本或文档的窗口。' } : inputOnlyModel.value && field.key === 'input_token_upper_bound' ? { ...field, hint: '留空使用整个请求的输入容量。更小上界必须由供应商保证；不能将单条文本的限制当作整个批次的上界，也不能使用近似分词估算。' } : geminiModel.value && field.key === 'public_name' ? { ...field, hint: 'Gemini 模型名称限 1 至 100 位 ASCII 字母、数字、点、短横线或下划线，以字母或数字开头，不能包含连续点。' } : geminiModel.value && field.key === 'output_limit' ? { ...field, hint: '供应商须保证 maxOutputTokens 约束全部计费输出，包括候选与思考 Tokens。' } : field)
  .map(field => {
    if (resource.value !== 'credits') return field
    const basis = values.value.basis_kind || 'paid'
    if (field.key === 'amount') return { ...field, required: basis !== 'grant' }
    if (field.key === 'bonus_amount') return { ...field, required: basis === 'grant' }
    if (field.key === 'fiat_currency' || field.key === 'fiat_amount') return { ...field, required: basis === 'paid' }
    return field
  }))
const detailRow = ref<Row | null>(null); const detailOpen = ref(false)
const detailFields = computed(() => {
  const allowed = new Set([...(config.value?.columns.map(c => c.key) || []), 'id', 'business_ref', 'tenant_id', 'state', 'status', 'amount', 'request_id', 'settlement_id', 'reason', 'requester', 'requester_id', 'requested_by', 'approver', 'approver_id', 'journal_id', 'single_operator', 'single_operator_exception', 'fiat_currency', 'fx_note', 'transfer_ref', 'proof_ref', 'created_at', 'approved_at', 'effective_at', 'deadline', 'action', 'actor', 'actor_id', 'target', 'target_type', 'tenant_scope', 'request_id', 'sanitized_diff', 'terminal_actor', 'terminal_reason', 'terminal_at'])
  return Object.entries(detailRow.value || {}).filter(([key, value]) => allowed.has(key) && (!key.startsWith('terminal_') || value != null))
})
const memberTenant = ref<Row | null>(null); const members = ref<Row[]>([]); const membersOpen = ref(false); const membersBusy = ref(false); const membersError = ref('')
const routeModel = ref<Row | null>(null); const routeOpen = ref(false); const costOpen = ref(false); const priceOpen = ref(false)
const historyModel = ref<Row | null>(null); const historyOpen = ref(false)
const publicationModel = ref<{ id: string; public_name: string } | null>(null), publicationOpen = ref(false)
const aliasModel = ref<{ id: string; public_name: string } | null>(null), aliasOpen = ref(false)
const platformContext = computed(() => keyAccessContext(session.me?.user.id, session.me?.tenant?.id, session.me?.user.platform_role))
const roleEditorOpen = ref(false), roleTarget = ref<PlatformRoleAccount | null>(null)
const orderJournal = ref<LifecyclePending[]>([])
const orderJournalError = ref('')
const pendingOrders = computed(() => orderJournal.value.filter((item): item is WalletOrderPending => item.kind !== 'ownership' && item.kind.startsWith(resource.value + '.')))
const terminationOpen = ref(false), terminationBusy = ref(false)
const terminationTarget = ref<{ row: Row; resource: WalletOrderResource; action: WalletOrderAction; original?: WalletOrderPending } | null>(null)
const terminationReason = ref(''), terminationError = ref(''), terminationReadError = ref('')
const terminationRetry = ref('')
const approvingOrder = ref<unknown>(null)
const detailLabels: Record<string, string> = { terminal_actor: '终止操作人', terminal_reason: '终止原因', terminal_at: '终止时间' }
const discoveryChannel = ref<DiscoveryChannel | null>(null); const discoveryOpen = ref(false)
const gatewayOpen = ref(false), existingGateway = ref<GatewayChannel | null>(null)
const gatewayDraft = ref<GatewayBindingDraft | null>(null)
const probeHistoryOpen = ref(false), probeHistoryTarget = ref<ProbeHistoryChannel | null>(null)
const channelHistoryOpen = ref(false), channelHistoryTarget = ref<ProbeHistoryChannel | null>(null)
const impactTarget = ref<(ProbeHistoryChannel & { external: boolean }) | null>(null)
const gatewayConfigTarget = ref<ProbeHistoryChannel | null>(null)
function openVersionImpact(row: Row) {
  if (!canReadPlatformHistory.value || resource.value !== 'channels') return
  try {
    impactTarget.value = { ...channelRequestHistoryTarget(row), external: externalProbeHistoryChannel(row) }
  } catch (cause) { ElMessage.error(errorText(cause)) }
}
function openGatewayConfig(row: Row) {
  if (!canReadPlatformHistory.value || resource.value !== 'channels' || !gatewayConfigKind(row.channel_kind) || !externalProbeHistoryChannel(row)) return
  try { gatewayConfigTarget.value = { ...probeHistoryChannel(row), channelKind: row.channel_kind } }
  catch (cause) { ElMessage.error(errorText(cause)) }
}
function openVersionHistory(kind: 'calls' | 'probes', version: ProbeHistoryVersion) {
  const target = impactTarget.value
  if (!target || !canReadPlatformHistory.value || target.id !== version.channel_id) return
  const channel = { ...target, initialVersion: version }
  if (kind === 'calls') {
    channelHistoryTarget.value = channel
    channelHistoryOpen.value = true
  } else if (target.external) {
    probeHistoryTarget.value = channel
    probeHistoryOpen.value = true
  }
}
function openProbeHistory(row: Row) {
  if (!canReadPlatformHistory.value || resource.value !== 'channels') return
  try {
    probeHistoryTarget.value = probeHistoryChannel(row)
    probeHistoryOpen.value = true
  } catch (e) { ElMessage.error(errorText(e)) }
}
function openChannelHistory(row: Row) {
  if (!canReadPlatformHistory.value || resource.value !== 'channels') return
  try {
    channelHistoryTarget.value = channelRequestHistoryTarget(row)
    channelHistoryOpen.value = true
  } catch (e) { ElMessage.error(errorText(e)) }
}
function openGateway(row?: Row) {
  if (!isAdmin.value || resource.value !== 'channels') return
  try {
    existingGateway.value = row ? parseGatewayChannel(row) : null
    gatewayOpen.value = true
  } catch (e) { ElMessage.error(errorText(e)) }
}
function reviewGatewayDraft(target: GatewayRouteTarget, draft: GatewayBindingDraft) {
  if (!isAdmin.value || resource.value !== 'channels') return
  gatewayDraft.value = draft
  routeModel.value = { ...target }
  routeOpen.value = true
}
function channelKindLabel(kind: unknown) {
  if (kind === 'sub2api') return 'Sub2API'
  if (kind === 'litellm') return 'LiteLLM'
  if (kind === 'direct') return '直连'
  return gatewayKinds.find(option => option.id === kind)?.title ?? '未知渠道类型'
}
const releaseOpen = ref(false)
const releaseChannel = ref<{ id: string; name: string } | null>(null)
const releaseModel = ref<{ id: string; public_name: string } | null>(null)
function showChannelRelease(row: Row) { if (!isAdmin.value) return; releaseChannel.value = { id: String(row.id), name: String(row.name) }; releaseModel.value = null; releaseOpen.value = true }
function showModelRelease(row: Row) { if (!isAdmin.value) return; releaseModel.value = { id: String(row.id), public_name: String(row.public_name) }; releaseChannel.value = null; releaseOpen.value = true }
const credentialChannel = ref<DiscoveryChannel | null>(null); const credentialOpen = ref(false)
function manageCredentials(row: Row) {
  credentialChannel.value = { id: String(row.id), name: String(row.name), current_version: String(row.current_version) }
  credentialOpen.value = true
}
function discoverModels(row: Row) {
  discoveryChannel.value = { id: String(row.id), name: String(row.name), current_version: String(row.current_version), enabled: row.enabled === true, quarantined: row.quarantined === true }
  discoveryOpen.value = true
}

function cell(row: Row, key: string): unknown {
  if (key === 'model_name') return row.model_name || lookups.value.models.find(m => m.id === row.model_id)?.public_name || row.model_id
  if (key === 'channel_name') return row.channel_name || lookups.value.channels.find(c => c.id === row.channel_id)?.name || row.channel_id
  if (key === 'protocol') return protocolInfo(row.protocol ?? (row.profile as Row | undefined)?.protocol)?.title || '未知协议'
  if (key === 'billing_mode') return protocolInfo(row.protocol ?? (row.profile as Row | undefined)?.protocol)?.inputOnly ? '仅输入计费' : '输入与输出计费'
  if (key === 'context_limit' || key === 'output_limit') return row[key] ?? (row.profile as Row | undefined)?.[key]
  if (key === 'active_revision') return row.active_revision ?? row.revision ?? 0
  if (key === 'region') return row.region ?? row.data_region
  if (key === 'state') return row.state ?? row.status
  if (key === 'status') return row.status ?? row.state
  if (key === 'actor') return row.actor ?? row.actor_id
  if (key === 'requester') return row.requester ?? row.requester_id
  if (key === 'tenant_id') return row.tenant_name || lookups.value.tenants.find(t => t.id === row.tenant_id)?.name || row.tenant_id
  if (key === 'rates') return row.rates && typeof row.rates === 'object' ? JSON.stringify(row.rates) : '未知成本'
  return row[key]
}
function parseReadRows(resourceName: string, value: unknown): Row[] {
  if (!Array.isArray(value)) throw new Error('管理列表响应无效。')
  if (resourceName === 'prices') return value.map(parsePriceVersion) as unknown as Row[]
  if (resourceName === 'cost-versions') return value.map(parseCostVersion) as unknown as Row[]
  return value as Row[]
}
async function load(page = cursors.value.at(-1) || '') {
  if (!config.value) return
  const reconciliation = reconciliationAddress.value
  if (reconciliationView.value && (!reconciliationAllowed.value || reconciliation.kind === 'invalid')) {
    rows.value = []; nextCursor.value = ''; loading.value = false
    error.value = reconciliation.kind === 'invalid' ? reconciliation.message : '当前角色没有收费核对查看权限。'
    return
  }
  const ticket = listScope.ticket('list'), endpoint = config.value.endpoint
  const active = () => listScope.accepts(ticket)
  clearChannelSelection()
  loading.value = true; error.value = ''
  const query = reconciliation.kind === 'exact' ? `?${new URLSearchParams({ ...reconciliation.target })}` : page ? `?cursor=${encodeURIComponent(page)}` : ''
  if (reconciliation.kind === 'exact') { rows.value = []; nextCursor.value = '' }
  try {
    const res = await request<unknown>(endpoint + query, 'GET', undefined, undefined, active)
    if (!active()) return
    rows.value = reconciliation.kind === 'exact' ? parseExactReconciliationRows(res.data, res.next_cursor, reconciliation.target) : parseReadRows(resource.value, res.data)
    nextCursor.value = reconciliation.kind === 'exact' ? '' : res.next_cursor || ''
    return rows.value
  } catch (e) { if (active()) error.value = errorText(e) }
  finally { if (active()) loading.value = false }
}
function editPlatformRole(row: Row) {
  if (resource.value !== 'users' || session.me?.user.platform_role !== 'admin' || loading.value) return
  try { roleTarget.value = platformRoleAccount(row); roleEditorOpen.value = true }
  catch (e) { ElMessage.error(errorText(e)) }
}
function refreshPlatformUsers() {
  return resource.value === 'users' && session.me?.user.platform_role === 'admin' ? load() : Promise.resolve(undefined)
}
let walletOperatorEpoch = 0
async function loadWalletOperator() {
  const ticket = ++walletOperatorEpoch
  walletSingleOperator.value = false
  if (!isAdmin.value || !['credits', 'refunds', 'wallet-requests'].includes(resource.value)) return
  try {
    const response = await request<unknown>('/platform/wallet-operator-settings')
    if (ticket === walletOperatorEpoch) walletSingleOperator.value = parseWalletOperatorSettings(response.data).current.single_operator
  } catch (e) { if (ticket === walletOperatorEpoch) error.value ||= `单人运营设置读取失败：${errorText(e)}` }
}
async function lookup() {
  const ticket = listScope.ticket('lookup')
  const tasks = [] as Promise<void>[]
  if (['tenants', 'catalog', 'prices'].includes(resource.value)) tasks.push(request<Row[]>('/platform/models').then(r => { if (listScope.accepts(ticket)) lookups.value.models = r.data || [] }))
  if (['credits', 'refunds'].includes(resource.value)) tasks.push(request<Row[]>('/platform/tenants').then(r => { if (listScope.accepts(ticket)) lookups.value.tenants = r.data || [] }))
  if (['catalog', 'cost-versions'].includes(resource.value)) tasks.push(readConfigurationRows('/platform/channels', () => listScope.accepts(ticket)).then(rows => { if (listScope.accepts(ticket)) lookups.value.channels = rows as Row[] }))
  const result = await Promise.allSettled(tasks)
  const failed = result.find(r => r.status === 'rejected')
  if (listScope.accepts(ticket) && failed?.status === 'rejected') error.value ||= `选项加载失败：${errorText(failed.reason)}`
}
function options(field: Field) {
  if (field.key === 'zq_usage_channel') return chatUsageOptions(lookups.value.channels)
  return field.options || (field.source ? lookups.value[field.source].map(row => ({ label: String(row.public_name || row.name || row.id), value: String(row.id) })) : []) }
function openForm(title: string, inputFields: Field[], path: string, method = 'POST', initial?: InputValues) {
  memberAccountMode.value = null
  originalTenantGrant.value = null
  dialogTitle.value = title; fields.value = inputFields; savePath.value = path; saveMethod.value = method; formError.value = ''
  values.value = Object.fromEntries(inputFields.map(f => [f.key, initial?.[f.key] ?? f.initial ?? (f.kind === 'multi' ? [] : f.kind === 'check' ? false : f.kind === 'integer' && !f.required ? undefined : '')]))
  dialog.value = true
}
function create() {
  if (resource.value === 'cost-versions' && isAdmin.value) { costOpen.value = true; return }
  if (resource.value === 'prices' && isAdmin.value) { priceOpen.value = true; return }
  if (!config.value?.fields) return
  openForm(config.value.createTitle || '新建', config.value.fields, config.value.endpoint)
}
async function save() {
  if (saving.value) return
  const formTarget = reconciliationForm.value
  const reconciliation = reconciliationView.value
  const row = reconciliation && formTarget && rows.value.find(item => item.id === formTarget.id)
  if (reconciliation && (!dialog.value || !formTarget || !row || !canReconciliationAction(row, formTarget.action))) return
  const ticket = reconciliation ? listScope.ticket('reconciliation-save') : null
  const active = () => ticket === null || listScope.accepts(ticket)
  saving.value = true; formError.value = ''
  try {
    const original = originalTenantGrant.value
    const memberAccount = memberAccountMode.value
    const body: Record<string, unknown> = original ? tenantGrantPatch(original, {
      model_ids: values.value.model_ids as string[],
      allowed_regions: values.value.allowed_regions as string[],
    }) : {}
    if (original && !Object.keys(body).length) {
      dialog.value = false
      return
    }
    if (memberAccount) {
      Object.assign(body, memberAccountInput(memberAccount, String(values.value.email ?? ''), String(values.value.password ?? '')))
    }
    for (const field of original ? [] : visibleFields.value) {
      if (memberAccount && (field.key === 'email' || field.key === 'password')) continue
      if (field.key === 'zq_usage_channel') continue
      const raw = values.value[field.key]
      if (field.required && (raw === '' || raw === undefined || raw === null || (Array.isArray(raw) && !raw.length))) throw new Error(`请填写${field.title}。`)
      if (field.kind === 'money' && (raw === '' || raw === undefined || raw === null)) continue
      if (field.kind === 'money') body[field.key] = cnyToMicro(String(raw))
      else if (field.kind === 'integer') { if (!field.required && (raw === '' || raw === undefined || raw === null)) continue; const v = Number(raw); if (!Number.isSafeInteger(v) || (field.min !== undefined && v < field.min)) throw new Error(`${field.title}须为有效整数。`); body[field.key] = v }
      else if (field.kind === 'date') { const date = new Date(String(raw)); if (Number.isNaN(date.getTime())) throw new Error('请选择有效的生效时间。'); body[field.key] = date.toISOString() }
      else if (field.key === 'retail_quantities') { let parsed: unknown; try { parsed = JSON.parse(String(raw)) } catch { throw new Error('retail_quantities 必须是有效 JSON。') } body[field.key] = parseTextRetailQuantitiesWire(parsed, reconciliationSchemaID.value) }
      else if (field.key === 'allowed_cidrs') body[field.key] = String(raw || '').split(/[\n,]+/).map(s => s.trim()).filter(Boolean)
      else if (field.kind === 'password' && !field.required && !raw) continue
      else if (field.kind === 'password') body[field.key] = raw
      else body[field.key] = typeof raw === 'string' ? raw.trim() : raw
    }
    if (modelForm.value) Object.assign(body, modelGenerationSettings(values.value.protocol, values.value.output_limit, values.value.default_output_limit, values.value.supports_tools))
    const financial = ['/platform/credits', '/platform/refunds', '/platform/reconciliations'].some(path => savePath.value === path || savePath.value.startsWith(`${path}/`))
    const payload = modelForm.value ? withChatUsage(body, values.value.zq_usage_channel, lookups.value.channels) : body
    await request(savePath.value, saveMethod.value, payload, financial ? stableOperationKey(savePath.value, body) : undefined, active)
    if (!active()) return
    dialog.value = false; values.value = {}; ElMessage.success('操作已完成。'); await load()
    if (membersOpen.value && memberTenant.value) await loadMembers(memberTenant.value)
  } catch (e) { if (active()) formError.value = errorText(e) } finally { if (active()) saving.value = false }
}
async function toggle(row: Row) {
  const originalResource = resource.value, originalContext = platformContext.value
  const kind = resource.value === 'catalog' ? 'models' : resource.value
  const body = resource.value === 'tenants' ? { status: row.status === 'active' ? 'suspended' : 'active' } : { enabled: !row.enabled }
  let publicNote = ''
  if (originalResource === 'catalog' && body.enabled === true) {
    try { const result = await request<unknown>(publicationPath(String(row.id))); const publication = parsePublication(result.data, String(row.id)); if (publication.public_visible) publicNote = '此模型保留了公开标记，重新启用后将恢复在匿名价格目录展示。' }
    catch (e) { ElMessage.error(errorText(e)); return }
  }
  if (originalResource !== resource.value || originalContext !== platformContext.value) return
  try { await ElMessageBox.confirm(`确认${body.enabled === false || body.status === 'suspended' ? '停用' : '启用'}「${row.name || row.public_name}」？${publicNote}已接受请求仍按既定规则处理。`, '更改可用状态', { type: 'warning', confirmButtonText: '确认变更', cancelButtonText: '取消' }) } catch { return }
  if (originalResource !== resource.value || originalContext !== platformContext.value) return
  try { await request(`/platform/${kind}/${encodeURIComponent(String(row.id))}`, 'PATCH', body); ElMessage.success('状态已更新。'); await load() } catch (e) { ElMessage.error(errorText(e)) }
}
function editChannel(row: Row) {
  const channelFields = configs.channels!.fields!.filter(f => f.key !== 'secret')
  openForm('更新渠道信息（密钥请在凭据池管理）', channelFields, `/platform/channels/${encodeURIComponent(String(row.id))}`, 'PATCH', { name: String(row.name), base_url: String(row.base_url), region: String(row.region || row.data_region || ''), allowed_cidrs: ((row.allowed_cidrs || []) as string[]).join('\n') })
}
async function probe(row: Row) {
  try { await ElMessageBox.confirm('探测会按已发布路由选择一个可用凭据，可能产生供应商费用；结果仅代表该成员本次校验。确认继续？', '渠道探测', { type: 'warning', confirmButtonText: '执行探测', cancelButtonText: '取消' }) } catch { return }
  try { const res = await request<{ ok: boolean; credential_id: string; message?: string; latency_ms?: number }>(`/platform/channels/${encodeURIComponent(String(row.id))}/probe`, 'POST', {}); const identity = `凭据 ${res.data.credential_id}：`; if (res.data.ok) ElMessage.success(`${identity}本次协议与用量校验通过${res.data.latency_ms !== undefined ? `，耗时 ${res.data.latency_ms}ms` : ''}。仅代表该成员。`); else ElMessage.warning(identity + (res.data.message || '本次探测未通过，请检查凭据配置。')); await load() } catch (e) { ElMessage.error(errorText(e)) }
}
async function approve(row: Row) {
  if (!canApprove(row)) return
  const kind = resource.value, context = platformContext.value, isWalletOrder = walletOrderResource(kind)
  const reconciliation = reconciliationView.value, address = reconciliationRoute.value
  const ticket = listScope.ticket('approval'), active = () => listScope.accepts(ticket)
  const selfException = isWalletOrder && isAdmin.value && String(row.requester || row.requester_id || '') === session.me?.user.id
  const prompt = selfException ? '你正在以 admin 同时制单并审批。该操作会记录 single_operator_exception，不属于双人审批；请核实原始凭证、客户、付款基准与金额。' : '审批将产生正式资金操作。请先核实原始凭证、客户与金额，且确认自己不是制单人。'
  try { await ElMessageBox.confirm(prompt, '确认财务审批', { type: 'warning', confirmButtonText: '核实并批准', cancelButtonText: '取消' }) } catch { return }
  if (!active() || resource.value !== kind || platformContext.value !== context || reconciliationRoute.value !== address || !canApprove(row)) return
  const path = `/platform/${kind}/${encodeURIComponent(String(row.id))}/approve`
  if (isWalletOrder) approvingOrder.value = row.id
  if (reconciliation) reconciliationApproving.value = true
  try {
    await request(path, 'POST', {}, stableOperationKey(path, {}), active)
    if (active()) { ElMessage.success('审批已完成。'); await load() }
  } catch (e) { if (active()) ElMessage.error(errorText(e)) }
  finally {
    if (active() && isWalletOrder) approvingOrder.value = null
    if (active() && reconciliation) reconciliationApproving.value = false
  }
}
async function rejectWalletRequest(row: Row) {
  if (resource.value !== 'wallet-requests' || row.state !== 'open' || !canCreateWalletFinance.value) return
  let reason = ''
  try {
    const result = await ElMessageBox.prompt('填写拒绝原因。只会关闭 open 申请，不会创建单据或改变钱包。', '拒绝客户申请', { type: 'warning', confirmButtonText: '确认拒绝并关闭', cancelButtonText: '取消', inputPlaceholder: '例如：未找到对应付款凭证', inputValidator: value => !!value?.trim() || '请填写拒绝原因。' })
    reason = result.value.trim()
  } catch { return }
  const path = `/platform/wallet-requests/${encodeURIComponent(String(row.id))}/close`
  try { await request(path, 'POST', { reason }, stableOperationKey(path, { reason })); ElMessage.success('申请已关闭，未产生钱包效果。'); await load() } catch (e) { ElMessage.error(errorText(e)) }
}
function canApprove(row: Row) {
  if (reconciliationView.value) return canReconciliationAction(row, 'approve')
  const pending = ['pending', 'proposed', 'pending_approval'].includes(String(row.state || row.status))
  if (['credits', 'refunds'].includes(resource.value)) {
    if (!pending || orderJournalError.value || pendingOrder(row) || approvingOrder.value !== null) return false
    if (isApprover.value) return String(row.requester || row.requester_id || '') !== session.me?.user.id
    return isAdmin.value && walletSingleOperator.value
  }
  return isApprover.value && pending && String(row.requester || row.requester_id || '') !== session.me?.user.id
}
function pendingOrder(row: Row) { return pendingOrders.value.find(item => item.target_id === row.id) }

function loadOrderJournal() {
  orderJournal.value = []; orderJournalError.value = ''
  const actor = session.me?.user.id
  if (!actor || !walletOrderResource(resource.value)) return
  try { orderJournal.value = lifecycleJournal.list(actor, 'platform') }
  catch { orderJournalError.value = '无法读取待核查的财务操作记录，请恢复当前浏览器会话存储。' }
}

function canTerminate(row: Row, action: WalletOrderAction) {
  const user = session.me?.user
  return !!user && walletOrderResource(resource.value) && !orderJournalError.value && !pendingOrder(row) &&
    approvingOrder.value !== row.id && walletOrderActionAllowed(row, user.id, user.platform_role, walletSingleOperator.value, action)
}

function openTermination(row: Row, action: WalletOrderAction) {
  const kind = resource.value
  if (!walletOrderResource(kind) || !canTerminate(row, action) || terminationBusy.value) return
  terminationTarget.value = { row, resource: kind, action }
  terminationReason.value = ''; terminationError.value = ''; terminationOpen.value = true
}

function openTerminationRetry(pending: WalletOrderPending) {
  const kind = resource.value
  if (!walletOrderResource(kind) || pending.operation_id !== terminationRetry.value || terminationBusy.value) return
  terminationTarget.value = {
    row: { id: pending.target_id }, resource: kind, action: pending.kind.endsWith('.reject') ? 'reject' : 'withdraw', original: pending,
  }
  terminationReason.value = ''; terminationError.value = ''; terminationOpen.value = true
}

async function finishTermination(pending: WalletOrderPending, receipt: unknown, actor: string, active: () => boolean) {
  const terminal = verifyWalletOrderReceipt(receipt, pending, actor)
  if (await walletOrderReasonDigest(pending.operation_id, terminal.terminal_reason) !== pending.reason_digest) throw new Error('单据终止回执与原原因不符。')
  lifecycleJournal.finish(actor, 'platform', pending)
  if (!active()) return
  rows.value = rows.value.map(row => row.id === terminal.id ? { ...row, ...terminal } : row)
  if (detailRow.value?.id === terminal.id) detailRow.value = { ...detailRow.value, ...terminal }
  loadOrderJournal()
  terminationOpen.value = false; terminationTarget.value = null; terminationReason.value = ''; terminationRetry.value = ''
  ElMessage.success(terminal.state === 'rejected' ? '单据已拒绝。' : '单据已撤销。')
  void load()
}

async function submitTermination() {
  const target = terminationTarget.value, actor = session.me?.user.id
  if (!target || !actor || target.resource !== resource.value || terminationBusy.value || orderJournalError.value) return
  const original = target.original
  if (original ? original.operation_id !== terminationRetry.value : !canTerminate(target.row, target.action)) return
  let body: { reason: string }
  try { body = walletOrderActionBody(terminationReason.value) }
  catch { terminationError.value = '填写 1 至 200 字节的终止原因，使用单行文字。'; return }
  const ticket = listScope.ticket('termination'), active = () => listScope.accepts(ticket)
  let pending: WalletOrderPending | undefined
  terminationBusy.value = true; terminationError.value = ''; terminationReadError.value = ''
  try {
    const operationID = original?.operation_id ?? newOperationKey()
    const reasonDigest = await walletOrderReasonDigest(operationID, body.reason)
    if (!active()) return
    if (original && reasonDigest !== original.reason_digest) {
      terminationError.value = '终止原因须与原提交一致。'
      return
    }
    const command: WalletOrderPending = original ?? {
      kind: `${target.resource}.${target.action}`, target_id: String(target.row.id), operation_id: operationID,
      tenant_id: String(target.row.tenant_id), reason_digest: reasonDigest,
    }
    if (!original) lifecycleJournal.begin(actor, 'platform', command)
    pending = command
    loadOrderJournal()
    const response = await commerceDeadline(request<unknown>(walletOrderPaths(pending).submit, 'POST', body, pending.operation_id, active))
    await finishTermination(pending, response.data, actor, active)
  } catch (e) {
    if (pending && !original && !unknownCommerceWrite(e)) {
      try { lifecycleJournal.finish(actor, 'platform', pending); pending = undefined }
      catch { if (active()) orderJournalError.value = '无法清除待核查的财务操作记录，请查询原终止回执。' }
    }
    if (active()) {
      if (pending && unknownCommerceWrite(e)) {
        terminationOpen.value = false
        terminationReason.value = ''
        terminationRetry.value = ''
        terminationReadError.value = '终止结果待核查，请查询原终止回执。'
      } else {
        loadOrderJournal()
        terminationError.value = errorText(e)
      }
    }
  } finally { if (active()) terminationBusy.value = false }
}

async function readTermination(pending: WalletOrderPending) {
  const actor = session.me?.user.id
  if (!actor || terminationBusy.value || !pendingOrders.value.some(item => item.operation_id === pending.operation_id)) return
  const ticket = listScope.ticket('termination'), active = () => listScope.accepts(ticket)
  terminationBusy.value = true; terminationReadError.value = ''; terminationRetry.value = ''
  try {
    const response = await request<unknown>(walletOrderPaths(pending).read, 'GET', undefined, pending.operation_id, active)
    await finishTermination(pending, response.data, actor, active)
  } catch (e) {
    if (active()) {
      if (e instanceof ApiError && e.status === 404 && e.code === 'not_found') {
        terminationRetry.value = pending.operation_id
        terminationReadError.value = '暂未查到原终止回执。可用原终止原因重试。'
      } else {
        terminationReadError.value = errorText(e)
      }
    }
  }
  finally { if (active()) terminationBusy.value = false }
}
function editGrant(row: Row) {
  if (!isAdmin.value) return
  if (!Array.isArray(row.model_ids) || !Array.isArray(row.allowed_regions) || ![...row.model_ids, ...row.allowed_regions].every(value => typeof value === 'string')) {
    ElMessage.error('客户授权读取不完整，请刷新后再试。')
    return
  }
  const modelIDs = row.model_ids as string[]
  const regions = row.allowed_regions as string[]
  const regionOptions = [
    { value: 'global', label: 'global（精确标签）' },
    { value: '*', label: '*（全部地域）' },
    ...[...new Set(regions)].filter(tag => tag !== 'global' && tag !== '*').map(tag => ({ value: tag, label: tag || '历史空标签' })),
  ]
  openForm('客户模型与地域授权', [
    { key: 'model_ids', title: '授权模型', kind: 'multi', source: 'models', hint: '空集合拒绝所有模型。收回授权会阻止后续派发。' },
    { key: 'allowed_regions', title: '允许地域', kind: 'multi', allowCreate: true, options: regionOptions, placeholder: '选择地域，或输入精确标签并按回车', hint: '标签须与渠道地域完全一致。* 须单独填写。清空后拒绝所有地域。调用仍须满足 API 密钥的地域限制。' },
  ], `/platform/tenants/${encodeURIComponent(String(row.id))}`, 'PATCH', { model_ids: [...modelIDs], allowed_regions: [...regions] })
  originalTenantGrant.value = { model_ids: [...modelIDs], allowed_regions: [...regions] }
}
async function loadMembers(row: Row) {
  if (!isAdmin.value || resource.value !== 'tenants') return
  const ticket = listScope.ticket('members')
  if (memberTenant.value?.id !== row.id) members.value = []
  memberTenant.value = row; membersOpen.value = true; membersBusy.value = true; membersError.value = ''
  try {
    const response = await request<Row[]>(`/platform/tenants/${encodeURIComponent(String(row.id))}/members`)
    if (listScope.accepts(ticket)) members.value = response.data || []
  } catch (e) { if (listScope.accepts(ticket)) membersError.value = errorText(e) }
  finally { if (listScope.accepts(ticket)) membersBusy.value = false }
}
const memberFields: Field[] = [
  { key: 'role', title: '角色', kind: 'select', required: true, initial: 'member', options: [{ label: '所有者', value: 'owner' }, { label: '成员', value: 'member' }, { label: '账单查看者', value: 'billing_viewer' }] },
  { key: 'allow_all_models', title: '允许全部租户已授权模型', kind: 'check', initial: false },
  { key: 'model_ids', title: '指定模型', kind: 'multi', source: 'models', initial: [], hint: '未勾选全部且指定模型为空时，无模型调用权限。' },
]
function createMember(mode: MemberAccountMode) {
  if (!memberTenant.value || !isAdmin.value) return
  const email: Field = { key: 'email', title: '成员邮箱', required: true }
  const inputFields = [email]
  if (mode === 'existing') {
    email.hint = '填写成员已注册的邮箱。成员继续使用原账号登录。'
  } else {
    inputFields.push({ key: 'password', title: '新成员初始密码', kind: 'password', required: true, hint: '12 至 72 字节。仅在邮箱尚无账号时用于创建账号，请通过安全渠道单独交付。' })
  }
  const title = mode === 'existing' ? '关联已有账号' : '添加新账号'
  openForm(title, [...inputFields, ...memberFields], `/platform/tenants/${encodeURIComponent(String(memberTenant.value.id))}/members`)
  memberAccountMode.value = mode
}
function editMember(row: Row) {
  if (!memberTenant.value || !isAdmin.value) return
  const fs = memberFields.concat({ key: 'status', title: '成员状态', kind: 'select', initial: 'active', options: [{ label: '启用', value: 'active' }, { label: '停用', value: 'suspended' }] })
  openForm('修改成员权限', fs, `/platform/tenants/${encodeURIComponent(String(memberTenant.value.id))}/members/${encodeURIComponent(String(row.user_id || row.id))}`, 'PATCH', { role: String(row.role), status: String(row.status), allow_all_models: !!row.allow_all_models, model_ids: (row.model_ids || []) as string[] })
}
function canEditRoute(row: Row) {
  return resource.value === 'catalog' && canReadPlatformHistory.value && isAdmin.value && row.service_offer_managed === false
}
function editRoute(row: Row) {
  if (!canEditRoute(row)) return
  gatewayDraft.value = null; routeModel.value = row; routeOpen.value = true
}
function showRouteHistory(row: Row) {
  if (resource.value !== 'catalog' || !canReadPlatformHistory.value) return
  historyModel.value = row; historyOpen.value = true
}
function editPublication(row: Row) { if (isAdmin.value) { publicationModel.value = { id: String(row.id), public_name: String(row.public_name) }; publicationOpen.value = true } }
function editAliases(row: Row) { if (isAdmin.value) { aliasModel.value = { id: String(row.id), public_name: String(row.public_name) }; aliasOpen.value = true } }
function rowPublicationLabel(row: Row) { return typeof row.public_visible === 'boolean' ? publicationLabel({ enabled: row.enabled === true, public_visible: row.public_visible }) : '查看公开设置' }
function canReconciliationAction(row: Row, action: 'release' | 'settle' | 'approve') {
  if (!reconciliationView.value || !reconciliationAllowed.value || loading.value || error.value || reconciliationApproving.value) return false
  const current = rows.value.find(item => item.id === row.id)
  return !!current && reconciliationActions(current, session.me?.user.platform_role, session.me?.user.id)[action]
}
function resolve(row: Row, action: 'release' | 'settle') {
  if (!canReconciliationAction(row, action)) return
  const fs: Field[] = [{ key: 'reason', title: '处理理由', kind: 'textarea', required: true }]
  if (action === 'settle') {
    const schemaID = String(row.schema_id || '')
    reconciliationSchemaID.value = schemaID
    const initial = JSON.stringify({ schema_id: schemaID, version: '1', side: 'retail', quantities: [{ dimension: 'text_input_token', unit: 'token', quantity: '0' }, { dimension: 'text_output_token', unit: 'token', quantity: '0' }] }, null, 2)
    fs.push({ key: 'retail_quantities', title: '可信最终 retail 用量向量', kind: 'textarea', required: true, initial, hint: '必须完整填写当前请求 schema 的 QuantitiesWire；数量使用十进制字符串。不得填写 input_tokens/output_tokens 或估算值。' }, { key: 'evidence_ref', title: '可信用量证据引用', required: true, hint: '不得以估算、临时累计量或最大预占代替最终量。' })
  }
  if (action === 'release') reconciliationSchemaID.value = ''
  fs.push({ key: 'action', title: '处理方式', kind: 'select', required: true, initial: action, options: [{ label: action === 'release' ? '释放客户冻结' : '提交收费复核', value: action }] })
  openForm(action === 'release' ? '释放冻结' : '提交有证据收费', fs, `/platform/reconciliations/${encodeURIComponent(String(row.id))}/resolve`)
  reconciliationForm.value = { id: row.id, action }
}
function showDetail(row: Row) { detailRow.value = row; detailOpen.value = true }
function formatDetail(value: unknown): string { return typeof value === 'object' ? JSON.stringify(value, null, 2) : String(value ?? '—') }
async function next() { const page = nextCursor.value; cursors.value.push(page); await load(page) }
async function previous() { cursors.value.pop(); await load() }
const reconciliationAccess = computed(() => reconciliationView.value && reconciliationAllowed.value)
watch([resource, platformContext, reconciliationRoute, reconciliationAccess], () => {
  listScope.reset(); clearChannelSelection(); operationsOpen.value = false; discoveryOpen.value = false; discoveryChannel.value = null; releaseOpen.value = false; releaseChannel.value = null; releaseModel.value = null; credentialOpen.value = false; credentialChannel.value = null; routeOpen.value = false; routeModel.value = null; historyOpen.value = false; historyModel.value = null; publicationOpen.value = false; publicationModel.value = null; aliasOpen.value = false; aliasModel.value = null; costOpen.value = false
  if (reconciliationForm.value) saving.value = false
  dialog.value = false; values.value = {}
  reconciliationForm.value = null; reconciliationApproving.value = false; reconciliationSchemaID.value = ''
  rows.value = []; search.value = ''; cursors.value = []; nextCursor.value = ''
  lookups.value = { tenants: [], models: [], channels: [] }
  void load(); void lookup(); void loadWalletOperator()
}, { flush: 'sync' })
watch([resource, platformContext], () => { gatewayOpen.value = false; existingGateway.value = null; gatewayDraft.value = null }, { flush: 'sync' })
watch([resource, platformContext, canReadPlatformHistory], () => {
  impactTarget.value = null
  gatewayConfigTarget.value = null
  probeHistoryOpen.value = false; probeHistoryTarget.value = null
  channelHistoryOpen.value = false; channelHistoryTarget.value = null
}, { flush: 'sync' })
watch([resource, platformContext], () => { roleEditorOpen.value = false; roleTarget.value = null }, { flush: 'sync' })
watch([resource, platformContext], () => {
  membersOpen.value = false
  memberTenant.value = null
  members.value = []
  membersBusy.value = false
  membersError.value = ''
}, { flush: 'sync' })
watch([resource, platformContext], () => {
  terminationOpen.value = false; terminationBusy.value = false; terminationTarget.value = null
  terminationReason.value = ''; terminationError.value = ''; terminationReadError.value = ''; terminationRetry.value = ''; approvingOrder.value = null
  detailOpen.value = false; detailRow.value = null
  loadOrderJournal()
}, { immediate: true, flush: 'sync' })
onMounted(() => { void load(); void lookup(); void loadWalletOperator() })
onBeforeUnmount(() => listScope.reset())
</script>

<template>
  <template v-if="config">
    <PageHeader :eyebrow="config.eyebrow" :title="config.title" :description="config.description">
      <el-button :icon="Refresh" :loading="loading" @click="load(); loadWalletOperator()">刷新</el-button>
      <el-button v-if="(config.fields || resource === 'cost-versions' || resource === 'prices') && (config.finance ? canCreateCurrentFinance : isAdmin)" :type="resource === 'channels' ? 'default' : 'primary'" :icon="Plus" @click="create">{{ config.createTitle }}</el-button>
      <el-button v-if="resource === 'channels' && isAdmin" type="primary" :icon="Plus" @click="openGateway()">接入上游网关</el-button>
    </PageHeader>
    <ErrorNotice :message="error" @retry="load()" />
    <el-alert v-if="orderJournalError || terminationReadError" :title="orderJournalError || terminationReadError" type="warning" :closable="false" show-icon />
    <section v-if="pendingOrders.length" class="panel">
      <div v-for="pending in pendingOrders" :key="pending.operation_id" class="panel-header">
        <div>待核查单据 <span class="mono">{{ pending.target_id }}</span></div>
        <div>
          <el-button :loading="terminationBusy" @click="readTermination(pending)">查询原终止回执</el-button>
          <el-button v-if="terminationRetry === pending.operation_id" :disabled="terminationBusy" @click="openTerminationRetry(pending)">重试原终止</el-button>
        </div>
      </div>
    </section>
    <section v-if="reconciliationView && reconciliationAddress.kind !== 'list'" class="panel" data-testid="exact-reconciliation" aria-label="按请求精确核对">
      <div class="panel-header reconciliation-heading">
        <h2 class="panel-title">按请求精确核对</h2>
        <router-link to="/platform/reconciliations" class="reconciliation-list-link">查看完整列表</router-link>
      </div>
      <div v-if="reconciliationAllowed && reconciliationAddress.kind === 'exact'" class="panel-body">
        <dl class="detail-list exact-reconciliation-facts">
          <dt>请求 ID</dt><dd class="mono">{{ reconciliationAddress.target.request_id }}</dd>
          <dt>客户 ID</dt><dd class="mono">{{ reconciliationAddress.target.tenant_id }}</dd>
        </dl>
        <el-table v-if="!error" v-loading="loading" :data="rows" :show-header="false" row-key="id" aria-label="原收费核对单" :empty-text="loading ? '正在读取收费核对单' : '该请求在指定客户下没有收费核对单。'">
          <el-table-column><template #default="{ row }">
            <dl class="detail-list exact-reconciliation-facts">
              <dt>核对单 ID</dt><dd class="mono">{{ row.id }}</dd>
              <dt>核对状态</dt><dd>{{ reconciliationStateLabel(row.state) }}</dd>
              <dt>预占状态</dt><dd>{{ label(row.reservation_status) }}</dd>
              <dt>核对原因</dt><dd>{{ row.reason || '—' }}</dd>
              <dt>资金截止</dt><dd>{{ time(row.deadline) }}</dd>
            </dl>
            <ReconciliationActions :row="row" :disabled="loading || saving || reconciliationApproving" @settle="resolve(row, 'settle')" @release="resolve(row, 'release')" @approve="approve(row)" />
          </template></el-table-column>
        </el-table>
      </div>
    </section>
    <section v-else-if="!reconciliationView || reconciliationAllowed" class="panel"><div class="filters"><el-input v-model="search" placeholder="搜索当前页记录" :prefix-icon="Search" clearable /><span class="muted small-text">当前页 {{ rows.length }} 条</span><template v-if="resource === 'channels' && isAdmin"><span class="muted small-text">已选 {{ selectedChannelIDs.length }} 个（仅当前页）</span><el-button :disabled="loading || !selectedChannelIDs.length" @click="openChannelOperation('enable')">批量启用</el-button><el-button :disabled="loading || !selectedChannelIDs.length" @click="openChannelOperation('disable')">批量停用</el-button><el-button @click="openChannelOperationHistory">批量回执</el-button></template></div>
      <el-table ref="channelTable" v-loading="loading" :data="filtered" row-key="id" empty-text="暂无记录。完成相关业务操作后，数据将显示在这里。" @selection-change="channelSelectionChanged">
        <el-table-column v-if="resource === 'channels' && isAdmin" type="selection" width="44" :reserve-selection="false" :selectable="() => !loading" />
        <el-table-column v-for="column in config.columns" :key="column.key" :label="column.title" :width="column.width" :min-width="column.minWidth || 120"><template #default="{ row }"><span v-if="column.type === 'coin'">{{ coin(cell(row, column.key)) }}</span><span v-else-if="column.type === 'money'">{{ money(cell(row, column.key)) }}</span><span v-else-if="column.type === 'date'">{{ time(cell(row, column.key)) }}</span><el-tag v-else-if="column.type === 'status'" :type="tagType(cell(row, column.key))">{{ label(cell(row, column.key)) }}</el-tag><el-tag v-else-if="column.type === 'bool'" :type="cell(row, column.key) ? (column.key === 'quarantined' ? 'danger' : 'success') : 'info'">{{ cell(row, column.key) ? '是' : '否' }}</el-tag><span v-else-if="column.type === 'id'" class="mono" :title="String(cell(row, column.key) || '')">{{ shortId(cell(row, column.key)) }}</span><span v-else-if="column.type === 'integer'">{{ integer(cell(row, column.key)) }}</span><span v-else>{{ cell(row, column.key) ?? '—' }}</span></template></el-table-column>
        <el-table-column v-if="resource === 'catalog'" label="公开目录" min-width="180"><template #default="{ row }"><el-tag :type="row.public_visible === true && row.enabled === true ? 'success' : 'info'">{{ rowPublicationLabel(row) }}</el-tag></template></el-table-column>
        <el-table-column v-if="resource === 'channels'" label="渠道类型" min-width="150"><template #default="{ row }">{{ channelKindLabel(row.channel_kind) }}</template></el-table-column>
        <el-table-column v-if="reconciliationView" label="预占状态" min-width="120"><template #default="{ row }">{{ label(row.reservation_status) }}</template></el-table-column>
        <el-table-column label="操作" :width="resource === 'channels' ? 520 : resource === 'tenants' ? 350 : resource === 'catalog' ? (isAdmin ? 240 : 172) : resource === 'reconciliations' ? 225 : walletOrderResource(resource) ? 190 : resource === 'users' ? 150 : 100" fixed="right"><template #default="{ row }"><div class="list-action">
          <template v-if="resource === 'tenants'"><el-button v-if="isAdmin" link type="primary" @click="loadMembers(row)">成员</el-button><el-button v-if="isAdmin" link type="primary" @click="editGrant(row)">授权</el-button><router-link v-if="isAdmin || isFinance" :to="{ path: '/platform/price-groups', query: { tenant: String(row.id) } }" class="tenant-pricing-link">定价</router-link><router-link v-if="isAdmin || isFinance" :to="{ path: '/platform/periodic-budget', query: { tenant: String(row.id) } }" class="tenant-pricing-link">周期预算</router-link><el-button v-if="isAdmin" link :type="row.status === 'active' ? 'danger' : 'primary'" @click="toggle(row)">{{ row.status === 'active' ? '暂停' : '启用' }}</el-button></template>
          <template v-else-if="resource === 'users'">
            <el-button v-if="session.me?.user.platform_role === 'admin'" link type="primary" :disabled="loading" @click="editPlatformRole(row)">修改角色</el-button>
            <el-button link type="primary" @click="showDetail(row)">明细</el-button>
          </template>
          <template v-else-if="resource === 'channels'">
            <el-button v-if="isAdmin" link type="primary" @click="editChannel(row)">更新</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="showChannelRelease(row)">资格证据</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="manageCredentials(row)">凭据池</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="probe(row)">探测</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="discoverModels(row)">发现模型</el-button>
            <el-button v-if="isAdmin && gatewayKind(row.channel_kind)" link type="primary" @click="openGateway(row)">接入试调</el-button>
            <el-button v-if="canReadPlatformHistory && externalProbeHistoryChannel(row)" link type="primary" @click="openProbeHistory(row)">试调历史</el-button>
            <el-button v-if="canReadPlatformHistory" link type="primary" @click="openChannelHistory(row)">调用记录</el-button>
            <el-button v-if="canReadPlatformHistory" link type="primary" @click="openVersionImpact(row)">版本对比</el-button>
            <el-button v-if="canReadPlatformHistory && gatewayConfigKind(row.channel_kind) && externalProbeHistoryChannel(row)" link type="primary" @click="openGatewayConfig(row)">网关配置</el-button>
            <el-button v-if="isAdmin" link :type="row.enabled ? 'danger' : 'primary'" @click="toggle(row)">{{ row.enabled ? '停用' : '启用' }}</el-button>
          </template>
          <template v-else-if="resource === 'catalog'">
            <el-button v-if="isAdmin" link type="primary" :data-route-edit="row.id" :disabled="!canEditRoute(row)" @click="editRoute(row)">路由</el-button>
            <el-button v-if="canReadPlatformHistory" link type="primary" :data-route-history="row.id" @click="showRouteHistory(row)">历史</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="showModelRelease(row)">资格证据</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="editAliases(row)">别名</el-button>
            <el-button v-if="isAdmin" link type="primary" @click="editPublication(row)">公开设置</el-button>
            <el-button v-if="isAdmin" link :type="row.enabled ? 'danger' : 'primary'" @click="toggle(row)">{{ row.enabled ? '停用' : '启用' }}</el-button>
            <span v-if="row.service_offer_managed === true" data-testid="route-catalog-managed" class="field-hint">路由由商品发布流程管理</span>
          </template>
          <template v-else-if="resource === 'wallet-requests'"><el-button v-if="row.state === 'open' && canCreateWalletFinance" link type="warning" @click="rejectWalletRequest(row)">拒绝并关闭</el-button><el-button link type="primary" @click="showDetail(row)">明细</el-button></template>
          <template v-else-if="walletOrderResource(resource)">
            <span v-if="pendingOrder(row)" class="muted small-text">待核查</span>
            <el-button v-else-if="canApprove(row)" link type="primary" @click="approve(row)">{{ resource === 'refunds' ? '批准退款' : '审批入账' }}</el-button>
            <el-button v-if="canTerminate(row, 'reject')" link type="danger" :disabled="terminationBusy" @click="openTermination(row, 'reject')">拒绝</el-button>
            <el-button v-if="canTerminate(row, 'withdraw')" link type="warning" :disabled="terminationBusy" @click="openTermination(row, 'withdraw')">撤销</el-button>
            <el-button link type="primary" @click="showDetail(row)">明细</el-button>
          </template>
          <ReconciliationActions v-else-if="reconciliationView" :row="row" :disabled="loading || saving || !!error || reconciliationApproving" @settle="resolve(row, 'settle')" @release="resolve(row, 'release')" @approve="approve(row)" />
          <el-button v-else link type="primary" @click="showDetail(row)">明细</el-button>
        </div></template></el-table-column>
      </el-table><div class="table-footer"><span>仅展示当前角色获授权的记录</span><div><el-button size="small" :disabled="!cursors.length || loading" @click="previous">上一页</el-button><el-button size="small" :disabled="!nextCursor || loading" @click="next">下一页</el-button></div></div>
    </section><p v-if="config.note" class="section-note"><el-icon><InfoFilled /></el-icon>{{ config.note }}</p>
  </template>
  <el-empty v-else description="没有这个管理页面" />
  <PlatformRoleEditor v-if="resource === 'users'" v-model="roleEditorOpen" :account="roleTarget" :refresh-users="refreshPlatformUsers" />
  <RouteEditor v-model="routeOpen" :model="routeModel" :gateway-draft="gatewayDraft" @saved="load()" />
  <RouteRevisions v-model="historyOpen" :model="historyModel" @saved="load()" />
  <ModelAliases v-model="aliasOpen" :model="aliasModel" />
  <ModelPublicationEditor v-model="publicationOpen" :model="publicationModel" @saved="load()" />
  <CostEditor v-model="costOpen" @saved="load()" />
  <PricingWriter v-model="priceOpen" kind="default_price.publish" @changed="load()" />
  <ChannelDiscovery v-model="discoveryOpen" :channel="discoveryChannel" />
  <GatewayOnboarding v-if="resource === 'channels' && isAdmin" v-model="gatewayOpen" :existing="existingGateway" @changed="load('')" @review="reviewGatewayDraft" />
  <ChannelVersionImpact v-if="impactTarget && canReadPlatformHistory" :channel="impactTarget" :external="impactTarget.external" @close="impactTarget = null" @history="openVersionHistory" />
  <GatewayConfig v-if="gatewayConfigTarget && canReadPlatformHistory" :channel="gatewayConfigTarget" @close="gatewayConfigTarget = null" />
  <GatewayProbeHistory v-if="resource === 'channels' && canReadPlatformHistory" v-model="probeHistoryOpen" :channel="probeHistoryTarget" />
  <ChannelRequestHistory v-if="resource === 'channels' && canReadPlatformHistory" v-model="channelHistoryOpen" :channel="channelHistoryTarget" />
  <ReleaseQualification v-model="releaseOpen" :channel="releaseChannel" :model="releaseModel" />
  <CredentialPool v-model="credentialOpen" :channel="credentialChannel" @saved="load()" />
  <ChannelOperations v-model="operationsOpen" :mode="operationsMode" :action="operationsAction" :targets="operationsTargets" :selection-epoch="selectionEpoch" :names="operationsNames" @applied="channelOperationApplied" />

  <el-dialog v-model="terminationOpen" :title="terminationTarget?.action === 'reject' ? '拒绝待审批单据' : '撤销待审批单据'" width="min(540px, calc(100vw - 24px))" data-testid="pending-order-termination-dialog" destroy-on-close :close-on-click-modal="false" :close-on-press-escape="!terminationBusy" :show-close="!terminationBusy">
    <p class="dialog-description">单据 <span class="mono">{{ terminationTarget?.row.business_ref || terminationTarget?.row.id }}</span> 终止后将停止审批，钱包余额维持原值。</p>
    <p v-if="terminationTarget?.resource === 'credits'" class="field-hint">已关联的充值申请将同时关闭。</p>
    <el-alert v-if="terminationError" :title="terminationError" type="error" :closable="false" show-icon />
    <el-form label-position="top" @submit.prevent="submitTermination">
      <el-form-item label="终止原因" required>
        <el-input v-model="terminationReason" type="textarea" :rows="2" aria-label="终止原因" :disabled="terminationBusy" maxlength="200" />
        <div class="field-hint">{{ terminationTarget?.original ? '填写与原提交一致的终止原因。' : '填写 1 至 200 字节的单行原因，供审计使用。' }}</div>
      </el-form-item>
    </el-form>
    <template #footer>
      <el-button :disabled="terminationBusy" @click="terminationOpen = false">取消</el-button>
      <el-button type="danger" :loading="terminationBusy" :disabled="!terminationReason.trim() || !!orderJournalError" @click="submitTermination">{{ terminationTarget?.action === 'reject' ? '确认拒绝' : '确认撤销' }}</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="dialog" :title="dialogTitle" :width="reconciliationView ? 'min(570px, calc(100vw - 24px))' : '570px'" :data-testid="reconciliationView ? 'reconciliation-resolve-dialog' : undefined" destroy-on-close :close-on-click-modal="false" @close="values = {}"><p class="dialog-description">请核对内容后提交。涉及敏感操作时，服务端会要求近期身份再认证。</p><el-alert v-if="formError" :title="formError" type="error" :closable="false" style="margin-bottom:20px" />
    <el-alert v-if="inputOnlyModel" title="仅输入计费：输出上限和默认输出固定为 0，工具与 SSE 关闭。发布前须核实供应商对整个请求的聚合输入硬上界及可信 usage 合同。" type="info" :closable="false" style="margin-bottom:20px" />
    <el-alert v-if="geminiModel" title="Gemini 当前仅支持无状态纯文本 JSON / SSE，函数工具固定关闭。渠道基础 URL 使用供应商的版本路径，如 /v1beta。" type="info" :closable="false" style="margin-bottom:20px" />
    <el-form label-position="top" @submit.prevent="save"><el-form-item v-for="field in visibleFields" :key="field.key" :label="field.title" :required="field.required">
      <el-checkbox v-if="field.kind === 'check'" v-model="values[field.key]">{{ field.title }}</el-checkbox>
      <el-select v-else-if="field.kind === 'select' || field.kind === 'multi'" v-model="values[field.key]" :multiple="field.kind === 'multi'" filterable :allow-create="field.allowCreate" :default-first-option="field.allowCreate" :placeholder="field.placeholder || '请选择'" style="width:100%"><el-option v-for="option in options(field)" :key="option.value" :label="option.label" :value="option.value" /></el-select>
      <el-input-number v-else-if="field.kind === 'integer'" v-model="values[field.key]" :min="field.min" :step="1" :precision="0" :placeholder="field.placeholder" controls-position="right" style="width:100%" />
      <el-input v-else-if="field.kind === 'textarea'" v-model="values[field.key]" type="textarea" :rows="3" :aria-label="reconciliationView ? field.title : undefined" :placeholder="field.placeholder" maxlength="2000" />
      <el-input v-else v-model="values[field.key]" :type="field.kind === 'password' ? 'password' : field.kind === 'date' ? 'datetime-local' : 'text'" :show-password="field.kind === 'password'" :autocomplete="field.kind === 'password' ? 'new-password' : 'off'" :placeholder="field.placeholder || (field.kind === 'money' ? '0.000000' : '')" :maxlength="field.kind === 'password' ? 256 : 1000" />
      <div v-if="field.hint" class="field-hint">{{ field.hint }}</div>
    </el-form-item></el-form><template #footer><el-button @click="dialog = false">取消</el-button><el-button type="primary" :loading="saving" @click="save">确认提交</el-button></template>
  </el-dialog>
  <el-dialog v-model="membersOpen" :title="`${memberTenant?.name || ''} · 成员`" width="850px" destroy-on-close>
    <div class="page-actions" style="justify-content:flex-end;margin-bottom:15px">
      <el-button @click="createMember('existing')">关联已有账号</el-button>
      <el-button type="primary" :icon="Plus" @click="createMember('new')">添加新账号</el-button>
    </div>
    <ErrorNotice :message="membersError" @retry="memberTenant && loadMembers(memberTenant)" /><el-table v-loading="membersBusy" :data="members" empty-text="暂无成员"><el-table-column prop="email" label="邮箱" min-width="220" /><el-table-column label="角色" min-width="130"><template #default="{ row }">{{ label(row.role) }}</template></el-table-column><el-table-column label="状态" width="100"><template #default="{ row }"><el-tag :type="tagType(row.status)">{{ label(row.status) }}</el-tag></template></el-table-column><el-table-column label="操作" width="100"><template #default="{ row }"><el-button link type="primary" @click="editMember(row)">权限</el-button></template></el-table-column></el-table>
  </el-dialog>
  <el-dialog v-model="detailOpen" title="业务明细" width="650px" destroy-on-close><dl v-if="detailRow" class="detail-list"><template v-for="[key, value] in detailFields" :key="key"><dt>{{ detailLabels[key] || key }}</dt><dd :class="{ mono: typeof value !== 'object' }"><pre v-if="typeof value === 'object'" class="code-block" style="font-size:10px">{{ formatDetail(value) }}</pre><span v-else>{{ key === 'terminal_at' ? time(value) : formatDetail(value) }}</span></dd></template></dl></el-dialog>
</template>

<style scoped>
.reconciliation-heading { flex-wrap: wrap; }
.reconciliation-list-link { color: var(--el-color-primary); font-size: 13px; font-weight: 500; }
.exact-reconciliation-facts { gap: 10px 12px; margin-bottom: 16px; grid-template-columns: minmax(75px, 110px) minmax(0, 1fr); }
</style>
