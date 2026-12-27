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
      </div>
    </v-card>

    <div v-if="canOpenIssueInvoiceDialog || issuedInvoiceNumber">
      <v-btn
        v-if="canOpenIssueInvoiceDialog"
        color="primary"
        prepend-icon="mdi-file-document-plus-outline"
        @click="openInvoiceDialog"
      >
        Issue invoice
      </v-btn>
      <v-alert v-if="issuedInvoiceNumber" type="success" variant="tonal" density="compact" class="mt-3">
        Invoice {{ issuedInvoiceNumber }} was created. Open it from the invoice records below to print or save as PDF.
      </v-alert>
    </div>

    <v-dialog v-model="showInvoiceDialog" max-width="500">
      <v-card>
        <v-card-title class="d-flex align-center pa-4">
          <v-icon class="mr-2">mdi-file-document-plus-outline</v-icon>
          Issue top-up invoice
          <v-spacer />
          <v-btn icon variant="text" size="small" :disabled="issuingInvoice" @click="closeInvoiceDialog">
            <v-icon>mdi-close</v-icon>
          </v-btn>
        </v-card-title>
        <v-divider />
        <v-card-text class="pa-4">
          <div class="text-body-2 text-medium-emphasis mb-4">
            <template v-if="isAdminUser">
              Select a user and enter the credit quantity required. The invoice total is calculated in
              {{ activeInvoiceCurrency }} at <strong>1 credit = {{ activeInvoiceRateLabel }}</strong
              >.
            </template>
            <template v-else>
              Enter the credit quantity required. The invoice total is calculated in {{ activeInvoiceCurrency }} at
              <strong>1 credit = {{ activeInvoiceRateLabel }}</strong
              >.
            </template>
          </div>
          <v-select
            v-if="isAdminUser"
            v-model="selectedInvoiceUserId"
            :items="invoiceTargetUserOptions"
            item-title="title"
            item-value="value"
            label="User"
            variant="outlined"
            class="mb-3"
            :loading="refreshingInvoiceCurrency"
            :disabled="issuingInvoice || invoiceTargetUserOptions.length === 0"
            :hint="
              !refreshingInvoiceCurrency && invoiceTargetUserOptions.length === 0
                ? 'No portal users available'
                : undefined
            "
            :persistent-hint="!refreshingInvoiceCurrency && invoiceTargetUserOptions.length === 0"
          />
          <v-text-field
            v-model="invoiceAmount"
            label="Credits"
            suffix="credits"
            type="number"
            min="1"
            step="1"
            variant="outlined"
            :autofocus="!isAdminUser"
            :loading="refreshingInvoiceCurrency"
            :disabled="issuingInvoice"
            @keyup.enter="issueInvoice"
          />
          <div v-if="invoiceTotalPreviewText || invoicePreviewError" class="invoice-preview-box pa-3 mb-3">
            <div class="d-flex align-center justify-space-between text-caption text-medium-emphasis">
              <span>Rate</span>
              <span>1 credit = {{ activeInvoiceRateLabel }}</span>
            </div>
            <div v-if="invoiceTotalPreviewText" class="d-flex align-center justify-space-between mt-1">
              <span class="text-body-2 font-weight-medium">Invoice total ({{ activeInvoiceCurrency }})</span>
              <span class="text-subtitle-1 font-weight-bold">{{ invoiceTotalPreviewText }}</span>
            </div>
            <div v-else-if="invoicePreviewError" class="text-caption text-error mt-1">
              {{ invoicePreviewError }}
            </div>
          </div>
          <v-alert
            v-if="!isAdminUser && !allowUserSelfIssue && !refreshingInvoiceCurrency"
            type="warning"
            variant="tonal"
            density="compact"
            class="mb-3"
          >
            Self-issuing invoices is disabled. Please contact an administrator.
          </v-alert>
          <v-alert v-else-if="invoiceError" type="error" variant="tonal" density="compact">
            {{ invoiceError }}
          </v-alert>
        </v-card-text>
        <v-divider />
        <v-card-actions class="pa-4">
          <v-spacer />
          <v-btn variant="text" :disabled="issuingInvoice" @click="closeInvoiceDialog">Cancel</v-btn>
          <v-btn color="primary" :loading="issuingInvoice" :disabled="!canIssueInvoice" @click="issueInvoice">
            Issue invoice
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-card variant="outlined">
      <v-card-title class="d-flex align-center justify-space-between flex-wrap ga-2 px-4 pt-4">
        <span class="text-h6">Invoice records</span>
        <span class="text-caption text-medium-emphasis">Generated invoices are retained by the system.</span>
      </v-card-title>
      <v-data-table
        :headers="invoiceHeaders"
        :items="invoices"
        :loading="loadingInvoices"
        :items-per-page="10"
        item-value="invoiceNumber"
        density="compact"
      >
        <template #item.invoiceNumber="{ item }">
          <span class="invoice-number">{{ item.invoiceNumber }}</span>
        </template>
        <template #item.user="{ item }">
          {{ item.username || item.userId }}
        </template>
        <template #item.issuedAt="{ item }">
          {{ formatDate(item.issuedAt) }}
        </template>
        <template #item.creditQuantity="{ item }">
          {{ item.creditQuantity || '-' }}
        </template>
        <template #item.creditAmount="{ item }"> {{ formatInvoiceAmount(item.creditAmount, item.currency) }} </template>
        <template #item.actions="{ item }">
          <v-btn
            :href="api.invoicePrintURL(item.invoiceNumber)"
            target="_blank"
            rel="noopener"
            size="small"
            variant="tonal"
            prepend-icon="mdi-printer-outline"
          >
            Open / Print
          </v-btn>
        </template>
        <template #no-data>
          <div class="pa-6 text-center text-medium-emphasis">No invoices issued</div>
        </template>
      </v-data-table>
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

        <v-spacer />

        <v-btn variant="tonal" color="primary" prepend-icon="mdi-refresh" :loading="loading" @click="loadData">
          {{ t('common.refresh') }}
        </v-btn>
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
          <v-tooltip v-if="item.type === 'grant' && item.remark" location="top">
            <template #activator="{ props: tooltipProps }">
              <v-chip v-bind="tooltipProps" color="success" size="small" variant="tonal">
                <v-icon start size="14">mdi-cash-plus</v-icon>
                Grant
              </v-chip>
            </template>
            <div class="grant-tooltip">
              <div>{{ item.remark }}</div>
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
          <span class="model-cell">{{ item.model || (item.type === 'debit' && item.remark) || '-' }}</span>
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
import {
  ApiError,
  api,
  type CreditSummary,
  type CreditTransaction,
  type CurrentUser,
  type InvoiceRecord,
  type PortalUser
} from '../services/api'
import {
  DEFAULT_CURRENCY_PER_CREDIT,
  DEFAULT_INVOICE_CURRENCY,
  calculateInvoiceTotal,
  formatCurrencyPerCreditDisplay,
  formatInvoiceAmount,
  normalizeCurrencyPerCredit,
  normalizeInvoiceCurrency
} from '../utils/invoiceCurrency'

const props = defineProps<{ currentUser: CurrentUser | null }>()

const { t } = useI18n()

const loading = ref(false)
const error = ref('')
const summary = ref<CreditSummary | null>(null)
const transactions = ref<CreditTransaction[]>([])
const users = ref<PortalUser[]>([])
const invoices = ref<InvoiceRecord[]>([])
const invoiceCurrency = ref(DEFAULT_INVOICE_CURRENCY)
const invoiceCurrencyPerCredit = ref(DEFAULT_CURRENCY_PER_CREDIT)
const allowUserSelfIssue = ref(false)
const selectedType = ref<TransactionTypeFilter>('all')
const selectedUserId = ref('all')
const selectedInvoiceUserId = ref('')
const invoiceAmount = ref('')
const invoiceError = ref('')
const issuedInvoiceNumber = ref('')
const issuingInvoice = ref(false)
const loadingInvoices = ref(false)
const refreshingInvoiceCurrency = ref(false)
const showInvoiceDialog = ref(false)
let transactionLoadGeneration = 0
let invoiceLoadGeneration = 0
let dialogRefreshId = 0

const isAdminUser = computed(() => props.currentUser?.role === 'admin')
const canOpenIssueInvoiceDialog = computed(() => isAdminUser.value || allowUserSelfIssue.value)
const activeInvoiceCurrency = computed(() => normalizeInvoiceCurrency(invoiceCurrency.value))
const activeInvoiceRate = computed(() => normalizeCurrencyPerCredit(invoiceCurrencyPerCredit.value))
const activeInvoiceRateLabel = computed(() =>
  formatInvoiceAmount(formatCurrencyPerCreditDisplay(activeInvoiceRate.value), activeInvoiceCurrency.value)
)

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

const invoiceHeaders = computed(() => [
  { title: 'Invoice #', key: 'invoiceNumber', sortable: true },
  ...(isAdminUser.value ? [{ title: 'User', key: 'user', sortable: true }] : []),
  { title: 'Date', key: 'issuedAt', sortable: true },
  { title: 'Credits', key: 'creditQuantity', sortable: true },
  { title: 'Amount', key: 'creditAmount', sortable: true },
  { title: '', key: 'actions', sortable: false, align: 'end' as const }
])

const invoiceTotalCalculation = computed(() => {
  const raw = invoiceAmount.value.trim()
  if (!raw) return null
  const amount = Number(raw)
  if (!Number.isInteger(amount) || amount <= 0) {
    return { ok: false as const, reason: 'invalid_credits' as const }
  }
  return calculateInvoiceTotal(raw, activeInvoiceRate.value)
})

const invoiceTotalPreviewText = computed(() => {
  const calc = invoiceTotalCalculation.value
  if (!calc || !calc.ok) return ''
  return formatInvoiceAmount(calc.amount, activeInvoiceCurrency.value)
})

const invoicePreviewError = computed(() => {
  const calc = invoiceTotalCalculation.value
  if (!calc || calc.ok) return ''
  if (calc.reason === 'too_small') {
    return `Calculated total must be at least ${formatInvoiceAmount('0.01', activeInvoiceCurrency.value)}`
  }
  if (calc.reason === 'too_large') {
    return 'Calculated invoice total exceeds maximum allowed amount'
  }
  return ''
})

const canIssueInvoice = computed(() => {
  const amount = Number(invoiceAmount.value)
  return (
    !issuingInvoice.value &&
    !refreshingInvoiceCurrency.value &&
    canOpenIssueInvoiceDialog.value &&
    (!isAdminUser.value || selectedInvoiceUserId.value !== '') &&
    invoiceAmount.value.trim() !== '' &&
    Number.isInteger(amount) &&
    amount > 0 &&
    !!invoiceTotalCalculation.value?.ok
  )
})

const userOptions = computed(() => [
  { title: 'All users', value: 'all' },
  ...users.value.map(user => ({ title: user.username, value: user.id }))
])

const invoiceTargetUserOptions = computed(() =>
  users.value
    .filter(user => user.role === 'user')
    .map(user => {
      const parts = [user.username]
      if (user.billingCompanyName) {
        parts.push(`(${user.billingCompanyName})`)
      }
      if (user.status !== 'active') {
        parts.push('[disabled]')
      }
      return { title: parts.join(' '), value: user.id }
    })
)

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

const loadUsers = async (rethrow = false) => {
  if (!isAdminUser.value) return
  try {
    users.value = await api.listUsers()
  } catch (err) {
    if (rethrow) throw err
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

const loadInvoices = async () => {
  const generation = ++invoiceLoadGeneration
  loadingInvoices.value = true
  try {
    const response = await api.listInvoices()
    if (generation !== invoiceLoadGeneration) return
    invoices.value = response.invoices || []
    invoiceCurrency.value = normalizeInvoiceCurrency(response.currency)
    invoiceCurrencyPerCredit.value = normalizeCurrencyPerCredit(response.currencyPerCredit)
    allowUserSelfIssue.value = !!response.allowUserSelfIssue
  } finally {
    if (generation === invoiceLoadGeneration) {
      loadingInvoices.value = false
    }
  }
}

const extractInvoiceErrorMessage = (err: unknown, fallback: string): string => {
  if (err instanceof ApiError && err.payload && typeof err.payload === 'object' && 'message' in err.payload) {
    const serverMessage = (err.payload as { message?: unknown }).message
    if (typeof serverMessage === 'string' && serverMessage.trim()) {
      return serverMessage
    }
  }
  if (err instanceof Error && err.message.trim()) {
    return err.message
  }
  return fallback
}

const syncDefaultInvoiceTargetUser = () => {
  if (!isAdminUser.value) {
    selectedInvoiceUserId.value = ''
    return
  }
  const available = invoiceTargetUserOptions.value
  if (selectedInvoiceUserId.value && available.some(option => option.value === selectedInvoiceUserId.value)) {
    return
  }
  if (selectedUserId.value !== 'all' && available.some(option => option.value === selectedUserId.value)) {
    selectedInvoiceUserId.value = selectedUserId.value
    return
  }
  if (available.length === 1) {
    selectedInvoiceUserId.value = available[0].value
    return
  }
  selectedInvoiceUserId.value = ''
}

const openInvoiceDialog = () => {
  invoiceAmount.value = ''
  invoiceError.value = ''
  issuedInvoiceNumber.value = ''
  selectedInvoiceUserId.value = ''
  syncDefaultInvoiceTargetUser()
  showInvoiceDialog.value = true
  const refreshId = ++dialogRefreshId
  refreshingInvoiceCurrency.value = true
  const tasks: Array<Promise<unknown>> = [loadInvoices()]
  if (isAdminUser.value) {
    tasks.push(loadUsers(true))
  }
  void Promise.all(tasks)
    .then(() => {
      if (refreshId === dialogRefreshId && showInvoiceDialog.value) {
        syncDefaultInvoiceTargetUser()
      }
    })
    .catch(err => {
      if (refreshId === dialogRefreshId && showInvoiceDialog.value) {
        invoiceError.value = extractInvoiceErrorMessage(err, 'Unable to refresh invoice settings')
      }
    })
    .finally(() => {
      if (refreshId === dialogRefreshId) {
        refreshingInvoiceCurrency.value = false
      }
    })
}

const closeInvoiceDialog = () => {
  if (issuingInvoice.value) return
  dialogRefreshId += 1
  refreshingInvoiceCurrency.value = false
  showInvoiceDialog.value = false
}

const issueInvoice = async () => {
  if (!canIssueInvoice.value) return
  issuingInvoice.value = true
  invoiceError.value = ''
  issuedInvoiceNumber.value = ''
  try {
    const response = await api.issueInvoice(
      invoiceAmount.value.trim(),
      isAdminUser.value ? selectedInvoiceUserId.value : undefined
    )
    invoiceLoadGeneration += 1
    loadingInvoices.value = false
    invoices.value = [
      response.invoice,
      ...invoices.value.filter(item => item.invoiceNumber !== response.invoice.invoiceNumber)
    ]
    if (response.invoice.currency) {
      invoiceCurrency.value = normalizeInvoiceCurrency(response.invoice.currency)
    }
    if (response.invoice.currencyPerCredit) {
      invoiceCurrencyPerCredit.value = normalizeCurrencyPerCredit(response.invoice.currencyPerCredit)
    }
    issuedInvoiceNumber.value = response.invoice.invoiceNumber
    invoiceAmount.value = ''
    showInvoiceDialog.value = false
  } catch (err) {
    invoiceError.value = extractInvoiceErrorMessage(err, 'Unable to issue invoice')
    if (err instanceof ApiError && (err.status === 400 || err.status === 403 || err.status === 404)) {
      void loadInvoices().catch(() => {})
      if (isAdminUser.value && (err.status === 400 || err.status === 404)) {
        void loadUsers()
          .then(() => {
            if (showInvoiceDialog.value) {
              syncDefaultInvoiceTargetUser()
            }
          })
          .catch(() => {})
      }
    }
  } finally {
    issuingInvoice.value = false
  }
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
    await Promise.all([loadTransactions(), loadInvoices()])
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

.invoice-number {
  font-family: monospace;
  font-weight: 600;
}

.invoice-preview-box {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.03);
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
