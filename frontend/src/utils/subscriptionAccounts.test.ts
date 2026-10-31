import { describe, expect, test } from 'bun:test'
import type { ForwardProxyConfig } from '../services/api'
import { subscriptionAccountLabel, canShowSubscriptionUsage } from './subscriptionAccounts'

describe('subscription account identity', () => {
  test('distinguishes same-plan accounts and Claude organizations without changing keys', () => {
    const aliases = { 'codex:a': 'Work A', 'codex:b': 'Work B', 'claude:a': 'Engineering', 'claude:b': 'Personal' }
    expect(subscriptionAccountLabel('codex:a', aliases)).toBe('Codex · Work A')
    expect(subscriptionAccountLabel('codex:b', aliases)).toBe('Codex · Work B')
    expect(subscriptionAccountLabel('claude:a', aliases)).toBe('Claude · Engineering')
    expect(subscriptionAccountLabel('claude:b', aliases)).toBe('Claude · Personal')
    aliases['codex:a'] = 'Renamed'
    expect(subscriptionAccountLabel('codex:a', aliases)).toBe('Codex · Renamed')
    expect(subscriptionAccountLabel('ChatGPT (team)', aliases)).toBe('ChatGPT (team)')
  })
  test('unnamed, cleared and duplicate labels retain distinguishable identity', () => {
    expect(subscriptionAccountLabel('claude:12345678901234567890', {})).toBe('Claude · 12345678...7890')
    expect(subscriptionAccountLabel('codex:a', { 'codex:a': '' })).toBe('Codex · a')
    const duplicate = { 'codex:a': 'Work', 'codex:b': 'Work', 'claude:a': 'Work' }
    expect(subscriptionAccountLabel('codex:a', duplicate)).toBe('Codex · Work · a')
    expect(subscriptionAccountLabel('codex:b', duplicate)).toBe('Codex · Work · b')
    expect(subscriptionAccountLabel('claude:a', duplicate)).toBe('Claude · Work')
  })
})

describe('subscription usage visibility', () => {
  const enabled = { available: true, enabled: true, forwardingEnabled: true, running: true } as ForwardProxyConfig
  test('requires admin, both switches, a running proxy and visible accounts', () => {
    expect(canShowSubscriptionUsage(enabled, true, 4)).toBe(true)
    expect(canShowSubscriptionUsage(enabled, false, 4)).toBe(false)
    expect(canShowSubscriptionUsage(enabled, true, 0)).toBe(false)
    expect(canShowSubscriptionUsage(null, true, 4)).toBe(false)
    for (const field of ['available', 'enabled', 'forwardingEnabled', 'running'] as const) {
      expect(canShowSubscriptionUsage({ ...enabled, [field]: false }, true, 4)).toBe(false)
    }
  })
})

test('channel filtering uses identity while retaining legacy name filters', async () => {
  const { matchesChannelFilter } = await import('./subscriptionAccounts')
  const row = {
    subscriptionAccountKey: 'codex:a',
    channelName: 'ChatGPT (team)',
    providerName: 'chatgpt.com',
    type: 'responses'
  }
  expect(matchesChannelFilter(row, null)).toBe(true)
  expect(matchesChannelFilter(row, 'codex:a')).toBe(true)
  expect(matchesChannelFilter(row, 'codex:b')).toBe(false)
  expect(matchesChannelFilter(row, 'ChatGPT (team)')).toBe(true)
  expect(matchesChannelFilter(row, 'chatgpt.com')).toBe(true)
})

describe('subscription label drafts', () => {
  test('reopening after a clear uses saved aliases, never a cached snapshot label', async () => {
    const { seedSubscriptionAliasDrafts } = await import('./subscriptionAccounts')
    const cached = [{ accountId: 'a', alias: 'Old label' }]
    expect(
      seedSubscriptionAliasDrafts(
        {},
        { 'codex:a': '' },
        'codex',
        cached.map(a => a.accountId)
      )
    ).toEqual({ a: '' })
    expect(seedSubscriptionAliasDrafts({}, {}, 'codex', ['a'])).toEqual({ a: '' })
  })
  test('refresh preserves edits and includes saved and newly observed accounts for both providers', async () => {
    const { seedSubscriptionAliasDrafts } = await import('./subscriptionAccounts')
    const aliases = { 'codex:a': 'Saved', 'codex:b': 'Work B', 'claude:org': 'Engineering' }
    const drafts = { a: 'Still typing' }
    expect(seedSubscriptionAliasDrafts(drafts, aliases, 'codex', ['a', 'new'])).toEqual({
      a: 'Still typing',
      b: 'Work B',
      new: ''
    })
    expect(seedSubscriptionAliasDrafts({}, aliases, 'claude', ['org', 'new-org'])).toEqual({
      org: 'Engineering',
      'new-org': ''
    })
    expect(drafts).toEqual({ a: 'Still typing' })
  })
})
