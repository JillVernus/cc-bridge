import { afterEach, beforeEach, describe, expect, test } from 'bun:test'
import { showPage } from '../../../test/page'
import { applyForwardProxyConfig } from '../../composables/useSubscriptionAccounts'
import type { ForwardProxyConfig, RequestLog } from '../../services/api'
import LogChannelCell from './LogChannelCell.vue'
import LogClientCell from './LogClientCell.vue'
import LogModelCell from './LogModelCell.vue'
import LogPriceCell from './LogPriceCell.vue'
import LogStatusCell from './LogStatusCell.vue'
import LogTimingCell from './LogTimingCell.vue'
import LogTokensCell from './LogTokensCell.vue'

const request = (changes: Partial<RequestLog> = {}) =>
  ({
    id: 'r1',
    status: 'completed',
    httpStatus: 200,
    type: 'responses',
    model: 'gpt-6-astra',
    channelName: 'Relay A',
    transport: 'sse',
    clientId: 'user_0123456789',
    sessionId: '0199-aaaa-cccc',
    firstTokenTime: '2026-12-28T03:00:01Z',
    firstTokenDurationMs: 1200,
    durationMs: 8000,
    inputTokens: 1234,
    outputTokens: 567,
    cacheCreationInputTokens: 0,
    cacheReadInputTokens: 0,
    price: 0.5,
    ...changes
  }) as RequestLog
const pending = request({ status: 'pending' })

// The visible part and the tooltip of a cell.
const parts = (cell: Awaited<ReturnType<typeof showPage>>) => {
  const [shown, tooltip] = cell.find('v-tooltip').children
  return { shown, tooltip, hasTooltip: !cell.find('v-tooltip').props.disabled }
}

describe('status', () => {
  test('explains errors and failovers in a tooltip', async () => {
    const item = request({ status: 'error', httpStatus: 429, error: 'rate limited', failoverInfo: 'next channel' })
    const { shown, tooltip, hasTooltip } = parts(await showPage(LogStatusCell, { item }))
    expect([shown.text, shown.find('v-chip').props.color, hasTooltip]).toEqual(['429', 'error', true])
    expect(tooltip.text).toBe('Failover: next channel Error: rate limited')
    expect(parts(await showPage(LogStatusCell, { item: request() })).hasTooltip).toBe(false)
  })

  test('marks requests with debug data', async () => {
    expect((await showPage(LogStatusCell, { item: request() })).has('.debug-indicator')).toBe(false)
    const item = request({ hasDebugData: true })
    expect((await showPage(LogStatusCell, { item })).has('.debug-indicator')).toBe(true)
  })
})

test('the timing cell shows first token, duration, streaming time and speed', async () => {
  const { shown, tooltip } = parts(await showPage(LogTimingCell, { item: request({ stream: true }) }))
  expect(shown.all('.timing-cell').map(cell => cell.text)).toEqual(['1.20s F', '8.00s D', '6.80s S', '70.9 T'])
  expect(shown.all('.timing-num').map(value => value.props.class)).toEqual([
    'timing-num duration-success',
    'timing-num duration-warning',
    'timing-num duration-warning',
    'timing-num'
  ])
  expect(tooltip.all('.timing-tooltip-row')).toHaveLength(4)
})

test('the timing cell has a dash for what is unknown', async () => {
  const item = request({ firstTokenTime: undefined, firstTokenDurationMs: undefined })
  const { shown } = parts(await showPage(LogTimingCell, { item }))
  const [firstToken] = shown.all('.timing-cell')
  expect(firstToken.text).toBe('- F')
  expect(firstToken.has('.timing-muted')).toBe(true)
})

describe('channel', () => {
  beforeEach(() =>
    applyForwardProxyConfig({ domainAliases: { 'api.example.com': 'Example API' } } as unknown as ForwardProxyConfig)
  )
  afterEach(() => applyForwardProxyConfig(null))
  const proxied = {
    channelUid: 'subscription:forward-proxy',
    channelName: 'Forward Proxied',
    providerName: 'api.example.com',
    domain: 'api.example.com'
  } as Partial<RequestLog>

  test('shows the name with the icon of its type', async () => {
    const cell = await showPage(LogChannelCell, { item: request(), withModel: false })
    expect(cell.text).toBe('Relay A')
    expect(cell.find('v-icon').props.icon).toBe('custom:codex')
  })

  test('marks forward-proxied requests and shows the alias of their domain', async () => {
    const cell = await showPage(LogChannelCell, { item: request(proxied), withModel: false })
    expect(cell.text).toBe('Example API mdi-shield-lock-outline Forward Proxy')
  })

  test('can hold the model too, with everything about it in the tooltip', async () => {
    const item = request({
      ...proxied,
      responseModel: 'gpt-6-other',
      reasoningEffort: 'high',
      serviceTier: 'priority',
      serviceTierOverridden: true,
      originalXInitiator: 'user'
    })
    const { shown, tooltip } = parts(await showPage(LogChannelCell, { item, withModel: true }))
    expect(shown.find('.stacked-secondary').text).toBe(
      'gpt-6-other high mdi-flash mdi-auto-fix mdi-account-outline'
    )
    const lines = tooltip.find('.stacked-tooltip').children.filter(line => line.text)
    expect(lines.map(line => line.text)).toEqual([
      'Channel: Example API (Forward Proxy)',
      'Provider Type: responses',
      'Legacy Provider Name: api.example.com',
      'Transport: SSE transport',
      'Model: gpt-6-other',
      'Reasoning Effort: high',
      'Requested: gpt-6-astra → gpt-6-other',
      'Fast mode: Yes',
      'Service tier forced by proxy: Yes',
      'X-Initiator: user'
    ])
  })
})

describe('model', () => {
  const cellFor = async (changes: Partial<RequestLog>) =>
    parts(await showPage(LogModelCell, { item: request(changes) }))

  test('is just the name if there is nothing to add', async () => {
    const { shown, hasTooltip } = await cellFor({})
    expect([shown.text, hasTooltip]).toEqual(['gpt-6-astra', false])
  })

  test('has a badge with the reasoning effort', async () => {
    const { shown, tooltip, hasTooltip } = await cellFor({ reasoningEffort: 'XHigh' })
    expect([shown.text, hasTooltip]).toEqual(['gpt-6-astra xhigh', true])
    expect(shown.has('.reasoning-effort-badge.effort-xhigh')).toBe(true)
    expect(tooltip.text).toBe('Reasoning Effort: xhigh')
  })

  test('tells which model was requested when another one answered', async () => {
    const mapped = await cellFor({ responseModel: 'gpt-6-other', serviceTier: 'ultrafast' })
    expect(mapped.shown.text).toBe('gpt-6-other mdi-swap-horizontal mdi-flash')
    expect(mapped.tooltip.text).toBe('gpt-6-astra mdi-arrow-right gpt-6-other mdi-flash Ultrafast')
    const withEffort = await cellFor({ responseModel: 'gpt-6-other', reasoningEffort: 'low' })
    expect(withEffort.tooltip.text).toBe('Reasoning Effort: low Requested gpt-6-astra → gpt-6-other')
  })

  test('explains the marks of the service tier', async () => {
    const { shown, tooltip } = await cellFor({ serviceTier: 'priority', serviceTierOverridden: true })
    expect(shown.text).toBe('gpt-6-astra mdi-flash mdi-auto-fix')
    expect(tooltip.text).toBe('Fast mode - Service tier forced by proxy')
  })
})

test('every reasoning effort has colours for the badge and the tooltip', async () => {
  for (const component of ['LogEffortBadge', 'LogEffortDetails']) {
    const source = await Bun.file(new URL(`./${component}.vue`, import.meta.url)).text()
    for (const effort of ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent', 'neutral']) {
      expect(source).toContain(`.effort-${effort} {`)
    }
  }
})

describe('client', () => {
  const show = async (changes: Partial<RequestLog> = {}, props = {}) => {
    const edited: string[] = []
    const cell = await showPage(LogClientCell, {
      item: request(changes),
      aliases: {},
      withSession: false,
      canEditAlias: true,
      onEditAlias: (userId: string) => edited.push(userId),
      ...props
    })
    return { cell, edited }
  }
  const tooltipLines = (cell: Awaited<ReturnType<typeof showPage>>) =>
    cell
      .find('.id-tooltip')
      .children.map(line => line.text)
      .filter(Boolean)

  test('shows the alias or a short ID, with the full ID in the tooltip', async () => {
    const { cell } = await show()
    expect(cell.find('.id-cell').text).toBe('0123...6789')
    expect(tooltipLines(cell)).toEqual(['Client ID: 0123456789', 'Transport: SSE transport'])
    const named = (await show({}, { aliases: { user_0123456789: 'Laptop' } })).cell
    expect(named.find('.id-cell').text).toBe('Laptop')
    expect(tooltipLines(named)[0]).toBe('Alias: Laptop')
  })

  test('admins edit the alias with a click', async () => {
    const admin = await show()
    await admin.cell.find('.id-cell').click()
    expect(admin.edited).toEqual(['user_0123456789'])
    const user = await show({}, { canEditAlias: false })
    await user.cell.find('.id-cell').click()
    expect(user.edited).toEqual([])
    expect(user.cell.has('.clickable-id')).toBe(false)
  })

  for (const withSession of [false, true]) {
    test(`marks transport, continue-thinking and model check, ${withSession ? 'stacked' : 'expanded'}`, async () => {
      const changes = { failoverInfo: 'continue_thinking hold round 2', degradeCheck: 'pass' }
      const { cell } = await show(changes, { withSession })
      expect(cell.all('.transport-icon').map(icon => icon.text)).toEqual([
        'mdi-broadcast',
        'mdi-pause-circle-outline',
        'mdi-shield-check'
      ])
      // Continue-thinking is explained in the tooltip of the cell and has none of its own.
      expect(cell.all('v-tooltip')).toHaveLength(2)
      expect(cell.find('.id-tooltip').text).toContain('Continue-thinking: ')
      expect(cell.find('.id-tooltip').text).toContain('Model check: passed')
    })
  }

  test('a check by cc-bridge has a chip and an explanation instead of an ID', async () => {
    const { cell } = await show({ clientId: 'cc-bridge', failoverInfo: 'session search 1' })
    expect(cell.has('.session-check-chip')).toBe(true)
    expect(cell.has('.id-cell')).toBe(false)
    expect(cell.find('.id-tooltip').text).toContain('Sent by cc-bridge to find a healthy account')
  })

  test('names the upstream session only if it is another one', async () => {
    const same = (await show({ upstreamAccount: 'acct', upstreamSession: '0199-aaaa-cccc' })).cell
    expect(tooltipLines(same).slice(2)).toEqual(['Upstream account: acct'])
    const other = (await show({ upstreamSession: 'other' })).cell
    expect(tooltipLines(other).slice(2)).toEqual(['Upstream session: other'])
  })

  test('requests without a client have a dash, and with sessions stacked still the session', async () => {
    expect((await show({ clientId: '' })).cell.text).toBe('—')
    const { cell } = await show({ clientId: '' }, { withSession: true })
    expect(parts(cell).shown.text).toBe('— 0199...cccc')
    expect(tooltipLines(cell)).toEqual(['Client ID: —', 'Session ID: 0199-aaaa-cccc'])
  })
})

test('the tokens cell always shows all four counts', async () => {
  const { shown, tooltip } = parts(await showPage(LogTokensCell, { item: request() }))
  expect(shown.all('.token-cell').map(cell => cell.text)).toEqual(['1.23K ↑', '567 ↓', '0 +', '0 ⚡'])
  expect(tooltip.all('.tooltip-row')).toHaveLength(4)
})

test('the price cell explains the price if its parts are known', async () => {
  const item = request({ inputCost: 0.3, cacheReadCost: 0.2, pricedByTargetModel: true })
  const { shown, tooltip, hasTooltip } = parts(await showPage(LogPriceCell, { item }))
  expect([shown.text, hasTooltip]).toEqual(['$0.500000 T', true])
  expect(tooltip.text).toBe(
    'Cost Breakdown Priced by target model Input: $0.300000 Cache Hit: $0.200000 Total: $0.500000'
  )
  const plain = parts(await showPage(LogPriceCell, { item: request({ price: 0 }) }))
  expect([plain.shown.text, plain.hasTooltip]).toEqual(['$0.000000', false])
})

test('running requests have placeholders', async () => {
  for (const cell of [LogStatusCell, LogTimingCell, LogTokensCell, LogPriceCell]) {
    const page = await showPage(cell, { item: pending })
    expect([page.has('.skeleton-bar'), page.text]).toEqual([true, ''])
  }
  const channel = await showPage(LogChannelCell, { item: pending, withModel: true })
  expect(channel.has('.skeleton-bar')).toBe(true)
  // The account of a subscription is known from the start.
  const subscription = { ...pending, subscriptionAccountKey: 'codex:acc-1' }
  expect((await showPage(LogChannelCell, { item: subscription, withModel: true })).has('.provider-chip')).toBe(true)
})
