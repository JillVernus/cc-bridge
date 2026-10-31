import { expect, test } from 'bun:test'
import { formatCSVRow } from './csv'

test('CSV fields retain quotes, commas, newlines, Unicode and empty values', () => {
  expect(formatCSVRow(['Codex · Team "A", APAC\nNight', '1', '研發', ''])).toBe(
    '"Codex · Team ""A"", APAC\nNight","1","研發",""'
  )
  expect(formatCSVRow(['plain', '1.2500'])).toBe('"plain","1.2500"')
})
