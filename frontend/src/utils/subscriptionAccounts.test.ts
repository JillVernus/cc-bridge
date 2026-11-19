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
  test('devin account keys label as Devin like the other subscription providers', () => {
    expect(subscriptionAccountLabel('devin:github|12345678901234567890:test-workspace', {})).toBe(
      'Devin · github|1...pace'
    )
    expect(subscriptionAccountLabel('devin:github|1:test-workspace', { 'devin:github|1:test-workspace': 'Lab' })).toBe(
      'Devin · Lab'
    )
  })
  test('unnamed, cleared and duplicate labels retain distinguishable identity', () => {
    expect(subscriptionAccountLabel('claude:12345678901234567890', {})).toBe('Claude · 12345678...7890')
    expect(subscriptionAccountLabel('codex:a', { 'codex:a': '' })).toBe('Codex · a')
    const duplicate = { 'codex:a': 'Work', 'codex:b': 'Work', 'claude:a': 'Work' }
    expect(subscriptionAccountLabel('codex:a', duplicate)).toBe('Codex · Work · a')
    expect(subscriptionAccountLabel('codex:b', duplicate)).toBe('Codex · Work · b')
    expect(subscriptionAccountLabel('claude:a', duplicate)).toBe('Claude · Work')
  })
  test('saved labels override captured names, then ID; captured names do not trigger saved-label suffixes', () => {
    const names = { 'codex:a': 'Alex', 'codex:b': 'Alex', 'codex:c': 'c***@example.com' }
    expect(subscriptionAccountLabel('codex:a', {}, names)).toBe('Codex · Alex')
    expect(subscriptionAccountLabel('codex:b', {}, names)).toBe('Codex · Alex')
    expect(subscriptionAccountLabel('codex:a', { 'codex:a': 'Team A' }, names)).toBe('Codex · Team A')
    expect(subscriptionAccountLabel('codex:b', { 'codex:a': 'Team A' }, names)).toBe('Codex · Alex')
    expect(subscriptionAccountLabel('codex:c', { 'codex:c': '' }, names)).toBe('Codex · c***@example.com')
    expect(subscriptionAccountLabel('claude:org', {}, names)).toBe('Claude · org')
    expect(subscriptionAccountLabel('ordinary-channel', {}, names)).toBe('ordinary-channel')
  })
  test('only matching saved labels and account types within one provider get ID suffixes', () => {
    const aliases = { 'codex:a': 'Work', 'codex:b': 'Work', 'codex:c': 'Other', 'claude:org': 'Work' }
    const types = { 'codex:a': 'team', 'codex:b': 'plus', 'codex:c': 'team', 'claude:org': 'team' }
    expect(subscriptionAccountLabel('codex:a', aliases, {}, types)).toBe('Codex · Work')
    expect(subscriptionAccountLabel('codex:b', aliases, {}, types)).toBe('Codex · Work')
    types['codex:b'] = ' TEAM '
    expect(subscriptionAccountLabel('codex:a', aliases, {}, types)).toBe('Codex · Work · a')
    expect(subscriptionAccountLabel('codex:b', aliases, {}, types)).toBe('Codex · Work · b')
    expect(subscriptionAccountLabel('codex:c', aliases, {}, types)).toBe('Codex · Other')
    expect(subscriptionAccountLabel('claude:org', aliases, {}, types)).toBe('Claude · Work')
    expect(subscriptionAccountLabel('codex:a', { 'codex:a': 'Work' }, { 'codex:b': 'Work' }, types)).toBe(
      'Codex · Work'
    )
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
