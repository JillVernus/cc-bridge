import { expect, test } from 'bun:test'
import { migrateLogColumnVisibility, migrateLogColumnWidths } from './requestLogColumns'

test('widths of the former token and timing columns become one width each', () => {
  expect(migrateLogColumnWidths({ model: 300, inputTokens: 60, cacheHit: 70 })).toEqual({ model: 300, tokens: 160 })
  expect(migrateLogColumnWidths({ durationMs: 200, tps: 60 })).toEqual({ firstTokenDurationMs: 200 })
  expect(migrateLogColumnWidths({ firstTokenDurationMs: 90, tps: 60 })).toEqual({ firstTokenDurationMs: 156 })
})

test('only the old default width of the time column is dropped', () => {
  expect(migrateLogColumnWidths({ initialTime: 140, price: 80 })).toEqual({ price: 80 })
  expect(migrateLogColumnWidths({ initialTime: 141 })).toEqual({ initialTime: 141 })
})

test('a combined column is visible when one of its former columns was', () => {
  expect(migrateLogColumnVisibility({ inputTokens: false, outputTokens: true })).toEqual({ tokens: true })
  expect(migrateLogColumnVisibility({ inputTokens: false, tokens: true })).toEqual({ tokens: false })
  expect(migrateLogColumnVisibility({ durationMs: false, tps: false })).toEqual({ firstTokenDurationMs: false })
  expect(migrateLogColumnVisibility({ firstTokenDurationMs: true, tps: false })).toEqual({ firstTokenDurationMs: true })
  expect(migrateLogColumnVisibility({ model: false })).toEqual({ model: false })
})
