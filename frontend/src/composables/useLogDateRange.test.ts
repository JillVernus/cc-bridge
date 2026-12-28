import { afterEach, expect, setSystemTime, test } from 'bun:test'
import { nextTick } from 'vue'
import { useLogDateRange, type DateUnit } from './useLogDateRange'

afterEach(() => setSystemTime())

const open = async (today: string, unit: DateUnit) => {
  setSystemTime(new Date(`${today}T12:00:00`))
  const dates = useLogDateRange()
  dates.setUnit(unit)
  await nextTick()
  const shown = () => `${dates.range.value.from.slice(0, 10)} ${dates.range.value.to.slice(0, 10)} ${dates.days.value}`
  return { dates, shown }
}

test('a day, in the time zone of the statistics', async () => {
  const { dates } = await open('2026-12-28', 'day')
  expect(dates.range.value).toEqual({ from: '2026-12-28T00:00:00+08:00', to: '2026-12-28T23:59:59+08:00' })
  expect([dates.year.value, dates.month.value, dates.days.value]).toEqual(['2026', '12', '28'])
  dates.next()
  expect(dates.days.value).toBe('28')
  dates.previous()
  expect(dates.isCurrent.value).toBe(false)
  expect(dates.days.value).toBe('27')
  dates.next()
  expect(dates.isCurrent.value).toBe(true)
})

test('weeks run from Monday to Sunday, also across a year', async () => {
  const sunday = await open('2027-01-03', 'week')
  expect(sunday.shown()).toBe('2026-12-28 2027-01-03 28-03')
  expect(sunday.dates.isCurrent.value).toBe(true)
  sunday.dates.previous()
  expect(sunday.shown()).toBe('2026-12-21 2026-12-27 21-27')
  expect((await open('2026-12-28', 'week')).shown()).toBe('2026-12-28 2027-01-03 28-03')
})

test('months have their own length', async () => {
  const { dates, shown } = await open('2028-03-15', 'month')
  dates.previous()
  expect(shown()).toBe('2028-02-01 2028-02-29 01-29')
  dates.next()
  expect(dates.isCurrent.value).toBe(true)
})

test('goes through all months from the last day of a month', async () => {
  const { dates, shown } = await open('2027-03-31', 'month')
  dates.previous()
  expect(shown()).toBe('2027-02-01 2027-02-28 01-28')
  dates.previous()
  expect(shown()).toBe('2027-01-01 2027-01-31 01-31')
})

test('another unit starts at today again', async () => {
  const { dates, shown } = await open('2026-12-28', 'day')
  dates.previous()
  dates.setUnit('month')
  await nextTick()
  expect(shown()).toBe('2026-12-01 2026-12-31 01-31')
})

test('a day opened as today stays the current one after midnight, until another is opened', async () => {
  const { dates } = await open('2026-12-28', 'day')
  setSystemTime(new Date('2026-12-29T00:30:00'))
  expect(dates.isCurrent.value).toBe(true)
  dates.previous()
  dates.next()
  expect(dates.days.value).toBe('28')
  expect(dates.isCurrent.value).toBe(false)
  dates.next()
  expect(dates.days.value).toBe('29')
  expect(dates.isCurrent.value).toBe(true)
})

test('today is the day in Singapore, wherever the browser is', () => {
  setSystemTime(new Date('2026-12-28T17:30:00Z'))
  const dates = useLogDateRange()
  expect(dates.range.value.from).toBe('2026-12-29T00:00:00+08:00')
  expect(dates.isCurrent.value).toBe(true)
})
