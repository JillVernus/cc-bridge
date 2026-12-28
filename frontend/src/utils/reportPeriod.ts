// The periods of the report. Its days are days in Singapore time, like those of the logs.

export const REPORT_PRESETS = ['today', 'yesterday', '7d', '30d', 'thisMonth', 'lastMonth'] as const
export type ReportPreset = (typeof REPORT_PRESETS)[number]

export interface Days {
  first: string // YYYY-MM-DD
  last: string
}

const HOUR = 3_600_000
const DAY = 24 * HOUR
const dayString = (time: number) => new Date(time).toISOString().slice(0, 10)

export const todayInSingapore = (now = Date.now()) => dayString(now + 8 * HOUR)

export const addDays = (day: string, count: number) => dayString(Date.parse(day) + count * DAY)

export const presetDays = (preset: ReportPreset, today = todayInSingapore()): Days => {
  const firstOfMonth = `${today.slice(0, 8)}01`
  switch (preset) {
    case 'today':
      return { first: today, last: today }
    case 'yesterday':
      return { first: addDays(today, -1), last: addDays(today, -1) }
    case '7d':
      return { first: addDays(today, -6), last: today }
    case '30d':
      return { first: addDays(today, -29), last: today }
    case 'thisMonth':
      return { first: firstOfMonth, last: today }
    case 'lastMonth': {
      const last = addDays(firstOfMonth, -1)
      return { first: `${last.slice(0, 8)}01`, last }
    }
  }
}

// The offset also tells the server where the days begin.
export const rangeOfDays = ({ first, last }: Days) => ({
  from: `${first}T00:00:00+08:00`,
  to: `${last}T23:59:59.999+08:00`
})

export const listDays = ({ first, last }: Days) => {
  const count = Math.round((Date.parse(last) - Date.parse(first)) / DAY) + 1
  return Array.from({ length: Math.max(0, count) }, (_, index) => addDays(first, index))
}
