import { describe, expect, test } from 'bun:test'

import type { DebugLogConfig } from '../services/api'
import {
  buildDebugLogConfigUpdatePayload,
  formatArchiveInventoryDisplay,
  parseArchiveApiKeyIds
} from './debugLogArchive'

describe('parseArchiveApiKeyIds', () => {
  test('rejects whitespace-only and non-integer inputs instead of turning them into 0 or silently dropping them', () => {
    const blank = parseArchiveApiKeyIds([' '])
    expect(blank.ids).toEqual([])
    expect(blank.invalidValues).toEqual([' '])
    expect(blank.error).toContain('(blank)')

    const nonNumeric = parseArchiveApiKeyIds(['not-a-key'])
    expect(nonNumeric.ids).toEqual([])
    expect(nonNumeric.invalidValues).toEqual(['not-a-key'])
    expect(nonNumeric.error).toContain('not-a-key')

    const mixed = parseArchiveApiKeyIds(['42', 'bad'])
    expect(mixed.ids).toEqual([42])
    expect(mixed.invalidValues).toEqual(['bad'])
    expect(mixed.error).toContain('bad')

    const negativeOrDecimal = parseArchiveApiKeyIds([-1, '1.5', '1e2'])
    expect(negativeOrDecimal.ids).toEqual([])
    expect(negativeOrDecimal.invalidValues).toEqual(['-1', '1.5', '1e2'])
    expect(negativeOrDecimal.error).not.toBeNull()
  })

  test('preserves intentional Master Key 0 and deduplicates valid non-negative integers', () => {
    expect(parseArchiveApiKeyIds(['0'])).toEqual({ ids: [0], invalidValues: [], error: null })
    expect(parseArchiveApiKeyIds([0, '0', ' 42 ', 42])).toEqual({ ids: [0, 42], invalidValues: [], error: null })
    expect(parseArchiveApiKeyIds([])).toEqual({ ids: [], invalidValues: [], error: null })
  })
})

describe('buildDebugLogConfigUpdatePayload', () => {
  const baseConfig: DebugLogConfig = {
    enabled: true,
    retentionHours: 24,
    fullRetentionHours: 168,
    headerRetentionHours: 168,
    headerRetentionForever: false,
    maxBodySize: 1048576,
    revision: 7,
    archiveConfigured: true,
    archiveConnected: true,
    archiveSchemaReady: true,
    archivePendingCount: 5
  }

  test('blocks save when explicit API key list contains blank or invalid entries', () => {
    for (const badKeys of [[' '], ['not-a-key'], ['42', 'bad']]) {
      const result = buildDebugLogConfigUpdatePayload(baseConfig, ['user-1'], badKeys)
      expect(result.ok).toBe(false)
      if (!result.ok) {
        expect(result.error.length).toBeGreaterThan(0)
      }
    }
  })

  test('omits read-only archive status fields and preserves Master Key 0 on valid save', () => {
    const result = buildDebugLogConfigUpdatePayload(baseConfig, [' user-1 '], ['0', '42'])
    expect(result.ok).toBe(true)
    if (result.ok) {
      expect(result.payload.archiveUserIds).toEqual(['user-1'])
      expect(result.payload.archiveApiKeyIds).toEqual([0, 42])
      expect(result.payload.expectedRevision).toBe(7)
      expect('archiveConfigured' in result.payload).toBe(false)
      expect('archivePendingCount' in result.payload).toBe(false)
    }
  })
})

describe('formatArchiveInventoryDisplay', () => {
  const labels = {
    unavailable: 'Unavailable (inventory lookup failed)',
    unknown: 'Unknown',
    none: 'None',
    formatTimestamp: (v?: string | null) => v || 'None'
  }

  test('surfaces error/unknown state instead of 0 when inventory lookup fails or count is null', () => {
    const errored = formatArchiveInventoryDisplay(
      {
        archivePendingCount: null,
        archiveOldestPendingAt: null,
        archiveInventoryError: 'inventory_lookup_failed'
      },
      labels
    )
    expect(errored).toEqual({
      pendingText: 'Unavailable (inventory lookup failed)',
      oldestText: 'Unknown',
      hasError: true
    })

    const missingCount = formatArchiveInventoryDisplay(
      {
        archivePendingCount: undefined,
        archiveOldestPendingAt: null
      },
      labels
    )
    expect(missingCount.hasError).toBe(true)
    expect(missingCount.pendingText).toBe('Unavailable (inventory lookup failed)')
  })

  test('renders confirmed zero and non-zero pending counts normally', () => {
    const empty = formatArchiveInventoryDisplay(
      {
        archivePendingCount: 0,
        archiveOldestPendingAt: null
      },
      labels
    )
    expect(empty).toEqual({ pendingText: '0', oldestText: 'None', hasError: false })

    const populated = formatArchiveInventoryDisplay(
      {
        archivePendingCount: 12,
        archiveOldestPendingAt: '2026-11-16T00:00:00Z'
      },
      labels
    )
    expect(populated).toEqual({
      pendingText: '12',
      oldestText: '2026-11-16T00:00:00Z',
      hasError: false
    })
  })
})
