import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { installBrowser } from '../../test/browser'
import { showPage } from '../../test/page'
import { api } from '../services/api'
import CheckedSessionChips from './CheckedSessionChips.vue'

const session = (account: string, usedBy: { apiKeyId: number; conversations: number }[]) => ({
  session: `id/${account}`,
  account,
  model: 'gpt-6.3-astra',
  conversations: usedBy.reduce((sum, user) => sum + user.conversations, 0),
  usedBy,
  checking: false,
  checkedAgo: 60,
  nextCheckIn: 240,
  expiresIn: 3540
})

let browser: ReturnType<typeof installBrowser>
let spy: { mockRestore: () => void }
beforeEach(() => {
  browser = installBrowser()
  const sessions = [session('acc-1', [{ apiKeyId: 5, conversations: 2 }]), session('acc-2', [])]
  spy = spyOn(api, 'getCheckedSessions').mockResolvedValue({
    channels: [{ channelId: 'a', name: 'Relay A', checkMinutes: 5, searching: false, sessions }]
  })
})
afterEach(() => {
  spy.mockRestore()
  browser.restore()
})

test('lists which API key uses each account', async () => {
  const page = await showPage(CheckedSessionChips, { apiKeyNames: { 5: 'laptop' } })
  await Bun.sleep(5)
  await page.find('.checked-session-chip').click()
  expect(page.all('th').map(head => head.text)).toContain('Used by')
  const rows = page.all('tr').map(row => row.text)
  expect(rows.find(row => row.includes('acc-1'))).toContain('laptop ×2')
  expect(rows.find(row => row.includes('acc-2'))).toContain('Spare')
  page.close()
})
