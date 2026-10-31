import { expect, mock, spyOn, test } from 'bun:test'
import { createRenderer, h } from 'vue'
import api from '../services/api'
import { useLogStream, type SubscriptionQuotaPayload } from './useLogStream'

test('delivers consecutive subscription snapshots without log events or extra fetches', () => {
  class FakeEventSource extends EventTarget {
    static instance: FakeEventSource
    onopen: (() => void) | null = null
    close = mock(() => {})
    constructor() {
      super()
      FakeEventSource.instance = this
    }
  }
  const originalEventSource = globalThis.EventSource
  globalThis.EventSource = FakeEventSource as unknown as typeof EventSource
  const url = spyOn(api, 'getLogStreamURL').mockReturnValue('/api/logs/stream')
  const originalFetch = globalThis.fetch
  const fetch = mock(() => Promise.reject(new Error('unexpected fetch')))
  globalThis.fetch = fetch as unknown as typeof globalThis.fetch
  const quota = mock((_payload: SubscriptionQuotaPayload) => {})
  const log = mock(() => {})
  const renderer = createRenderer({
    patchProp() {},
    insert() {},
    remove() {},
    setText() {},
    setElementText() {},
    createElement: () => ({}),
    createText: () => ({}),
    createComment: () => ({}),
    parentNode: () => null,
    nextSibling: () => null
  })
  const app = renderer.createApp({
    setup() {
      useLogStream({ autoConnect: true, onSubscriptionQuota: quota, onLogCreated: log })
      return () => h('div')
    }
  })
  try {
    app.mount({})
    for (let i = 0; i < 100; i++) {
      const payload = { provider: i % 2 ? 'claude' : 'codex', accounts: [{ updatedAt: String(i) }] }
      FakeEventSource.instance.dispatchEvent(
        new MessageEvent('subscription:quota', {
          data: JSON.stringify({ type: 'subscription:quota', data: payload })
        })
      )
      expect(quota).toHaveBeenLastCalledWith(payload)
    }
    expect(quota).toHaveBeenCalledTimes(100)
    expect(log).not.toHaveBeenCalled()
    expect(fetch).not.toHaveBeenCalled()
  } finally {
    app.unmount()
    url.mockRestore()
    globalThis.fetch = originalFetch
    globalThis.EventSource = originalEventSource
  }
  expect(FakeEventSource.instance.close).toHaveBeenCalled()
})
