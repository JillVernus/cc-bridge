import { afterEach, beforeEach, describe, expect, test } from 'bun:test'
import { applyForwardProxyConfig } from '../composables/useSubscriptionAccounts'
import type { ForwardProxyConfig, RequestLog } from '../services/api'
import * as display from './requestLogDisplay'

const request = (changes: Partial<RequestLog> = {}) =>
  ({ status: 'completed', httpStatus: 200, type: 'responses', model: 'gpt-6-astra', ...changes }) as RequestLog
const forwardProxied = (changes: Partial<RequestLog> = {}) =>
  request({ channelUid: 'subscription:forward-proxy', channelName: 'Forward Proxied', ...changes })
const markOf = (mark: display.LogMark | null) => mark && [mark.icon, mark.color, mark.label]

test('durations, prices and IDs', () => {
  expect(display.formatPaddedDuration(1200).trim()).toBe('1200\u00A0ms')
  expect([5000, 5001, 15000, 15001].map(display.durationClass)).toEqual([
    'duration-success',
    'duration-warning',
    'duration-warning',
    'duration-error'
  ])
  expect([display.formatRequestPrice(0.1234567), display.formatRequestPrice(undefined)]).toEqual([
    '$0.123457',
    '$0.000000'
  ])
  expect([display.formatTotalPrice(1.239), display.formatTotalPrice(0)]).toEqual(['$1.24', '$0.00'])
  expect(['', '12345678', '0199-aaaa-cccc'].map(display.shortenId)).toEqual(['—', '12345678', '0199...cccc'])
  expect(['user_0123456789', 'cc-bridge', 'user_', undefined].map(display.shortenUserId)).toEqual([
    '0123...6789',
    'cc-b...idge',
    '—',
    '—'
  ])
})

test('the status is the HTTP status, or else its name', () => {
  expect(display.statusLabel(request({ status: 'error', httpStatus: 429 }))).toBe(429)
  expect(display.statusLabel(request({ status: 'timeout', httpStatus: 0 }))).toBe('Timeout')
  expect(display.statusLabel(request({ status: 'retry_wait' as RequestLog['status'], httpStatus: 0 }))).toBe(
    'retry_wait'
  )
  expect(['completed', 'failover', 'retry_wait'].map(display.statusColor)).toEqual(['success', 'orange', 'grey'])
})

test('shows the model that answered', () => {
  expect(display.displayModel(request())).toBe('gpt-6-astra')
  expect(display.displayModel(request({ responseModel: 'gpt-6-other' }))).toBe('gpt-6-other')
  expect(display.hasModelMapping(request({ responseModel: 'gpt-6-astra' }))).toBe(false)
})

test('efforts have a colour of their own if known', () => {
  expect(display.effortLabel(' XHigh ')).toBe('xhigh')
  expect(['low', 'medium', 'high', 'XHigh', 'max', 'ultra', 'persistent', 'other'].map(display.effortClass)).toEqual([
    'effort-low',
    'effort-medium',
    'effort-high',
    'effort-xhigh',
    'effort-max',
    'effort-ultra',
    'effort-persistent',
    'effort-neutral'
  ])
})

test('service tiers', () => {
  const tiers = ['priority', 'fast', 'ultrafast', 'default', undefined]
  expect(tiers.map(serviceTier => display.isAccelerated(request({ serviceTier })))).toEqual([
    true,
    true,
    true,
    false,
    false
  ])
  expect(display.speedLabel(request({ serviceTier: 'ultrafast' }))).toBe('Ultrafast')
  const overridden = (serviceTier?: string) => display.tierOverrideLabel(request({ serviceTier }))
  expect(overridden('priority')).not.toBe(overridden())
})

test('icons of the provider types', () => {
  expect(['claude', 'gemini', 'openaiold', 'responses', 'codeium', 'other'].map(display.providerIcon)).toEqual([
    'custom:claude',
    'custom:gemini',
    'custom:codex',
    'custom:codex',
    'mdi-robot-outline',
    ''
  ])
})

test('a request has a cost breakdown if one of its parts cost something', () => {
  expect(display.hasCostBreakdown(request({ inputCost: 0 }))).toBe(false)
  expect(display.hasCostBreakdown(request({ cacheReadCost: 0.1 }))).toBe(true)
})

describe('forward-proxied requests', () => {
  beforeEach(() =>
    applyForwardProxyConfig({ domainAliases: { 'api.example.com': 'Example API' } } as unknown as ForwardProxyConfig)
  )
  afterEach(() => applyForwardProxyConfig(null))

  test('show the name of their domain, and the former provider name', () => {
    const item = forwardProxied({ providerName: 'api.example.com', domain: 'api.example.com' } as Partial<RequestLog>)
    expect(display.channelDisplayName(item)).toBe('Example API')
    expect(display.legacyProviderName(item)).toBe('api.example.com')
    expect(display.legacyProviderName(request({ providerName: 'Relay A', channelName: 'Relay B' }))).toBe('')
  })

  test('show who started them, as far as the header said it was a user', () => {
    const mark = (originalXInitiator?: string, effectiveXInitiator?: string) =>
      markOf(display.xInitiatorMark(forwardProxied({ originalXInitiator, effectiveXInitiator })))
    expect(mark('user')).toEqual(['mdi-account-outline', 'primary', 'user'])
    expect(mark(' User', 'agent')).toEqual(['mdi-account-switch-outline', 'warning', 'user → agent'])
    expect(mark('agent')).toBeNull()
    expect(display.xInitiatorMark(request({ originalXInitiator: 'user' }))).toBeNull()
  })
})

test('transports', () => {
  const iconOf = (transport?: string) => display.transportMark(request({ transport }))?.icon
  expect(['WebSocket', 'ws', 'sse', 'connect', 'https', 'odd', undefined].map(iconOf)).toEqual([
    'mdi-lan-connect',
    'mdi-lan-connect',
    'mdi-broadcast',
    'mdi-connection',
    'mdi-web',
    undefined,
    undefined
  ])
})

test('continue-thinking requests are marked with their role and round', () => {
  const mark = (failoverInfo?: string) => markOf(display.continueThinkingMark(request({ failoverInfo })))
  expect(mark('continue_thinking hold round 2')?.slice(0, 2)).toEqual(['mdi-pause-circle-outline', 'warning'])
  expect(mark('continue_thinking hold round 2')?.[2]).toContain('2')
  expect(mark('continue_thinking folded_return round 3')?.slice(0, 2)).toEqual(['mdi-call-merge', 'success'])
  expect(mark('429 > next channel')).toBeNull()
  expect(mark()).toBeNull()
})

test('results of the model degrade check', () => {
  const iconOf = (degradeCheck?: string) => display.degradeCheckMark(request({ degradeCheck }))?.icon
  expect(iconOf()).toBeUndefined()
  expect(iconOf('pass')).toBe('mdi-shield-check')
  expect(['fail', 'blocked', 'none', 'wrong:12'].map(iconOf)).toEqual(Array(4).fill('mdi-shield-alert'))
  expect(['skipped', 'inconclusive'].map(iconOf)).toEqual(Array(2).fill('mdi-shield-outline'))
  expect(iconOf('routed')).toBe('')
  expect(display.degradeCheckMark(request({ degradeCheck: 'wrong:12' }))?.label).toContain('12')
})
