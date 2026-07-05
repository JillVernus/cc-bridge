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
          <v-chip :color="item.type === 'grant' ? 'success' : 'error'" size="small" variant="tonal">
            <v-icon start size="14">{{ item.type === 'grant' ? 'mdi-cash-plus' : 'mdi-cash-minus' }}</v-icon>
            {{ item.type === 'grant' ? 'Grant' : 'Debit' }}
          </v-chip>
        </template>

        <template #item.amount="{ item }">
          <span :class="item.type === 'grant' ? 'text-success' : 'text-error'">
            {{ formatSignedAmount(item) }}
          </span>
        </template>

        <template #item.user="{ item }">
          <v-chip size="small" variant="tonal">
            {{ item.username || item.userId }}
          </v-chip>
        </template>

        <template #item.details="{ item }">
          <div v-if="item.type === 'debit'" class="transaction-details">
            <span v-if="item.model">{{ item.model }}</span>
            <span v-if="item.endpoint">{{ item.endpoint }}</span>
            <span v-if="item.providerName">{{ item.providerName }}</span>
            <span v-if="item.sourceRequestLogId" class="request-id">{{ item.sourceRequestLogId }}</span>
            <span v-if="!item.model && !item.endpoint && !item.providerName && !item.sourceRequestLogId">-</span>
          </div>
          <div v-else class="transaction-details">
            <span>{{ item.actorUsername || item.actorUserId || '-' }}</span>
            <span v-if="item.remark">{{ item.remark }}</span>
          </div>
        </template>

        <template #item.balanceAfter="{ item }">
          {{ formatCredit(item.balanceAfter) }}
        </template>

        <template #item.createdAt="{ item }">
          {{ formatDate(resolveCreditTransactionTimestamp(item)) }}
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
  { title: t('credits.amount'), key: 'amount', sortable: true },
  { title: 'Details', key: 'details', sortable: false },
  { title: t('credits.balance'), key: 'balanceAfter', sortable: true },
  { title: 'Time', key: 'createdAt', sortable: true }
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

const formatSignedAmount = (transaction: CreditTransaction) => {
  const prefix = transaction.type === 'grant' ? '+' : '-'
  return `${prefix}${formatCredit(Math.abs(transaction.amount))}`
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

.transaction-details {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  align-items: center;
}

.transaction-details span {
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.request-id {
  font-family: monospace;
  font-size: 0.78rem;
}
</style>
