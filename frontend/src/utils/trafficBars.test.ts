import { describe, expect, test } from 'bun:test'
import { barTime, periodName, requestsPerBlock, trafficBars } from './trafficBars'

const day = { from: '2026-12-28T00:00:00+08:00', to: '2026-12-28T23:59:59+08:00' }
const week = { from: '2026-12-21T00:00:00+08:00', to: '2026-12-27T23:59:59+08:00' }
const month = { from: '2026-12-01T00:00:00+08:00', to: '2026-12-31T23:59:59+08:00' }
const point = (timestamp: string, success: number, failure = 0) => ({ timestamp, success, failure })
const bar = (requests: number) => ({ start: 0, end: 0, requests, failed: 0 })

describe('trafficBars', () => {
  test('has a bar for each part of the period', () => {
    expect(trafficBars([], day, 'day')).toHaveLength(48)
    expect(trafficBars([], week, 'week')).toHaveLength(42)
    expect(trafficBars([], month, 'month')).toHaveLength(31)
  })

  test('adds up finished requests by Singapore time and leaves out other times', () => {
    const bars = trafficBars(
      [
        point('2026-12-27T15:59:00Z', 9),
        point('2026-12-27T16:00:00Z', 2, 1),
        point('2026-12-27T16:15:00Z', 3),
        point('2026-12-28T15:45:00Z', 4),
        point('2026-12-28T16:00:00Z', 9)
      ],
      day,
      'day'
    )
    expect(bars[0]).toMatchObject({ requests: 6, failed: 1 })
    expect(bars[47].requests).toBe(4)
    expect(bars.reduce((sum, { requests }) => sum + requests, 0)).toBe(10)
  })

  test('names bars and periods', () => {
    expect(barTime(trafficBars([], day, 'day')[47], 'day')).toBe('23:30 – 00:00')
    expect(barTime(trafficBars([], week, 'week')[1], 'week')).toBe('Mon, Dec 21, 04:00 – 08:00')
    expect(barTime(trafficBars([], month, 'month')[30], 'month')).toBe('Thu, Dec 31')
    expect(periodName(day, 'day')).toBe('Dec 28, 2026')
    expect(periodName(week, 'week')).toBe('Dec 21 – Dec 27, 2026')
    expect(periodName(month, 'month')).toBe('December 2026')
  })
})

test.each([
  [0, 1],
  [11, 1],
  [12, 2],
  [275, 25],
  [276, 30],
  [2811, 300]
])('%d requests in the tallest bar make blocks of %d', (tallest, size) => {
  expect(requestsPerBlock([bar(1), bar(tallest)])).toBe(size)
})
