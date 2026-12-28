import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { api, type ChannelConcurrencyEntry } from '../../services/api'
import ConcurrencyChips from './ConcurrencyChips.vue'

const channel = (changes: Partial<ChannelConcurrencyEntry>): ChannelConcurrencyEntry => ({
  pool: 'responses',
  channelId: 'a',
  name: 'Relay A',
  limit: 2,
  inFlight: 1,
  queued: 0,
  queueEnabled: true,
  ...changes
})

let browser: ReturnType<typeof installBrowser>
let load: ReturnType<typeof spyOn<typeof api, 'getChannelConcurrency'>>
beforeEach(() => {
  browser = installBrowser()
  load = spyOn(api, 'getChannelConcurrency')
})
afterEach(() => {
  load.mockRestore()
  browser.restore()
})

test('shows slots in use and requests waiting of every limited channel', async () => {
  load.mockResolvedValue({
    channels: [
      channel({}),
      channel({ channelId: 'b', name: 'Relay B', inFlight: 2 }),
      channel({ channelId: 'c', name: 'Relay C', inFlight: 2, queued: 3 }),
      channel({ channelId: 'a', pool: 'chat', name: 'Chat A', queueEnabled: false })
    ]
  })
  const page = await showPage(ConcurrencyChips)
  await Bun.sleep(0)
  const chips = page.all('v-chip').map(chip => [chip.text.replace('mdi-traffic-light ', ''), chip.props.color])
  expect(chips).toEqual([
    ['Relay A 1/2', undefined],
    ['Relay B 2/2', 'info'],
    ['Relay C 2/2 · 3', 'warning'],
    ['Chat A 1/2', undefined]
  ])
  const tooltips = page.all('v-tooltip').map(tooltip => tooltip.text)
  expect(tooltips[2]).toContain('2 of 2 slots in use 3 waiting for a slot')
  expect(tooltips[3]).toContain('Queue off')
  page.close()
})

test('does not ask while the page is hidden', async () => {
  browser.setVisible(false)
  const page = await showPage(ConcurrencyChips)
  expect(load).not.toHaveBeenCalled()
  page.close()
})
