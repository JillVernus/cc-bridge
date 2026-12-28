import { expect, test } from 'bun:test'
import { showPage } from '../../../test/page'
import LogActionBar from './LogActionBar.vue'

const state = { streamEnabled: true, streamState: 'connected', pollingEnabled: true, total: 12 }

test('the chips and the button report what was clicked', async () => {
  const events: string[] = []
  const bar = await showPage(LogActionBar, {
    ...state,
    onToggleStream: () => events.push('stream'),
    onTogglePolling: () => events.push('polling'),
    onOpenSettings: () => events.push('settings')
  })
  await bar.find('v-chip', 'Live').click()
  await bar.find('v-chip.auto-refresh-chip').click()
  await bar.find('v-btn').click()
  expect(events).toEqual(['stream', 'polling', 'settings'])
})

test('shows the state of the live updates and the number of requests', async () => {
  const textFor = async (changes: object) => (await showPage(LogActionBar, { ...state, ...changes })).text
  expect(await textFor({})).toContain('Live')
  expect(await textFor({ streamState: 'connecting' })).toContain('Connecting...')
  expect(await textFor({ streamEnabled: false })).toContain('Polling')
  expect(await textFor({})).toContain('12 records')
})

test('auto-refresh is an icon only, explained by its tooltip', async () => {
  const iconAndTooltip = async (pollingEnabled: boolean) => {
    const bar = await showPage(LogActionBar, { ...state, pollingEnabled })
    const chip = bar.find('v-chip.auto-refresh-chip')
    return [chip.text, chip.parent?.parent?.props.text === chip.props['aria-label'], chip.props['aria-label']]
  }
  expect(await iconAndTooltip(true)).toEqual(['mdi-sync', true, 'Auto-refreshing...'])
  expect(await iconAndTooltip(false)).toEqual(['mdi-sync-off', true, 'Auto-refresh off'])
})
