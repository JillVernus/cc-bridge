import { describe, expect, test } from 'bun:test'
import { isKnownSuffix, splitModelSuffix, withSuffix } from './modelSuffix'
import { parseOAuthTokens } from './oauthTokens'
import { channelNameOfUrl, parseQuickInput } from './quickChannelInput'

describe('modelSuffix', () => {
  test.each([
    ['gpt-5(high)', 'gpt-5', 'high'],
    [' gpt-5 (High) ', 'gpt-5 ', 'High'],
    ['gpt-5()', 'gpt-5', ''],
    ['gpt-5', 'gpt-5', ''],
    ['(high)', '(high)', ''],
    ['gpt(a(b))', 'gpt(a(b))', '']
  ])('splits %p', (model, base, suffix) => expect(splitModelSuffix(model)).toEqual({ base, suffix }))

  test('replaces, adds and removes an effort', () => {
    expect(withSuffix('gpt-5(low)', 'high')).toBe('gpt-5(high)')
    expect(withSuffix('gpt-5 ', 'max')).toBe('gpt-5(max)')
    expect(withSuffix('gpt-5(low)', '')).toBe('gpt-5')
    expect(withSuffix(' ', 'high')).toBe('')
  })

  test('knows the efforts of the API', () => {
    for (const level of ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent', ' HIGH ']) {
      expect(isKnownSuffix(level)).toBe(true)
    }
    expect(isKnownSuffix('odd')).toBe(false)
  })
})

describe('quickChannelInput', () => {
  test('finds the first address and every key once', () => {
    const long = 'a1'.repeat(16)
    expect(parseQuickInput(`use https://a.example/v1/, https://b.example\nsk-1;sk-1 AIzaX ${long} short`)).toEqual({
      baseUrl: 'https://a.example/v1',
      apiKeys: ['sk-1', 'AIzaX', long]
    })
    expect(parseQuickInput(' ')).toEqual({ baseUrl: '', apiKeys: [] })
  })

  test.each([
    ['https://api.relay.example/v1', 'relay'],
    ['https://www.relay.example', 'relay'],
    ['http://localhost:3000', 'localhost'],
    ['https://', 'channel']
  ])('names %s %s', (url, name) => expect(channelNameOfUrl(url)).toBe(name))
})

describe('parseOAuthTokens', () => {
  const idToken = `x.${btoa(JSON.stringify({ email: 'me@mail.example' }))}.y`
  const tokens = { access_token: 'at', account_id: 'acc', refresh_token: 'rt', id_token: idToken }
  const parse = (value: unknown) => parseOAuthTokens(JSON.stringify(value))
  const account = (credentials: object, extra = {}) => ({
    accounts: [
      { platform: 'other', type: 'oauth' },
      { platform: 'OpenAI', type: 'OAuth', credentials, extra }
    ]
  })

  test('reads the file of the Codex CLI', () => {
    expect(parse({ tokens, last_refresh: 'L' })).toEqual({
      tokens: { ...tokens, last_refresh: 'L' },
      email: 'me@mail.example',
      expiresAt: undefined
    })
  })

  test('reads tokens alone, with the email next to them', () => {
    expect(parse({ ...tokens, email: 'you@mail.example' })).toMatchObject({ tokens, email: 'you@mail.example' })
  })

  test('reads an export, also without a refresh token', () => {
    const credentials = { access_token: 'at', chatgpt_account_id: 'acc', refresh_token: 'rt' }
    expect(parse(account(credentials, { last_refresh: 'L' }))).toMatchObject({
      tokens: { access_token: 'at', account_id: 'acc', refresh_token: 'rt', last_refresh: 'L' },
      expiresAt: undefined
    })
    const short = { ...credentials, refresh_token: undefined }
    expect(parse(account({ ...short, expires_at: 'E' }))).toMatchObject({ expiresAt: 'E' })
    expect(parse(account(short))).toMatchObject({ expiresAt: 'unknown' })
  })

  test.each([
    ['{', 'invalidJson'],
    ['null', 'invalidJson'],
    ['{}', 'noAccessToken'],
    ['{"accounts":[]}', 'noEligibleAccount'],
    ['{"access_token":"a"}', 'noAccountId'],
    ['{"access_token":"a","account_id":42,"refresh_token":"c"}', 'noAccountId'],
    ['{"access_token":"a","account_id":"b"}', 'noRefreshToken']
  ] as const)('refuses %s', (text, error) => expect(parseOAuthTokens(text)).toEqual({ error }))
})
