import { afterEach, beforeEach, expect, test } from 'bun:test'
import { installBrowser } from '../../test/browser'
import { showPage } from '../../test/page'
import SideBar from './SideBar.vue'

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  browser = installBrowser()
  Object.assign(window, { addEventListener: () => {}, removeEventListener: () => {} })
})
afterEach(() => browser.restore())

const show = () =>
  showPage(SideBar, { current: 'logs', username: 'admin', version: 'v1', theme: 'dark', menuOpen: false })
const button = (page: Awaited<ReturnType<typeof show>>) => page.find('.sidebar-toggle')

test('stays collapsed after a reload, until it is expanded', async () => {
  const first = await show()
  expect(first.has('.collapsed')).toBe(false)
  await button(first).click()
  expect(first.has('.collapsed')).toBe(true)
  expect(first.find('.link').props.title).toBe('Logs')
  first.close()

  const second = await show()
  expect(second.has('.collapsed')).toBe(true)
  expect(button(second).props['aria-label']).toBe('Expand sidebar')
  await button(second).click()
  second.close()
  const third = await show()
  expect(third.has('.collapsed')).toBe(false)
  third.close()
})
