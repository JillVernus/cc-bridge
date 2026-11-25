import { describe, expect, test } from 'bun:test'
import {
  FORWARD_PROXY_CHANNEL_NAME,
  FORWARD_PROXY_CHANNEL_NAME_LEGACY,
  FORWARD_PROXY_CHANNEL_UID,
  resolveProviderGroupKey,
  resolveRequestLogChannelDisplayName
} from './channelDisplay'

const createOptions = (domainAliases: Record<string, string> = {}) => ({
  isForwardProxy: true,
  displaySubscriptionAccount: (key: string) => `Account(${key})`,
  getDomainAlias: (host?: string) => {
    const normalized = host?.trim().toLowerCase() || ''
    return normalized ? domainAliases[normalized] || null : null
  }
})

describe('resolveRequestLogChannelDisplayName', () => {
  test('prioritizes subscription account label over domain alias and channel name', () => {
    const result = resolveRequestLogChannelDisplayName(
      {
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: 'ChatGPT (plus)',
        domain: 'chatgpt.com',
        providerName: 'chatgpt.com',
        subscriptionAccountKey: 'codex:acct-1'
      },
      createOptions({ 'chatgpt.com': 'Codex Alias' })
    )

    expect(result).toBe('Account(codex:acct-1) [plus]')
  })

  test('uses Intercept Domain alias when there is no subscription account label', () => {
    const result = resolveRequestLogChannelDisplayName(
      {
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: FORWARD_PROXY_CHANNEL_NAME,
        domain: 'daily-cloudcode-pa.googleapis.com',
        providerName: 'daily-cloudcode-pa.googleapis.com',
        type: 'gemini'
      },
      createOptions({ 'daily-cloudcode-pa.googleapis.com': 'Antigravity' })
    )

    expect(result).toBe('Antigravity')
  })

  test('falls back to raw domain/host instead of Forward Proxied when no alias exists', () => {
    const result = resolveRequestLogChannelDisplayName(
      {
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: FORWARD_PROXY_CHANNEL_NAME,
        domain: 'daily-cloudcode-pa.googleapis.com',
        providerName: 'daily-cloudcode-pa.googleapis.com',
        type: 'gemini'
      },
      createOptions()
    )

    expect(result).toBe('daily-cloudcode-pa.googleapis.com')
  })

  test('falls back to providerName for legacy Forward Proxied rows without domain', () => {
    const result = resolveRequestLogChannelDisplayName(
      {
        channelId: 0,
        channelName: FORWARD_PROXY_CHANNEL_NAME_LEGACY,
        providerName: 'api.example.com',
        type: 'forward-proxy'
      },
      createOptions()
    )

    expect(result).toBe('api.example.com')
  })

  test('keeps meaningful forward-proxy channelName such as Official Claude when no alias is set', () => {
    const result = resolveRequestLogChannelDisplayName(
      {
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: 'Official Claude',
        domain: 'api.anthropic.com',
        providerName: 'api.anthropic.com',
        type: 'claude'
      },
      createOptions()
    )

    expect(result).toBe('Official Claude')
  })

  test('falls back to type then em-dash when forward-proxy host is missing', () => {
    expect(
      resolveRequestLogChannelDisplayName(
        {
          channelUid: FORWARD_PROXY_CHANNEL_UID,
          channelName: FORWARD_PROXY_CHANNEL_NAME,
          type: 'gemini'
        },
        createOptions()
      )
    ).toBe('gemini')

    expect(
      resolveRequestLogChannelDisplayName(
        {
          channelUid: FORWARD_PROXY_CHANNEL_UID,
          channelName: FORWARD_PROXY_CHANNEL_NAME
        },
        createOptions()
      )
    ).toBe('—')
  })

  test('preserves standard non-forward-proxy channel display order', () => {
    const result = resolveRequestLogChannelDisplayName(
      {
        channelId: 3,
        channelName: 'Backup Channel',
        providerName: 'Primary Channel',
        domain: 'ignored.example.com',
        type: 'claude'
      },
      {
        ...createOptions({ 'ignored.example.com': 'Should Not Apply' }),
        isForwardProxy: false
      }
    )

    expect(result).toBe('Primary Channel')
  })
})

describe('resolveProviderGroupKey', () => {
  test('uses subscriptionAccountKey when present on forward-proxy logs', () => {
    expect(
      resolveProviderGroupKey({
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: 'ChatGPT (plus)',
        domain: 'chatgpt.com',
        providerName: 'chatgpt.com',
        subscriptionAccountKey: 'codex:acct-1'
      })
    ).toBe('codex:acct-1')
  })

  test('keeps meaningful forward-proxy channelName when subscriptionAccountKey is missing', () => {
    expect(
      resolveProviderGroupKey({
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: 'Official Claude',
        domain: 'api.anthropic.com',
        providerName: 'api.anthropic.com',
        type: 'claude'
      })
    ).toBe('Official Claude')
  })

  test('falls back from Forward Proxied placeholder to domain, non-placeholder providerName, or type', () => {
    expect(
      resolveProviderGroupKey({
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: FORWARD_PROXY_CHANNEL_NAME,
        domain: 'daily-cloudcode-pa.googleapis.com',
        providerName: 'Antigravity',
        type: 'gemini'
      })
    ).toBe('daily-cloudcode-pa.googleapis.com')

    expect(
      resolveProviderGroupKey({
        channelId: 0,
        channelName: FORWARD_PROXY_CHANNEL_NAME_LEGACY,
        providerName: 'api.example.com',
        type: 'forward-proxy'
      })
    ).toBe('api.example.com')

    expect(
      resolveProviderGroupKey({
        channelUid: FORWARD_PROXY_CHANNEL_UID,
        channelName: FORWARD_PROXY_CHANNEL_NAME,
        providerName: FORWARD_PROXY_CHANNEL_NAME,
        type: 'claude'
      })
    ).toBe('claude')
  })

  test('uses providerName then type for non-forward-proxy logs', () => {
    expect(
      resolveProviderGroupKey({
        channelId: 3,
        channelName: 'Backup Channel',
        providerName: 'Primary Channel',
        domain: 'ignored.example.com',
        type: 'claude'
      })
    ).toBe('Primary Channel')
  })
})
