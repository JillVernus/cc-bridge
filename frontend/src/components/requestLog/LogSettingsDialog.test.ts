import { afterEach, beforeEach, expect, mock, spyOn, test } from 'bun:test'
import { nextTick, reactive, ref } from 'vue'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { useLogColumns } from '../../composables/useLogColumns'
import { api } from '../../services/api'
import LogSettingsDialog from './LogSettingsDialog.vue'

let browser: ReturnType<typeof installBrowser>
let clear: ReturnType<typeof spyOn<typeof api, 'clearRequestLogs'>>
let cleanup: ReturnType<typeof spyOn<typeof api, 'cleanupRequestLogs'>>
beforeEach(() => {
  browser = installBrowser()
  clear = spyOn(api, 'clearRequestLogs').mockResolvedValue(undefined as never)
  cleanup = spyOn(api, 'cleanupRequestLogs').mockResolvedValue({ deletedCount: 4, retentionDays: 60 } as never)
})
afterEach(() => {
  clear.mockRestore()
  cleanup.mockRestore()
  browser.restore()
})

const show = async (isAdmin = true) => {
  const events: unknown[][] = []
  const aliases = reactive({
    names: { user_aaaa: 'Laptop' } as Record<string, string>,
    isTaken: () => false,
    save: async () => {},
    remove: mock(async (_userId: string) => {})
  })
  const columns = reactive(useLogColumns({ showChannel: ref(isAdmin), viewportWidth: ref(1440) }))
  const page = await showPage(LogSettingsDialog, {
    modelValue: true,
    isAdmin,
    columns,
    pollingInterval: 5,
    aliases,
    'onUpdate:modelValue': (shown: boolean) => events.push(['shown', shown]),
    'onUpdate:pollingInterval': (seconds: number) => events.push(['interval', seconds]),
    onEditAlias: (userId: string) => events.push(['edit', userId]),
    onLogsRemoved: () => events.push(['removed'])
  })
  return { page, events, columns, aliases }
}

test('changes columns, stacking and the refresh interval', async () => {
  const { page, events, columns } = await show()
  await page.all('v-checkbox').find(box => box.props.label === 'Price')!.emit('update:modelValue', false)
  expect(columns.visibility.price).toBe(false)
  await page.find('v-btn', 'Show All').click()
  expect(columns.visibility.price).toBe(true)
  await page.find('v-btn-toggle').emit('update:modelValue', 'stacked')
  expect(columns.isStacked('providerName')).toBe(true)
  await page.find('v-slider').emit('update:modelValue', 9)
  expect(events).toEqual([['interval', 9]])
})

test('portal users see the display settings only', async () => {
  const adminOnly = ['Retention', 'User ID Aliases', 'Database']
  const user = (await show(false)).page
  const admin = (await show()).page
  for (const title of adminOnly) {
    expect(admin.text).toContain(title)
    expect(user.text).not.toContain(title)
  }
  expect(user.all('v-checkbox').map(box => box.props.label)).not.toContain('Channel')
})

test('lists the aliases, to edit or to remove', async () => {
  const { page, events, aliases } = await show()
  const alias = page.find('.alias-item')
  expect(alias.text).toStartWith('Laptop → aaaa')
  const [edit, remove] = alias.all('v-btn')
  await edit.click()
  expect(events).toEqual([['edit', 'user_aaaa']])
  await remove.click()
  expect(aliases.remove).toHaveBeenCalledWith('user_aaaa')
})

test('clearing the logs needs a confirmation that warns about the archive', async () => {
  const { page, events } = await show()
  await page.find('v-btn', 'Clear').click()
  expect(clear).not.toHaveBeenCalled()
  const confirmation = page.all('v-dialog')[1]
  expect(confirmation.find('v-alert').text).toContain('archived debug logs')
  await confirmation.find('v-btn', 'mdi-check').click()
  await nextTick()
  expect(clear).toHaveBeenCalledTimes(1)
  expect(events).toEqual([['shown', false], ['removed']])
})

test('the cleanup removes logs older than the chosen days and says how many', async () => {
  const { page, events } = await show()
  await page.find('v-select').emit('update:modelValue', 60)
  await page.find('v-btn', 'mdi-broom').click()
  await page.all('v-dialog')[1].find('v-btn', 'mdi-check').click()
  await nextTick()
  expect(cleanup).toHaveBeenCalledWith(60)
  expect(page.all('v-dialog')).toHaveLength(2)
  expect(page.all('v-dialog')[1].text).toMatch(/4.*60/)
  expect(events).toEqual([['removed']])
})
