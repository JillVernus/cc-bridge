import type { GroupStats } from '../../services/api'
import { formatCSVRow } from '../../utils/csv'
import { formatAverageDuration, formatNumber } from '../../utils/format'
import { cacheHitRate } from '../../utils/requestLogSummary'
import { formatRequestLogTps } from '../../utils/requestLogTps'
import { formatCost } from '../requestLog/format'

export interface BreakdownRow extends GroupStats {
  id: string
  name: string
}

const percent = (part: number, whole: number) => (whole > 0 ? (part / whole) * 100 : 0)

interface Column {
  value: (row: BreakdownRow) => number
  text: (value: number) => string
  digits?: number // in the exported file
}

const count = { text: (value: number) => value.toLocaleString('en') }
const tokens = { text: (value: number) => formatNumber(value) }
const rate = { text: (value: number) => `${value.toFixed(1)}%`, digits: 1 }

export const BREAKDOWN_COLUMNS = {
  requests: { value: row => row.count, ...count },
  succeeded: { value: row => percent(row.success, row.count), ...rate },
  input: { value: row => row.inputTokens, ...tokens },
  output: { value: row => row.outputTokens, ...tokens },
  cacheWrite: { value: row => row.cacheCreationInputTokens, ...tokens },
  cacheRead: { value: row => row.cacheReadInputTokens, ...tokens },
  cacheHit: { value: cacheHitRate, text: value => `${value}%` },
  speed: { value: row => row.avgTps, text: formatRequestLogTps, digits: 1 },
  time: { value: row => row.avgLatencyMs, text: formatAverageDuration, digits: 0 },
  perRequest: { value: row => (row.count > 0 ? row.cost / row.count : 0), text: formatCost, digits: 6 },
  cost: { value: row => row.cost, text: value => `$${value.toFixed(2)}`, digits: 4 }
} satisfies Record<string, Column>

export type BreakdownColumn = keyof typeof BREAKDOWN_COLUMNS
export const BREAKDOWN_COLUMN_IDS = Object.keys(BREAKDOWN_COLUMNS) as BreakdownColumn[]

export const sortRows = (rows: BreakdownRow[], column: BreakdownColumn | 'name', isAscending: boolean) =>
  [...rows].sort((a, b) => {
    const byName = a.name.localeCompare(b.name)
    const { value } = BREAKDOWN_COLUMNS[column === 'name' ? 'cost' : column]
    const difference = column === 'name' ? byName : value(a) - value(b)
    return (isAscending ? difference : -difference) || byName
  })

// All numbers are written in full, so that a spreadsheet can add them up.
export const toCsv = (rows: BreakdownRow[], titles: Record<BreakdownColumn | 'name' | 'failed', string>) =>
  [
    [titles.name, 'ID', ...BREAKDOWN_COLUMN_IDS.map(id => titles[id]), titles.failed],
    ...rows.map(row => [
      row.name,
      row.id, // a shortened name can stand for several
      ...BREAKDOWN_COLUMN_IDS.map(id => {
        const { value, digits }: Column = BREAKDOWN_COLUMNS[id]
        return digits === undefined ? String(value(row)) : value(row).toFixed(digits)
      }),
      String(row.failure)
    ])
  ]
    .map(formatCSVRow)
    .join('\n')
