import type { StatsHistoryDataPoint } from '../services/api'
import type { DateUnit } from '../composables/useLogDateRange'

const HOUR = 3_600_000
const SLOT_MS: Record<DateUnit, number> = { day: HOUR / 2, week: 4 * HOUR, month: 24 * HOUR }

export const TRAFFIC_BLOCKS = 11 // the height of the tallest bar

export interface TrafficBar {
  start: number
  end: number
  requests: number // that finished
  failed: number
}

// The finished requests of a period: per half hour of a day, per 4 hours of a week or per day of a month.
export const trafficBars = (
  points: Pick<StatsHistoryDataPoint, 'timestamp' | 'success' | 'failure'>[],
  range: { from: string; to: string },
  unit: DateUnit
): TrafficBar[] => {
  const slot = SLOT_MS[unit]
  const first = Date.parse(range.from)
  const count = Math.ceil((Date.parse(range.to) - first) / slot)
  const bars = Array.from({ length: count }, (_, index) => ({
    start: first + index * slot,
    end: first + (index + 1) * slot,
    requests: 0,
    failed: 0
  }))
  for (const { timestamp, success, failure } of points) {
    const bar = bars[Math.floor((Date.parse(timestamp) - first) / slot)]
    if (!bar) continue
    bar.requests += success + failure
    bar.failed += failure
  }
  return bars
}

// How many requests one block stands for: a round number with which the tallest bar fits.
export const requestsPerBlock = (bars: TrafficBar[]) => {
  const needed = Math.max(...bars.map(bar => bar.requests), 1) / TRAFFIC_BLOCKS
  const magnitude = 10 ** Math.floor(Math.log10(needed))
  const step = [1, 1.5, 2, 2.5, 3, 4, 5, 10].map(factor => factor * magnitude).find(size => size >= needed)!
  return Math.max(1, Math.ceil(step))
}

// Periods are days in Singapore time, see useLogDateRange.
export const formatPeriodTime = (time: number, options: Intl.DateTimeFormatOptions) =>
  new Date(time).toLocaleString('en', { timeZone: 'Asia/Singapore', hourCycle: 'h23', ...options })

export const barTime = ({ start, end }: TrafficBar, unit: DateUnit) => {
  const clock = (time: number) => formatPeriodTime(time, { hour: '2-digit', minute: '2-digit' })
  const day = formatPeriodTime(start, { weekday: 'short', month: 'short', day: 'numeric' })
  const hours = `${clock(start)} – ${clock(end)}`
  return { day: hours, week: `${day}, ${hours}`, month: day }[unit]
}

// The shown period: "Dec 27, 2026", "Dec 21 – Dec 27, 2026" or "December 2026".
export const periodName = (range: { from: string; to: string }, unit: DateUnit) => {
  const format = (time: string, options: Intl.DateTimeFormatOptions) => formatPeriodTime(Date.parse(time), options)
  if (unit === 'month') return format(range.from, { month: 'long', year: 'numeric' })
  const last = format(range.to, { month: 'short', day: 'numeric', year: 'numeric' })
  return unit === 'day' ? last : `${format(range.from, { month: 'short', day: 'numeric' })} – ${last}`
}
