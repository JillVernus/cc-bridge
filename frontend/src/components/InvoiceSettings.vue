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
          <div class="section-title mb-2">{{ t('invoiceSettings.providerSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-text-field
              v-model="form.companyName"
              :label="t('invoiceSettings.companyName')"
              maxlength="200"
              density="compact"
              variant="outlined"
              hide-details
            />
          </v-card>

          <div class="section-title mb-2">{{ t('invoiceSettings.bankSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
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
import { ApiError, api, type InvoiceAssetKind, type InvoiceProviderSettings } from '../services/api'

const MAX_ASSET_BYTES = 2 * 1024 * 1024

const props = defineProps<{
  modelValue: boolean
}>()

defineEmits<{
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
const deletingLogo = ref(false)
const deletingStamp = ref(false)
const hasLogo = ref(false)
const hasStamp = ref(false)
const logoVersion = ref(1)
const stampVersion = ref(1)
let loadRequestId = 0
const logoInputRef = ref<HTMLInputElement | null>(null)
const stampInputRef = ref<HTMLInputElement | null>(null)
const snackbar = ref({ show: false, text: '', color: 'success' })

const form = ref({
  companyName: '',
  bankName: '',
  bankCode: '',
  branchCode: '',
  accountNumber: '',
  accountHolder: ''
})

const isMutating = computed(
  () => saving.value || uploadingLogo.value || uploadingStamp.value || deletingLogo.value || deletingStamp.value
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

const applySettings = (settings: InvoiceProviderSettings) => {
  form.value = {
    companyName: settings.companyName || '',
    bankName: settings.bankName || '',
    bankCode: settings.bankCode || '',
    branchCode: settings.branchCode || '',
    accountNumber: settings.accountNumber || '',
    accountHolder: settings.accountHolder || ''
  }
  hasLogo.value = !!settings.hasLogo
  hasStamp.value = !!settings.hasStamp
}

const applyAssetFlags = (settings: InvoiceProviderSettings) => {
  hasLogo.value = !!settings.hasLogo
  hasStamp.value = !!settings.hasStamp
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
  saving.value = true
  try {
    const updated = await api.updateInvoiceSettings(form.value)
    applySettings(updated)
    showSnackbar(t('invoiceSettings.saveSuccess'), 'success')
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
  } else {
    stampInputRef.value?.click()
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

  const uploadingRef = kind === 'logo' ? uploadingLogo : uploadingStamp
  uploadingRef.value = true
  try {
    const updated = await api.uploadInvoiceAsset(kind, file)
    applyAssetFlags(updated)
    if (kind === 'logo') {
      logoVersion.value += 1
    } else {
      stampVersion.value += 1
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
  const deletingRef = kind === 'logo' ? deletingLogo : deletingStamp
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
</style>
