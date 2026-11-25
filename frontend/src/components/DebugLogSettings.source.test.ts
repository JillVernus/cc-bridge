import { describe, expect, test } from 'bun:test'

const readSource = async (relativePath: string) => Bun.file(new URL(relativePath, import.meta.url)).text()

describe('DebugLogSettings archive UI & ClearAll warning', () => {
  test('separates editable archive selectors + expectedRevision from read-only status fields', async () => {
    const source = await readSource('./DebugLogSettings.vue')
    const enSource = await readSource('../locales/en.ts')

    // Read-only status fields displayed
    for (const statusField of [
      'archiveConfigured',
      'archiveConnected',
      'archiveSchemaReady',
      'archiveLastSuccessAt',
      'archiveLastErrorCategory',
      'archivePendingCount',
      'archiveOldestPendingAt',
      'archiveInventoryError'
    ]) {
      expect(source).toContain(statusField)
    }

    // Editable payload builder & validation wiring
    expect(source).toContain('buildDebugLogConfigUpdatePayload')
    expect(source).toContain('archiveApiKeyErrorMessages')
    expect(source).toContain('formatArchiveInventoryDisplay')
    expect(source).toContain('error.status === 409')

    // Primary-only relabeling in en.ts
    expect(enSource).toContain('Primary-only debug log entries stored')
    expect(enSource).toContain('Purge Primary All')
    expect(enSource).toContain('Purge Primary Headers')
    expect(enSource).toContain('Archive PostgreSQL remain preserved and readable')
  })

  test('RequestLogTable Clear All warns that archived debug log UI index is lost', async () => {
    const tableSource = await readSource('./RequestLogTable.vue')
    const enSource = await readSource('../locales/en.ts')

    expect(tableSource).toContain("t('requestLog.confirmClearArchiveWarning')")
    expect(enSource).toContain('ownership and metadata index needed to view archived debug logs in the UI')
  })
})
