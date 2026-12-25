import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { escapeHtml } from './escapeHtml'

describe('escapeHtml', () => {
  test('neutralises markup', () => {
    expect(escapeHtml(`<img src=x onerror="a('b')">&`)).toBe(
      '&#60;img src=x onerror=&#34;a(&#39;b&#39;)&#34;&#62;&#38;'
    )
  })

  test('leaves ordinary model names unchanged', () => {
    expect(escapeHtml('claude-opus-5-6[1m]')).toBe('claude-opus-5-6[1m]')
  })

  test('is applied to the client-supplied model names in the Report donut', () => {
    const source = readFileSync(new URL('../components/ReportView.vue', import.meta.url), 'utf8')
    expect(source).toContain('.map(([name]) => escapeHtml(name))')
  })
})
