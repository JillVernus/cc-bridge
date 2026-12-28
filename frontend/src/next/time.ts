import i18n from '../plugins/i18n'
import { formatPeriodTime } from '../utils/trafficBars'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

const timeOf = (value: string | undefined | null) => {
  const time = value ? Date.parse(value) : NaN
  return Number.isNaN(time) ? null : time
}

// "Dec 28, 14:30" in Singapore time, with the year when it is another one.
export const dateTime = (value: string | undefined | null, now = Date.now()) => {
  const time = timeOf(value)
  if (time === null) return ''
  const year = (at: number) => formatPeriodTime(at, { year: 'numeric' })
  return formatPeriodTime(time, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    ...(year(time) === year(now) ? {} : { year: 'numeric' })
  })
}

export const dayOf = (value: string | undefined | null, now = Date.now()) => {
  const time = timeOf(value)
  if (time === null) return ''
  const isOld = Math.abs(now - time) > 300 * DAY
  return formatPeriodTime(time, { month: 'short', day: 'numeric', ...(isOld ? { year: 'numeric' } : {}) })
}

// "14:30" today, with the day otherwise.
export const timeOrDate = (value: string | undefined | null, now = Date.now()) =>
  dayOf(value) === dayOf(new Date(now).toISOString())
    ? formatPeriodTime(Date.parse(value!), { hour: '2-digit', minute: '2-digit' })
    : dateTime(value, now)

// "5 min ago", "3 h ago", or the day.
export const ago = (value: string | undefined | null, now = Date.now()) => {
  const time = timeOf(value)
  if (time === null) return ''
  const age = now - time
  if (age < MINUTE) return i18n.global.t('nextTime.justNow')
  if (age < HOUR) return i18n.global.t('nextTime.minutesAgo', { count: Math.floor(age / MINUTE) })
  if (age < DAY) return i18n.global.t('nextTime.hoursAgo', { count: Math.floor(age / HOUR) })
  return dayOf(value, now)
}

// "4:05" below an hour, for countdowns.
export const clockLeft = (ms: number) => {
  const seconds = Math.max(0, Math.ceil(ms / 1000))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}

// "40 s", "12 min", "3 h 5 min", "2 d 4 h".
export const timeLeft = (ms: number) => {
  if (ms < MINUTE) return `${Math.max(0, Math.ceil(ms / 1000))} s`
  if (ms < HOUR) return `${Math.floor(ms / MINUTE)} min`
  const [big, small, bigUnit, smallUnit] = ms < DAY ? [HOUR, MINUTE, 'h', 'min'] : [DAY, HOUR, 'd', 'h']
  const rest = Math.floor((ms % big) / small)
  return `${Math.floor(ms / big)} ${bigUnit}${rest ? ` ${rest} ${smallUnit}` : ''}`
}
