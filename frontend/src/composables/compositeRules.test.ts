import { afterEach, beforeEach, describe, expect, spyOn, test } from 'bun:test'
import { nextTick, ref } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import { api, type Channel, type CompositeMapping } from '../services/api'
import { useMessagesCompositeChains } from './useMessagesCompositeChains'
import { useResponsesCompositeRules } from './useResponsesCompositeRules'

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  browser = installBrowser()
})
afterEach(() => browser.restore())

const channel = (id: string, serviceType: Channel['serviceType'] = 'responses') =>
  ({ id, index: 0, name: id.toUpperCase(), serviceType }) as Channel

describe('useResponsesCompositeRules', () => {
  const use = (saved: CompositeMapping[], channelIndex: number | undefined = 3) => {
    const mappings = ref(saved)
    const [rules] = mountComposable(() =>
      useResponsesCompositeRules({
        mappings,
        channels: ref([channel('b'), channel('a'), channel('c', 'openai-oauth'), channel('x', 'claude')]),
        channelIndex: ref(channelIndex),
        onChange: changed => (mappings.value = changed)
      })
    )
    return { ...rules, mappings }
  }
  const exact = (pattern: string, targetChannelId = 'a'): CompositeMapping => ({
    matchType: 'exact',
    pattern,
    targetChannelId
  })

  test('puts a new rule before the one for all other models', () => {
    const { addRule, setFallbackChannel, setPattern, mappings } = use([exact('one')])
    setFallbackChannel('b')
    addRule()
    setPattern(1, ' two ')
    expect(mappings.value.map(({ matchType, pattern }) => `${matchType}:${pattern}`)).toEqual([
      'exact:one',
      'exact:two',
      'fallback:'
    ])
    setFallbackChannel('')
    expect(mappings.value).toHaveLength(2)
  })

  test('offers only channels that the rule does not use yet as backups', () => {
    const { rules, addBackup, backupOptionsFor, canAddBackup, moveBackup, mappings } = use([exact('one')])
    addBackup(0)
    addBackup(0)
    expect(canAddBackup(rules[0])).toBe(false)
    expect(backupOptionsFor(rules[0], 0).map(option => option.channelId)).toEqual(['b'])
    moveBackup(0, 0, 1)
    expect(mappings.value[0].failoverTargets?.map(target => target.channelId)).toEqual(['c', 'b'])
  })

  test('leaves a legacy rule as it is until its match type is chosen', () => {
    const legacy = { pattern: 'gpt', targetChannelId: 'x', targetPool: 'messages' as const, failoverChain: ['a'] }
    const { addRule, setMatchType, mappings, validationError } = use([legacy])
    addRule()
    expect(mappings.value[0]).toEqual(legacy)
    expect(validationError.value).toContain('Convert every legacy')
    setMatchType(0, 'prefix')
    expect(mappings.value[0]).toMatchObject({ matchType: 'prefix', targetChannelId: '', targetPool: 'responses' })
  })

  test('shows no test result for rules that are not saved', async () => {
    const answer = Promise.withResolvers<never>()
    const request = spyOn(api, 'testResponsesCompositeMapping').mockImplementation(() => answer.promise)
    const { previewModel, runPreview, preview, canPreview, setPattern } = use([exact('one')])
    previewModel.value = 'one'
    const running = runPreview()
    setPattern(0, 'other')
    await nextTick()
    expect(canPreview.value).toBe(false)
    answer.resolve({ matched: true } as never)
    await running
    expect(preview.value).toBeNull()
    expect(request).toHaveBeenCalledWith(3, 'one')
    request.mockRestore()
  })
})

test('a Messages composite has a chain of channels from both pools for each kind of model', () => {
  const mappings = ref<CompositeMapping[]>([{ pattern: 'opus', targetChannelId: 'm', targetModel: 'big' }])
  const [{ modelChains, addChannelSlot, updateChannelAt, getAvailableTargetsFor, isModelValid }] = mountComposable(() =>
    useMessagesCompositeChains({
      mappings,
      messagesChannels: ref([channel('m', 'claude'), channel('self', 'composite')]),
      responsesChannels: ref([channel('r')]),
      onChange: changed => (mappings.value = changed)
    })
  )
  expect(modelChains.opus).toEqual(['messages|m'])
  addChannelSlot('opus')
  expect(getAvailableTargetsFor('opus', 1).map(option => option.key)).toEqual(['responses|r'])
  expect(isModelValid('opus')).toBe(false)
  updateChannelAt('opus', 1, 'responses|r')
  expect(isModelValid('opus')).toBe(true)
  expect(mappings.value.find(({ pattern }) => pattern === 'opus')).toEqual({
    pattern: 'opus',
    targetChannelId: 'm',
    targetPool: 'messages',
    failoverTargets: [{ pool: 'responses', channelId: 'r' }],
    failoverChain: ['r'],
    targetModel: 'big'
  })
})
