import { describe, expect, test } from 'bun:test'
import type { Channel, CompositeMapping } from '../services/api'
import {
  messagesCompositeError,
  normalizeCompositeMappings,
  responsesCompositeError,
  type FindTarget
} from './compositeMappings'

// Both pools have channels with the same ids.
const pools: Record<string, Record<string, Channel['serviceType']>> = {
  messages: { a: 'claude', b: 'openai', nested: 'composite' },
  responses: { a: 'responses', b: 'openai-oauth', other: 'claude' }
}
const findTarget: FindTarget = (pool, id) =>
  pools[pool][id] && { id, index: 0, name: `${pool} ${id}`, baseUrl: '', serviceType: pools[pool][id] }

describe('normalizeCompositeMappings', () => {
  test('keeps every field of a rule, trimmed', () => {
    const rule: CompositeMapping = {
      pattern: ' gpt ',
      matchType: 'prefix',
      targetChannelId: ' a ',
      targetPool: 'messages',
      targetModel: ' gpt-x ',
      failoverTargets: [{ channelId: ' b ' }, { channelId: ' ' }],
      acceptedResponseModels: [' gpt-x ', '']
    }
    const [saved] = normalizeCompositeMappings([rule])
    expect(saved).toEqual({
      pattern: 'gpt',
      matchType: 'prefix',
      targetChannelId: 'a',
      targetPool: 'responses',
      targetModel: 'gpt-x',
      failoverTargets: [{ pool: 'responses', channelId: 'b' }],
      failoverChain: ['b'],
      acceptedResponseModels: ['gpt-x']
    })
    expect(normalizeCompositeMappings([saved])).toEqual([saved])
  })

  test('reads the older list of backups, in the pool of the target', () => {
    const [saved] = normalizeCompositeMappings([
      { pattern: 'opus', targetChannelId: 'a', targetPool: 'responses', failoverChain: ['b', ''] }
    ])
    expect(saved.failoverTargets).toEqual([{ pool: 'responses', channelId: 'b' }])
  })

  test('a rule for all other models has no pattern', () => {
    const [saved] = normalizeCompositeMappings([{ pattern: 'x', matchType: 'fallback', targetChannelId: 'a' }])
    expect(saved.pattern).toBe('')
  })
})

describe('messagesCompositeError', () => {
  const rule = (pattern: string, extra: Partial<CompositeMapping> = {}): CompositeMapping => ({
    pattern,
    targetChannelId: 'a',
    failoverTargets: [{ channelId: 'b' }],
    ...extra
  })
  const others = [rule('haiku'), rule('sonnet')]
  const error = (...rules: CompositeMapping[]) => messagesCompositeError(rules, findTarget)

  test('accepts one rule with a backup for each model', () => {
    expect(error(...others, rule('opus'))).toBe('')
    expect(error(...others, rule('opus', { targetPool: 'responses' }))).toBe('')
  })
  test.each([
    ['no rule for a model', others],
    ['the same model twice', [...others, rule('haiku')]],
    ['an unknown model', [...others, rule('gpt')]],
    ['no pattern', [...others, rule(' ')]],
    ['a wildcard', [...others, rule('*')]],
    ['no target', [...others, rule('opus', { targetChannelId: ' ' })]],
    ['a target that is gone', [...others, rule('opus', { targetChannelId: 'gone' })]],
    ['a target that is a composite itself', [...others, rule('opus', { targetChannelId: 'nested' })]],
    ['no backup', [...others, rule('opus', { failoverTargets: [] })]],
    ['a backup that is gone', [...others, rule('opus', { failoverTargets: [{ channelId: 'gone' }] })]],
    [
      'a backup of a wrong type',
      [...others, rule('opus', { failoverTargets: [{ pool: 'responses', channelId: 'other' }] })]
    ]
  ])('refuses %s', (_name, rules) => expect(error(...rules)).not.toBe(''))
})

describe('responsesCompositeError', () => {
  const rule = (matchType: CompositeMapping['matchType'], pattern: string, extra: Partial<CompositeMapping> = {}) => ({
    matchType,
    pattern,
    targetChannelId: 'a',
    ...extra
  })
  const error = (...rules: CompositeMapping[]) => responsesCompositeError(rules, findTarget)

  test('accepts rules with or without backups', () => {
    const backup = { failoverTargets: [{ channelId: 'b' }] }
    expect(error(rule('exact', 'gpt'), rule('prefix', 'gpt'), rule('fallback', '', backup))).toBe('')
  })
  test('accepts older rules, also to the Messages pool, until all are converted', () => {
    const legacy = rule(undefined, 'gpt', {
      targetPool: 'messages',
      failoverTargets: [{ pool: 'responses', channelId: 'b' }]
    })
    expect(error(legacy)).toBe('')
    expect(error(legacy, rule('exact', 'gpt'))).not.toBe('')
  })
  test.each([
    ['no rules', []],
    ['an unknown match type', [rule('contains' as never, 'gpt')]],
    ['no pattern', [rule('exact', ' ')]],
    ['an older rule without a pattern', [rule(undefined, '')]],
    ['the same rule twice', [rule('exact', 'gpt'), rule('exact', 'GPT ')]],
    ['two rules for all other models', [rule('fallback', ''), rule('fallback', '')]],
    ['no target', [rule('exact', 'gpt', { targetChannelId: '' })]],
    ['a target that is gone', [rule('exact', 'gpt', { targetChannelId: 'gone' })]],
    ['a target of a wrong type', [rule('exact', 'gpt', { targetChannelId: 'other' })]],
    ['a backup of a wrong type', [rule('exact', 'gpt', { failoverTargets: [{ channelId: 'other' }] })]]
  ])('refuses %s', (_name, rules) => expect(error(...rules)).not.toBe(''))
})
