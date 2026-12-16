import { describe, expect, test } from 'bun:test'
import { parse } from 'vue/compiler-sfc'

const componentSourcePath = new URL('./CreditHistory.vue', import.meta.url)

const readComponentSource = async () => Bun.file(componentSourcePath).text()

const loadCreditHistoryHelpers = async () => {
  const source = await readComponentSource()
  const { descriptor } = parse(source, { filename: 'CreditHistory.vue' })
  expect(descriptor.script?.content).toBeDefined()

  const transpiler = new Bun.Transpiler({ loader: 'ts', target: 'browser' })
  const code = transpiler
    .transformSync(descriptor.script!.content)
    .replace(/export const ([A-Za-z0-9_]+) =/g, 'const $1 =')
    .replace(/export\s*\{\};?/g, '')
  const helpers: Record<string, unknown> = {}
  new Function(
    'exports',
    `${code}
exports.buildCreditTransactionFilter = buildCreditTransactionFilter
exports.buildCreditTransactionListRequest = buildCreditTransactionListRequest
exports.resolveCreditTransactionTimestamp = resolveCreditTransactionTimestamp
exports.formatCreditHistoryTokens = formatCreditHistoryTokens
exports.hasCreditCostBreakdown = hasCreditCostBreakdown`
  )(helpers)
  return helpers
}

describe('CreditHistory component', () => {
  test('loads balance separately from server-filtered transaction history', async () => {
    const source = await readComponentSource()

    expect(source).toContain('const loadSummary = async () =>')
    expect(source).toContain('api.getCreditSummary()')
    expect(source).toContain('api.listCreditTransactions(')
    expect(source).toContain('buildCreditTransactionListRequest({')
    expect(source).toContain('api.listUsers()')
    expect(source).not.toContain('transactions.value = creditSummary.transactions')
    expect(source).not.toContain('transactions.value.filter')
  })

  test('builds server-side transaction filters for both regular users and admins', async () => {
    const { buildCreditTransactionFilter } = await loadCreditHistoryHelpers()

    expect(
      buildCreditTransactionFilter({ isAdminUser: false, selectedType: 'debit', selectedUserId: 'user-2' })
    ).toEqual({
      limit: 100,
      type: 'debit'
    })
    expect(
      buildCreditTransactionFilter({ isAdminUser: true, selectedType: 'grant', selectedUserId: 'user-2' })
    ).toEqual({
      limit: 100,
      type: 'grant',
      userId: 'user-2'
    })
    expect(buildCreditTransactionFilter({ isAdminUser: true, selectedType: 'all', selectedUserId: 'all' })).toEqual({
      limit: 100
    })
  })

  test('builds the admin transaction list request with the selected userId', async () => {
    const { buildCreditTransactionListRequest } = await loadCreditHistoryHelpers()

    expect(
      buildCreditTransactionListRequest({ isAdminUser: true, selectedType: 'debit', selectedUserId: 'user-selected' })
    ).toEqual({
      filter: {
        limit: 100,
        type: 'debit',
        userId: 'user-selected'
      }
    })
  })

  test('builds the normal-user transaction list request without a selected userId', async () => {
    const { buildCreditTransactionListRequest } = await loadCreditHistoryHelpers()

    expect(
      buildCreditTransactionListRequest({ isAdminUser: false, selectedType: 'grant', selectedUserId: 'admin-selected' })
    ).toEqual({
      filter: {
        limit: 100,
        type: 'grant'
      }
    })
  })

  test('falls back from missing invalid and Go zero request timestamps to createdAt', async () => {
    const { resolveCreditTransactionTimestamp } = await loadCreditHistoryHelpers()
    const createdAt = '2026-07-05T03:30:00Z'

    expect(resolveCreditTransactionTimestamp({ requestTime: undefined, createdAt })).toBe(createdAt)
    expect(resolveCreditTransactionTimestamp({ requestTime: 'not-a-date', createdAt })).toBe(createdAt)
    expect(resolveCreditTransactionTimestamp({ requestTime: '0001-01-01T00:00:00Z', createdAt })).toBe(createdAt)
    expect(resolveCreditTransactionTimestamp({ requestTime: '2026-07-05T03:31:00Z', createdAt })).toBe(
      '2026-07-05T03:31:00Z'
    )
  })

  test('falls back from Go zero request time on transaction-shaped grant data', async () => {
    const { resolveCreditTransactionTimestamp } = await loadCreditHistoryHelpers()
    const transaction = {
      id: 'credit-txn-1',
      userId: 'user-1',
      username: 'alice',
      type: 'grant',
      amount: 25,
      balanceBefore: 10,
      balanceAfter: 35,
      actorUserId: 'admin-1',
      actorUsername: 'admin',
      remark: 'manual grant',
      requestTime: '0001-01-01T00:00:00Z',
      createdAt: '2026-07-05T03:35:00Z'
    }

    expect(resolveCreditTransactionTimestamp(transaction)).toBe(transaction.createdAt)
  })

  test('renders credit history with spend columns and no hidden details', async () => {
    const source = await readComponentSource()

    expect(source).toContain('mdi-cash-plus')
    expect(source).toContain('mdi-cash-minus')
    expect(source).toContain('mdi-refresh')
    expect(source).toContain("item.type === 'grant'")
    expect(source).toContain("item.type === 'debit'")
    expect(source).toContain("{ title: 'Type', key: 'type'")
    expect(source).toContain("{ title: 'Time', key: 'createdAt'")
    expect(source).toContain("{ title: 'Request ID', key: 'sourceRequestLogId'")
    expect(source).toContain("{ title: 'Model', key: 'model'")
    expect(source).toContain("{ title: 'Tokens', key: 'tokens'")
    expect(source).toContain("{ title: 'Amount', key: 'amount'")
    expect(source).toContain("{ title: 'Remain Balance', key: 'balanceAfter'")
    expect(source).not.toContain("{ title: 'Details', key: 'details'")
    expect(source).toContain('formatCreditHistoryTokens(item)')
    expect(source).toContain('hasCreditCostBreakdown(item)')
    expect(source).toContain('item.model')
    expect(source).toContain('item.sourceRequestLogId')
    expect(source).toContain('item.remark')
    expect(source).not.toContain('Admin:')
    expect(source).not.toContain('item.actorUsername')
    expect(source).not.toContain('item.actorUserId')
    expect(source).not.toContain('item.endpoint')
    expect(source).not.toContain('item.providerName')
  })

  test('formats tokens and cost breakdown data from request logs', async () => {
    const { formatCreditHistoryTokens, hasCreditCostBreakdown } = await loadCreditHistoryHelpers()

    expect(
      formatCreditHistoryTokens({
        inputTokens: 1200,
        outputTokens: 450,
        cacheCreationInputTokens: 0,
        cacheReadInputTokens: 300
      })
    ).toBe('1.20K ↑ / 450 ↓ / 300 ⚡')
    expect(formatCreditHistoryTokens({ inputTokens: 0, outputTokens: 0 })).toBe('-')
    expect(hasCreditCostBreakdown({ inputCost: 0.01, outputCost: 0 })).toBe(true)
    expect(hasCreditCostBreakdown({ inputCost: 0, outputCost: 0, cacheCreationCost: 0, cacheReadCost: 0 })).toBe(false)
  })

  test('uses compact Vuetify filters and a dense transaction table', async () => {
    const source = await readComponentSource()

    expect(source).toContain('<v-btn-toggle v-model="selectedType"')
    expect(source).toContain('<v-select')
    expect(source).toContain('<v-data-table')
    expect(source).toContain('density="compact"')
    expect(source).toContain('defineProps<{ currentUser: CurrentUser | null }>()')
  })

  test('issues and retains printable invoices from the credits page', async () => {
    const source = await readComponentSource()

    expect(source).toContain('Issue top-up invoice')
    expect(source).toContain('<v-dialog v-model="showInvoiceDialog" max-width="500">')
    expect(source).toContain('@click="openInvoiceDialog"')
    expect(source).toContain('canOpenIssueInvoiceDialog')
    expect(source).toContain('allowUserSelfIssue')
    expect(source).toContain('invoiceTargetUserOptions')
    expect(source).toContain('v-model="selectedInvoiceUserId"')
    expect(source).toContain('isAdminUser.value ? selectedInvoiceUserId.value : undefined')
    expect(source).toContain('api.listInvoices()')
    expect(source).toContain('api.invoicePrintURL(item.invoiceNumber)')
    expect(source).toContain('Open / Print')
    expect(source).toContain(':disabled="!canIssueInvoice"')
    expect(source).toContain('Number.isInteger(amount)')
    expect(source).toContain('step="1"')
    expect(source).toContain('{{ activeInvoiceCurrency }}')
    expect(source).toContain('{{ activeInvoiceRateLabel }}')
    expect(source).toContain('suffix="credits"')
    expect(source).toContain('invoiceTotalPreviewText')
    expect(source).toContain('invoicePreviewError')
    expect(source).toContain('calculateInvoiceTotal(')
    expect(source).toContain('item.creditQuantity')
    expect(source).toContain('extractInvoiceErrorMessage')
    expect(source).toContain('err instanceof ApiError')
    expect(source).toContain('formatInvoiceAmount(item.creditAmount, item.currency)')
    expect(source).toContain('!refreshingInvoiceCurrency.value')
    expect(source).toContain('loadingInvoices.value = false')
  })
})
