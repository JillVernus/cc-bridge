import { describe, expect, test } from 'bun:test'

const componentSourcePath = new URL('./CreditHistory.vue', import.meta.url)

const readComponentSource = async () => Bun.file(componentSourcePath).text()

describe('CreditHistory component', () => {
  test('loads credit summary and transaction history through the credit API', async () => {
    const source = await readComponentSource()

    expect(source).toContain('api.getCreditSummary()')
    expect(source).toContain('api.listCreditTransactions')
    expect(source).toContain('api.listUsers()')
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
