import type { DebugLogConfig, DebugLogConfigUpdate } from '../services/api'

export interface ParsedArchiveApiKeyIdsResult {
  ids: number[]
  invalidValues: string[]
  error: string | null
}

export function parseArchiveApiKeyIds(values: Array<number | string>): ParsedArchiveApiKeyIdsResult {
  const ids: number[] = []
  const seen = new Set<number>()
  const invalidValues: string[] = []

  for (const raw of values) {
    if (typeof raw === 'number') {
      if (!Number.isSafeInteger(raw) || raw < 0) {
        invalidValues.push(String(raw))
        continue
      }
      if (!seen.has(raw)) {
        seen.add(raw)
        ids.push(raw)
      }
      continue
    }

    const trimmed = String(raw).trim()
    if (trimmed === '' || !/^\d+$/.test(trimmed)) {
      invalidValues.push(String(raw))
      continue
    }
    const parsed = Number(trimmed)
    if (!Number.isSafeInteger(parsed) || parsed < 0) {
      invalidValues.push(String(raw))
      continue
    }
    if (!seen.has(parsed)) {
      seen.add(parsed)
      ids.push(parsed)
    }
  }

  return {
    ids,
    invalidValues,
    error:
      invalidValues.length > 0
        ? `Invalid API key ID(s): ${invalidValues.map(v => (v.trim() === '' ? '(blank)' : v)).join(', ')}. Enter non-negative integers (e.g. 0 for Master Key).`
        : null
  }
}

export type BuildDebugLogUpdateResult = { ok: true; payload: DebugLogConfigUpdate } | { ok: false; error: string }

export function buildDebugLogConfigUpdatePayload(
  config: DebugLogConfig,
  editableArchiveUserIds: string[],
  editableArchiveApiKeyIds: Array<number | string>
): BuildDebugLogUpdateResult {
  const parsedKeys = parseArchiveApiKeyIds(editableArchiveApiKeyIds)
  if (parsedKeys.error) {
    return { ok: false, error: parsedKeys.error }
  }

  return {
    ok: true,
    payload: {
      showResponseModelToUsers: config.showResponseModelToUsers,
      enabled: config.enabled,
      fullRetentionHours: config.fullRetentionHours,
      headerRetentionHours: config.headerRetentionHours,
      headerRetentionForever: config.headerRetentionForever,
      maxBodySize: config.maxBodySize,
      archiveUserIds: editableArchiveUserIds.map(id => id.trim()).filter(Boolean),
      archiveApiKeyIds: parsedKeys.ids,
      expectedRevision: config.revision
    }
  }
}

export interface ArchiveInventoryDisplay {
  pendingText: string
  oldestText: string
  hasError: boolean
}

export function formatArchiveInventoryDisplay(
  config: Pick<DebugLogConfig, 'archivePendingCount' | 'archiveOldestPendingAt' | 'archiveInventoryError'>,
  labels: {
    unavailable: string
    unknown: string
    none: string
    formatTimestamp: (value?: string | null) => string
  }
): ArchiveInventoryDisplay {
  if (config.archiveInventoryError || config.archivePendingCount === null || config.archivePendingCount === undefined) {
    return {
      pendingText: labels.unavailable,
      oldestText: labels.unknown,
      hasError: true
    }
  }

  return {
    pendingText: String(config.archivePendingCount),
    oldestText: config.archiveOldestPendingAt ? labels.formatTimestamp(config.archiveOldestPendingAt) : labels.none,
    hasError: false
  }
}
