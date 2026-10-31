import { afterEach, expect, spyOn, test } from 'bun:test'
import { createRenderer, h, nextTick, ref, type Ref } from 'vue'
import api, { type ForwardProxyConfig } from '../services/api'
import {
  applyForwardProxyConfig,
  applySubscriptionAliases,
  captureSubscriptionMetadata,
  forwardProxyConfig,
  receiveForwardProxyConfig,
  subscriptionAliases,
  useSubscriptionAccountLabels
} from './useSubscriptionAccounts'

const enabled = {
  available: true,
  enabled: true,
  forwardingEnabled: true,
  running: true,
  codexAccountAliases: { a: 'Work A' }
} as ForwardProxyConfig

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
const mountLabels = (role: Ref<string>) => {
  const app = renderer.createApp({
    setup() {
      useSubscriptionAccountLabels(() => role.value)
      return () => h('div')
    }
  })
  app.mount({})
  return app
}
afterEach(() => applyForwardProxyConfig(null))

test('late label fetches cannot restore admin configuration after demotion or unmount', async () => {
  const pending: Array<(config: ForwardProxyConfig) => void> = []
  const load = spyOn(api, 'getForwardProxyConfig').mockImplementation(
    () => new Promise(resolve => pending.push(resolve))
  )
  const role = ref('admin')
  const app = mountLabels(role)
  try {
    role.value = 'user'
    await nextTick()
    pending[0](enabled)
    await nextTick()
    expect(forwardProxyConfig.value).toBeNull()
    expect(subscriptionAliases.value).toEqual({})
    role.value = 'admin'
    await nextTick()
    app.unmount()
    pending[1](enabled)
    await nextTick()
    expect(forwardProxyConfig.value).toBeNull()
    expect(subscriptionAliases.value).toEqual({})
    expect(load).toHaveBeenCalledTimes(2)
  } finally {
    load.mockRestore()
  }
})

test('a delayed chart fetch cannot undo a saved disable or a newer label', async () => {
  let resolve!: (config: ForwardProxyConfig) => void
  const load = spyOn(api, 'getForwardProxyConfig').mockImplementation(
    () =>
      new Promise(done => {
        resolve = done
      })
  )
  const app = mountLabels(ref('admin'))
  try {
    applyForwardProxyConfig({ ...enabled, enabled: false })
    applySubscriptionAliases({ 'codex:a': 'Renamed' })
    resolve(enabled)
    await nextTick()
    expect(forwardProxyConfig.value?.enabled).toBe(false)
    expect(subscriptionAliases.value).toEqual({ 'codex:a': 'Renamed' })
  } finally {
    app.unmount()
    load.mockRestore()
  }
})

test('live alias events do not discard an in-flight proxy-status snapshot', () => {
  const revision = captureSubscriptionMetadata()
  applySubscriptionAliases({ 'codex:a': 'New label' })
  receiveForwardProxyConfig({ ...enabled, enabled: false }, revision)
  expect(forwardProxyConfig.value?.enabled).toBe(false)
  expect(subscriptionAliases.value['codex:a']).toBe('New label')
})

test('an old quota snapshot cannot undo a rename or cleared labels', () => {
  const old = captureSubscriptionMetadata()
  applySubscriptionAliases({ 'codex:a': 'New label' })
  applySubscriptionAliases({ 'codex:a': 'Old label' }, old.aliases)
  expect(subscriptionAliases.value['codex:a']).toBe('New label')
  const beforeClear = captureSubscriptionMetadata()
  applySubscriptionAliases({})
  applySubscriptionAliases({ 'codex:a': 'Old label' }, beforeClear.aliases)
  expect(subscriptionAliases.value).toEqual({})
})

test('saving proxy switches does not overwrite aliases from another response', () => {
  applySubscriptionAliases({ 'codex:a': 'Latest label' })
  applyForwardProxyConfig({ ...enabled, enabled: false })
  expect(subscriptionAliases.value['codex:a']).toBe('Latest label')
})
