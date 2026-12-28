import { describe, expect, test } from 'bun:test'

const requestLogTableSourcePath = new URL('./RequestLogTable.vue', import.meta.url)

const readRequestLogTableSource = async () => Bun.file(requestLogTableSourcePath).text()

const expectSourceOrder = (source: string, markers: string[]) => {
  let previousIndex = -1
  for (const marker of markers) {
    const index = source.indexOf(marker)
    expect(index).toBeGreaterThan(previousIndex)
    previousIndex = index
  }
}

describe('RequestLogTable channel filter', () => {
  test('renders the channel filter from the Channel column header', async () => {
    const source = await readRequestLogTableSource()

    expect(source).not.toContain('class="channel-filter-bar')

    const headersSlotStart = source.indexOf('<template v-slot:headers="{ columns: headerCells }">')
    const headersSlotEnd = source.indexOf('<template v-slot:item.status="{ item }">')
    expect(headersSlotStart).toBeGreaterThan(0)
    expect(headersSlotEnd).toBeGreaterThan(headersSlotStart)

    const headersSlot = source.slice(headersSlotStart, headersSlotEnd)
    expect(headersSlot).toContain("column.key === 'providerName'")
    expect(headersSlot).toContain('channel-header-filter')
    expect(headersSlot).toContain('selectedChannelFilter')
    expect(headersSlot).toContain("t('requestLog.filterByChannel')")
  })

})

describe('RequestLogTable log admin controls', () => {
  test('hides admin-only log settings and aliases from regular users', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain("const canManageLogAdminSettings = computed(() => props.currentUserRole === 'admin')")

    expect(source).toContain('canManageLogAdminSettings && openAliasDialog(item.clientId)')
    expect(source).not.toContain('class="text-caption mono-text id-cell clickable-id"')
  })

  test('allows regular users to open request body details without enabling admin controls', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('@click="openDebugModal(item)"')
    expect(source).toContain(
      "const canOpenDebugDetails = computed(() => props.currentUserRole === 'admin' || props.currentUserRole === 'user')"
    )
    expect(source).toContain("canOpenDebugDetails.value ? 'clickable-row' : ''")
    expect(source).toContain('if (canOpenDebugDetails.value) openDebugModal(item)')
    expect(source).toContain('if (!canOpenDebugDetails.value) return')
    expect(source).toContain(':current-user-role="currentUserRole"')
    expect(source).toContain('canManageLogAdminSettings && openAliasDialog(item.clientId)')
  })
})

describe('RequestLogTable user log scope', () => {
  test('hides the channel filter from regular users', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain("column.key === 'providerName' && canManageLogAdminSettings")
  })

  test('admins can switch all/admin log scope and regular users do not send scope', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('v-if="canManageLogAdminSettings" class="d-flex justify-end mb-2"')
    expect(source).toContain('v-model="selectedAdminScope"')
    expect(source).toContain('type PortalDataScope')
    expect(source).toContain("get: () => props.adminScope || 'all'")
    expect(source).toContain('(canManageLogAdminSettings.value ? selectedAdminScope.value : undefined)')
  })
})

describe('RequestLogTable continue-thinking indicators', () => {
  test('renders distinct icons next to transport and moves continue-thinking text into the client tooltip', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('getContinueThinkingRole')
    expect(source).toContain('continue_thinking hold round ')
    expect(source).toContain('continue_thinking folded_return round ')
    expect(source).toContain('mdi-pause-circle-outline')
    expect(source).toContain('mdi-call-merge')
    expect(source).toContain("t('requestLog.continueThinkingHeld'")
    expect(source).toContain("t('requestLog.continueThinkingFoldedReturn'")
    expect(source).not.toContain('<v-tooltip v-if="getContinueThinkingIcon(item)"')

    const clientSlot = source.slice(
      source.indexOf('<template v-slot:item.clientId="{ item }">'),
      source.indexOf('<template v-slot:item.sessionId="{ item }">')
    )
    expectSourceOrder(clientSlot, ['{{ getContinueThinkingIcon(item) }}', '{{ getContinueThinkingLabel(item) }}'])
  })
})

describe('RequestLogTable model degrade check', () => {
  test('shows the result beside the transport icon in both client layouts', async () => {
    const source = await readRequestLogTableSource()

    expect(source.split('{{ getDegradeCheckView(item)?.icon }}')).toHaveLength(3)
    expect(source.split('{{ getDegradeCheckView(item)?.label }}')).toHaveLength(3)
  })
})

describe('RequestLogTable reasoning effort badges', () => {
  test('renders lowercase text badges in compact and expanded model layouts', async () => {
    const source = await readRequestLogTableSource()

    expect(source.match(/class="reasoning-effort-badge"/g)?.length).toBe(3)
    expect(source).toContain(':class="getReasoningEffortClass(item.reasoningEffort)"')
    expect(source).toContain('{{ getReasoningEffortLabel(item.reasoningEffort) }}')
    expect(source).not.toContain('getReasoningEffortIcon')
    expect(source).not.toContain('getReasoningEffortColor')
    expect(source).not.toContain("t('logs.reasoningEffort')")
    expect(source).toContain("t('requestLog.reasoningEffort')")
    expect(source).toContain('flex-wrap: wrap')

    const mobileModelSection = source.slice(
      source.indexOf('<!-- Model & Channel -->'),
      source.indexOf('<!-- Session & Client -->')
    )
    expect(mobileModelSection).toContain('class="reasoning-effort-badge"')
  })

  test('supports all known efforts and a neutral fallback with stable badge sizing', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain("new Set(['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'])")
    expect(source).toContain("return reasoningEffortLevels.has(normalized) ? `effort-${normalized}` : 'effort-neutral'")
    expect(source).toContain('min-width: 38px')
    expect(source).toContain('max-width: 84px')
    expect(source).toContain('height: 20px')
    expect(source).toContain('letter-spacing: 0')
    for (const effort of ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent', 'neutral']) {
      expect(source).toContain(`.effort-${effort}`)
    }
  })
})

describe('RequestLogTable token metrics', () => {
  test('always renders cache creation and cache read in desktop and mobile logs', async () => {
    const source = await readRequestLogTableSource()
    const mobileLogStart = source.indexOf('<!-- Session & Client -->')
    const mobileMetricsStart = source.indexOf('<!-- Metrics -->', mobileLogStart)
    const mobileMetrics = source.slice(mobileMetricsStart, source.indexOf('</v-card>', mobileMetricsStart))
    const desktopTokens = source.slice(
      source.indexOf('<template v-slot:item.tokens="{ item }">'),
      source.indexOf('<template v-slot:item.price="{ item }">')
    )

    expect(mobileMetrics).toContain(
      "{{ t('requestLog.cacheCreation') }}: {{ formatNumber(item.cacheCreationInputTokens) }}"
    )
    expect(mobileMetrics).toContain("{{ t('requestLog.cacheHit') }}: {{ formatNumber(item.cacheReadInputTokens) }}")
    expect(desktopTokens).toContain('formatNumber(item.cacheCreationInputTokens, 2)')
    expect(desktopTokens).toContain('formatNumber(item.cacheReadInputTokens, 2)')
    expect(desktopTokens).not.toContain('v-if="item.cacheCreationInputTokens')
    expect(desktopTokens).not.toContain('v-if="item.cacheReadInputTokens')
  })
})

describe('RequestLogTable action bar', () => {
  test('carries no X-Initiator override indicator', async () => {
    const source = await readRequestLogTableSource()

    // The override is a forbidden feature, so neither the chip nor the state it read may come back.
    expect(source).not.toContain('forwardProxyOverrideBadgeLabel')
    expect(source).not.toContain('xInitiatorOverrideRuntime')
    expect(source).not.toContain("t('forwardProxy.xInitiatorOverride")
  })
})

describe('RequestLogTable forward-proxy channel display', () => {
  test('delegates channel display name resolution to resolveRequestLogChannelDisplayName', async () => {
    const source = await readRequestLogTableSource()
    expect(source).toContain('resolveRequestLogChannelDisplayName(item, {')
    expect(source).toContain('isForwardProxy: isForwardProxyLog(item)')
    expect(source).toContain('getDomainAlias: getForwardProxyDomainAlias')
  })
})
