import { afterEach, beforeEach, describe, expect, test } from 'bun:test'
import { api, ApiError, isFullChannelPool, type ChannelPool } from './api'

const originalFetch = globalThis.fetch

interface Call {
  method: string
  url: string
  body: unknown
  ifMatch?: string
}

let calls: Call[] = []
let etag = ''
// The API service keeps the newest revision per pool, so every test has to use newer ones.
let revision = 1000

const channel = { name: 'A', serviceType: 'claude' as const, baseUrl: 'https://upstream.example', apiKeys: [] }

describe('channel API methods', () => {
  beforeEach(() => {
    calls = []
    etag = ''
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({
        method: init?.method ?? 'GET',
        url: String(input),
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
        ifMatch: (init?.headers as Record<string, string>)['If-Match']
      })
      return new Response('{}', { headers: etag ? { ETag: etag } : {} })
    }) as typeof fetch
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  const pools: Array<[ChannelPool, string]> = [
    ['messages', '/api'],
    ['responses', '/api/responses'],
    ['gemini', '/api/gemini'],
    ['chat', '/api/chat']
  ]

  for (const [pool, base] of pools) {
    test(`${pool}: every request goes to its own pool`, async () => {
      await api.getChannels(pool)
      await api.addChannel(pool, channel)
      await api.updateChannel(pool, 3, { name: 'B' })
      await api.deleteChannel(pool, 3)
      await api.reorderChannels(pool, [2, 1])
      await api.setChannelStatus(pool, 3, 'disabled')
      await api.updateLoadBalance(pool, 'random')
      await api.addApiKey(pool, 3, 'key')
      await api.removeApiKey(pool, 3, 0)
      await api.fetchUpstreamModels(pool, 3)
      await api.getChannelMetrics(pool)

      expect(calls.map(({ method, url, body }) => [method, url, body])).toEqual([
        ['GET', `${base}/channels`, undefined],
        ['POST', `${base}/channels`, channel],
        ['PUT', `${base}/channels/3`, { name: 'B' }],
        ['DELETE', `${base}/channels/3`, undefined],
        ['POST', `${base}/channels/reorder`, { order: [2, 1] }],
        ['PATCH', `${base}/channels/3/status`, { status: 'disabled' }],
        ['PUT', `${base}/loadbalance`, { strategy: 'random' }],
        ['POST', `${base}/channels/3/keys`, { apiKey: 'key' }],
        ['DELETE', `${base}/channels/3/keys/index/0`, undefined],
        ['GET', `${base}/channels/3/models`, undefined],
        ['GET', `${base}/channels/metrics`, undefined]
      ])
    })

    test(`${pool}: a change names the revision of the pool that was loaded`, async () => {
      const loaded = `"${++revision}"`
      etag = loaded
      await api.getChannels(pool)
      etag = ''
      await api.updateChannel(pool, 3, { name: 'B' })
      await api.deleteChannel(pool, 3)
      await api.reorderChannels(pool, [1])

      expect(calls.slice(1).map(call => call.ifMatch)).toEqual([loaded, loaded, loaded])
    })
  }

  test('the revision of one pool is not used for another', async () => {
    etag = `"${++revision}"`
    await api.getChannels('messages')
    etag = `"${++revision}"`
    await api.getChannels('chat')
    etag = ''
    await api.addChannel('messages', channel)

    expect(calls[2].ifMatch).toBe(`"${revision - 1}"`)
  })

  test('a change moves the revision on for the next change', async () => {
    etag = `"${++revision}"`
    await api.updateChannel('responses', 3, { name: 'B' })
    await api.setChannelPromotion('responses', 3, 300)

    expect(calls[1]).toEqual({
      method: 'POST',
      url: '/api/responses/channels/3/promotion',
      body: { duration: 300 },
      ifMatch: `"${revision}"`
    })
  })

  test('an answer that arrives late does not bring back an older revision', async () => {
    const older = `"${++revision}"`
    const newer = `"${++revision}"`
    etag = newer
    await api.getChannels('gemini')
    etag = older
    await api.getChannels('gemini')
    etag = ''
    await api.deleteChannel('gemini', 3)

    expect(calls[2].ifMatch).toBe(newer)
  })

  test('a refused change throws the status and the message of the server', async () => {
    globalThis.fetch = (async () =>
      new Response('{"error":"Configuration changed; reload and retry"}', { status: 409 })) as unknown as typeof fetch

    const error = await api.updateChannel('messages', 3, { name: 'B' }).catch(err => err)

    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 409, message: 'Configuration changed; reload and retry' })
  })

  test('a channel with a stable id is sent with that id', async () => {
    await api.updateChannel('gemini', { id: 'a b', index: 3 }, { name: 'B' })
    await api.fetchUpstreamModels('gemini', { id: 'a b', index: 3 })

    expect(calls.map(call => call.url)).toEqual([
      '/api/gemini/channels/3?channelId=a%20b',
      '/api/gemini/channels/3/models?channelId=a%20b'
    ])
  })

  test('requests only some pools support', async () => {
    await api.resumeChannel('messages', 3)
    await api.moveApiKey('responses', 3, 1, 'top')
    await api.moveApiKey('messages', 3, 1, 'bottom')
    await api.getAllChannelUsageQuotas('gemini')
    await api.resetChannelUsageQuota('responses', 3)

    expect(calls.map(({ method, url }) => [method, url])).toEqual([
      ['POST', '/api/channels/3/resume'],
      ['POST', '/api/responses/channels/3/keys/index/1/top'],
      ['POST', '/api/channels/3/keys/index/1/bottom'],
      ['GET', '/api/gemini/channels/usage'],
      ['POST', '/api/responses/channels/3/usage/reset']
    ])
    expect(pools.map(([pool]) => isFullChannelPool(pool))).toEqual([true, true, false, false])
  })
})
