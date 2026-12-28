import { afterEach, beforeEach, describe, expect, spyOn, test } from 'bun:test'
import { ref } from 'vue'
import { ApiError, type Channel, type ChannelPool } from '../services/api'
import { channelToForm, formToChannel } from '../utils/channelForm'
import { useChannels, type NewChannel, type SaveChannelOptions } from './useChannels'

const originalFetch = globalThis.fetch
const refuse = (status: number, error: string) => new Response(JSON.stringify({ error }), { status })

const stored = (index: number, extra: Partial<Channel> = {}): Channel => ({
  id: `id-${index}`,
  index,
  name: `Channel ${index}`,
  serviceType: 'claude',
  baseUrl: 'https://upstream.example',
  status: 'active',
  ...extra
})
const masked = (index: number, key = index) => ({ index, masked: `sk-${key}***` })
const form = (extra: Partial<NewChannel> = {}): NewChannel => ({
  name: 'New',
  serviceType: 'claude',
  baseUrl: 'https://upstream.example',
  ...extra
})

// A server that knows the channels of every pool. `answers` replaces its answer to single requests.
const setup = (openPool: ChannelPool | null, serverChannels: Channel[] = []) => {
  const pool = ref<ChannelPool | null>(openPool)
  const requests: string[] = []
  const toasts: string[] = []
  const errors: unknown[] = []
  const answers: Record<string, () => Response | Promise<Response>> = {}
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).replace(/^\/api/, '')
    const request = `${init?.method ?? 'GET'} ${path}`
    requests.push(init?.body ? `${request} ${init.body}` : request)
    if (answers[request]) return answers[request]()
    if (request.startsWith('GET')) {
      return new Response(JSON.stringify({ channels: serverChannels, current: 0, loadBalance: 'failover' }))
    }
    return new Response('{}')
  }) as typeof fetch
  let saved = false
  const composable = useChannels({
    pool,
    notify: (message, type) => toasts.push(`${type}: ${message}`),
    onError: error => errors.push(error)
  })
  const channels = {
    ...composable,
    // Resolves to whether the form was told to close.
    save: async (channel: NewChannel, existing: Channel | null, options: SaveChannelOptions = {}) => {
      saved = false
      await composable.save(channel, existing, {
        ...options,
        onSaved: () => {
          saved = true
          options.onSaved?.()
        }
      })
      return saved
    }
  }
  return { pool, requests, toasts, errors, answers, channels }
}

describe('useChannels', () => {
  let warn: ReturnType<typeof spyOn>
  beforeEach(() => {
    warn = spyOn(console, 'warn').mockImplementation(() => {})
  })
  afterEach(() => {
    globalThis.fetch = originalFetch
    warn.mockRestore()
  })

  test('loads only the open pool, and nothing on other pages', async () => {
    const { pool, requests, channels } = setup('chat', [
      stored(0),
      stored(1, { status: 'suspended' }),
      stored(2, { status: 'disabled' })
    ])
    await channels.refresh()
    expect(channels.channelsByPool.chat.channels).toHaveLength(3)
    expect(channels.channelsByPool.messages.channels).toHaveLength(0)
    expect([channels.activeCount.value, channels.failoverCount.value]).toEqual([1, 2])

    pool.value = null
    await channels.refresh()
    expect(requests).toEqual(['GET /chat/channels'])
    expect(channels.currentPool.value).toBe('messages')
  })

  test('an answer is stored for the pool it was requested for after a change of the page', async () => {
    const { pool, answers, channels } = setup('responses')
    answers['GET /responses/channels'] = async () => {
      pool.value = 'gemini'
      return new Response(JSON.stringify({ channels: [stored(0)], current: 0, loadBalance: 'random' }))
    }
    await channels.refresh()
    expect(channels.channelsByPool.responses.channels).toHaveLength(1)
    expect(channels.channelsByPool.gemini.channels).toHaveLength(0)
  })

  test('reset forgets the channels of every pool', async () => {
    const { pool, channels } = setup('messages', [stored(0)])
    await channels.refresh()
    pool.value = 'chat'
    await channels.refresh()
    channels.reset()
    expect(Object.values(channels.channelsByPool).flatMap(data => data.channels)).toEqual([])
  })

  test('an edit adds new keys first and then removes old ones from the last to the first', async () => {
    const { requests, toasts, channels } = setup('responses', [stored(3)])
    const saved = await channels.save(form({ apiKeys: [' new-key ', ''] }), stored(3), {
      removeExistingKeys: [masked(0), masked(2)]
    })

    expect(saved).toBe(true)
    expect(requests).toEqual([
      'PUT /responses/channels/3?channelId=id-3 {"name":"New"}',
      'POST /responses/channels/3/keys {"apiKey":"new-key"}',
      'DELETE /responses/channels/3/keys/index/2',
      'DELETE /responses/channels/3/keys/index/0',
      'GET /responses/channels'
    ])
    expect(toasts).toEqual(['success: Channel updated successfully'])
  })

  test('keys follow a channel whose number changed while its form was open', async () => {
    const { requests, answers, channels } = setup('chat')
    answers['PUT /chat/channels/3?channelId=id-3'] = () => new Response('{"id":"id-3","index":2}')
    await channels.save(form({ apiKeys: ['k'] }), stored(3), { removeExistingKeys: [masked(0)] })
    expect(requests.slice(1, 3)).toEqual([
      'POST /chat/channels/2/keys {"apiKey":"k"}',
      'DELETE /chat/channels/2/keys/index/0'
    ])
  })

  test('removes the chosen keys, also when they were moved or removed since the form was opened', async () => {
    // Before: 0, 1, 2, 3. Then 3 was moved to the top and 1 was removed.
    const now = [masked(0, 3), masked(1, 0), masked(2, 2)]
    const { requests, channels } = setup('messages', [stored(3, { maskedKeys: now })])
    await channels.refresh()
    await channels.save(form(), stored(3), { removeExistingKeys: [masked(0), masked(1), masked(2)] })
    expect(requests.filter(request => request.startsWith('DELETE'))).toEqual([
      'DELETE /channels/3/keys/index/2',
      'DELETE /channels/3/keys/index/1'
    ])
  })

  test('names the revision of the list on screen when it removes keys, also when a newer one is known', async () => {
    const { answers, channels } = setup('messages')
    const list = (etag: string) => () =>
      new Response(JSON.stringify({ channels: [stored(3, { maskedKeys: [masked(0)] })] }), { headers: { ETag: etag } })
    const sent: unknown[] = []
    const plainFetch = globalThis.fetch
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PUT') sent.push((init.headers as Record<string, string>)['If-Match'])
      return plainFetch(input, init)
    }) as typeof fetch
    answers['GET /channels'] = list('"2"')
    await channels.refresh()
    answers['GET /channels'] = list('"1"') // a slow answer from before
    await channels.refresh()
    await channels.save(form(), stored(3), { removeExistingKeys: [masked(0)] })
    await channels.save(form(), stored(3))
    expect(sent[0]).toBe('"1"')
    expect(sent[1]).not.toBe('"1"') // the newest one that is known
    expect(sent).toHaveLength(2)
  })

  // Answers the list of the Chat pool only when told to.
  const setupLateList = () => {
    const context = setup('chat')
    const list = Promise.withResolvers<Response>()
    const requested = Promise.withResolvers<void>()
    context.answers['GET /chat/channels'] = () => {
      requested.resolve()
      return list.promise
    }
    const answer = () =>
      list.resolve(new Response(JSON.stringify({ channels: [stored(7)], current: -1, loadBalance: '' })))
    return { ...context, requested: requested.promise, answer }
  }

  test('the form for a new channel closes before the list is loaded', async () => {
    const { pool, answers, channels, requested, answer } = setupLateList()
    answers['POST /chat/channels'] = () => new Response('{"id":"id-7","index":7}')
    let closed = false
    const saving = channels.save(form(), null, { onSaved: () => (closed = true) })
    await requested
    expect(closed).toBe(true)
    // The channel is on the list at once, with the identity the next edit needs.
    expect(channels.channelsByPool.chat.channels.map(ch => [ch.id, ch.index, ch.name])).toEqual([['id-7', 7, 'New']])

    pool.value = 'messages'
    answer()
    await saving
    expect(channels.channelsByPool.chat.channels[0].name).toBe('Channel 7')
  })

  test('the form of an edit closes after the list is loaded, so it cannot be opened with old key positions', async () => {
    const { channels, requested, answer } = setupLateList()
    let shownWhenClosed: string[] | undefined
    const saving = channels.save(form(), stored(7), {
      removeExistingKeys: [masked(0)],
      onSaved: () => (shownWhenClosed = channels.channelsByPool.chat.channels.map(ch => ch.name))
    })
    await requested
    expect(shownWhenClosed).toBeUndefined()
    answer()
    await saving
    expect(shownWhenClosed).toEqual(['Channel 7'])
  })

  test('a key that is refused does not undo the edit', async () => {
    const { toasts, errors, answers, channels } = setup('messages')
    answers['POST /channels/3/keys'] = () => refuse(400, 'API key already exists')
    expect(await channels.save(form({ apiKeys: ['k'] }), stored(3))).toBe(true)
    expect(toasts).toEqual(['success: Channel updated successfully', 'warning: API key already exists'])
    expect(errors).toEqual([])
  })

  test('the old keys stay when a new one is refused', async () => {
    const { requests, toasts, answers, channels } = setup('messages')
    answers['POST /channels/3/keys'] = () => refuse(400, 'API key already exists')
    await channels.save(form({ apiKeys: ['k'] }), stored(3), { removeExistingKeys: [masked(0)] })
    expect(requests.filter(request => request.startsWith('DELETE'))).toEqual([])
    expect(toasts.at(-1)).toBe('warning: The old keys were kept, because a new one was refused: API key already exists')
  })

  test('sends only what was changed in the form, so a change made elsewhere in the meantime stays', async () => {
    const oauthTokens = { access_token: 'old', account_id: 'a', id_token: 'i', refresh_token: 'r' }
    const opened = stored(3, {
      serviceType: 'openai-oauth',
      modelMapping: { a: 'b' },
      oauthTokens,
      quotaType: 'requests',
      quotaLimit: 5,
      quotaResetAt: '2026-12-28T16:00:39Z',
      quotaResetInterval: 1
    })
    const { requests, channels } = setup('responses')
    const edited = { ...formToChannel(channelToForm(opened), 'responses'), description: 'Note' }
    await channels.save(edited, opened)
    expect(requests[0]).toBe('PUT /responses/channels/3?channelId=id-3 {"description":"Note"}')
  })

  test('a new channel is saved without changing the order', async () => {
    const { requests, toasts, answers, channels } = setup('messages', [stored(0), stored(1)])
    answers['POST /channels'] = () => new Response('{"id":"id-1","index":1}')
    expect(await channels.save(form(), null)).toBe(true)
    expect(requests.map(request => request.split(' {')[0])).toEqual(['POST /channels', 'GET /channels'])
    expect(toasts).toEqual(['success: Channel added successfully'])
  })

  for (const [pool, base, promoted] of [
    ['messages', '', true],
    ['responses', '/responses', true],
    ['gemini', '/gemini', false],
    ['chat', '/chat', false]
  ] as const) {
    test(`quick add puts the channel first in the ${pool} pool`, async () => {
      const { requests, answers, channels } = setup(pool, [
        stored(0, { priority: 2 }),
        stored(1, { priority: 1 }),
        stored(2, { status: 'disabled' })
      ])
      await channels.refresh()
      requests.length = 0
      answers[`POST ${base}/channels`] = () => new Response('{"id":"id-3","index":3}')
      expect(await channels.save(form(), null, { isQuickAdd: true })).toBe(true)

      expect(requests.slice(1)).toEqual([
        `POST ${base}/channels/reorder {"order":[3,1,0]}`,
        ...(promoted ? [`POST ${base}/channels/3/promotion {"duration":300}`] : []),
        `GET ${base}/channels`
      ])
    })
  }

  test('quick add keeps the channel when only its order cannot be set', async () => {
    const { errors, answers, channels } = setup('messages')
    answers['POST /channels'] = () => new Response('{"id":"id-0","index":0}')
    answers['POST /channels/reorder'] = () => refuse(500, 'no')
    expect(await channels.save(form(), null, { isQuickAdd: true })).toBe(true)
    expect(errors).toEqual([])
  })

  for (const refused of ['PUT /channels/3?channelId=id-3', 'POST /channels', 'POST /channels/reorder']) {
    test(`a conflict in "${refused}" loads the current channels and keeps the form open`, async () => {
      const { requests, toasts, errors, answers, channels } = setup('messages')
      answers['POST /channels'] = () => new Response('{"id":"id-0","index":0}')
      answers[refused] = () => refuse(409, 'Configuration changed; reload and retry')
      const saved = await channels.save(form(), refused.startsWith('PUT') ? stored(3) : null, { isQuickAdd: true })

      expect(saved).toBe(false)
      expect(toasts.at(-1)).toBe(
        'warning: Channel configuration changed. Refreshed latest channel state; please retry.'
      )
      expect(requests.at(-1)).toBe('GET /channels')
      expect(errors).toEqual([])
      expect(channels.isSaving.value).toBe(false)
    })
  }

  test('any other failure is reported and keeps the form open', async () => {
    const { errors, answers, channels } = setup('messages')
    answers['POST /channels'] = () => refuse(400, 'name is required')
    expect(await channels.save(form(), null)).toBe(false)
    expect(errors[0]).toBeInstanceOf(ApiError)
    expect(channels.isSaving.value).toBe(false)
  })

  test('a second save is ignored while one is running', async () => {
    const { requests, channels } = setup('messages')
    const first = channels.save(form(), stored(3))
    expect(channels.isSaving.value).toBe(true)
    expect(await channels.save(form(), stored(3))).toBe(false)
    await first
    expect(requests.filter(request => request.startsWith('PUT'))).toHaveLength(1)
  })

  test('removes a channel of the open pool and loads the rest', async () => {
    const { requests, toasts, channels } = setup('gemini')
    await channels.remove('gemini', stored(2))
    expect(requests).toEqual(['DELETE /gemini/channels/2?channelId=id-2', 'GET /gemini/channels'])
    expect(toasts).toEqual(['success: Channel deleted successfully'])
  })

  test('removes the chosen channel although another page is open by then', async () => {
    const { pool, requests, channels } = setup('chat')
    pool.value = null
    await channels.remove('chat', stored(2))
    expect(requests[0]).toBe('DELETE /chat/channels/2?channelId=id-2')
  })

  test('shows a new load balance strategy only when the server took it, and loads the new revision', async () => {
    const { requests, toasts, answers, channels } = setup('chat')
    answers['GET /chat/channels'] = () => new Response('{"channels":[],"current":-1,"loadBalance":"random"}')
    await channels.setLoadBalance('random')
    expect(requests).toEqual(['PUT /chat/loadbalance {"strategy":"random"}', 'GET /chat/channels'])
    expect(channels.currentChannels.value.loadBalance).toBe('random')
    answers['PUT /chat/loadbalance'] = () => refuse(400, 'invalid strategy')
    await channels.setLoadBalance('failover')
    expect(channels.currentChannels.value.loadBalance).toBe('random')
    expect(toasts.at(-1)).toStartWith('error: ')
  })

  test('the Responses channels for the import picker are loaded once', async () => {
    const { requests, channels } = setup('messages', [stored(0)])
    await channels.ensureLoaded('responses')
    await channels.ensureLoaded('responses')
    expect(requests).toEqual(['GET /responses/channels'])
  })
})
