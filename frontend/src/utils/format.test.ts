import { describe, expect, test } from 'bun:test'
import { formatAverageDuration, formatDateTime, formatFileSize, formatNumber } from './format'

describe('formatNumber', () => {
  test.each([
    [undefined, '0'],
    [0, '0'],
    [999, '999'],
    [0.4, '0'],
    [1000, '1.0K'],
    [1234, '1.2K'],
    [999_999, '1000.0K'],
    [1_000_000, '1.0M'],
    [12_345_678, '12.3M']
  ])('%p → %p', (value, expected) => expect(formatNumber(value)).toBe(expected))

  test('with two digits', () => {
    expect(formatNumber(1234, 2)).toBe('1.23K')
    expect(formatNumber(1_234_567, 2)).toBe('1.23M')
    expect(formatNumber(12, 2)).toBe('12')
  })
})

describe('formatDateTime', () => {
  test('missing values', () => {
    expect(formatDateTime(undefined)).toBe('-')
    expect(formatDateTime(null)).toBe('-')
    expect(formatDateTime('', 'never')).toBe('never')
  })
  test('text that is not a date is shown as it is', () => expect(formatDateTime('soon')).toBe('soon'))
  test('a date uses the locale of the browser', () => {
    const value = '2026-12-28T03:04:05Z'
    expect(formatDateTime(value)).toBe(new Date(value).toLocaleString())
  })
})

test.each([
  [0, '0 B'],
  [1023, '1023 B'],
  [1536, '1.5 KB'],
  [5 * 1024 * 1024, '5.0 MB']
])('formatFileSize %p → %p', (bytes, expected) => expect(formatFileSize(bytes)).toBe(expected))

test.each([
  [0, '--'],
  [NaN, '--'],
  [850.4, '850ms'],
  [1500, '1.5s'],
  [12_300, '12s']
])('formatAverageDuration %p → %p', (ms, expected) => expect(formatAverageDuration(ms)).toBe(expected))
