import { afterEach, beforeEach, expect, setSystemTime, test } from 'bun:test'
import { reactive } from 'vue'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { useLogDateRange } from '../../composables/useLogDateRange'
import LogTopPanels from './LogTopPanels.vue'

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  browser = installBrowser()
  setSystemTime(new Date(2026, 11, 28, 12))
})
afterEach(() => {
  setSystemTime()
  browser.restore()
})

const show = async () => {
  const period = reactive(useLogDateRange())
  const page = await showPage(LogTopPanels, { period }, { default: () => 'the summary' })
  return { period, page }
}

test('chooses the day, week or month to show', async () => {
  const { page, period } = await show()
  const shown = () => ['.date-year', '.date-month', '.date-days'].map(name => page.find(name).text)
  const [previous, next] = page.find('.date-nav').all('v-btn')
  expect(shown()).toEqual(['2026', '12', '28'])
  expect(next.props.disabled).toBe(true)
  await previous.click()
  expect(shown()).toEqual(['2026', '12', '27'])
  expect(next.props.disabled).toBe(false)
  await next.click()
  await page.find('.unit-toggle').emit('update:modelValue', 'week')
  expect(shown()).toEqual(['2026', '12', '28-03'])
  expect(period.range.from).toBe('2026-12-28T00:00:00+08:00')
})

test('the date filter can be collapsed, and has no splitter then', async () => {
  const { page } = await show()
  expect(page.text).toContain('the summary')
  expect(page.has('.panel-splitter')).toBe(true)
  await page.find('.date-filter-collapse-btn').click()
  expect(page.has('.panel-splitter')).toBe(false)
  expect(page.has('.date-nav')).toBe(false)
  await page.find('.collapse-toggle-btn').click()
  expect(page.has('.date-nav')).toBe(true)
})
