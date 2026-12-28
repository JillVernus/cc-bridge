import { describe, expect, test } from 'bun:test'

const appSourcePath = new URL('./App.vue', import.meta.url)
const modalSourcePath = new URL('./components/AddChannelModal.vue', import.meta.url)
const logTypesSourcePath = new URL('./services/types/logs.ts', import.meta.url)

const readSource = async (path: URL) => Bun.file(path).text()

// The requests of a save and their order are covered by composables/useChannels.test.ts.
describe('channel save sequencing', () => {
  test('modal disables repeat submit while a save is in flight', async () => {
    const [appSource, modalSource] = await Promise.all([readSource(appSourcePath), readSource(modalSourcePath)])

    expect(appSource).toContain(':saving="isSavingChannel"')

    expect(modalSource).toContain('saving?: boolean')
    expect(modalSource).toContain(':loading="saving"')
    expect(modalSource).toMatch(/:disabled="[^"]*saving/)
    expect(modalSource).toMatch(/const handleSubmit = async \(\) => \{\s*if \(props\.saving\) return/)
    expect(modalSource).toMatch(/const handleQuickSubmit = \(\) => \{\s*if \(props\.saving\) return/)
  })

  test('removing an existing API key waits for the save', async () => {
    const modalSource = await readSource(modalSourcePath)

    expect(modalSource).toContain('pendingExistingKeyDeleteIndexes')
    expect(modalSource).toContain('removeExistingKeyIndexes')

    const deleteExistingKeyStart = modalSource.indexOf('const deleteExistingKey =')
    const moveExistingKeyStart = modalSource.indexOf('const moveExistingKeyToTop =')
    expect(deleteExistingKeyStart).toBeGreaterThan(0)
    expect(moveExistingKeyStart).toBeGreaterThan(deleteExistingKeyStart)
    const deleteExistingKeyBody = modalSource.slice(deleteExistingKeyStart, moveExistingKeyStart)
    expect(deleteExistingKeyBody).not.toContain('api.remove')
  })
})

describe('channel reasoning suffixes', () => {
  test('offers max, ultra, and persistent and documents the complete API effort contract', async () => {
    const [modalSource, typesSource] = await Promise.all([
      readSource(modalSourcePath),
      readSource(logTypesSourcePath)
    ])

    expect(modalSource).toContain(
      "const thinkingSuffixLevels = ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'] as const"
    )
    expect(typesSource).toContain('Codex reasoning effort (low/medium/high/xhigh/max/ultra/persistent)')
  })
})
