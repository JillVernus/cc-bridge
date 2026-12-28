import { describe, expect, test } from 'bun:test'

const reportViewSourcePath = new URL('./ReportView.vue', import.meta.url)
const logTypesSourcePath = new URL('../services/types/logs.ts', import.meta.url)

const readReportViewSource = async () => Bun.file(reportViewSourcePath).text()
const readLogTypesSource = async () => Bun.file(logTypesSourcePath).text()

describe('ReportView Avg TPS', () => {
  test('renders Avg TPS in report summary, charts, breakdown tables, and CSV export', async () => {
    const source = await readReportViewSource()

    expect(source).toContain("t('report.avgTps')")
    expect(source).toContain('fmtTps(stats?.avgTps ?? 0)')
    expect(source).toContain('dailyTpsSeries')
    expect(source).toContain('dailyTpsOptions')
    expect(source).toContain('dp.avgTps')
    expect(source).toContain('fmtTps(row.avgTps)')
    expect(source).toContain("'Avg TPS'")
    expect(source).toContain('r.avgTps.toFixed(1)')
  })

  test('models Avg TPS in report API response types', async () => {
    const source = await readLogTypesSource()
    const dailyStatsType = source.slice(
      source.indexOf('export interface DailyStatsDataPoint'),
      source.indexOf('export interface DailyStatsResponse')
    )

    expect(source).toContain('avgTps: number')
    expect(source).toContain('avgTpsSampleCount: number')
    expect(dailyStatsType).toContain('avgTps: number')
    expect(dailyStatsType).toContain('avgTpsSampleCount: number')
  })
})

describe('ReportView breakdown sorting', () => {
  test('supports clicking breakdown table headers to toggle sort order', async () => {
    const source = await readReportViewSource()

    expect(source).toContain("const breakdownSortColumn = ref<BreakdownSortColumn>('cost')")
    expect(source).toContain("const breakdownSortDirection = ref<SortDirection>('desc')")
    expect(source).toContain('const toggleBreakdownSort = (column: BreakdownSortColumn) =>')
    expect(source).toContain('displaySubscriptionAccount(row.key)')
    expect(source).toContain('sortBreakdownRows(toRows(stats.value?.byModel))')
    expect(source).toContain('aria-sort')
    expect(source).toContain("toggleBreakdownSort('name')")
    expect(source).toContain("toggleBreakdownSort('requests')")
    expect(source).toContain("toggleBreakdownSort('avgTps')")
    expect(source).toContain("toggleBreakdownSort('avgCostPerReq')")
  })
})

describe('ReportView role-aware scope', () => {
  test('hides channel breakdown for regular users and sends admin report scope only for admins', async () => {
    const source = await readReportViewSource()

    expect(source).toContain("currentUserRole?: 'admin' | 'user'")
    expect(source).toContain("const isAdminUser = computed(() => props.currentUserRole === 'admin')")
    expect(source).toContain('v-if="isAdminUser" v-model="adminScope"')
    expect(source).toContain('<v-tab v-if="isAdminUser" value="channel"')
    expect(source).toContain("const activeBreakdown = ref(isAdminUser.value ? 'channel' : 'model')")
    expect(source).toContain("if (!isAdminUser.value && activeBreakdown.value === 'channel')")
    expect(source).toContain('const reportScope = computed(() => (isAdminUser.value ? adminScope.value : undefined))')
    expect(source).toContain('let reportFetchGeneration = 0')
    expect(source).toContain('const generation = ++reportFetchGeneration')
    expect(source).toContain('const scope = reportScope.value')
    expect(source).toContain('api.getReportStats(from, to, endpointParam.value, scope)')
    expect(source).toContain('api.getReportDailyStats(from, to, endpointParam.value, scope)')
    expect(source).toContain('if (generation !== reportFetchGeneration || scope !== reportScope.value) return')
  })
})

test('CSV export uses the tested escaping rule for data rows', async () => {
  const source = await readReportViewSource()
  expect(source).toContain("import { formatCSVRow } from '../utils/csv'")
  expect(source).toContain('csvRows.push(formatCSVRow(line))')
})
