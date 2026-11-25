import { describe, expect, test } from 'bun:test'

const componentSourcePath = new URL('./InvoiceSettings.vue', import.meta.url)

const readSource = async () => Bun.file(componentSourcePath).text()

describe('InvoiceSettings component', () => {
  test('uses admin-only preview routes, preserves unsaved text on asset mutations, and gates save on load', async () => {
    const source = await readSource()

    // Admin DB preview URL with monotonic cache-buster
    expect(source).toContain("api.invoiceAssetURL('logo', logoVersion)")
    expect(source).toContain("api.invoiceAssetURL('stamp', stampVersion)")
    expect(source).toContain('logoVersion.value += 1')
    expect(source).toContain('stampVersion.value += 1')

    // Asset upload/delete only updates flags, never resets form fields, and guards concurrent mutations
    expect(source).toContain('applyAssetFlags(updated)')
    expect(source).toContain('file.size > MAX_ASSET_BYTES')
    expect(source).toContain('if (!loaded.value || isMutating.value)')

    // Load failure gates save, offers retry, and ignores stale responses
    expect(source).toContain(':disabled="loading || !loaded || isMutating"')
    expect(source).toContain('v-else-if="loadFailed"')
    expect(source).toContain("t('invoiceSettings.retry')")
    expect(source).toContain('if (requestId !== loadRequestId) return')

    // Backend message extraction and snackbar outside v-dialog
    expect(source).toContain('error instanceof ApiError')
    expect(source.indexOf('<v-snackbar')).toBeGreaterThan(source.indexOf('</v-dialog>'))
  })
})
