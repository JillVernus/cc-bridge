import { afterEach, beforeEach, expect, jest, setSystemTime, spyOn, test } from 'bun:test'
import { ref, type App } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import { api, type PortalDataScope } from '../services/api'
import type { DateUnit } from './useLogDateRange'
import { useTrafficBars } from './useTrafficBars'

type History = Awaited<ReturnType<typeof api.getStatsHistory>>

let browser: ReturnType<typeof installBrowser>
let app: App
let load: ReturnType<typeof spyOn<typeof api, 'getStatsHistory'>>
beforeEach(() => {
  browser = installBrowser()
  jest.useFakeTimers()
  setSystemTime(new Date('2026-12-28T04:10:00Z')) // 12:10 in Singapore
})
afterEach(() => {
  app.unmount()
  load.mockRestore()
  jest.useRealTimers()
  setSystemTime()
  browser.restore()
})

const historyOf = (success: number) =>
  ({ dataPoints: [{ timestamp: '2026-12-28T04:00:00Z', success, failure: 0 }] }) as unknown as History
const dayRange = (day: number) => ({ from: `2026-12-${day}T00:00:00+08:00`, to: `2026-12-${day}T23:59:59+08:00` })
const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve()
}
const setup = async () => {
  load = spyOn(api, 'getStatsHistory').mockImplementation(async () => historyOf(5))
  const options = {
    totalRequests: ref<number | undefined>(5),
    finished: ref({ requests: 7, failed: 2 }),
    range: ref(dayRange(28)),
    unit: ref<DateUnit>('day'),
    scope: ref<PortalDataScope>('all'),
    showsNow: ref(true)
  }
  const [bars, mounted] = mountComposable(() => useTrafficBars(options))
  app = mounted
  await settle()
  return { ...options, bars }
}

test('adds requests that finish after loading to the bar of now', async () => {
  const { bars, finished, showsNow } = await setup()
  expect(bars.value[24]).toMatchObject({ requests: 5, failed: 0 })
  finished.value = { requests: 9, failed: 3 }
  expect(bars.value[24]).toMatchObject({ requests: 7, failed: 1 })
  showsNow.value = false
  expect(bars.value[24]).toMatchObject({ requests: 5, failed: 0 })
})

test('loads again at most every 15 seconds while the number of requests changes', async () => {
  const { totalRequests } = await setup()
  totalRequests.value = 6
  await settle()
  jest.advanceTimersByTime(10_000)
  totalRequests.value = 7
  await settle()
  expect(load).toHaveBeenCalledTimes(1)
  jest.advanceTimersByTime(5_000)
  expect(load).toHaveBeenCalledTimes(2)
  jest.advanceTimersByTime(60_000)
  expect(load).toHaveBeenCalledTimes(2)
})

test('drops an answer for a period that is no longer shown', async () => {
  const { bars, range } = await setup()
  const slow = Promise.withResolvers<History>()
  load.mockImplementationOnce(() => slow.promise)
  range.value = dayRange(27)
  await settle()
  range.value = dayRange(28)
  await settle()
  slow.resolve(historyOf(99))
  await settle()
  expect(bars.value[24].requests).toBe(5)
})
