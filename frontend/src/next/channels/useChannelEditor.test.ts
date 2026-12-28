import { afterEach, beforeEach, describe, expect, spyOn, test } from 'bun:test'
import { nextTick, ref } from 'vue'
import { installBrowser, mountComposable } from '../../../test/browser'
import { useChannelForm } from '../../composables/useChannelForm'
import { api, type Channel, type ChannelPool } from '../../services/api'
import { serviceTypesOf } from './serviceTypes'
import { ALL_MODELS, useChannelEditor } from './useChannelEditor'

let browser: ReturnType<typeof installBrowser>
let aliases: { mockRestore: () => void }
beforeEach(() => {
  browser = installBrowser()
  aliases = spyOn(api, 'getModelAliases').mockImplementation(async () => ({}) as never)
})
afterEach(() => {
  aliases.mockRestore()
  browser.restore()
})

const optionsOf = (pool: ChannelPool, channel: Channel | null) => ({
  pool: ref(pool),
  channel: ref(channel),
  messagesChannels: ref([{ id: 'm', index: 1, name: 'M', serviceType: 'claude', baseUrl: '' } as Channel]),
  responsesChannels: ref([{ id: 'r', index: 1, name: 'R', serviceType: 'responses', baseUrl: '' } as Channel])
})
const edit = (pool: ChannelPool, channel: Channel | null) => {
  const [editor] = mountComposable(() => useChannelEditor(optionsOf(pool, channel)))
  editor.load()
  return editor
}

// Every setting a channel can have. Which of them count depends on the pool and the type.
const saved = (pool: ChannelPool, serviceType: Channel['serviceType']): Channel => ({
  id: 'own',
  index: 4,
  name: 'Own',
  serviceType,
  baseUrl: 'https://own.example/v1',
  website: 'https://own.example',
  description: 'Note',
  apiKeyCount: 1,
  maskedKeys: [{ index: 0, masked: 'sk-0***' }],
  modelMapping: { sol: 'gpt-6.2-sol(high)', ' odd ': 'x' },
  priceMultipliers: { [ALL_MODELS]: { inputMultiplier: 0.8 }, sol: { outputMultiplier: 0, cacheReadMultiplier: 2 } },
  insecureSkipVerify: true,
  responseHeaderTimeout: 45,
  streamUsageUnsupported: true,
  codexServiceTierOverride: 'force_fast',
  codexPriorityStandardBilling: true,
  responsesEncryptedReasoningMode: 'always',
  responsesWebSocketEnabled: true,
  responsesWebSocketKeyRotation: true,
  continueThinkingEnabled: true,
  quotaType: 'credit',
  quotaLimit: 12.5,
  quotaResetAt: '2026-12-28T04:00:00Z',
  quotaResetInterval: 2,
  quotaResetUnit: 'weeks',
  quotaResetMode: 'rolling',
  quotaModels: ['sol'],
  rateLimitRpm: 30,
  queueEnabled: true,
  queueTimeout: 20,
  maxConcurrent: 3,
  concurrencyQueueEnabled: true,
  concurrencyQueueTimeout: 90,
  keyLoadBalance: 'random',
  contentFilter: { enabled: true, rules: [{ keyword: 'busy', statusCode: 503 }] },
  compositeMappings:
    pool === 'responses'
      ? [{ matchType: 'exact', pattern: 'sol', targetChannelId: 'r' }]
      : ['haiku', 'sonnet', 'opus'].map(pattern => ({
          pattern,
          targetChannelId: 'm',
          targetPool: 'messages',
          failoverTargets: [{ pool: 'responses', channelId: 'r' }]
        }))
})

describe('saving a channel that was only looked at sends what the classic form sends', () => {
  for (const pool of ['messages', 'responses', 'gemini', 'chat'] as const) {
    for (const type of serviceTypesOf(pool)) {
      test(`${pool}, ${type}`, async () => {
        const channel = saved(pool, type)
        const editor = edit(pool, channel)
        await nextTick()
        const [classic] = mountComposable(() => useChannelForm(optionsOf(pool, channel)))
        classic.load()
        expect(editor.problem.value).toBeNull()
        expect(editor.isDirty.value).toBe(false)
        const built = editor.build()
        expect(built).not.toBeNull()
        const expected = classic.build()
        // The rows drop spaces around model names.
        if (expected?.channel.modelMapping && ' odd ' in expected.channel.modelMapping) {
          const { ' odd ': odd, ...others } = expected.channel.modelMapping
          expected.channel.modelMapping = { ...others, odd }
        }
        expect(built).toEqual(expected)
      })
    }
  }
})

test('adds a channel from a pasted address and keys', async () => {
  const editor = edit('responses', null)
  expect(editor.problem.value?.tab).toBe('connection')
  editor.quick.text = 'https://relay.example/v1\nsk-first-key-123456\nsk-second-key-123456'
  await nextTick()
  await nextTick()
  expect(editor.putFirst.value).toBe(true)
  expect(editor.isDirty.value).toBe(true)
  expect(editor.problem.value).toBeNull()
  expect(editor.build()?.channel).toMatchObject({
    baseUrl: 'https://relay.example/v1',
    apiKeys: ['sk-first-key-123456', 'sk-second-key-123456']
  })
})

test('says which tab keeps the channel from being saved', async () => {
  const editor = edit('responses', saved('responses', 'openai'))
  editor.renames.value.push({ from: 'only', to: '' })
  await nextTick()
  expect(editor.problem.value?.tab).toBe('models')
  editor.renames.value.pop()
  editor.prices.value.push({ model: '', inputMultiplier: 2 })
  await nextTick()
  expect(editor.problem.value?.tab).toBe('models')
  editor.prices.value.pop()
  editor.form.name = ' '
  expect(editor.problem.value?.tab).toBe('connection')
})

test('an empty row or multiplier changes nothing', async () => {
  const editor = edit('responses', saved('responses', 'openai'))
  await nextTick()
  const before = editor.build()
  editor.renames.value.push({ from: '', to: '' })
  editor.prices.value.push({ model: '', inputMultiplier: '' })
  editor.prices.value[0].outputMultiplier = ''
  await nextTick()
  expect(editor.problem.value).toBeNull()
  expect(editor.build()).toEqual(before)
})

test('what was filled in from a pasted text goes when that text is replaced, and typed values stay', async () => {
  const editor = edit('responses', null)
  const paste = async (text: string) => {
    editor.quick.text = text
    await nextTick()
    await nextTick()
  }
  await paste('https://one.example/v1\nsk-first-key-123456')
  editor.putFirst.value = false
  await paste('https://two.example/v1')
  expect(editor.form.baseUrl).toBe('https://two.example/v1')
  expect(editor.newKeys.value).toBe('')
  expect(editor.problem.value?.tab).toBe('connection')
  expect(editor.putFirst.value).toBe(false)

  await paste('https://two.example/v1\nsk-wrong-key-123456')
  editor.newKeys.value = 'sk-corrected'
  await paste('https://three.example/v1\nsk-wrong-key-123456')
  expect([editor.form.baseUrl, editor.newKeys.value]).toEqual(['https://three.example/v1', 'sk-corrected'])
  await paste('https://two.example/v1')

  editor.newKeys.value = 'sk-typed'
  await paste('https://three.example/v1')
  expect(editor.newKeys.value).toBe('sk-typed')
  await paste('')
  expect([editor.form.baseUrl, editor.form.name, editor.newKeys.value]).toEqual(['', '', 'sk-typed'])
})

test('a channel with keys needs a login to become an account', () => {
  const editor = edit('responses', { ...saved('responses', 'responses'), oauthTokens: undefined })
  editor.form.serviceType = 'openai-oauth'
  expect(editor.problem.value).toEqual({ tab: 'connection', text: 'Paste the auth.json of the account' })
  expect(edit('responses', { ...saved('responses', 'openai-oauth'), oauthTokens: undefined }).problem.value).toBeNull()
})

test('numbers are checked on every tab, and the default wait is fine', async () => {
  const editor = edit('responses', { ...saved('responses', 'openai'), responseHeaderTimeout: 0 })
  expect(editor.problem.value).toBeNull()
  editor.form.responseHeaderTimeout = 5
  expect(editor.problem.value?.tab).toBe('advanced')
  editor.form.rateLimitRpm = 0.5
  expect(editor.problem.value?.tab).toBe('limits')
  editor.form.rateLimitRpm = ''
  editor.form.quotaLimit = -1
  expect(editor.problem.value?.tab).toBe('limits')
  editor.prices.value[0].outputMultiplier = -1
  expect(editor.problem.value?.tab).toBe('models')
})
