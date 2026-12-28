import { describe, expect, test } from 'bun:test'
import type { Channel, ChannelPool } from '../services/api'
import { channelOptions, changedFields, channelToForm, emptyChannelForm, formToChannel } from './channelForm'

const channel = (extra: Partial<Channel> = {}): Channel => ({
  index: 1,
  name: 'Own',
  serviceType: 'openai',
  baseUrl: 'https://own.example',
  ...extra
})
// What the server receives when a channel is opened and saved without a change.
const resaved = (extra: Partial<Channel>, pool: ChannelPool = 'messages') =>
  JSON.parse(JSON.stringify(formToChannel(channelToForm(channel(extra)), pool)))

const BASICS = {
  name: 'Own',
  serviceType: 'openai',
  baseUrl: 'https://own.example',
  website: '',
  insecureSkipVerify: false,
  responseHeaderTimeout: 0,
  description: '',
  apiKeys: [],
  modelMapping: {},
  priceMultipliers: {},
  codexPriorityStandardBilling: false,
  quotaType: '',
  rateLimitRpm: 0,
  maxConcurrent: 0,
  keyLoadBalance: '',
  contentFilter: { enabled: false, rules: [], keywords: [], statusCode: 429 }
}

// Everything that a channel can have at once, also what does not belong to its service type.
const EVERYTHING: Partial<Channel> = {
  website: 'https://site.example',
  description: 'text',
  insecureSkipVerify: true,
  responseHeaderTimeout: 30,
  modelMapping: { opus: 'gpt-x' },
  priceMultipliers: { opus: { inputMultiplier: 2 } },
  oauthTokens: { access_token: 'a', account_id: 'b', refresh_token: 'c' },
  codexPriorityStandardBilling: true,
  codexServiceTierOverride: 'force_fast',
  responsesEncryptedReasoningMode: 'always',
  streamUsageUnsupported: true,
  responsesWebSocketEnabled: true,
  responsesWebSocketKeyRotation: true,
  continueThinkingEnabled: true,
  degradeCheck: { enabled: false, checkMinutes: 5, searchLimit: 3, rules: [{ model: 'gpt-x' }] },
  compositeMappings: [{ pattern: 'opus', targetChannelId: 'c1', failoverChain: ['c2'] }],
  quotaType: 'credit',
  quotaLimit: 10,
  quotaResetAt: '2026-12-28T01:02:00.000Z',
  quotaResetInterval: 2,
  quotaResetUnit: 'weeks',
  quotaModels: ['opus'],
  quotaResetMode: 'rolling',
  rateLimitRpm: 5,
  queueEnabled: true,
  queueTimeout: 9,
  maxConcurrent: 2,
  concurrencyQueueEnabled: true,
  concurrencyQueueTimeout: 7,
  keyLoadBalance: 'random',
  contentFilter: { enabled: true, rules: [{ keyword: 'busy', statusCode: 503 }] }
}
const {
  oauthTokens,
  compositeMappings: _mappings,
  codexServiceTierOverride,
  responsesEncryptedReasoningMode,
  streamUsageUnsupported,
  responsesWebSocketEnabled,
  responsesWebSocketKeyRotation,
  continueThinkingEnabled,
  degradeCheck,
  ...COMMON
} = EVERYTHING
const COMMON_SAVED = {
  ...BASICS,
  ...COMMON,
  contentFilter: { ...COMMON.contentFilter, keywords: ['busy'], statusCode: 503 }
}
const OAUTH_URL = 'https://chatgpt.com/backend-api/codex/responses'
const WEB_SOCKET = { responsesWebSocketEnabled, responsesWebSocketKeyRotation }
const COMPOSITE = {
  baseUrl: '',
  compositeMappings: [
    {
      pattern: 'opus',
      targetChannelId: 'c1',
      targetPool: 'messages',
      failoverTargets: [{ pool: 'messages', channelId: 'c2' }],
      failoverChain: ['c2']
    }
  ]
}

describe('a channel that is opened and saved', () => {
  test('sends only the basics when nothing else is set', () => {
    expect(resaved({})).toEqual({ ...BASICS, streamUsageUnsupported: false })
  })

  // The settings that are sent in addition to the common ones.
  const cases: [ChannelPool, Channel['serviceType'], Record<string, unknown>][] = [
    ['messages', 'openai', { streamUsageUnsupported }],
    ['messages', 'openai_chat', { streamUsageUnsupported }],
    ['messages', 'openaiold', { streamUsageUnsupported }],
    ['messages', 'claude', {}],
    ['messages', 'gemini', {}],
    ['messages', 'responses', {}],
    ['messages', 'composite', COMPOSITE],
    ['gemini', 'gemini', {}],
    ['chat', 'openai', { streamUsageUnsupported }],
    ['responses', 'openai', { ...WEB_SOCKET, streamUsageUnsupported }],
    ['responses', 'openaiold', WEB_SOCKET],
    ['responses', 'claude', WEB_SOCKET],
    ['responses', 'gemini', WEB_SOCKET],
    ['responses', 'composite', { ...WEB_SOCKET, ...COMPOSITE }],
    [
      'responses',
      'responses',
      {
        ...WEB_SOCKET,
        codexServiceTierOverride,
        responsesEncryptedReasoningMode,
        continueThinkingEnabled,
        degradeCheck
      }
    ],
    [
      'responses',
      'openai-oauth',
      { responsesWebSocketEnabled, codexServiceTierOverride, continueThinkingEnabled, oauthTokens, baseUrl: OAUTH_URL }
    ]
  ]
  test.each(cases)('%s / %s keeps the settings it has, and drops others', (pool, serviceType, extra) => {
    expect(resaved({ ...EVERYTHING, serviceType }, pool)).toEqual({ ...COMMON_SAVED, serviceType, ...extra })
  })

  test('keeps the backups and accepted models of a composite rule', () => {
    const rule = {
      pattern: 'gpt',
      matchType: 'prefix' as const,
      targetChannelId: 'c1',
      targetPool: 'responses' as const,
      targetModel: 'gpt-x',
      failoverTargets: [{ pool: 'responses' as const, channelId: 'c2' }],
      failoverChain: ['c2'],
      acceptedResponseModels: ['gpt-x']
    }
    const { compositeMappings } = resaved({ serviceType: 'composite', compositeMappings: [rule] }, 'responses')
    expect(compositeMappings).toEqual([rule])
  })

  test('has no quota settings in the Chat pool', () => {
    expect(channelOptions(emptyChannelForm(), 'chat').quota).toBe(false)
    expect(channelOptions(emptyChannelForm(), 'gemini').quota).toBe(true)
  })

  test('a model check turns off WebSocket and continue-thinking, and needs models', () => {
    const rules = [{ model: 'gpt-x' }, { model: '' }]
    const checked: Partial<Channel> = { serviceType: 'responses', degradeCheck: { enabled: true, rules } }
    const saved = resaved({ ...EVERYTHING, ...checked }, 'responses')
    expect(saved.degradeCheck).toEqual({ enabled: true, rules: [{ model: 'gpt-x' }] })
    expect(saved).not.toHaveProperty('responsesWebSocketEnabled')
    expect(saved).not.toHaveProperty('responsesWebSocketKeyRotation')
    expect(saved).not.toHaveProperty('continueThinkingEnabled')
  })

  test('reads the older content filter, with one status for all keywords', () => {
    const { contentFilter } = resaved({ contentFilter: { enabled: true, keywords: ['a ', '', 'b'], statusCode: 503 } })
    const rules = ['a', 'b'].map(keyword => ({ keyword, statusCode: 503 }))
    expect(contentFilter).toEqual({ enabled: true, rules, keywords: ['a', 'b'], statusCode: 503 })
  })
})

describe('what is typed in the form', () => {
  const saved = (typed: Record<string, unknown>, pool: ChannelPool = 'messages') =>
    formToChannel({ ...channelToForm(channel()), ...typed }, pool)

  test('is sent also when it was turned off or emptied, because the server keeps what is left out', () => {
    const off = channelToForm(channel({ ...EVERYTHING, serviceType: 'claude' }))
    Object.assign(off, { website: ' ', insecureSkipVerify: false, responseHeaderTimeout: '', keyLoadBalance: '' })
    Object.assign(off, { contentFilterEnabled: false, rateLimitRpm: '', maxConcurrent: '' })
    Object.assign(off, { quotaLimit: '', quotaResetInterval: '', quotaModels: [] })
    expect(formToChannel(off, 'messages')).toMatchObject({
      website: '',
      insecureSkipVerify: false,
      responseHeaderTimeout: 0,
      keyLoadBalance: '',
      contentFilter: { enabled: false, rules: [{ keyword: 'busy', statusCode: 503 }] },
      rateLimitRpm: 0,
      maxConcurrent: 0,
      quotaLimit: 0,
      quotaResetInterval: 0,
      quotaModels: []
    })
  })

  test('is trimmed', () => {
    expect(saved({ name: ' A ', baseUrl: ' https://a.example/ ', website: ' ', description: ' d ' })).toMatchObject({
      name: 'A',
      baseUrl: 'https://a.example',
      website: '',
      description: 'd'
    })
  })

  test('an emptied number is 0, which means the default', () => {
    for (const empty of ['', NaN, undefined]) {
      const quota = { quotaType: 'credit', quotaLimit: empty, quotaResetInterval: empty }
      expect(saved({ ...quota, rateLimitRpm: empty, maxConcurrent: empty })).toMatchObject({
        quotaLimit: 0,
        quotaResetInterval: 0,
        rateLimitRpm: 0,
        queueEnabled: undefined,
        maxConcurrent: 0
      })
    }
  })

  test('a limit of 0 turns it off, and only a real limit has a queue', () => {
    expect(saved({ rateLimitRpm: 0, queueEnabled: true })).toMatchObject({ rateLimitRpm: 0, queueEnabled: undefined })
    expect(saved({ rateLimitRpm: -1 }).rateLimitRpm).toBe(0)
    expect(saved({ rateLimitRpm: 2.7, queueEnabled: true, queueTimeout: '' })).toMatchObject({
      rateLimitRpm: 2,
      queueEnabled: true,
      queueTimeout: 60
    })
    expect(saved({ maxConcurrent: 2, concurrencyQueueEnabled: true, concurrencyQueueTimeout: 0 })).toMatchObject({
      concurrencyQueueTimeout: 300
    })
    expect(saved({ maxConcurrent: 2 })).toMatchObject({
      concurrencyQueueEnabled: false,
      concurrencyQueueTimeout: undefined
    })
  })

  test('a filter status that is not an error becomes 429', () => {
    const contentFilterRules = [200, 400, 599, 600, ''].map(statusCode => ({ keyword: 'k', statusCode }))
    const rules = saved({ contentFilterEnabled: true, contentFilterRules }).contentFilter?.rules
    expect(rules?.map(rule => rule.statusCode)).toEqual([429, 400, 599, 429, 429])
  })

  test('the time of a quota reset is Singapore time', () => {
    const { quotaResetAt } = channelToForm(channel({ quotaResetAt: '2026-12-28T16:02:39Z' }))
    expect(quotaResetAt).toBe('2026-12-29T00:02')
    const quota = { quotaType: 'requests', quotaResetInterval: 2 }
    expect(saved({ ...quota, quotaResetAt })).toMatchObject({
      quotaResetAt: '2026-12-28T16:02:00.000Z',
      quotaResetInterval: 2
    })
  })

  test('a changed quota is sent whole, and an emptied time is removed', () => {
    const changesOf = (opened: Partial<Channel>, form: Record<string, unknown>) => {
      const before = channel({ quotaType: 'requests', quotaLimit: 5, ...opened })
      return changedFields(before, 'responses', formToChannel({ ...channelToForm(before), ...form }, 'responses'))
    }
    // The form shows days where the server has no unit, and counts hours.
    expect(changesOf({}, { quotaResetAt: '2026-12-29T00:00', quotaResetInterval: 1 })).toMatchObject({
      quotaResetAt: '2026-12-28T16:00:00.000Z',
      quotaResetUnit: 'days'
    })
    const quotaResetAt = '2026-12-28T16:00:39Z'
    expect(changesOf({ quotaResetAt }, { quotaLimit: 6 })).not.toHaveProperty('quotaResetAt')
    expect(changesOf({ quotaResetAt }, { quotaResetAt: '' }).quotaResetAt).toBe('0001-01-01T00:00:00Z')
    expect(changesOf({ quotaResetAt }, { name: 'New' })).toEqual({ name: 'New' })
  })

  test('new keys are sent only where the channel uses keys', () => {
    const apiKeys = ['sk-1', ' ']
    expect(saved({ apiKeys }).apiKeys).toEqual(['sk-1'])
    for (const serviceType of ['openai-oauth', 'composite']) expect(saved({ apiKeys, serviceType }).apiKeys).toEqual([])
    const imported = { apiKeys, serviceType: 'responses', importFromResponsesChannelId: 'c1' }
    expect(saved(imported)).toMatchObject({ apiKeys: [], importFromResponsesChannelId: 'c1' })
    expect(saved(imported, 'responses')).toMatchObject({ apiKeys: ['sk-1'], importFromResponsesChannelId: undefined })
  })
})
