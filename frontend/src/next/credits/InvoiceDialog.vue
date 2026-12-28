<template>
  <ConfirmDialog
    v-model="open"
    :title="t('nextCredits.issueTitle')"
    :text="t('nextCredits.issueText', { rate: rateText })"
    :action="t('nextCredits.issue')"
    :busy="isBusy"
    :incomplete="!isCurrent || !userId || !total?.ok"
    @confirm="issue"
  >
    <div class="dialog-fields">
      <label>
        {{ t('nextCredits.user') }}
        <select v-model="userId" class="select">
          <option value="" disabled>
            {{ t(customers.length ? 'nextCredits.chooseUser' : 'nextCredits.noUsers') }}
          </option>
          <option v-for="user in customers" :key="user.id" :value="user.id">{{ nameOf(user) }}</option>
        </select>
      </label>
      <label>
        {{ t('nextCredits.credits') }}
        <input v-model="credits" class="input number" type="number" min="1" step="1" />
      </label>
    </div>
    <p v-if="total" class="total" :class="{ problem: !total.ok }">
      {{
        total.ok
          ? t('nextCredits.totalIs', { total: formatInvoiceAmount(total.amount, activeCurrency) })
          : t(`nextCredits.wrongTotal.${total.reason}`)
      }}
    </p>
  </ConfirmDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type PortalUser } from '../../services/api'
import {
  calculateInvoiceTotal,
  formatCurrencyPerCreditDisplay,
  formatInvoiceAmount,
  normalizeCurrencyPerCredit,
  normalizeInvoiceCurrency
} from '../../utils/invoiceCurrency'
import ConfirmDialog from '../ConfirmDialog.vue'
import { useAction } from '../useAction'

const props = defineProps<{
  users: PortalUser[]
  suggested: string
  currency?: string
  rate?: string
  refresh: () => Promise<boolean> // the rate and the users can have changed
}>()
const emit = defineEmits<{ issued: [] }>()
const open = defineModel<boolean>({ required: true })

const { t } = useI18n()
const { isBusy, run } = useAction()

const activeCurrency = computed(() => normalizeInvoiceCurrency(props.currency))
const activeRate = computed(() => normalizeCurrencyPerCredit(props.rate))
const rateText = computed(() =>
  formatInvoiceAmount(formatCurrencyPerCreditDisplay(activeRate.value), activeCurrency.value)
)

// Admins do not pay for credits.
const customers = computed(() => props.users.filter(({ role }) => role === 'user'))
const nameOf = ({ username, billingCompanyName, status }: PortalUser) =>
  [
    username,
    billingCompanyName && `(${billingCompanyName})`,
    status !== 'active' && `– ${t('nextAccess.disabled').toLowerCase()}`
  ]
    .filter(Boolean)
    .join(' ')

const userId = ref('')
const credits = ref<number | ''>('')
// The server uses its own rate, so an invoice waits until the shown total has that rate too.
const isCurrent = ref(false)
let updates = 0
const update = async () => {
  const latest = ++updates
  isCurrent.value = false
  const isDone = await props.refresh()
  if (latest === updates) isCurrent.value = isDone
}
watch(open, isOpen => {
  if (!isOpen) return
  const [first, second] = customers.value
  userId.value = customers.value.find(({ id }) => id === props.suggested)?.id ?? (second ? '' : (first?.id ?? ''))
  credits.value = ''
  void update()
})
const total = computed(() =>
  credits.value === '' ? null : calculateInvoiceTotal(String(credits.value), activeRate.value)
)

const issue = async () => {
  const isDone = await run(async () => {
    const { invoice } = await api.issueInvoice(String(credits.value), userId.value)
    return t('nextCredits.issued', { number: invoice.invoiceNumber })
  })
  if (isDone) {
    open.value = false
    emit('issued')
  } else void update() // the rate or the user can be the reason
}
</script>

<style scoped>
.total {
  margin: 12px 0 0;
  color: var(--text);
  font-weight: 600;
}

.total.problem {
  color: var(--bad);
  font-weight: 400;
}
</style>
