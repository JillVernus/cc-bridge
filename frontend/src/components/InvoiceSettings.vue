<template>
  <v-dialog :model-value="modelValue" @update:model-value="$emit('update:modelValue', $event)" max-width="640">
    <v-card class="settings-card modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4">
        <v-icon class="mr-2">mdi-file-document-edit-outline</v-icon>
        {{ t('invoiceSettings.title') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="$emit('update:modelValue', false)" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="primary"
          @click="saveSettings"
          :loading="saving"
          :disabled="loading || !loaded || isMutating"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>

      <v-card-text class="modal-content">
        <div v-if="loading" class="text-center pa-6">
          <v-progress-circular indeterminate size="28" />
        </div>
        <div v-else-if="loadFailed" class="pa-4 text-center">
          <v-alert type="error" variant="tonal" density="compact" class="mb-4 text-left">
            {{ loadErrorMessage || t('invoiceSettings.loadFailed') }}
          </v-alert>
          <v-btn color="primary" variant="tonal" prepend-icon="mdi-refresh" @click="loadSettings">
            {{ t('invoiceSettings.retry') }}
          </v-btn>
        </div>
        <div v-else-if="loaded">
          <v-alert v-if="hasUnsavedChanges" type="info" variant="tonal" density="compact" class="mb-4">
            {{ t('invoiceSettings.unsavedChangesHint') }}
          </v-alert>

          <div class="section-title mb-2">{{ t('invoiceSettings.providerSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-text-field
              v-model="form.companyName"
              :label="t('invoiceSettings.companyName')"
              maxlength="200"
              density="compact"
              variant="outlined"
              class="mb-3"
              hide-details
            />
            <v-combobox
              v-model="form.currency"
              :items="currencyOptions"
              :label="t('invoiceSettings.currency')"
              :hint="t('invoiceSettings.currencyHint')"
              :error-messages="currencyError"
              maxlength="10"
              persistent-hint
              density="compact"
              variant="outlined"
              class="mb-3"
              @update:focused="handleCurrencyFocusChange"
            />
            <v-text-field
              v-model="form.currencyPerCredit"
              :label="t('invoiceSettings.currencyPerCredit')"
              :prefix="activeCurrencyPrefix"
              :hint="currencyPerCreditHint"
              :error-messages="currencyPerCreditError"
              inputmode="decimal"
              maxlength="20"
              persistent-hint
              density="compact"
              variant="outlined"
              @blur="normalizeCurrencyPerCreditField"
            />
          </v-card>

          <div class="section-title mb-2">{{ t('invoiceSettings.issuanceSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-switch
              v-model="form.allowUserSelfIssue"
              :label="t('invoiceSettings.allowUserSelfIssue')"
              :hint="t('invoiceSettings.allowUserSelfIssueHint')"
              persistent-hint
              color="primary"
              density="compact"
            />
          </v-card>

          <div class="section-title mb-2">{{ t('invoiceSettings.paymentSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-btn-toggle
              v-model="form.paymentMethod"
              mandatory
              density="compact"
              variant="outlined"
              divided
              color="primary"
              class="mb-4"
            >
              <v-btn value="bank" size="small">
                <v-icon start size="16">mdi-bank-outline</v-icon>
                {{ t('invoiceSettings.paymentMethodBank') }}
              </v-btn>
              <v-btn value="online" size="small">
                <v-icon start size="16">mdi-qrcode</v-icon>
                {{ t('invoiceSettings.paymentMethodOnline') }}
              </v-btn>
            </v-btn-toggle>

            <div v-if="form.paymentMethod === 'bank'">
              <v-text-field
                v-model="form.bankName"
                :label="t('invoiceSettings.bankName')"
                maxlength="200"
                density="compact"
                variant="outlined"
                class="mb-3"
                hide-details
              />
              <div class="d-flex ga-3 mb-3">
                <v-text-field
                  v-model="form.bankCode"
                  :label="t('invoiceSettings.bankCode')"
                  maxlength="200"
                  density="compact"
                  variant="outlined"
                  hide-details
                />
                <v-text-field
                  v-model="form.branchCode"
                  :label="t('invoiceSettings.branchCode')"
                  maxlength="200"
                  density="compact"
                  variant="outlined"
                  hide-details
                />
              </div>
              <v-text-field
                v-model="form.accountNumber"
                :label="t('invoiceSettings.accountNumber')"
                maxlength="200"
                density="compact"
                variant="outlined"
                class="mb-3"
                hide-details
              />
              <v-text-field
                v-model="form.accountHolder"
                :label="t('invoiceSettings.accountHolder')"
                :hint="t('invoiceSettings.accountHolderHint')"
                maxlength="200"
                persistent-hint
                density="compact"
                variant="outlined"
              />
            </div>

            <div v-else>
              <v-text-field
                v-model="form.onlinePaymentUrl"
                :label="t('invoiceSettings.onlinePaymentUrl')"
                :hint="t('invoiceSettings.onlinePaymentUrlHint')"
                :error-messages="onlinePaymentUrlError"
                placeholder="https://..."
                type="url"
                maxlength="1000"
                persistent-hint
                density="compact"
                variant="outlined"
                class="mb-4"
              />

              <v-textarea
                v-model="form.onlinePaymentMessage"
                :label="t('invoiceSettings.onlinePaymentMessage')"
                :placeholder="t('invoiceSettings.onlinePaymentMessagePlaceholder')"
                :hint="t('invoiceSettings.onlinePaymentMessageHint')"
                maxlength="500"
                rows="2"
                auto-grow
                persistent-hint
                density="compact"
                variant="outlined"
                class="mb-4"
              />

              <div class="asset-box">
                <div class="text-subtitle-2 mb-1">{{ t('invoiceSettings.qrTitle') }}</div>
                <div class="text-caption text-medium-emphasis mb-2">{{ t('invoiceSettings.imageHint') }}</div>
                <div class="asset-preview qr-preview mb-2">
                  <img
                    v-if="hasQr"
                    :src="api.invoiceAssetURL('qr', qrVersion)"
                    alt="Payment QR code preview"
                    class="asset-preview-img"
                  />
                  <span v-else class="text-caption text-medium-emphasis text-center px-2">
                    {{ t('invoiceSettings.noQr') }}
                  </span>
                </div>
                <input
                  ref="qrInputRef"
                  type="file"
                  accept="image/png,image/jpeg,image/webp"
                  class="d-none"
                  @change="handleAssetSelected('qr', $event)"
                />
                <div class="d-flex ga-2">
                  <v-btn
                    size="small"
                    variant="tonal"
                    color="primary"
                    prepend-icon="mdi-upload"
                    :loading="uploadingQr"
                    :disabled="isMutating"
                    @click="triggerFilePicker('qr')"
                  >
                    {{ hasQr ? t('invoiceSettings.replace') : t('invoiceSettings.upload') }}
                  </v-btn>
                  <v-btn
                    v-if="hasQr"
                    size="small"
                    variant="text"
                    color="error"
                    :loading="deletingQr"
                    :disabled="isMutating"
                    @click="removeAsset('qr')"
                  >
                    {{ t('invoiceSettings.remove') }}
                  </v-btn>
                </div>
              </div>
            </div>
          </v-card>

          <div class="section-title mb-2">{{ t('invoiceSettings.imagesSection') }}</div>
          <v-card variant="outlined" class="pa-3">
            <div class="text-caption text-medium-emphasis mb-3">{{ t('invoiceSettings.imageHint') }}</div>

            <div class="asset-grid">
              <div class="asset-box">
                <div class="text-subtitle-2 mb-2">{{ t('invoiceSettings.logoTitle') }}</div>
                <div class="asset-preview mb-2">
                  <img
                    v-if="hasLogo"
                    :src="api.invoiceAssetURL('logo', logoVersion)"
                    alt="Company logo preview"
                    class="asset-preview-img"
                  />
                  <span v-else class="text-caption text-medium-emphasis text-center px-2">
                    {{ t('invoiceSettings.noLogo') }}
                  </span>
                </div>
                <input
                  ref="logoInputRef"
                  type="file"
                  accept="image/png,image/jpeg,image/webp"
                  class="d-none"
                  @change="handleAssetSelected('logo', $event)"
                />
                <div class="d-flex ga-2">
                  <v-btn
                    size="small"
                    variant="tonal"
                    color="primary"
                    prepend-icon="mdi-upload"
                    :loading="uploadingLogo"
                    :disabled="isMutating"
                    @click="triggerFilePicker('logo')"
                  >
                    {{ hasLogo ? t('invoiceSettings.replace') : t('invoiceSettings.upload') }}
                  </v-btn>
                  <v-btn
                    v-if="hasLogo"
                    size="small"
                    variant="text"
                    color="error"
                    :loading="deletingLogo"
                    :disabled="isMutating"
                    @click="removeAsset('logo')"
                  >
                    {{ t('invoiceSettings.remove') }}
                  </v-btn>
                </div>
              </div>

              <div class="asset-box">
                <div class="text-subtitle-2 mb-2">{{ t('invoiceSettings.stampTitle') }}</div>
                <div class="asset-preview mb-2">
                  <img
                    v-if="hasStamp"
                    :src="api.invoiceAssetURL('stamp', stampVersion)"
                    alt="Company stamp preview"
                    class="asset-preview-img"
                  />
                  <span v-else class="text-caption text-medium-emphasis text-center px-2">
                    {{ t('invoiceSettings.noStamp') }}
                  </span>
                </div>
                <input
                  ref="stampInputRef"
                  type="file"
                  accept="image/png,image/jpeg,image/webp"
                  class="d-none"
                  @change="handleAssetSelected('stamp', $event)"
                />
                <div class="d-flex ga-2">
                  <v-btn
                    size="small"
                    variant="tonal"
                    color="primary"
                    prepend-icon="mdi-upload"
                    :loading="uploadingStamp"
                    :disabled="isMutating"
                    @click="triggerFilePicker('stamp')"
                  >
                    {{ hasStamp ? t('invoiceSettings.replace') : t('invoiceSettings.upload') }}
                  </v-btn>
                  <v-btn
                    v-if="hasStamp"
                    size="small"
                    variant="text"
                    color="error"
                    :loading="deletingStamp"
                    :disabled="isMutating"
                    @click="removeAsset('stamp')"
                  >
                    {{ t('invoiceSettings.remove') }}
                  </v-btn>
                </div>
              </div>
            </div>
          </v-card>
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>

  <v-snackbar v-model="snackbar.show" :color="snackbar.color" :timeout="3000">
    {{ snackbar.text }}
  </v-snackbar>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  ApiError,
  api,
  type InvoiceAssetKind,
  type InvoicePaymentMethod,
  type InvoiceProviderSettings
} from '../services/api'
import {
  DEFAULT_CURRENCY_PER_CREDIT,
  DEFAULT_INVOICE_CURRENCY,
  INVOICE_CURRENCY_PRESETS,
  calculateInvoiceTotal,
  formatCurrencyPerCreditDisplay,
  formatInvoiceAmount,
  invoiceCurrencyPrefix,
  isValidCurrencyPerCredit,
  normalizeCurrencyPerCredit,
  normalizeInvoiceCurrency,
  parseCurrencyPerCredit
} from '../utils/invoiceCurrency'

const MAX_ASSET_BYTES = 2 * 1024 * 1024
const currencyOptions = [...INVOICE_CURRENCY_PRESETS]

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const { t } = useI18n()

const loading = ref(false)
const loaded = ref(false)
const loadFailed = ref(false)
const loadErrorMessage = ref('')
const saving = ref(false)
const uploadingLogo = ref(false)
const uploadingStamp = ref(false)
const uploadingQr = ref(false)
const deletingLogo = ref(false)
const deletingStamp = ref(false)
const deletingQr = ref(false)
const hasLogo = ref(false)
const hasStamp = ref(false)
const hasQr = ref(false)
const logoVersion = ref(1)
const stampVersion = ref(1)
const qrVersion = ref(1)
let loadRequestId = 0
const logoInputRef = ref<HTMLInputElement | null>(null)
const stampInputRef = ref<HTMLInputElement | null>(null)
const qrInputRef = ref<HTMLInputElement | null>(null)
const snackbar = ref({ show: false, text: '', color: 'success' })

const form = ref<{
  companyName: string
  currency: string | null
  currencyPerCredit: string
  allowUserSelfIssue: boolean
  paymentMethod: InvoicePaymentMethod
  bankName: string
  bankCode: string
  branchCode: string
  accountNumber: string
  accountHolder: string
  onlinePaymentUrl: string
  onlinePaymentMessage: string
}>({
  companyName: '',
  currency: DEFAULT_INVOICE_CURRENCY,
  currencyPerCredit: DEFAULT_CURRENCY_PER_CREDIT,
  allowUserSelfIssue: false,
  paymentMethod: 'bank',
  bankName: '',
  bankCode: '',
  branchCode: '',
  accountNumber: '',
  accountHolder: '',
  onlinePaymentUrl: '',
  onlinePaymentMessage: ''
})

const savedOnlinePaymentUrl = ref('')
const savedFormSnapshot = ref('')

const isValidCurrencyCode = (value: string | null): boolean => {
  const cleaned = String(value ?? '')
    .trim()
    .toUpperCase()
  return cleaned === '' || /^[A-Z]{2,10}$/.test(cleaned)
}

const isValidOnlinePaymentUrl = (value: string): boolean => {
  const cleaned = value.trim()
  if (cleaned === '') return true
  if (cleaned.length > 1000) return false
  for (let i = 0; i < cleaned.length; i += 1) {
    const code = cleaned.charCodeAt(i)
    if (code <= 0x20 || code === 0x7f || (code >= 0x80 && code <= 0x9f) || /\s/.test(cleaned[i])) {
      return false
    }
  }
  try {
    const parsed = new URL(cleaned)
    return (
      (parsed.protocol === 'http:' || parsed.protocol === 'https:') &&
      parsed.hostname !== '' &&
      parsed.username === '' &&
      parsed.password === ''
    )
  } catch {
    return false
  }
}

const activeCurrencyCode = computed(() => normalizeInvoiceCurrency(form.value.currency ?? undefined))
const activeCurrencyPrefix = computed(() => invoiceCurrencyPrefix(activeCurrencyCode.value).trim())

const currencyError = computed(() =>
  isValidCurrencyCode(form.value.currency) ? '' : t('invoiceSettings.invalidCurrency')
)

const currencyPerCreditError = computed(() =>
  isValidCurrencyPerCredit(form.value.currencyPerCredit) ? '' : t('invoiceSettings.invalidCurrencyPerCredit')
)

const currencyPerCreditHint = computed(() => {
  const parsed = parseCurrencyPerCredit(form.value.currencyPerCredit)
  if (!parsed) {
    return t('invoiceSettings.currencyPerCreditHint')
  }
  const sample = calculateInvoiceTotal('100', parsed.canonical)
  if (!sample.ok) {
    return t('invoiceSettings.currencyPerCreditHint')
  }
  const rate = formatInvoiceAmount(formatCurrencyPerCreditDisplay(parsed.canonical), activeCurrencyCode.value)
  const sampleTotal = formatInvoiceAmount(sample.amount, activeCurrencyCode.value)
  return t('invoiceSettings.currencyPerCreditPreview', { rate, sampleTotal })
})

const onlinePaymentUrlError = computed(() =>
  form.value.paymentMethod === 'online' && !isValidOnlinePaymentUrl(form.value.onlinePaymentUrl)
    ? t('invoiceSettings.invalidPaymentUrl')
    : ''
)

const serializeFormSnapshot = () => {
  const parsedRate = parseCurrencyPerCredit(form.value.currencyPerCredit)
  return JSON.stringify({
    companyName: form.value.companyName.trim(),
    currency:
      String(form.value.currency ?? '')
        .trim()
        .toUpperCase() || DEFAULT_INVOICE_CURRENCY,
    currencyPerCredit: parsedRate ? parsedRate.canonical : form.value.currencyPerCredit.trim(),
    allowUserSelfIssue: !!form.value.allowUserSelfIssue,
    paymentMethod: form.value.paymentMethod,
    bankName: form.value.bankName.trim(),
    bankCode: form.value.bankCode.trim(),
    branchCode: form.value.branchCode.trim(),
    accountNumber: form.value.accountNumber.trim(),
    accountHolder: form.value.accountHolder.trim(),
    onlinePaymentUrl: form.value.onlinePaymentUrl.trim(),
    onlinePaymentMessage: form.value.onlinePaymentMessage.trim()
  })
}

const hasUnsavedChanges = computed(() => loaded.value && serializeFormSnapshot() !== savedFormSnapshot.value)

const isMutating = computed(
  () =>
    saving.value ||
    uploadingLogo.value ||
    uploadingStamp.value ||
    uploadingQr.value ||
    deletingLogo.value ||
    deletingStamp.value ||
    deletingQr.value
)

const extractErrorMessage = (error: unknown, fallback: string): string => {
  if (error instanceof ApiError && error.payload && typeof error.payload === 'object' && 'message' in error.payload) {
    const serverMessage = (error.payload as { message?: unknown }).message
    if (typeof serverMessage === 'string' && serverMessage.trim()) {
      return serverMessage
    }
  }
  if (error instanceof Error && error.message.trim()) {
    return error.message
  }
  return fallback
}

const showSnackbar = (text: string, color: string) => {
  snackbar.value = { show: true, text, color }
}

const normalizeCurrencyField = () => {
  const cleaned = String(form.value.currency ?? '')
    .trim()
    .toUpperCase()
  form.value.currency = cleaned || DEFAULT_INVOICE_CURRENCY
}

const handleCurrencyFocusChange = (focused: boolean) => {
  if (!focused) {
    normalizeCurrencyField()
  }
}

const normalizeCurrencyPerCreditField = () => {
  const parsed = parseCurrencyPerCredit(form.value.currencyPerCredit)
  if (parsed) {
    form.value.currencyPerCredit = parsed.canonical
  }
}

const applySettings = (settings: InvoiceProviderSettings) => {
  form.value = {
    companyName: settings.companyName || '',
    currency: settings.currency || DEFAULT_INVOICE_CURRENCY,
    currencyPerCredit: normalizeCurrencyPerCredit(settings.currencyPerCredit),
    allowUserSelfIssue: !!settings.allowUserSelfIssue,
    paymentMethod: settings.paymentMethod === 'online' ? 'online' : 'bank',
    bankName: settings.bankName || '',
    bankCode: settings.bankCode || '',
    branchCode: settings.branchCode || '',
    accountNumber: settings.accountNumber || '',
    accountHolder: settings.accountHolder || '',
    onlinePaymentUrl: settings.onlinePaymentUrl || '',
    onlinePaymentMessage: settings.onlinePaymentMessage || ''
  }
  savedOnlinePaymentUrl.value = form.value.onlinePaymentUrl
  savedFormSnapshot.value = serializeFormSnapshot()
  hasLogo.value = !!settings.hasLogo
  hasStamp.value = !!settings.hasStamp
  hasQr.value = !!settings.hasQr
}

const applyAssetFlags = (settings: InvoiceProviderSettings) => {
  hasLogo.value = !!settings.hasLogo
  hasStamp.value = !!settings.hasStamp
  hasQr.value = !!settings.hasQr
}

const loadSettings = async () => {
  const requestId = ++loadRequestId
  loading.value = true
  loaded.value = false
  loadFailed.value = false
  loadErrorMessage.value = ''
  try {
    const settings = await api.getInvoiceSettings()
    if (requestId !== loadRequestId) return
    applySettings(settings)
    loaded.value = true
    logoVersion.value += 1
    stampVersion.value += 1
    qrVersion.value += 1
  } catch (error: unknown) {
    if (requestId !== loadRequestId) return
    loadFailed.value = true
    loadErrorMessage.value = extractErrorMessage(error, t('invoiceSettings.loadError'))
  } finally {
    if (requestId === loadRequestId) {
      loading.value = false
    }
  }
}

const saveSettings = async () => {
  if (!loaded.value || isMutating.value) return
  normalizeCurrencyField()
  normalizeCurrencyPerCreditField()
  if (currencyError.value) {
    showSnackbar(currencyError.value, 'error')
    return
  }
  if (currencyPerCreditError.value) {
    showSnackbar(currencyPerCreditError.value, 'error')
    return
  }
  if (onlinePaymentUrlError.value) {
    showSnackbar(onlinePaymentUrlError.value, 'error')
    return
  }
  const effectiveOnlineUrl =
    form.value.paymentMethod === 'bank' && !isValidOnlinePaymentUrl(form.value.onlinePaymentUrl)
      ? savedOnlinePaymentUrl.value
      : form.value.onlinePaymentUrl
  saving.value = true
  try {
    const updated = await api.updateInvoiceSettings({
      ...form.value,
      currency: String(form.value.currency ?? DEFAULT_INVOICE_CURRENCY),
      currencyPerCredit: normalizeCurrencyPerCredit(form.value.currencyPerCredit),
      onlinePaymentUrl: effectiveOnlineUrl
    })
    applySettings(updated)
    showSnackbar(t('invoiceSettings.saveSuccess'), 'success')
    emit('update:modelValue', false)
  } catch (error: unknown) {
    showSnackbar(extractErrorMessage(error, t('invoiceSettings.saveError')), 'error')
  } finally {
    saving.value = false
  }
}

const triggerFilePicker = (kind: InvoiceAssetKind) => {
  if (isMutating.value) return
  if (kind === 'logo') {
    logoInputRef.value?.click()
  } else if (kind === 'stamp') {
    stampInputRef.value?.click()
  } else {
    qrInputRef.value?.click()
  }
}

const handleAssetSelected = async (kind: InvoiceAssetKind, event: Event) => {
  const input = event.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (!file) return

  if (!loaded.value || isMutating.value) {
    if (input) {
      input.value = ''
    }
    return
  }

  if (file.size > MAX_ASSET_BYTES) {
    showSnackbar(t('invoiceSettings.fileTooLarge'), 'error')
    if (input) {
      input.value = ''
    }
    return
  }

  const uploadingRef = kind === 'logo' ? uploadingLogo : kind === 'stamp' ? uploadingStamp : uploadingQr
  uploadingRef.value = true
  try {
    const updated = await api.uploadInvoiceAsset(kind, file)
    applyAssetFlags(updated)
    if (kind === 'logo') {
      logoVersion.value += 1
    } else if (kind === 'stamp') {
      stampVersion.value += 1
    } else {
      qrVersion.value += 1
    }
    showSnackbar(t('invoiceSettings.uploadSuccess'), 'success')
  } catch (error: unknown) {
    showSnackbar(extractErrorMessage(error, t('invoiceSettings.uploadError')), 'error')
  } finally {
    uploadingRef.value = false
    if (input) {
      input.value = ''
    }
  }
}

const removeAsset = async (kind: InvoiceAssetKind) => {
  if (!loaded.value || isMutating.value) return
  const deletingRef = kind === 'logo' ? deletingLogo : kind === 'stamp' ? deletingStamp : deletingQr
  deletingRef.value = true
  try {
    const updated = await api.deleteInvoiceAsset(kind)
    applyAssetFlags(updated)
    showSnackbar(t('invoiceSettings.deleteSuccess'), 'success')
  } catch (error: unknown) {
    showSnackbar(extractErrorMessage(error, t('invoiceSettings.deleteError')), 'error')
  } finally {
    deletingRef.value = false
  }
}

watch(
  () => props.modelValue,
  open => {
    if (open) {
      loadSettings()
    } else {
      loadRequestId += 1
      loading.value = false
    }
  }
)
</script>

<style scoped>
.modal-card {
  display: flex;
  flex-direction: column;
  max-height: 85vh;
}

.modal-header {
  flex-shrink: 0;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}

.modal-content {
  flex: 1;
  overflow-y: auto;
  min-height: 0;
  padding: 16px;
}

.modal-action-btn {
  width: 36px;
  height: 36px;
}

.section-title {
  font-size: 0.875rem;
  font-weight: 600;
}

.asset-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 16px;
}

.asset-box {
  display: flex;
  flex-direction: column;
}

.asset-preview {
  height: 96px;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px dashed rgba(var(--v-theme-on-surface), 0.24);
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.03);
  padding: 8px;
  overflow: hidden;
}

.asset-preview-img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}

.qr-preview {
  width: 140px;
  height: 140px;
}
</style>
