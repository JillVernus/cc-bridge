<template>
  <div class="credit-history d-flex flex-column ga-4">
    <v-card variant="outlined" class="pa-4">
      <div class="d-flex align-center justify-space-between flex-wrap ga-3">
        <div class="d-flex align-center ga-3">
          <v-avatar color="primary" variant="tonal" size="42">
            <v-icon>mdi-wallet-outline</v-icon>
          </v-avatar>
          <div>
            <div class="text-caption text-medium-emphasis">{{ t('credits.balance') }}</div>
            <div class="text-h5 font-weight-semibold">{{ balanceText }}</div>
          </div>
        </div>
        <v-btn variant="tonal" color="primary" prepend-icon="mdi-refresh" :loading="loading" @click="loadData">
          {{ t('common.refresh') }}
        </v-btn>
      </div>
    </v-card>

    <v-card variant="outlined" class="pa-3">
      <div class="d-flex align-center flex-wrap ga-3">
        <v-btn-toggle v-model="selectedType" mandatory density="compact" variant="outlined" divided>
          <v-btn value="all" size="small">All</v-btn>
          <v-btn value="grant" size="small">
            <v-icon start size="16">mdi-cash-plus</v-icon>
            Grant
          </v-btn>
          <v-btn value="debit" size="small">
            <v-icon start size="16">mdi-cash-minus</v-icon>
            Debit
          </v-btn>
        </v-btn-toggle>

        <v-select
          v-if="isAdminUser && userOptions.length > 1"
          v-model="selectedUserId"
          :items="userOptions"
          item-title="title"
          item-value="value"
          label="User"
          density="compact"
          variant="outlined"
          hide-details
          class="user-filter"
        />
      </div>
    </v-card>

    <v-alert v-if="error" type="error" variant="tonal" density="compact">
      {{ error }}
    </v-alert>

    <v-card variant="outlined">
      <v-data-table
        :headers="headers"
        :items="displayedTransactions"
        :loading="loading"
        :items-per-page="25"
        item-value="id"
        density="compact"
      >
        <template #item.type="{ item }">
          <v-tooltip
            v-if="item.type === 'grant' && (item.actorUsername || item.actorUserId || item.remark)"
            location="top"
          >
            <template #activator="{ props: tooltipProps }">
              <v-chip v-bind="tooltipProps" color="success" size="small" variant="tonal">
                <v-icon start size="14">mdi-cash-plus</v-icon>
                Grant
              </v-chip>
            </template>
            <div class="grant-tooltip">
              <div v-if="item.actorUsername || item.actorUserId">
                Admin: {{ item.actorUsername || item.actorUserId }}
              </div>
              <div v-if="item.remark">Remark: {{ item.remark }}</div>
            </div>
          </v-tooltip>
          <v-chip v-else :color="item.type === 'grant' ? 'success' : 'error'" size="small" variant="tonal">
            <v-icon start size="14">{{ item.type === 'grant' ? 'mdi-cash-plus' : 'mdi-cash-minus' }}</v-icon>
            {{ item.type === 'grant' ? 'Grant' : 'Debit' }}
          </v-chip>
        </template>

        <template #item.user="{ item }">
          <v-chip size="small" variant="tonal">
            {{ item.username || item.userId }}
          </v-chip>
        </template>

        <template #item.createdAt="{ item }">
          {{ formatDate(resolveCreditTransactionTimestamp(item)) }}
        </template>

        <template #item.sourceRequestLogId="{ item }">
          <v-tooltip v-if="item.sourceRequestLogId" location="top" max-width="520">
            <template #activator="{ props: tooltipProps }">
              <span v-bind="tooltipProps" class="request-id">{{ item.sourceRequestLogId }}</span>
            </template>
            <span class="request-id-tooltip">{{ item.sourceRequestLogId }}</span>
          </v-tooltip>
          <span v-else>-</span>
        </template>

        <template #item.model="{ item }">
          <span class="model-cell">{{ item.model || '-' }}</span>
        </template>

        <template #item.tokens="{ item }">
          <v-tooltip v-if="formatCreditHistoryTokens(item) !== '-'" location="top" max-width="300">
            <template #activator="{ props: tooltipProps }">
              <span v-bind="tooltipProps" class="tokens-cell">{{ formatCreditHistoryTokens(item) }}</span>
            </template>
            <div class="tokens-tooltip">
              <div class="tooltip-row">
                <span class="tooltip-label">Input:</span>
                <span>{{ formatNumber(item.inputTokens) }}</span>
              </div>
              <div class="tooltip-row">
                <span class="tooltip-label">Output:</span>
                <span>{{ formatNumber(item.outputTokens) }}</span>
              </div>
              <div v-if="item.cacheCreationInputTokens" class="tooltip-row">
                <span class="tooltip-label">Cache Create:</span>
                <span>{{ formatNumber(item.cacheCreationInputTokens) }}</span>
              </div>
              <div v-if="item.cacheReadInputTokens" class="tooltip-row">
                <span class="tooltip-label">Cache Hit:</span>
                <span>{{ formatNumber(item.cacheReadInputTokens) }}</span>
              </div>
            </div>
          </v-tooltip>
          <span v-else>-</span>
        </template>

        <template #item.amount="{ item }">
          <v-tooltip v-if="item.type === 'debit' && hasCreditCostBreakdown(item)" location="top" max-width="300">
            <template #activator="{ props: tooltipProps }">
              <span v-bind="tooltipProps" class="text-error amount-with-tooltip">
                {{ formatSignedAmount(item) }}
                <span v-if="item.pricedByTargetModel" class="priced-by-target-badge" title="Priced by target model"
                  >T</span
                >
              </span>
            </template>
            <div class="cost-breakdown-tooltip">
              <div class="cost-breakdown-title">Cost Breakdown</div>
              <div v-if="item.pricedByTargetModel" class="cost-breakdown-row cost-note">
                <span class="cost-label">Priced by target model</span>
              </div>
              <div v-if="item.inputCost" class="cost-breakdown-row">
                <span class="cost-label">Input:</span>
                <span class="cost-value">{{ formatDetailedCredit(item.inputCost) }}</span>
              </div>
              <div v-if="item.outputCost" class="cost-breakdown-row">
                <span class="cost-label">Output:</span>
                <span class="cost-value">{{ formatDetailedCredit(item.outputCost) }}</span>
              </div>
              <div v-if="item.cacheCreationCost" class="cost-breakdown-row">
                <span class="cost-label">Cache Create:</span>
                <span class="cost-value">{{ formatDetailedCredit(item.cacheCreationCost) }}</span>
              </div>
              <div v-if="item.cacheReadCost" class="cost-breakdown-row">
                <span class="cost-label">Cache Hit:</span>
                <span class="cost-value">{{ formatDetailedCredit(item.cacheReadCost) }}</span>
              </div>
              <div class="cost-breakdown-total">
                <span class="cost-label">Total:</span>
                <span class="cost-value">{{ formatDetailedCredit(item.amount) }}</span>
              </div>
            </div>
          </v-tooltip>
          <span v-else :class="item.type === 'grant' ? 'text-success' : 'text-error'">
            {{ formatSignedAmount(item) }}
          </span>
        </template>

        <template #item.balanceAfter="{ item }">
          {{ formatCredit(item.balanceAfter) }}
        </template>

        <template #no-data>
          <div class="pa-6 text-center text-medium-emphasis">No credit transactions</div>
        </template>
      </v-data-table>
    </v-card>
  </div>
</template>

<script lang="ts">
export type CreditHistoryTransactionType = 'grant' | 'debit'
export type TransactionTypeFilter = 'all' | CreditHistoryTransactionType

export interface CreditHistoryFilterState {
  isAdminUser: boolean
  selectedType: TransactionTypeFilter
  selectedUserId: string
}

export interface CreditHistoryTimestampSource {
  requestTime?: string
  createdAt?: string
}

export interface CreditHistorySpendFields {
  inputTokens?: number
  outputTokens?: number
  cacheCreationInputTokens?: number
  cacheReadInputTokens?: number
  inputCost?: number
  outputCost?: number
  cacheCreationCost?: number
  cacheReadCost?: number
}

export interface CreditHistoryTransactionListRequest {
  filter: ReturnType<typeof buildCreditTransactionFilter>
}

export const CREDIT_TRANSACTION_LIMIT = 100

export const buildCreditTransactionFilter = ({
  isAdminUser,
  selectedType,
  selectedUserId
}: CreditHistoryFilterState) => {
  const filter: { userId?: string; type?: CreditHistoryTransactionType; limit: number } = {
    limit: CREDIT_TRANSACTION_LIMIT
  }
  if (selectedType !== 'all') {
    filter.type = selectedType
  }
  if (isAdminUser && selectedUserId !== 'all') {
    filter.userId = selectedUserId
  }
  return filter
}

export const buildCreditTransactionListRequest = (state: CreditHistoryFilterState) => ({
  filter: buildCreditTransactionFilter(state)
})

export const usableCreditTimestamp = (value?: string) => {
  if (!value) return undefined
  const date = new Date(value)
  if (Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1) return undefined
  return value
}

export const resolveCreditTransactionTimestamp = ({ requestTime, createdAt }: CreditHistoryTimestampSource) =>
  usableCreditTimestamp(requestTime) || usableCreditTimestamp(createdAt)

export const formatCreditHistoryTokenNumber = (tokens?: number) => {
  const value = tokens ?? 0
  if (value >= 1000000) return (value / 1000000).toFixed(2) + 'M'
  if (value >= 1000) return (value / 1000).toFixed(2) + 'K'
  return String(value)
}

export const formatCreditHistoryTokens = (item: CreditHistorySpendFields) => {
  const parts: string[] = []
  if (item.inputTokens) parts.push(`${formatCreditHistoryTokenNumber(item.inputTokens)} ↑`)
  if (item.outputTokens) parts.push(`${formatCreditHistoryTokenNumber(item.outputTokens)} ↓`)
  if (item.cacheCreationInputTokens) parts.push(`${formatCreditHistoryTokenNumber(item.cacheCreationInputTokens)} +`)
  if (item.cacheReadInputTokens) parts.push(`${formatCreditHistoryTokenNumber(item.cacheReadInputTokens)} ⚡`)
  return parts.length ? parts.join(' / ') : '-'
}

export const hasCreditCostBreakdown = (item: CreditHistorySpendFields) =>
  !!(item.inputCost || item.outputCost || item.cacheCreationCost || item.cacheReadCost)
</script>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type CreditSummary, type CreditTransaction, type CurrentUser, type PortalUser } from '../services/api'

const props = defineProps<{ currentUser: CurrentUser | null }>()

const { t } = useI18n()

const loading = ref(false)
const error = ref('')
const summary = ref<CreditSummary | null>(null)
const transactions = ref<CreditTransaction[]>([])
const users = ref<PortalUser[]>([])
const selectedType = ref<TransactionTypeFilter>('all')
const selectedUserId = ref('all')
let transactionLoadGeneration = 0

const isAdminUser = computed(() => props.currentUser?.role === 'admin')

const creditFormatter = new Intl.NumberFormat(undefined, {
  minimumFractionDigits: 2,
  maximumFractionDigits: 2
})

const headers = computed(() => [
  { title: 'Type', key: 'type', sortable: true },
  ...(isAdminUser.value ? [{ title: 'User', key: 'user', sortable: true }] : []),
  { title: 'Time', key: 'createdAt', sortable: true },
  { title: 'Request ID', key: 'sourceRequestLogId', sortable: false },
  { title: 'Model', key: 'model', sortable: true },
  { title: 'Tokens', key: 'tokens', sortable: false },
  { title: 'Amount', key: 'amount', sortable: true },
  { title: 'Remain Balance', key: 'balanceAfter', sortable: true }
])

const userOptions = computed(() => [
  { title: 'All users', value: 'all' },
  ...users.value.map(user => ({ title: user.username, value: user.id }))
])

const balanceText = computed(() => {
  if (isAdminUser.value || summary.value?.account.unlimited || props.currentUser?.creditUnlimited) {
    return t('credits.unlimited')
  }
  const balance = summary.value?.account.balance ?? props.currentUser?.creditBalance ?? 0
  return formatCredit(balance)
})

const displayedTransactions = computed(() => transactions.value)

const formatCredit = (value: number) => creditFormatter.format(value)

const formatDetailedCredit = (value: number) => `$${value.toFixed(6)}`

const formatSignedAmount = (transaction: CreditTransaction) => {
  const prefix = transaction.type === 'grant' ? '+' : '-'
  const amount = Math.abs(transaction.amount)
  return transaction.type === 'debit' ? `${prefix}${formatDetailedCredit(amount)}` : `${prefix}${formatCredit(amount)}`
}

const formatNumber = (value?: number) => {
  const n = value ?? 0
  if (n >= 1000000) return (n / 1000000).toFixed(1) + 'M'
  if (n >= 1000) return (n / 1000).toFixed(1) + 'K'
  return String(n)
}

const formatDate = (value?: string) => {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

const loadUsers = async () => {
  if (!isAdminUser.value) return
  try {
    users.value = await api.listUsers()
  } catch {
    users.value = []
  }
}

const loadSummary = async () => {
  if (isAdminUser.value) return
  summary.value = await api.getCreditSummary()
}

const loadTransactions = async () => {
  const generation = ++transactionLoadGeneration
  const request = buildCreditTransactionListRequest({
    isAdminUser: isAdminUser.value,
    selectedType: selectedType.value,
    selectedUserId: selectedUserId.value
  })
  const response = await api.listCreditTransactions(request.filter)
  if (generation !== transactionLoadGeneration) return
  transactions.value = response.transactions || []
}

const loadData = async () => {
  loading.value = true
  error.value = ''
  try {
    if (isAdminUser.value) {
      await loadUsers()
    } else {
      await loadSummary()
    }
    await loadTransactions()
  } catch (err) {
    error.value = err instanceof Error ? err.message : t('credits.loadError')
  } finally {
    loading.value = false
  }
}

const reloadTransactions = async () => {
  const generation = transactionLoadGeneration + 1
  loading.value = true
  error.value = ''
  try {
    await loadTransactions()
  } catch (err) {
    if (generation !== transactionLoadGeneration) return
    error.value = err instanceof Error ? err.message : t('credits.loadError')
  } finally {
    if (generation === transactionLoadGeneration) {
      loading.value = false
    }
  }
}

watch([selectedType, selectedUserId], () => {
  void reloadTransactions()
})

onMounted(() => {
  void loadData()
})
</script>

<style scoped>
.user-filter {
  max-width: 260px;
}

.request-id,
.model-cell {
  display: inline-block;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.request-id {
  font-family: monospace;
  font-size: 0.78rem;
}

.request-id-tooltip,
.tokens-cell {
  font-family: monospace;
  font-size: 0.78rem;
}

.amount-with-tooltip {
  cursor: help;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}

.grant-tooltip,
.tokens-tooltip,
.cost-breakdown-tooltip {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 180px;
}

.tooltip-row,
.cost-breakdown-row,
.cost-breakdown-total {
  display: flex;
  justify-content: space-between;
  gap: 16px;
}

.tooltip-label,
.cost-label {
  color: rgba(var(--v-theme-on-surface), 0.72);
}

.cost-breakdown-title,
.cost-breakdown-total {
  font-weight: 600;
}

.cost-breakdown-total {
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.18);
  padding-top: 4px;
  margin-top: 2px;
}

.cost-note {
  font-style: italic;
}

.priced-by-target-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  margin-left: 4px;
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
  font-size: 0.62rem;
  font-weight: 700;
}
</style>
