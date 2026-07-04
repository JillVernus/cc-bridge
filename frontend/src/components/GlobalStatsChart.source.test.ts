import { describe, expect, test } from 'bun:test'

const globalStatsChartSourcePath = new URL('./GlobalStatsChart.vue', import.meta.url)

const readGlobalStatsChartSource = async () => Bun.file(globalStatsChartSourcePath).text()

describe('GlobalStatsChart role-aware views', () => {
  test('hides provider cost history from regular users and coerces saved cost preferences', async () => {
    const source = await readGlobalStatsChartSource()

    expect(source).toContain("currentUserRole?: 'admin' | 'user'")
    expect(source).toContain('adminScope?: PortalDataScope')
    expect(source).toContain("const canViewProviderCost = computed(() => props.currentUserRole === 'admin')")
    expect(source).toContain(
      "const statsScope = computed(() => (props.currentUserRole === 'admin' ? props.adminScope || 'all' : undefined))"
    )
    expect(source).toContain('<v-btn v-if="canViewProviderCost" value="cost" size="x-small">')
    expect(source).toContain("view !== 'cost' || canViewProviderCost.value ? view : 'traffic'")
    expect(source).toContain("if (!canViewProviderCost.value && newVal === 'cost')")
    expect(source).toContain("if (selectedView.value === 'cost' && canViewProviderCost.value)")
    expect(source).toContain('statsScope.value')
    expect(source).toContain('let chartFetchGeneration = 0')
    expect(source).toContain('const generation = chartFetchGeneration')
    expect(source).toContain('const scope = statsScope.value')
    expect(source).toContain('if (generation !== chartFetchGeneration || scope !== statsScope.value) return')
    expect(source).toContain('chartFetchGeneration += 1')
    expect(source).toContain('watch(statsScope, () =>')
    expect(source).toContain("if (mode === 'cost' && canViewProviderCost.value)")
    expect(source).toContain("if (mode === 'cost') return []")
    expect(source).not.toContain(
      "if (selectedView.value === 'cost') {\n      const newData = await api.getProviderStatsHistory"
    )
  })
})
