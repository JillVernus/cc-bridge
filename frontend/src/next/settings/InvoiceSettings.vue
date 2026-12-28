<template>
  <template v-if="draft">
    <div class="box fields">
      <FormField :label="t('nextSettings.invoices.company')">
        <input v-model="draft.companyName" class="input" :aria-label="t('nextSettings.invoices.company')" />
      </FormField>
      <FormField :label="t('nextSettings.invoices.currency')" :hint="rateHint">
        <SuggestInput
          v-model="draft.currency"
          class="currency"
          :suggestions="[...INVOICE_CURRENCY_PRESETS]"
          :aria-label="t('nextSettings.invoices.currency')"
        />
        <label class="line">
          {{ t('nextSettings.invoices.oneCredit') }}
          <input v-model="draft.currencyPerCredit" class="input number" inputmode="decimal" />
          {{ normalizeInvoiceCurrency(draft.currency) }}
        </label>
      </FormField>
      <FormField :label="t('nextSettings.invoices.whoIssues')" :hint="t('nextSettings.invoices.whoIssuesHint')">
        <ToggleSwitch v-model="draft.allowUserSelfIssue" :label="t('nextSettings.invoices.selfIssue')" />
      </FormField>
    </div>

    <div class="heading">
      <h2>{{ t('nextSettings.invoices.payment') }}</h2>
      {{ t('nextSettings.invoices.paymentHint') }}
    </div>
    <div class="box fields">
      <FormField :label="t('nextSettings.invoices.method')">
        <SegmentedButtons
          v-model="draft.paymentMethod"
          :label="t('nextSettings.invoices.method')"
          :options="[
            { value: 'bank', label: t('nextSettings.invoices.bank') },
            { value: 'online', label: t('nextSettings.invoices.online') }
          ]"
        />
      </FormField>
      <template v-if="draft.paymentMethod === 'bank'">
        <FormField :label="t('nextSettings.invoices.bankName')">
          <input v-model="draft.bankName" class="input" :aria-label="t('nextSettings.invoices.bankName')" />
        </FormField>
        <FormField :label="t('nextSettings.invoices.codes')">
          <input
            v-model="draft.bankCode"
            class="input mono code"
            :placeholder="t('nextSettings.invoices.bankCode')"
            :aria-label="t('nextSettings.invoices.bankCode')"
          />
          <input
            v-model="draft.branchCode"
            class="input mono code"
            :placeholder="t('nextSettings.invoices.branchCode')"
            :aria-label="t('nextSettings.invoices.branchCode')"
          />
        </FormField>
        <FormField :label="t('nextSettings.invoices.account')">
          <input v-model="draft.accountNumber" class="input mono" :aria-label="t('nextSettings.invoices.account')" />
        </FormField>
        <FormField :label="t('nextSettings.invoices.holder')">
          <input
            v-model="draft.accountHolder"
            class="input"
            :placeholder="t('nextSettings.invoices.holderPlaceholder')"
            :aria-label="t('nextSettings.invoices.holder')"
          />
        </FormField>
      </template>
      <template v-else>
        <FormField :label="t('nextSettings.invoices.link')">
          <input
            v-model="draft.onlinePaymentUrl"
            class="input mono"
            placeholder="https://"
            :aria-label="t('nextSettings.invoices.link')"
          />
        </FormField>
        <FormField :label="t('nextSettings.invoices.message')">
          <input
            v-model="draft.onlinePaymentMessage"
            class="input"
            :placeholder="t('nextSettings.invoices.messagePlaceholder')"
            :aria-label="t('nextSettings.invoices.message')"
          />
        </FormField>
      </template>
    </div>

    <div class="heading">
      <h2>{{ t('nextSettings.invoices.images') }}</h2>
      {{ t('nextSettings.invoices.imagesHint') }}
    </div>
    <div class="box fields">
      <FormField
        v-for="kind in IMAGES"
        :key="kind"
        :label="t(`nextSettings.invoices.${kind}`)"
        :hint="t(`nextSettings.invoices.${kind}Hint`)"
      >
        <img v-if="images[kind]" :src="api.invoiceAssetURL(kind, versions)" :alt="t(`nextSettings.invoices.${kind}`)" />
        <label class="button upload" :class="{ disabled: isBusy }">
          {{ t(images[kind] ? 'nextSettings.invoices.replace' : 'nextSettings.invoices.upload') }}
          <input
            type="file"
            accept="image/png,image/jpeg,image/webp"
            :aria-label="t('nextSettings.invoices.uploadOf', { name: t(`nextSettings.invoices.${kind}`) })"
            :disabled="isBusy"
            @change="upload(kind, $event.target as HTMLInputElement)"
          />
        </label>
        <button v-if="images[kind]" type="button" class="button danger" :disabled="isBusy" @click="remove(kind)">
          {{ t('nextSettings.invoices.removeImage') }}
        </button>
      </FormField>
    </div>
  </template>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  api,
  type InvoiceAssetKind,
  type InvoiceProviderSettings,
  type UpdateInvoiceProviderSettingsRequest
} from '../../services/api'
import {
  DEFAULT_CURRENCY_PER_CREDIT,
  DEFAULT_INVOICE_CURRENCY,
  INVOICE_CURRENCY_PRESETS,
  calculateInvoiceTotal,
  formatInvoiceAmount,
  isValidCurrencyPerCredit,
  normalizeCurrencyPerCredit,
  normalizeInvoiceCurrency
} from '../../utils/invoiceCurrency'
import { isValidPaymentUrl } from '../../utils/paymentUrl'
import FormField from '../form/FormField.vue'
import SuggestInput from '../form/SuggestInput.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import SegmentedButtons from '../SegmentedButtons.vue'
import { useSettings } from './useSettings'

const IMAGES: InvoiceAssetKind[] = ['logo', 'stamp', 'qr']
const MAX_BYTES = 2 * 1024 * 1024
const TEXTS = [
  'companyName',
  'bankName',
  'bankCode',
  'branchCode',
  'accountNumber',
  'accountHolder',
  'onlinePaymentUrl',
  'onlinePaymentMessage'
] as const

const { t } = useI18n()

const images = ref<Record<InvoiceAssetKind, boolean>>({ logo: false, stamp: false, qr: false })
const versions = ref(1) // a replaced image keeps its address
let storedLink = ''

const showImages = ({ hasLogo, hasStamp, hasQr }: InvoiceProviderSettings) => {
  images.value = { logo: hasLogo, stamp: hasStamp, qr: hasQr }
  versions.value++
}
const receive = (settings: InvoiceProviderSettings): UpdateInvoiceProviderSettingsRequest => {
  showImages(settings)
  storedLink = settings.onlinePaymentUrl || ''
  return {
    ...(Object.fromEntries(TEXTS.map(key => [key, settings[key] || ''])) as Record<(typeof TEXTS)[number], string>),
    currency: settings.currency || DEFAULT_INVOICE_CURRENCY,
    currencyPerCredit: normalizeCurrencyPerCredit(settings.currencyPerCredit),
    allowUserSelfIssue: !!settings.allowUserSelfIssue,
    paymentMethod: settings.paymentMethod === 'online' ? 'online' : 'bank'
  }
}

const { draft, isBusy, run } = useSettings<UpdateInvoiceProviderSettingsRequest>('invoices', {
  load: async () => receive(await api.getInvoiceSettings()),
  save: async value => {
    for (const key of TEXTS) value[key] = value[key].trim()
    return receive(
      await api.updateInvoiceSettings({
        ...value,
        currency: value.currency.trim().toUpperCase() || DEFAULT_INVOICE_CURRENCY,
        currencyPerCredit: normalizeCurrencyPerCredit(value.currencyPerCredit),
        // A half-typed link is not shown while customers pay by bank transfer, so it does not block saving.
        onlinePaymentUrl: isValidPaymentUrl(value.onlinePaymentUrl) ? value.onlinePaymentUrl : storedLink
      })
    )
  },
  problem: value => {
    if (!/^([A-Z]{2,10})?$/i.test(value.currency.trim())) return t('nextSettings.invoices.wrongCurrency')
    if (!isValidCurrencyPerCredit(value.currencyPerCredit)) return t('nextSettings.invoices.wrongRate')
    if (value.paymentMethod === 'online' && !isValidPaymentUrl(value.onlinePaymentUrl)) {
      return t('nextSettings.invoices.wrongLink')
    }
    return ''
  }
})

const rateHint = computed(() => {
  const { currency, currencyPerCredit } = draft.value!
  const total = calculateInvoiceTotal('100', currencyPerCredit || DEFAULT_CURRENCY_PER_CREDIT)
  return isValidCurrencyPerCredit(currencyPerCredit) && total.ok
    ? t('nextSettings.invoices.example', { total: formatInvoiceAmount(total.amount, currency) })
    : undefined
})

const upload = async (kind: InvoiceAssetKind, input: HTMLInputElement) => {
  const file = input.files?.[0]
  input.value = '' // so that the same file can be chosen again
  if (!file) return
  await run(async () => {
    if (file.size > MAX_BYTES) throw new Error(t('nextSettings.invoices.tooLarge'))
    showImages(await api.uploadInvoiceAsset(kind, file))
    return t('nextSettings.invoices.uploaded')
  })
}
const remove = (kind: InvoiceAssetKind) =>
  run(async () => {
    showImages(await api.deleteInvoiceAsset(kind))
    return t('nextSettings.invoices.removed')
  })
</script>

<style scoped src="./settings.css"></style>
<style scoped>
:deep(.input.currency) {
  width: 96px;
}

.input.code {
  width: 130px;
}

img {
  max-width: 160px;
  max-height: 72px;
  padding: 4px;
  border: 1px solid var(--line);
  background: #fff;
}

.upload {
  cursor: pointer;
}

.upload input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
}

.upload:focus-within {
  outline: 2px solid var(--brand);
  outline-offset: 2px;
}

.upload.disabled {
  opacity: 0.6;
}
</style>
