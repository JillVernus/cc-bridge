import { expect, test } from 'bun:test'
import { ref } from 'vue'
import type { Channel, ChannelPool } from '../services/api'
import { useChannelDialogs } from './useChannelDialogs'
import type { NewChannel, SaveChannelOptions } from './useChannels'

const one = { id: 'one', index: 0, name: 'One' } as Channel
const two = { id: 'two', index: 1, name: 'Two' } as Channel

const open = (pool: ChannelPool) => {
  const currentPool = ref(pool)
  const isSignedIn = ref(true)
  const calls: string[] = []
  let finishSave = () => {}
  let loaded: Promise<void> = Promise.resolve()
  const dialogs = useChannelDialogs({
    currentPool,
    isSignedIn,
    channels: {
      ensureLoaded: (needed: ChannelPool) => {
        calls.push(`load ${needed}`)
        return loaded
      },
      save: async (_channel: NewChannel, existing: Channel | null, options?: SaveChannelOptions) => {
        calls.push(`save ${existing?.name ?? 'new'}`)
        finishSave = () => options?.onSaved?.()
      },
      remove: async (from: ChannelPool, channel: Channel) => {
        calls.push(`remove ${from} ${channel.name}`)
      }
    } as never
  })
  return {
    ...dialogs,
    currentPool,
    isSignedIn,
    calls,
    finishSave: () => finishSave(),
    loadWith: (p: Promise<void>) => (loaded = p)
  }
}

test('only the form of a Claude channel needs the Codex channels, and it does not open after the session ended', async () => {
  const codex = open('responses')
  await codex.openForm(one)
  expect([codex.showForm.value, codex.editing.value, codex.calls]).toEqual([true, one, []])

  const claude = open('messages')
  let answer = () => {}
  claude.loadWith(new Promise(resolve => (answer = resolve)))
  const opening = claude.openForm(null)
  expect([claude.showForm.value, claude.calls]).toEqual([false, ['load responses']])
  claude.isSignedIn.value = false
  answer()
  await opening
  expect(claude.showForm.value).toBe(false)
})

test('the rules of an old Codex composite need the Claude channels', async () => {
  const codex = open('responses')
  await codex.openForm({ ...one, compositeMappings: [{ matchType: 'exact', pattern: 'a', targetChannelId: 'x' }] })
  expect(codex.calls).toEqual([])
  await codex.openForm({ ...one, compositeMappings: [{ pattern: 'a', targetChannelId: 'x' }] })
  expect(codex.calls).toEqual(['load messages'])
})

test('a finished save closes its own form, but not the one opened after it', async () => {
  const page = open('responses')
  await page.openForm(one)
  await page.save({} as NewChannel)
  page.closeForm()
  await page.openForm(two)
  page.finishSave()
  expect([page.showForm.value, page.editing.value]).toEqual([true, two])

  await page.save({} as NewChannel)
  page.finishSave()
  expect([page.showForm.value, page.editing.value]).toEqual([false, null])
  expect(page.calls).toEqual(['save One', 'save Two'])
})

test('a channel is deleted from the pool it was chosen in, and only after the confirmation', async () => {
  const page = open('responses')
  page.askDelete(one)
  page.closeDelete()
  await page.confirmDelete()
  expect(page.calls).toEqual([])

  page.askDelete(one)
  page.currentPool.value = 'chat'
  await page.confirmDelete()
  expect(page.calls).toEqual(['remove responses One'])
  expect([page.showDelete.value, page.isDeleting.value]).toEqual([false, false])
})
