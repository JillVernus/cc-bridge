import { describe, expect, test } from 'bun:test'

const componentSourcePath = new URL('./InvoiceSettings.vue', import.meta.url)

const readSource = async () => Bun.file(componentSourcePath).text()

describe('InvoiceSettings component', () => {
  test('uses admin-only preview routes, preserves unsaved text on asset mutations, and gates save on load', async () => {
    const source = await readSource()

    // Admin DB preview URL with monotonic cache-buster
    expect(source).toContain("api.invoiceAssetURL('logo', logoVersion)")
    expect(source).toContain("api.invoiceAssetURL('stamp', stampVersion)")
    expect(source).toContain("api.invoiceAssetURL('qr', qrVersion)")
    expect(source).toContain('logoVersion.value += 1')
    expect(source).toContain('stampVersion.value += 1')
    expect(source).toContain('qrVersion.value += 1')

    // Currency selector, currency-per-credit rate, and single-select bank/online payment mode
    expect(source).toContain('<v-combobox')
    expect(source).toContain('v-model="form.currency"')
    expect(source).toContain('@update:focused="handleCurrencyFocusChange"')
    expect(source).toContain('v-model="form.currencyPerCredit"')
    expect(source).toContain('@blur="normalizeCurrencyPerCreditField"')
    expect(source).toContain('currencyPerCreditError')
    expect(source).toContain('currencyPerCreditHint')
    expect(source).toContain('<v-switch')
    expect(source).toContain('v-model="form.allowUserSelfIssue"')
    expect(source).toContain('v-model="form.paymentMethod"')
    expect(source).toContain('v-if="form.paymentMethod === \'bank\'"')
    expect(source).toContain('v-model="form.onlinePaymentUrl"')
    expect(source).toContain('v-model="form.onlinePaymentMessage"')
    expect(source).toContain('hasUnsavedChanges')
    expect(source).toContain('savedOnlinePaymentUrl')
    expect(source).toContain('onlinePaymentUrlError')
    expect(source).toContain('currencyError')

    // Asset upload/delete only updates flags, never resets form fields, and guards concurrent mutations
    expect(source).toContain('applyAssetFlags(updated)')
    expect(source).toContain('file.size > MAX_ASSET_BYTES')
    expect(source).toContain('if (!loaded.value || isMutating.value)')

    // Load failure gates save, offers retry, and ignores stale responses
    expect(source).toContain(':disabled="loading || !loaded || isMutating"')
    expect(source).toContain('v-else-if="loadFailed"')
    expect(source).toContain("t('invoiceSettings.retry')")
    expect(source).toContain('if (requestId !== loadRequestId) return')

    // Closes modal after save while keeping snackbar outside v-dialog so save toast stays visible
    expect(source).toContain("emit('update:modelValue', false)")
    expect(source).toContain('error instanceof ApiError')
    expect(source.indexOf('<v-snackbar')).toBeGreaterThan(source.indexOf('</v-dialog>'))
  })
})
