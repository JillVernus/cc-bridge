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

describe('RequestLogTable top panels', () => {
  test('hides the active session card while keeping the date filter resize splitter', async () => {
    const source = await readRequestLogTableSource()
    const dateFilterIndex = source.indexOf('class="panel-wrapper date-filter-panel"')
    expect(dateFilterIndex).toBeGreaterThan(0)

    const topPanelTemplate = source.slice(0, dateFilterIndex)

    expect(topPanelTemplate).not.toContain("t('requestLog.activeSessions')")
    expect(topPanelTemplate).toContain(`@pointerdown="startPanelResize($event, 'splitter2')"`)
  })
})

describe('RequestLogTable channel filter', () => {
  test('renders the channel filter from the Channel column header', async () => {
    const source = await readRequestLogTableSource()

    expect(source).not.toContain('class="channel-filter-bar')

    const headersSlotStart = source.indexOf('<template v-slot:headers="{ columns }">')
    const headersSlotEnd = source.indexOf('<template v-slot:item.status="{ item }">')
    expect(headersSlotStart).toBeGreaterThan(0)
    expect(headersSlotEnd).toBeGreaterThan(headersSlotStart)

    const headersSlot = source.slice(headersSlotStart, headersSlotEnd)
    expect(headersSlot).toContain("column.key === 'providerName'")
    expect(headersSlot).toContain('channel-header-filter')
    expect(headersSlot).toContain('selectedChannelFilter')
    expect(headersSlot).toContain("t('requestLog.filterByChannel')")
  })

  test('sends the selected channel as an explicit channel request-log filter', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('filter.channel = selectedChannelFilter.value')
    expect(source).not.toContain('filter.provider = selectedChannelFilter.value')
  })
})

describe('RequestLogTable log admin controls', () => {
  test('hides admin-only log settings and aliases from regular users', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain("const canManageLogAdminSettings = computed(() => props.currentUserRole === 'admin')")
    expect(source).toContain('<v-btn icon variant="text" size="small" class="neo-btn" @click="showSettings = true">')

    const settingsDialog = source.slice(
      source.indexOf('<v-dialog v-model="showSettings"'),
      source.indexOf('<v-dialog v-model="showConfirmClear"')
    )
    expect(settingsDialog).toContain('<template v-if="canManageLogAdminSettings">')
    expect(settingsDialog).toContain("t('requestLog.retentionCleanup')")
    expect(settingsDialog).toContain("t('requestLog.userAliasManagement')")
    expect(settingsDialog).toContain("t('requestLog.databaseOps')")

    expect(source).toContain("canManageLogAdminSettings && summaryGroupBy === 'client' && openAliasDialog(String(key))")
    expect(source).toContain(":class=\"{ 'clickable-id': canManageLogAdminSettings && summaryGroupBy === 'client' }\"")
    expect(source).toContain('canManageLogAdminSettings && openAliasDialog(item.clientId)')
    expect(source).not.toContain('class="text-caption mono-text id-cell clickable-id"')
    expect(source).toContain('if (!canManageLogAdminSettings.value) return')
    expect(source).toContain('if (canManageLogAdminSettings.value) {')
    expect(source).toContain('loadUserAliases()')
  })

  test('allows regular users to open request body details without enabling admin controls', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('@click="openDebugModal(item)"')
    expect(source).toContain(
      "const canOpenDebugDetails = computed(() => props.currentUserRole === 'admin' || props.currentUserRole === 'user')"
    )
    expect(source).toContain("const classes = [animationClass, canOpenDebugDetails.value ? 'clickable-row' : '']")
    expect(source).toContain('if (canOpenDebugDetails.value) openDebugModal(item)')
    expect(source).toContain('if (!canOpenDebugDetails.value) return')
    expect(source).toContain(':current-user-role="currentUserRole"')
    expect(source).toContain('canManageLogAdminSettings && openAliasDialog(item.clientId)')
  })
})

describe('RequestLogTable user log scope', () => {
  test('defaults regular users away from channel summary and hides channel-only controls', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain(
      "const summaryGroupBy = ref<SummaryGroupBy>(canManageLogAdminSettings.value ? 'provider' : 'apiKey')"
    )
    expect(source).toContain("if (!canManageLogAdminSettings.value && summaryGroupBy.value === 'provider')")
    expect(source).toContain('summaryGroupByOptions.value.some(option => option.value === summaryGroupBy.value)')
    expect(source).toContain('<v-tooltip v-if="canManageLogAdminSettings" :text="t(\'requestLog.groupByProvider\')"')
    expect(source).toContain(".filter(h => canManageLogAdminSettings.value || h.key !== 'providerName')")
    expect(source).toContain("column.key === 'providerName' && canManageLogAdminSettings")
    expect(source).toContain('visibleStackPairConfigs')
    expect(source).toContain('const isColumnAvailable = (key: string): boolean =>')
    expect(source).toContain('if (!isColumnAvailable(config.primary)) return false')
    expect(source).toContain('filter.channel = selectedChannelFilter.value')
    expect(source).toContain('if (!canManageLogAdminSettings.value) return')
  })

  test('admins can switch all/admin log scope and regular users do not send scope', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('v-if="canManageLogAdminSettings" class="d-flex justify-end mb-2"')
    expect(source).toContain('v-model="selectedAdminScope"')
    expect(source).toContain('type PortalDataScope')
    expect(source).toContain("get: () => props.adminScope || 'all'")
    expect(source).toContain("props.currentUserRole === 'admin' ? selectedAdminScope.value : undefined")
    expect(source).toContain('filter.scope = scope')
    expect(source).toContain('const scope = currentLogScope()')
    expect(source).toContain("Object.fromEntries(Object.entries(names).filter(([key]) => key !== 'providerName'))")
    expect(source).toContain('api.getActiveSessions(undefined, scope)')
    expect(source).toContain('let logScopeGeneration = 0')
    expect(source).toContain(
      'const isRequestLogRefreshCurrent = (generation: number, scope: PortalDataScope | undefined) =>'
    )
    expect(source).toContain('logScopeGeneration += 1')
    expect(source).toContain('if (!isRequestLogRefreshCurrent(generation, scope)) return')
  })
})

describe('RequestLogTable summary Avg TPS', () => {
  test('renders Avg TPS as a sortable summary column', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain("avgTps: t('requestLog.tps')")
    expect(source).toContain("toggleSummarySort('avgTps')")
    expect(source).toContain('summaryColumnWidths.avgTps')
    expect(source).toContain('{{ formatSummaryTps(data.avgTps) }}')
    expect(source).toContain('{{ formatSummaryTps(currentTotals.avgTps) }}')
  })

  test('models Avg TPS in request-log group stats and totals', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('avgTps: number')
    expect(source).toContain('avgTpsSampleCount: number')
    expect(source).toContain('averageSummaryTps')
    expect(source).toContain('totals.avgTpsSampleCount += data.avgTpsSampleCount ?? 0')
  })

  test('places Avg TPS between cache hit rate and cost in summary views', async () => {
    const source = await readRequestLogTableSource()

    const mobileRows = source.slice(source.indexOf('<!-- Metrics -->'), source.indexOf('<!-- Mobile Total Card -->'))
    expectSourceOrder(mobileRows, [
      "{{ t('requestLog.cacheHitRate') }}: {{ calcHitRate(data) }}%",
      "{{ t('requestLog.tps') }}: {{ formatSummaryTps(data.avgTps) }}",
      '{{ formatPriceSummary(data.cost) }}'
    ])

    const mobileTotal = source.slice(
      source.indexOf('<!-- Mobile Total Card -->'),
      source.indexOf('<!-- Desktop Summary Table -->')
    )
    expectSourceOrder(mobileTotal, [
      "{{ t('requestLog.cacheHitRate') }}: {{ calcHitRate(currentTotals) }}%",
      "{{ t('requestLog.tps') }}: {{ formatSummaryTps(currentTotals.avgTps) }}",
      '{{ formatPriceSummary(currentTotals.cost) }}'
    ])

    const desktopHeader = source.slice(
      source.indexOf('<!-- Header table -->'),
      source.indexOf('<!-- Body table (scrollable) -->')
    )
    expectSourceOrder(desktopHeader, [
      "toggleSummarySort('cacheHitRate')",
      "toggleSummarySort('avgTps')",
      "toggleSummarySort('cost')"
    ])

    const desktopBody = source.slice(
      source.indexOf('<!-- Body table (scrollable) -->'),
      source.indexOf('<!-- Footer table -->')
    )
    expectSourceOrder(desktopBody, [
      '{{ calcHitRate(data) }}%',
      '{{ formatSummaryTps(data.avgTps) }}',
      '{{ formatPriceSummary(data.cost) }}'
    ])

    const desktopFooterStart = source.indexOf('<!-- Footer table -->')
    const desktopFooter = source.slice(desktopFooterStart, source.indexOf('</tbody>', desktopFooterStart))
    expectSourceOrder(desktopFooter, [
      '{{ calcHitRate(currentTotals) }}%',
      '{{ formatSummaryTps(currentTotals.avgTps) }}',
      '{{ formatPriceSummary(currentTotals.cost) }}'
    ])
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
  test('shows the result beside the transport icon in both client layouts and follows live updates', async () => {
    const source = await readRequestLogTableSource()

    expect(source.split('{{ getDegradeCheckView(item)?.icon }}')).toHaveLength(3)
    expect(source.split('{{ getDegradeCheckView(item)?.label }}')).toHaveLength(3)
    expect(source).toContain('updated.degradeCheck = payload.degradeCheck')
    expect(source).toContain('updated.upstreamAccount = payload.upstreamAccount')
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
    expect(desktopTokens).toContain('formatTokensCompact(item.cacheCreationInputTokens)')
    expect(desktopTokens).toContain('formatTokensCompact(item.cacheReadInputTokens)')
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

  test('toggles auto-refresh from a small chip like the live indicator', async () => {
    const source = await readRequestLogTableSource()
    const actionBarStart = source.indexOf('<div class="action-bar mb-4">')
    const actionBar = source.slice(actionBarStart, source.indexOf('<v-spacer />', actionBarStart))

    // One chip, no icon+text button: the wording lives in the tooltip so the bar stays narrow.
    expect(actionBar).toContain('class="mr-2 clickable-chip auto-refresh-chip"')
    expect(actionBar).toContain('@click="toggleAutoRefresh"')
    expect(actionBar).not.toContain("'neo-btn-active': autoRefreshEnabled")
    expect(actionBar).toContain(
      ":text=\"autoRefreshEnabled ? t('requestLog.autoRefreshing') : t('requestLog.autoRefreshOff')\""
    )
  })
})

describe('RequestLogTable subscription usage', () => {
  test('sits in a separate section ahead of the action bar', async () => {
    const source = await readRequestLogTableSource()

    expectSourceOrder(source, [
      'v-if="showSubscriptionUsage"',
      'v-for="account in quotaRows"',
      '<div class="action-bar mb-4">',
      "t('requestLog.totalRecords'"
    ])
  })

  test('is hidden for non-admin roles', async () => {
    const source = await readRequestLogTableSource()

    expectSourceOrder(source, [
      'const canViewCodexUsage = computed(() => canLoadForwardProxyConfig(props.currentUserRole))',
      'const quotaRows = computed(() => {',
      'if (!canViewCodexUsage.value) return []',
      '...codexUsageAccounts.value.map(',
      '...claudeUsageAccounts.value.map('
    ])

    const usageFetch = source.slice(
      source.indexOf('const refreshForwardProxyCodexUsage = async () => {'),
      source.indexOf('// Admin-only, like the endpoint behind it:')
    )
    expect(usageFetch).toContain('if (!canLoadForwardProxyConfig(props.currentUserRole)) {')
    expect(usageFetch).toContain('codexUsageAccounts.value = []')
  })

  test('shows Claude subscription windows through the same gate and helpers', async () => {
    const source = await readRequestLogTableSource()

    expect(source).toContain('accountId: account.organizationId')
    expect(source).toContain('const summary = summarizeCodexUsage(account.quota, overrideClockNow.value)')
    expect(source).toContain("windowRow('primary', 'forwardProxy.codexUsagePrimaryWindow')")
    expect(source).toContain("windowRow('secondary', 'forwardProxy.codexUsageSecondaryWindow')")

    // A demoted session must keep no copy of either vendor's snapshot.
    const usageFetch = source.slice(
      source.indexOf('const refreshForwardProxyCodexUsage = async () => {'),
      source.indexOf('// Admin-only, like the endpoint behind it:')
    )
    expect(usageFetch).toContain('claudeUsageAccounts.value = []')
    expect(usageFetch).toContain(
      "handleSubscriptionQuota({ provider: 'claude', accounts: usage.claudeAccounts ?? [] })"
    )
  })

  test('leads with account identity and keeps the plan secondary', async () => {
    const source = await readRequestLogTableSource()
    expect(source).toContain("const name = displaySubscriptionAccount(key, account.provider === 'claude')")
    expect(source).toContain('v-if="account.plan"')
    expect(source).toContain('subscriptionAccountDialog?.rename(account.key)')
    expect(source).toContain('hideQuotaAccount(account.provider, account.accountId)')
    expect(source).toContain('canShowSubscriptionUsage(')
    expect(source).toContain('subscriptionAccountKey: payload.subscriptionAccountKey')
  })

  test('lists every banked reset expiry, not just the soonest', async () => {
    const source = await readRequestLogTableSource()

    // ChatGPT dates each credit separately, so the count line names the soonest and the rest get
    // a row each rather than being dropped.
    expect(source).toContain('const creditsExpiryRows = (credits?.expiries ?? []).slice(1)')
    expect(source).toContain('v-for="expiry in account.creditsExpiryRows"')
  })

  test('weights the tooltip so the readings lead and the labels recede', async () => {
    const source = await readRequestLogTableSource()

    // The label column repeats on every row and names what the reading already says, so it sits
    // behind the reading rather than in front of it.
    expect(source).toContain('.codex-usage-tooltip .forward-proxy-override-tooltip-domain {')
    expect(source).toContain('color: rgba(255, 255, 255, 0.6);')
    // The first row is the tooltip's header, not a label: which subscription this is.
    expect(source).toContain('.codex-usage-tooltip .codex-usage-tooltip-account {')

    expect(source).toContain('severity: codexUsageColor(window.usedPercent)')
    expect(source).toContain('class="codex-usage-tooltip-available" :class="`is-${window.severity}`"')
    expect(source).toContain('.codex-usage-tooltip .codex-usage-tooltip-available.is-error {')
  })

  test('says how long a banked reset has left, not only the date it lapses', async () => {
    const source = await readRequestLogTableSource()

    // A banked reset is use-it-or-lose-it, so every expiry — the soonest on the count line and
    // each of the rest — carries the time left beside it, from the same helper the window rows use.
    expect(source).toContain('const countdown = formatCodexResetCountdown(expiresAt, overrideClockNow.value)')
    expect(source).toContain('countdown: expiryCountdown(expiry)')
    expect(source).toContain('countdown: expiryCountdown(credits.expiresAt)')

    // Split into fields rather than one joined string, so the date can be weighted apart from the
    // count and the countdown.
    expect(source).toContain('{{ account.bankedResets.value }}')
    expect(source).toContain('{{ expiry.countdown }}')

    // An expiry inside the urgency window is the one place this tooltip spends a hue.
    expect(source).toContain('expiringSoon: isCodexCreditExpiringSoon(expiry, overrideClockNow.value)')
    expect(source).toContain("'codex-usage-tooltip-expiring': expiry.expiringSoon")
    expect(source).toContain('.codex-usage-tooltip .codex-usage-tooltip-expiring {')
  })

  test('shows remaining quota and switches strip countdowns to local reset times', async () => {
    const source = await readRequestLogTableSource()
    expect(source).toContain('remaining: window.availablePercent')
    expect(source).toContain(':model-value="window.remaining"')
    expect(source).toContain(':color="window.severity"')
    expect(source).toContain('v-if="quotaCompact && window.untilReset"')
    expect(source).toContain('const showResetTime = ref(false)')
    expect(source).toContain('@click="showResetTime = !showResetTime"')
    expect(source).toContain('showResetTime ? window.resetTarget : window.timeLeft')
    expect(source).toContain('v-else-if="!quotaCompact"')
    expect(source).toContain(':aria-hidden="!window.untilReset || undefined"')
    expect(source).toContain('min-height: 1.5em;')
    expect(source).toContain("localStorage.getItem(quotaLayoutKey) === 'true'")
    expect(source).toContain('localStorage.setItem(quotaLayoutKey, String(quotaCompact.value))')
  })

  test('reserves the reset line on expanded cards so idle windows stay aligned across cards', async () => {
    const source = await readRequestLogTableSource()
    const quotaGrid = source.slice(
      source.indexOf('<div class="quota-grid"'),
      source.indexOf('<span v-if="!quotaCompact" class="quota-footer')
    )
    expect(quotaGrid).toContain('v-else-if="!quotaCompact"')
    expect(quotaGrid).not.toContain('v-else-if="window.untilReset"')
    expect(source).toContain(
      '.quota-reset {\n  grid-column: 2 / -1;\n  font-size: 12px;\n  line-height: 1.5;\n  min-height: 1.5em;\n}'
    )
    expect(source).toContain('.compact .quota-window {\n  align-content: start;\n}')
    expect(source).toContain('@container (min-width: 980px) {\n  .compact .quota-window {\n    align-content: center;')
  })

  test('weights the reset instant above the rest of a window row', async () => {
    const source = await readRequestLogTableSource()

    // The row's three facts are separate fields, not one joined string: as one string they all
    // rendered in the same grey, and the instant is the one thing the tooltip is read for.
    expect(source).toContain('<span class="codex-usage-tooltip-reset">{{ window.reset }}</span>')
    expect(source).toContain('.codex-usage-tooltip .codex-usage-tooltip-reset {')
    expect(source).toContain('.codex-usage-tooltip .codex-usage-tooltip-countdown {')
    // Hue stays reserved for how close a window is to its limit, which is what the chip colour
    // already means; the emphasis here is brightness and weight.
    expect(source).toContain('font-weight: 500;')
  })

  test('updates from quota SSE independently of log rows, and syncs on load and reconnect', async () => {
    const source = await readRequestLogTableSource()
    expect(source).toContain('onSubscriptionQuota: handleSubscriptionQuota')
    const handler = source.slice(
      source.indexOf('const handleSubscriptionQuota ='),
      source.indexOf('const handleLogDebugData =')
    )
    expect(handler).toContain('if (!canLoadForwardProxyConfig(props.currentUserRole)) return')
    expect(handler).toContain('mergeSubscriptionQuotaAccounts(')
    expect(handler).not.toContain('logs.value')
    expect(handler).not.toContain('setTimeout')
    expect(handler).not.toContain('api.')
    expect(source).not.toContain('scheduleForwardProxyConfigRefresh')
    expect(source).not.toContain('codexUsageRefreshTimer')
    for (const [start, end] of [
      ['const refreshLogs =', '// Watch date/unit changes'],
      ['const silentRefresh =', '</script>']
    ]) {
      expect(source.slice(source.indexOf(start), source.indexOf(end))).toContain('refreshForwardProxyCodexUsage()')
    }
    expect(source).toContain('applySubscriptionAliases(payload.aliases)')
    expect(source).toContain('applySubscriptionAliases(usage.aliases, revision.aliases)')
    expect(source).toContain('receiveForwardProxyConfig(proxyCfg.config, proxyCfg.revision)')
  })
})

describe('RequestLogTable forward-proxy channel display', () => {
  test('delegates channel display name resolution to resolveRequestLogChannelDisplayName', async () => {
    const source = await readRequestLogTableSource()
    expect(source).toContain('resolveRequestLogChannelDisplayName(item, {')
    expect(source).toContain('isForwardProxy: isForwardProxyLog(item)')
    expect(source).toContain('getDomainAlias: getForwardProxyDomainAlias')
    expect(source).toContain('const provider = resolveProviderGroupKey(updated)')
  })
})
