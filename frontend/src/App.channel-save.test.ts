import { expect, test } from 'bun:test'

// How the form behaves while a save runs is covered by components/AddChannelModal.test.ts,
// the requests of a save and their order by composables/useChannels.test.ts.
test('the channel form knows when a save is running', async () => {
  const source = await Bun.file(new URL('./App.vue', import.meta.url)).text()
  expect(source).toContain(':saving="isSavingChannel"')
})
