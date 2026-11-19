import { describe, expect, test } from 'bun:test'

import { stripModelEffortSuffix } from './requestLogModel'

describe('stripModelEffortSuffix', () => {
  const cases: Array<[string, { type?: string; reasoningEffort?: string }, string, string]> = [
    ['codeium high', { type: 'codeium', reasoningEffort: 'high' }, 'swe-2-high', 'swe-2'],
    ['codeium max', { type: 'codeium', reasoningEffort: 'max' }, 'claude-fable-5-2-max', 'claude-fable-5-2'],
    ['codeium case-insensitive', { type: 'codeium', reasoningEffort: 'HIGH' }, 'swe-2-high', 'swe-2'],
    ['codeium suffix is not the effort', { type: 'codeium', reasoningEffort: 'low' }, 'gpt-6-luna-high', 'gpt-6-luna-high'],
    ['codeium without effort', { type: 'codeium' }, 'session-titler', 'session-titler'],
    ['codeium model is only the suffix', { type: 'codeium', reasoningEffort: 'high' }, '-high', '-high'],
    ['other providers keep their model', { type: 'responses', reasoningEffort: 'high' }, 'gpt-5-high', 'gpt-5-high']
  ]

  for (const [name, item, model, expected] of cases) {
    test(name, () => {
      expect(stripModelEffortSuffix(item, model)).toBe(expected)
    })
  }
})
