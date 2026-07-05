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
exports.resolveCreditTransactionTimestamp = resolveCreditTransactionTimestamp`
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

    expect(buildCreditTransactionFilter({ isAdminUser: false, selectedType: 'debit', selectedUserId: 'user-2' })).toEqual(
      {
        limit: 100,
        type: 'debit'
      }
    )
    expect(buildCreditTransactionFilter({ isAdminUser: true, selectedType: 'grant', selectedUserId: 'user-2' })).toEqual(
      {
        limit: 100,
        type: 'grant',
        userId: 'user-2'
      }
    )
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

  test('renders grants and debits with operational row details', async () => {
    const source = await readComponentSource()

    expect(source).toContain('mdi-cash-plus')
    expect(source).toContain('mdi-cash-minus')
    expect(source).toContain('mdi-refresh')
    expect(source).toContain("item.type === 'grant'")
    expect(source).toContain("item.type === 'debit'")
    expect(source).toContain('item.model')
    expect(source).toContain('item.endpoint')
    expect(source).toContain('item.providerName')
    expect(source).toContain('item.sourceRequestLogId')
    expect(source).toContain('item.actorUsername')
    expect(source).toContain('item.remark')
  })

  test('uses compact Vuetify filters and a dense transaction table', async () => {
    const source = await readComponentSource()

    expect(source).toContain('<v-btn-toggle v-model="selectedType"')
    expect(source).toContain('<v-select')
    expect(source).toContain('<v-data-table')
    expect(source).toContain('density="compact"')
    expect(source).toContain('defineProps<{ currentUser: CurrentUser | null }>()')
  })
})
