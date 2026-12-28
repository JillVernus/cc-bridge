const FORMER_TOKEN_COLUMNS = ['inputTokens', 'outputTokens', 'cacheCreation', 'cacheHit']
const FORMER_TIMING_COLUMNS = ['durationMs', 'tps']

const takeColumns = <T>(columns: Record<string, T>, names: string[]): T[] => {
  const values = names.filter(name => name in columns).map(name => columns[name])
  names.forEach(name => delete columns[name])
  return values
}

// Widths saved when tokens and timing had several columns and the time showed AM/PM.
export const migrateLogColumnWidths = (saved: Record<string, number>): Record<string, number> => {
  const widths = { ...saved }
  if (takeColumns(widths, FORMER_TOKEN_COLUMNS).length) widths.tokens = 160
  const timing = takeColumns(widths, FORMER_TIMING_COLUMNS)
  if (timing.length) {
    widths.firstTokenDurationMs = Math.max(156, ...[widths.firstTokenDurationMs, ...timing].map(width => width || 0))
  }
  if (widths.initialTime === 140) delete widths.initialTime
  return widths
}

export const migrateLogColumnVisibility = (saved: Record<string, boolean>): Record<string, boolean> => {
  const visibility = { ...saved }
  const tokens = takeColumns(visibility, FORMER_TOKEN_COLUMNS)
  if (tokens.length) visibility.tokens = tokens.some(Boolean)
  const timing = takeColumns(visibility, FORMER_TIMING_COLUMNS)
  if (timing.length) visibility.firstTokenDurationMs = [visibility.firstTokenDurationMs, ...timing].some(Boolean)
  return visibility
}
