import { afterEach, beforeEach, expect, setSystemTime, test } from 'bun:test'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import type { SubscriptionQuotaAccount } from '../../composables/useSubscriptionQuota'
import { applySubscriptionAliases } from '../../composables/useSubscriptionAccounts'
import SubscriptionUsage from './SubscriptionUsage.vue'

const NOW = new Date('2026-12-28T04:00:00Z')
const quota = {
  primary_used_percent: 91,
  primary_window_minutes: 300,
  primary_reset_at: '2026-12-28T06:00:00Z',
  secondary_used_percent: 40,
  secondary_window_minutes: 10080
}
const codex: SubscriptionQuotaAccount = {
  key: 'codex:acc-1',
  provider: 'codex',
  accountId: 'acc-1',
  maskedAccountId: 'acc…1',
  plan: 'plus',
  updatedAt: '2026-12-28T03:50:00Z',
  quota: {
    ...quota,
    rate_limit_reset_credits: {
      available_count: 2,
      total_earned_count: 3,
      credits: [{ expires_at: '2027-01-20T04:00:00Z' }, { expires_at: '2026-12-29T04:00:00Z' }]
    }
  }
}
const claude: SubscriptionQuotaAccount = {
  key: 'claude:org-1',
  provider: 'claude',
  accountId: 'org-1',
  maskedAccountId: 'org…1',
  plan: undefined,
  updatedAt: '2026-12-28T03:40:00Z',
  quota
}

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  browser = installBrowser()
  setSystemTime(NOW)
  applySubscriptionAliases({ 'codex:acc-1': 'Work' })
})
afterEach(() => {
  setSystemTime()
  applySubscriptionAliases({})
  browser.restore()
})

const show = (accounts: SubscriptionQuotaAccount[], props = {}) =>
  showPage(SubscriptionUsage, { accounts, hiding: new Set(), connected: true, ...props })
const windowsOf = (page: Awaited<ReturnType<typeof show>>) => page.all('span.quota-window').map(window => window.text)

test('names the account first, with its plan if known', async () => {
  const page = await show([codex, claude])
  const [first, second] = page.all('button.quota-identity')
  expect(first.text).toBe('Codex · Work plus')
  expect(second.has('.quota-plan')).toBe(false)
  page.close()
})

test('shows what is left of both windows, for both providers', async () => {
  const page = await show([codex, claude])
  expect(windowsOf(page)).toEqual(['5h 9% Resets in 2h', '7d 60%', '5h 9% Resets in 2h', '7d 60%'])
  const bars = page.all('v-progress-linear').slice(0, 2)
  expect(bars.map(bar => [bar.props['model-value'], bar.props.color])).toEqual([
    [9, 'error'],
    [60, 'success']
  ])
  page.close()
})

test('the short layout is remembered and switches between time left and reset time', async () => {
  const page = await show([codex])
  await page.find('button', 'Subscription').click()
  expect(browser.storage.get('requestlog-subscription-compact')).toBe('true')
  const reset = page.find('button.quota-reset')
  expect(reset.text).toBe('mdi-clock-outline 2h')
  await reset.click()
  expect(page.find('button.quota-reset').text).toMatch(/\d:\d\d/)
  page.close()

  const again = await show([codex])
  expect(again.has('button.quota-reset')).toBe(true)
  await again.find('button.quota-identity').click()
  expect(browser.storage.get('requestlog-subscription-compact')).toBe('false')
  again.close()
})

test('the tooltip lists every banked reset with the time left, and marks one that expires soon', async () => {
  const page = await show([codex])
  const tooltip = page.find('.codex-usage-tooltip')
  const resets = tooltip.all('.codex-usage-tooltip-countdown').map(countdown => countdown.text)
  expect(resets).toEqual(['(in 2h)', '(in 1d)', '(in 23d)'])
  expect(tooltip.text).toContain('2 of 3')
  const urgent = tooltip.all('.codex-usage-tooltip-expiring')
  expect(urgent).toHaveLength(1)
  expect(urgent[0].text).toContain('29')
  expect(tooltip.all('.codex-usage-tooltip-available').map(reading => reading.props.class)).toEqual([
    'codex-usage-tooltip-available is-error',
    'codex-usage-tooltip-available is-success'
  ])
  page.close()
})

test('an account can be renamed or hidden from its menu', async () => {
  const hidden: string[][] = []
  const page = await show([codex], { onHide: (...account: string[]) => hidden.push(account) })
  const [rename, hide] = page.all('v-list-item')
  await hide.click()
  expect(hidden).toEqual([['codex', 'acc-1']])
  await rename.click()
  expect(page.has('v-dialog')).toBe(true)
  page.close()
})

test('the styles keep idle windows aligned and give the tooltip readings their colours', async () => {
  const source = await Bun.file(new URL('./SubscriptionUsage.vue', import.meta.url)).text()
  // A window without a reset time still takes the line, so the cards of all accounts have the same rows.
  expect(source).toMatch(/\.quota-reset \{[^}]*min-height: 1\.5em;/)
  expect(source).toMatch(/\.compact \.quota-window \{\s*align-content: start;/)
  for (const name of ['available.is-success', 'available.is-warning', 'available.is-error', 'expiring']) {
    expect(source).toContain(`.codex-usage-tooltip .codex-usage-tooltip-${name} {`)
  }
})
