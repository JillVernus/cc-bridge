<template>
  <PageHeader :title="t('next.credits')" />
  <p v-if="loadError" class="problem">{{ loadError }}</p>

  <div class="heading">
    <h2>
      {{ t('nextCredits.invoices') }}<span class="count">{{ invoices.length }}</span>
    </h2>
    <button type="button" class="button push" @click="isIssuing = true">
      <v-icon size="16">mdi-plus</v-icon>{{ t('nextCredits.issue') }}
    </button>
  </div>
  <div class="box table-box">
    <table>
      <thead>
        <tr>
          <th>{{ t('nextCredits.number') }}</th>
          <th>{{ t('nextCredits.user') }}</th>
          <th>{{ t('nextCredits.date') }}</th>
          <th class="right">{{ t('nextCredits.credits') }}</th>
          <th class="right">{{ t('nextCredits.amount') }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr v-for="invoice in shownInvoices" :key="invoice.invoiceNumber">
          <td class="mono">{{ invoice.invoiceNumber }}</td>
          <td>{{ invoice.username || invoice.userId }}</td>
          <td>{{ dateTime(invoice.issuedAt) }}</td>
          <td class="right">{{ invoice.creditQuantity || '–' }}</td>
          <td class="right">{{ formatInvoiceAmount(invoice.creditAmount, invoice.currency) }}</td>
          <td class="buttons">
            <a
              class="link-button"
              :href="api.invoicePrintURL(invoice.invoiceNumber)"
              target="_blank"
              rel="noopener"
              :title="t('nextCredits.openHint')"
            >
              <v-icon size="16">mdi-open-in-new</v-icon>{{ t('nextCredits.open') }}
            </a>
          </td>
        </tr>
        <tr v-if="!invoices.length">
          <td colspan="6" class="empty">{{ t(isLoaded ? 'nextCredits.noInvoices' : 'common.loading') }}</td>
        </tr>
      </tbody>
    </table>
  </div>
  <button
    v-if="invoices.length > FEW_INVOICES"
    type="button"
    class="link-button more"
    @click="showsAllInvoices = !showsAllInvoices"
  >
    {{ showsAllInvoices ? t('nextCredits.showFewer') : t('nextCredits.showAll', { count: invoices.length }) }}
  </button>

  <div class="heading">
    <h2>
      {{ t('nextCredits.history') }}<span class="count">{{ total.toLocaleString('en') }}</span>
    </h2>
  </div>
  <div class="tools">
    <SegmentedButtons
      v-model="kind"
      :label="t('nextCredits.kind')"
      :options="KINDS.map(value => ({ value, label: t(`nextCredits.kinds.${value}`) }))"
    />
    <select v-model="userId" class="select" :aria-label="t('nextCredits.user')">
      <option value="all">{{ t('nextCredits.allUsers') }}</option>
      <option v-for="user in users" :key="user.id" :value="user.id">{{ user.username }}</option>
    </select>
    <button type="button" class="button push" :disabled="isLoading" @click="load">
      <v-icon size="16">mdi-refresh</v-icon>{{ t('common.refresh') }}
    </button>
  </div>
  <div class="box table-box" :class="{ stale: isLoading }">
    <table>
      <thead>
        <tr>
          <th>{{ t('nextCredits.time') }}</th>
          <th>{{ t('nextCredits.user') }}</th>
          <th>{{ t('nextCredits.for') }}</th>
          <th>{{ t('nextCredits.tokens') }}</th>
          <th class="right">{{ t('nextCredits.credits') }}</th>
          <th class="right">{{ t('nextCredits.balance') }}</th>
        </tr>
      </thead>
      <tbody>
        <template v-for="item in transactions" :key="item.id">
          <tr class="entry" @click="toggle(item.id)">
            <td>
              <button type="button" :aria-expanded="openId === item.id">
                {{ dateTime(resolveCreditTransactionTimestamp(item)) }}
              </button>
            </td>
            <td>{{ item.username || item.userId }}</td>
            <td class="reason">{{ item.model || item.remark || '–' }}</td>
            <td><LogTokensCell v-if="hasTokens(item)" :item="item" /></td>
            <td class="right" :class="{ added: item.type === 'grant' }">{{ signedAmount(item) }}</td>
            <td class="right">{{ formatCredit(item.balanceAfter) }}</td>
          </tr>
          <tr v-if="openId === item.id" class="detail">
            <td colspan="6">
              <dl>
                <template v-for="{ label, value } in detailsOf(item)" :key="label">
                  <dt>{{ label }}</dt>
                  <dd>{{ value }}</dd>
                </template>
              </dl>
            </td>
          </tr>
        </template>
        <tr v-if="!transactions.length">
          <td colspan="6" class="empty">{{ t(isLoaded ? 'nextCredits.noHistory' : 'common.loading') }}</td>
        </tr>
      </tbody>
    </table>
  </div>
  <button
    v-if="transactions.length < total && transactions.length"
    type="button"
    class="link-button more"
    :disabled="isLoading"
    @click="loadMore"
  >
    {{ t('nextCredits.showMore', { shown: transactions.length, total: total.toLocaleString('en') }) }}
  </button>

  <InvoiceDialog
    v-model="isIssuing"
    :users="users"
    :suggested="userId"
    :currency="currency"
    :rate="rate"
    @refresh="refreshInvoicing"
    @issued="loadInvoices"
  />
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LogTokensCell from '../components/requestLog/LogTokensCell.vue'
import { showToast } from '../composables/useToasts'
import { api, type CreditTransaction, type InvoiceRecord, type PortalUser } from '../services/api'
import {
  buildCreditTransactionFilter,
  resolveCreditTransactionTimestamp,
  type TransactionTypeFilter
} from '../utils/creditHistory'
import { formatInvoiceAmount } from '../utils/invoiceCurrency'
import { formatRequestPrice } from '../utils/requestLogDisplay'
import InvoiceDialog from './credits/InvoiceDialog.vue'
import PageHeader from './PageHeader.vue'
import SegmentedButtons from './SegmentedButtons.vue'
import { dateTime } from './time'
import { errorText } from './useAction'

const FEW_INVOICES = 10
const KINDS = ['all', 'grant', 'debit'] as const

const { t } = useI18n()

const users = ref<PortalUser[]>([])
const isLoaded = ref(false)
const isLoading = ref(false)
const loadError = ref('')

// Invoices
const invoices = ref<InvoiceRecord[]>([])
const currency = ref<string>()
const rate = ref<string>()
const showsAllInvoices = ref(false)
const shownInvoices = computed(() => (showsAllInvoices.value ? invoices.value : invoices.value.slice(0, FEW_INVOICES)))
const isIssuing = ref(false)

const loadUsers = async () => {
  users.value = await api.listUsers()
}
const loadInvoices = async () => {
  const list = await api.listInvoices()
  invoices.value = list.invoices ?? []
  currency.value = list.currency
  rate.value = list.currencyPerCredit
}
// The rate and the users can have changed since the page was opened.
const refreshInvoicing = async () => {
  try {
    await Promise.all([loadUsers(), loadInvoices()])
  } catch (error) {
    showToast(errorText(error), 'error')
  }
}

// Credits added and spent
const kind = ref<TransactionTypeFilter>('all')
const userId = ref('all')
const transactions = ref<CreditTransaction[]>([])
const total = ref(0)
let request = 0
const loadTransactions = async (offset = 0) => {
  const current = ++request
  const filter = buildCreditTransactionFilter({
    isAdminUser: true,
    selectedType: kind.value,
    selectedUserId: userId.value
  })
  const list = await api.listCreditTransactions({ ...filter, offset })
  if (current !== request) return // the filter changed in the meantime
  // New entries move the older ones down, so the next part can begin with some that are already shown.
  const shown = offset ? transactions.value : []
  const known = new Set(shown.map(({ id }) => id))
  transactions.value = [...shown, ...(list.transactions ?? []).filter(({ id }) => !known.has(id))]
  total.value = list.total ?? transactions.value.length
}

const run = async (action: () => Promise<unknown>) => {
  isLoading.value = true
  try {
    await action()
    loadError.value = ''
    isLoaded.value = true
  } catch (error) {
    loadError.value = errorText(error)
  } finally {
    isLoading.value = false
  }
}
const load = () => run(() => Promise.all([loadUsers(), loadInvoices(), loadTransactions()]))
const loadMore = () => run(() => loadTransactions(transactions.value.length))
watch([kind, userId], () => run(loadTransactions))
onMounted(load)

const openId = ref<string | null>(null)
const toggle = (id: string) => {
  if (!getSelection()?.toString()) openId.value = openId.value === id ? null : id // selecting text is not a click
}

const creditFormat = new Intl.NumberFormat('en', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const formatCredit = (credit: number) => creditFormat.format(credit)
const signedAmount = ({ type, amount }: CreditTransaction) =>
  type === 'grant' ? `+${formatCredit(Math.abs(amount))}` : `−${Math.abs(amount).toFixed(6)}`
const hasTokens = (item: CreditTransaction) =>
  item.inputTokens + item.outputTokens + item.cacheCreationInputTokens + item.cacheReadInputTokens > 0

const detailsOf = (item: CreditTransaction) => {
  const costs = [
    { label: t('requestLog.input'), cost: item.inputCost },
    { label: t('requestLog.output'), cost: item.outputCost },
    { label: t('nextLogs.cacheRead'), cost: item.cacheReadCost },
    { label: t('nextLogs.cacheWrite'), cost: item.cacheCreationCost }
  ]
  return [
    ...costs.filter(({ cost }) => cost).map(({ label, cost }) => ({ label, value: formatRequestPrice(cost) })),
    { label: t('nextCredits.priced'), value: item.pricedByTargetModel && t('nextCredits.pricedByTarget') },
    { label: t('nextCredits.balanceBefore'), value: formatCredit(item.balanceBefore) },
    { label: t('nextCredits.remark'), value: item.remark },
    { label: t('nextCredits.addedBy'), value: item.type === 'grant' && (item.actorUsername || item.actorUserId) },
    { label: t('nextCredits.requestId'), value: item.sourceRequestLogId }
  ].filter(({ value }) => value)
}
</script>

<style scoped>
.push {
  align-self: center;
  margin-left: auto;
}

.tools {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
}

td {
  white-space: nowrap;
}

td.mono {
  font-family: var(--mono);
  font-size: 13px;
}

td.reason {
  min-width: 160px;
  white-space: normal;
  overflow-wrap: anywhere;
}

.more {
  margin-top: 8px;
}

.stale table {
  opacity: 0.6;
}

.entry {
  cursor: pointer;
}

.entry:hover {
  background: var(--raise);
}

.added {
  color: var(--good);
}

tr.detail td {
  height: auto;
  padding: 12px 16px;
  background: var(--bg);
  white-space: normal;
}

dl {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 4px 20px;
  margin: 0;
}

dt {
  color: var(--soft);
}

dd {
  margin: 0;
  font-family: var(--mono);
  overflow-wrap: anywhere;
}
</style>
