import { afterEach, beforeEach, expect, test } from 'bun:test'
import { nextTick } from 'vue'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { quotaReading } from '../quotaReading'
import QuotaPanel from './QuotaPanel.vue'

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  browser = installBrowser()
})
afterEach(async () => {
  quotaReading.value = 'remaining' // shared by all pages
  await nextTick()
  browser.restore()
})

const accounts = [
  {
    key: 'codex:acc-1',
    provider: 'codex',
    accountId: 'acc-1',
    updatedAt: new Date().toISOString(),
    quota: { primary_used_percent: 94, secondary_used_percent: 17.5 }
  }
]
const show = () => showPage(QuotaPanel, { accounts, hiding: new Set(), connected: true })
type Panel = Awaited<ReturnType<typeof show>>
const percents = (panel: Panel) => panel.all('.percent').map(({ text }) => text)
const litBlocks = (panel: Panel) => panel.all('.blocks').map(meter => meter.all('i.on').length)

test('shows what is left or what is used, and remembers the choice', async () => {
  const panel = await show()
  expect(percents(panel)).toEqual(['6%', '82.50%'])

  await panel.find('button', 'Used').click()
  expect(percents(panel)).toEqual(['94%', '17.50%'])
  expect(browser.stored('newUiQuotaReading')).toBe('used')
  panel.close()

  const reopened = await show()
  expect(percents(reopened)).toEqual(['94%', '17.50%'])
  // The warning follows what is left, whichever number is shown.
  expect(reopened.all('td.low')).toHaveLength(1)
  expect(reopened.find('td.low').text).toContain('94%')
  reopened.close()
})

test('fills the meter with the shown number', async () => {
  const panel = await show()
  const left = litBlocks(panel)
  await panel.find('button', 'Used').click()
  expect(left).toEqual([1, 9])
  expect(litBlocks(panel)).toEqual([10, 2])
  panel.close()
})
