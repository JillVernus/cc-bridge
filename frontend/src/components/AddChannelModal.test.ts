import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { nextTick, reactive } from 'vue'
import { installBrowser } from '../../test/browser'
import { showPage } from '../../test/page'
import i18n from '../plugins/i18n'
import { api, type Channel, type ChannelPool } from '../services/api'
import AddChannelModal from './AddChannelModal.vue'

let browser: ReturnType<typeof installBrowser>
let page: Awaited<ReturnType<typeof showPage>> | null
let spies: Array<{ mockRestore: () => void }>

beforeEach(() => {
  browser = installBrowser()
  page = null
  spies = [spyOn(api, 'getModelAliases').mockImplementation(async () => ({}) as never)]
})
afterEach(() => {
  page?.close()
  spies.forEach(spy => spy.mockRestore())
  browser.restore()
})

const channel = (extra: Partial<Channel>): Channel => ({
  id: 'own',
  index: 4,
  name: 'Own',
  serviceType: 'openai',
  baseUrl: 'https://own.example/',
  apiKeyCount: 2,
  maskedKeys: [
    { index: 0, masked: 'sk-0***' },
    { index: 1, masked: 'sk-1***' }
  ],
  ...extra
})
const relay = channel({ id: 'relay', index: 1, serviceType: 'responses', baseUrl: 'https://relay.example' })

const open = async (pool: ChannelPool, edited: Channel | null) => {
  const saves: { channel: Channel; options: Record<string, unknown> }[] = []
  const props = reactive({
    show: false,
    saving: false,
    channel: edited,
    channelType: pool,
    responsesChannels: [relay],
    onSave: (channel: Channel, options: Record<string, unknown>) => {
      saves.push(JSON.parse(JSON.stringify({ channel, options })))
    },
    'onUpdate:show': (show: boolean) => (props.show = show)
  })
  const shown = await showPage(AddChannelModal, props)
  page = shown
  const reopen = async (next: Channel | null) => {
    props.show = false
    await nextTick()
    props.channel = next
    props.show = true
    await nextTick()
  }
  await reopen(edited)

  const field = (key: string) => {
    const found = shown.all('').find(node => node.props.label === i18n.global.t(key))
    if (!found) throw new Error(`No field ${key}`)
    return found
  }
  const fill = async (key: string, value: unknown) => {
    await field(key).emit('update:modelValue', value)
    await field(key).emit('input', {})
  }
  const saveButton = () => shown.all('v-btn.modal-action-btn')[1]
  const save = async () => {
    await saveButton().click()
    await nextTick()
    return saves[saves.length - 1]
  }
  const button = (text: string, at = 0) => {
    const found = shown.all('v-btn').filter(node => node.text === text).at(at)
    if (!found) throw new Error(`No button ${text}`)
    return found
  }
  const addKey = async (key: string) => {
    await fill('addChannel.addNewApiKey', key)
    await button('Add', -1).click()
  }
  return { props, saves, reopen, field, fill, addKey, save, saveButton, button, shown }
}

test('adds a channel from a pasted address and keys', async () => {
  const { shown, saveButton, save } = await open('responses', null)
  expect(saveButton().props.disabled).toBe(true)
  const input = shown.find('v-textarea.quick-input-textarea')
  await input.emit('update:modelValue', 'https://api.relay.example/ sk-1, sk-2\nsk-1 word')
  await input.emit('input', {})
  const { channel, options } = await save()
  expect(channel).toMatchObject({
    serviceType: 'responses',
    baseUrl: 'https://api.relay.example',
    apiKeys: ['sk-1', 'sk-2']
  })
  expect(channel.name).toMatch(/^relay-\w{6}$/)
  expect(options).toEqual({ isQuickAdd: true })
})

test('saves no second time while a save is running, in both forms', async () => {
  for (const edited of [channel({}), null]) {
    const { props, saves, save, saveButton, shown } = await open('messages', edited)
    const pasted = 'https://relay.example sk-1'
    if (!edited) await shown.find('v-textarea.quick-input-textarea').emit('update:modelValue', pasted)
    expect(saveButton().props.disabled).toBe(false)
    props.saving = true
    await nextTick()
    expect(saveButton().props).toMatchObject({ disabled: true, loading: true })
    await save()
    expect(saves).toHaveLength(0)
    shown.close()
    page = null
  }
})

test('removes existing keys only with the save', async () => {
  const removals = spyOn(api, 'removeApiKey').mockImplementation(async () => {})
  spies.push(removals)
  const { button, save, shown } = await open('messages', channel({}))
  await button('mdi-close', 1).click()
  expect(shown.text).toContain('sk-1***')
  expect(shown.text).not.toContain('sk-0***')
  expect((await save()).options).toEqual({ removeExistingKeys: [{ index: 0, masked: 'sk-0***' }] })
  expect(removals).not.toHaveBeenCalled()
})

test('imports address and keys of a Responses channel instead of using its own', async () => {
  const { button, fill, addKey, save } = await open('messages', channel({ serviceType: 'responses' }))
  await button('mdi-close', 1).click()
  await addKey('sk-own')
  expect((await save()).channel.apiKeys).toEqual(['sk-own'])
  await fill('addChannel.importResponsesChannel', 'relay')
  const { channel: saved, options } = await save()
  expect(saved).toMatchObject({ importFromResponsesChannelId: 'relay', baseUrl: 'https://relay.example', apiKeys: [] })
  expect(options).toEqual({ removeExistingKeys: [] })
  await fill('addChannel.importResponsesChannel', '')
  expect((await save()).channel).toMatchObject({ apiKeys: [], baseUrl: 'https://own.example' })
})

test('an import that was chosen for one channel does not change the address of the next', async () => {
  const { fill, save, reopen } = await open('messages', channel({ serviceType: 'responses' }))
  await fill('addChannel.importResponsesChannel', 'relay')
  await reopen(channel({ id: 'next', serviceType: 'responses', baseUrl: 'https://next.example' }))
  expect((await save()).channel.baseUrl).toBe('https://next.example')
})

test('refuses a key twice, and marks the one it already has', async () => {
  const { button, addKey, save, field, shown } = await open('chat', channel({}))
  for (const key of ['sk-1', 'sk-2', ' sk-2 ']) await addKey(key)
  expect(field('addChannel.addNewApiKey').props['error-messages']).toBe('This key already exists')
  expect(shown.all('v-chip').filter(node => node.text.includes('Duplicate'))).toHaveLength(1)
  await button('mdi-close', 3).click()
  expect(shown.all('v-chip').filter(node => node.text.includes('Duplicate'))).toHaveLength(1)
  expect((await save()).channel.apiKeys).toEqual(['sk-2'])
})

test('saves a typed model mapping without a click on Add', async () => {
  const { fill, save } = await open('messages', channel({ modelMapping: { opus: 'a' } }))
  await fill('addChannel.sourceModel', 'haiku ')
  await fill('addChannel.targetModel', 'b(high)')
  expect((await save()).channel.modelMapping).toEqual({ opus: 'a', haiku: 'b(high)' })
})

test('starts empty for every channel, also after a save', async () => {
  const { reopen, fill, save, field } = await open('messages', channel({}))
  await fill('addChannel.addNewApiKey', 'sk-typed')
  await fill('addChannel.sourceModel', 'haiku')
  await fill('addChannel.modelNameDefault', 'opus')
  await save()
  await reopen(channel({ id: 'next', name: 'Next' }))
  expect(field('addChannel.addNewApiKey').props.modelValue).toBe('')
  expect(field('addChannel.sourceModel').props.modelValue).toBe('')
  expect(field('addChannel.modelNameDefault').props.modelValue).toBe('')
})

test('the detailed form takes over what was pasted', async () => {
  const { shown, save } = await open('chat', null)
  const input = shown.find('v-textarea.quick-input-textarea')
  await input.emit('update:modelValue', 'https://relay.example sk-1')
  await shown.find('v-btn.mode-toggle-btn').click()
  const { channel, options } = await save()
  expect(channel).toMatchObject({ serviceType: 'openai', baseUrl: 'https://relay.example', apiKeys: ['sk-1'] })
  expect(channel.name).toMatch(/^relay-/)
  expect(options).toEqual({ removeExistingKeys: [] })
})

test('a model check needs a model, and hides the transports it turns off', async () => {
  const { shown, saveButton } = await open('responses', channel({ serviceType: 'responses' }))
  const transports = [i18n.global.t('addChannel.responsesWebSocket'), i18n.global.t('addChannel.continueThinking')]
  const shownTransports = () => {
    const titles = shown.all('div.text-body-1').map(title => title.text)
    return transports.filter(name => titles.includes(name))
  }
  expect(shownTransports()).toEqual(transports)
  expect(saveButton().props.disabled).toBe(false)
  const check = shown.all('v-switch').find(node => node.props['aria-label'] === i18n.global.t('degradeCheck.title'))
  await check?.emit('update:modelValue', true)
  expect(shownTransports()).toEqual([])
  expect(saveButton().props.disabled).toBe(true)
})

test('a new OAuth channel needs a login', async () => {
  const { shown, fill, save, saveButton } = await open('responses', null)
  await shown.find('v-btn.mode-toggle-btn').click()
  await fill('addChannel.channelNameLabel', 'Codex')
  await fill('addChannel.serviceType', 'openai-oauth')
  expect(saveButton().props.disabled).toBe(true)
  const input = shown.find('v-textarea.oauth-json-textarea')
  await input.emit('update:modelValue', '{}')
  await input.emit('input', {})
  expect(input.props['error-messages']).toBe(i18n.global.t('addChannel.oauthMissingAccessToken'))
  await input.emit('update:modelValue', '{"access_token":"at","account_id":"account-12345","refresh_token":"rt"}')
  await input.emit('input', {})
  expect(shown.text).toContain('account-1234...')
  expect((await save()).channel.oauthTokens).toMatchObject({ access_token: 'at', refresh_token: 'rt' })
})

test('a pasted login that is cleared again is not saved', async () => {
  const oauthTokens = { access_token: 'old', account_id: 'account-old-1', refresh_token: 'r' }
  const { shown, save } = await open('responses', channel({ serviceType: 'openai-oauth', oauthTokens }))
  const input = shown.find('v-textarea.oauth-json-textarea')
  for (const text of ['{"access_token":"at","account_id":"account-12345","refresh_token":"rt"}', '']) {
    await input.emit('update:modelValue', text)
    await input.emit('input', {})
  }
  expect(shown.text).toContain('account-old-...')
  expect((await save()).channel.oauthTokens).toEqual(oauthTokens)
})

test('moves an existing key at once, only in pools that support it', async () => {
  const moves = spyOn(api, 'moveApiKey').mockImplementation(async () => {})
  spies.push(moves)
  const { shown, button, reopen, props } = await open('messages', channel({}))
  await button('mdi-arrow-up-bold').click()
  expect(moves).toHaveBeenCalledWith('messages', 4, 1, 'top')
  expect(shown.text.indexOf('sk-1***')).toBeLessThan(shown.text.indexOf('sk-0***'))
  props.channelType = 'gemini'
  await reopen(channel({}))
  expect(() => button('mdi-arrow-up-bold')).toThrow()
})

test('leaves out a price multiplier that was typed and cleared again', async () => {
  const { fill, button, save } = await open('messages', channel({}))
  await fill('addChannel.modelNameDefault', 'opus')
  await fill('addChannel.inputMultiplier', 2)
  await fill('addChannel.outputMultiplier', '')
  await button('Add', 1).click()
  expect((await save()).channel.priceMultipliers).toEqual({ opus: { inputMultiplier: 2 } })
})

test('an answer for the channel before does not touch the one that is open now', async () => {
  const move = Promise.withResolvers<void>()
  const models = Promise.withResolvers<Awaited<ReturnType<typeof api.fetchUpstreamModels>>>()
  spies.push(spyOn(api, 'moveApiKey').mockImplementation(() => move.promise))
  spies.push(spyOn(api, 'fetchUpstreamModels').mockImplementation(() => models.promise))
  const maskedKeys = [0, 1, 2].map(index => ({ index, masked: `sk-${index}***` }))
  const { button, reopen, save, field } = await open('messages', channel({ maskedKeys }))
  await button('mdi-arrow-up-bold').click()
  await button('mdi-refresh').click()

  await reopen(channel({ id: 'next', index: 5 }))
  move.resolve()
  models.resolve({ success: true, models: [{ id: 'other' }] })
  for (let i = 0; i < 5; i++) await nextTick()
  expect(field('addChannel.targetModel').props.items).toEqual([])
  await button('mdi-close', 1).click()
  expect((await save()).options).toEqual({ removeExistingKeys: [{ index: 0, masked: 'sk-0***' }] })
})
