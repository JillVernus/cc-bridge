import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { createRenderer, h, nextTick, ref, type Ref } from 'vue'
import api, { type ForwardProxyConfig, type ForwardProxyCodexUsageAccount } from '../services/api'
import {
  applyForwardProxyConfig,
  applySubscriptionAliases,
  applySubscriptionAccountProfiles,
  displaySubscriptionAccount,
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
let restoreUsage: () => void
beforeEach(() => {
  const usage = spyOn(api, 'getForwardProxyCodexUsage').mockResolvedValue({ accounts: [], running: true })
  restoreUsage = () => usage.mockRestore()
})
afterEach(() => {
  restoreUsage()
  applyForwardProxyConfig(null)
})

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

test('captured name and masked email are fallback labels, not saved aliases', () => {
  const accounts = [
    { accountId: 'a', name: 'Alex', maskedEmail: 'a***@example.com', updatedAt: '2026-10-31T12:00:00Z' },
    { accountId: 'b', maskedEmail: 'b***@example.com', updatedAt: '2026-10-31T12:00:00Z' }
  ] as ForwardProxyCodexUsageAccount[]
  applySubscriptionAccountProfiles(accounts)
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Alex')
  expect(displaySubscriptionAccount('codex:b')).toBe('Codex · b***@example.com')
  applySubscriptionAliases({ 'codex:a': 'Work' })
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Work')
  applySubscriptionAliases({})
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Alex')
  applySubscriptionAccountProfiles([{ ...accounts[0], name: 'Old', updatedAt: '2026-10-31T11:00:00Z' }])
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Alex')
  applyForwardProxyConfig(null)
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · a')
})

test('shared labels distinguish types and re-evaluate suffixes when a plan changes', () => {
  const accounts = [
    { accountId: 'a', planType: 'team', updatedAt: '2026-10-31T12:00:00Z' },
    { accountId: 'b', quota: { plan_type: 'plus' }, updatedAt: '2026-10-31T12:00:00Z' }
  ] as ForwardProxyCodexUsageAccount[]
  applySubscriptionAccountProfiles(accounts)
  applySubscriptionAliases({ 'codex:a': 'Work', 'codex:b': 'Work' })
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Work [team]')
  expect(displaySubscriptionAccount('codex:b')).toBe('Codex · Work [plus]')
  expect(displaySubscriptionAccount('codex:a', false)).toBe('Codex · Work')
  applySubscriptionAccountProfiles([{ ...accounts[1], planType: 'team', updatedAt: '2026-10-31T12:01:00Z' }])
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Work · a [team]')
  expect(displaySubscriptionAccount('codex:b')).toBe('Codex · Work · b [team]')
  applySubscriptionAccountProfiles(accounts)
  expect(displaySubscriptionAccount('codex:b')).toBe('Codex · Work · b [team]')
  applySubscriptionAliases({ 'codex:a': 'Work', 'codex:b': 'Personal' })
  expect(displaySubscriptionAccount('codex:a')).toBe('Codex · Work [team]')
})

test('reports and charts load captured profiles without the log table', async () => {
  const config = spyOn(api, 'getForwardProxyConfig').mockResolvedValue(enabled)
  const usage = spyOn(api, 'getForwardProxyCodexUsage').mockResolvedValue({
    accounts: [{ accountId: 'b', name: 'Blair', updatedAt: '2026-10-31T12:00:00Z' } as ForwardProxyCodexUsageAccount],
    running: true
  })
  const role = ref('admin')
  const app = mountLabels(role)
  try {
    await nextTick()
    expect(displaySubscriptionAccount('codex:b')).toBe('Codex · Blair')
    role.value = 'user'
    await nextTick()
    expect(displaySubscriptionAccount('codex:b')).toBe('Codex · b')
  } finally {
    app.unmount()
    config.mockRestore()
    usage.mockRestore()
  }
})

test('a late profile fetch cannot restore admin-only names after demotion', async () => {
  const config = spyOn(api, 'getForwardProxyConfig').mockResolvedValue(enabled)
  let resolve!: (usage: Awaited<ReturnType<typeof api.getForwardProxyCodexUsage>>) => void
  const usage = spyOn(api, 'getForwardProxyCodexUsage').mockImplementation(
    () =>
      new Promise(done => {
        resolve = done
      })
  )
  const role = ref('admin')
  const app = mountLabels(role)
  try {
    await nextTick()
    role.value = 'user'
    await nextTick()
    resolve({
      accounts: [
        { accountId: 'a', name: 'Private name', updatedAt: '2026-10-31T12:00:00Z' } as ForwardProxyCodexUsageAccount
      ],
      running: true
    })
    await nextTick()
    expect(displaySubscriptionAccount('codex:a')).toBe('Codex · a')
    expect(forwardProxyConfig.value).toBeNull()
  } finally {
    app.unmount()
    config.mockRestore()
    usage.mockRestore()
  }
})
