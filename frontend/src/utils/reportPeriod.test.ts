import { describe, expect, test } from 'bun:test'
import { listDays, presetDays, rangeOfDays, REPORT_PRESETS, todayInSingapore } from './reportPeriod'

test('the day changes at midnight in Singapore', () => {
  expect(todayInSingapore(Date.parse('2026-12-28T15:59:59Z'))).toBe('2026-12-28')
  expect(todayInSingapore(Date.parse('2026-12-28T16:00:00Z'))).toBe('2026-12-29')
})

describe('the days of a period', () => {
  const expected = {
    today: ['2026-03-05', '2026-03-05'],
    yesterday: ['2026-03-04', '2026-03-04'],
    '7d': ['2026-02-27', '2026-03-05'],
    '30d': ['2026-02-04', '2026-03-05'],
    thisMonth: ['2026-03-01', '2026-03-05'],
    lastMonth: ['2026-02-01', '2026-02-28']
  }
  for (const preset of REPORT_PRESETS) {
    test(preset, () => {
      const [first, last] = expected[preset]
      expect(presetDays(preset, '2026-03-05')).toEqual({ first, last })
    })
  }
})

test('a range covers its days completely', () => {
  const { from, to } = rangeOfDays({ first: '2026-02-27', last: '2026-03-01' })
  expect(new Date(from).toISOString()).toBe('2026-02-26T16:00:00.000Z')
  expect(new Date(to).toISOString()).toBe('2026-03-01T15:59:59.999Z')
  expect(listDays({ first: '2026-02-27', last: '2026-03-01' })).toEqual(['2026-02-27', '2026-02-28', '2026-03-01'])
})
