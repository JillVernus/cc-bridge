import type { OAuthTokens } from '../services/api'

type Json = Record<string, any>

export type OAuthImport =
  | {
      tokens: OAuthTokens
      email?: string
      expiresAt?: string // only without a refresh token
    }
  | { error: 'noEligibleAccount' | 'noAccessToken' | 'noAccountId' | 'noRefreshToken' | 'invalidJson' }

export const emailOfIdToken = (idToken?: string): string | undefined => {
  try {
    const parts = idToken?.split('.') ?? []
    return parts.length === 3 ? JSON.parse(atob(parts[1])).email : undefined
  } catch {
    return undefined
  }
}

export const maskAccountId = (accountId: string) => `${accountId.substring(0, 12)}...`

const isOpenAIOAuth = (account: Json) =>
  String(account?.platform).toLowerCase() === 'openai' && String(account?.type).toLowerCase() === 'oauth'

const parse = (text: string): OAuthImport => {
  const json: Json = JSON.parse(text)
  const isExport = Array.isArray(json.accounts)
  let tokens: Json | undefined
  let lastRefresh = json.last_refresh
  let email: string | undefined
  let expiresAt: string | undefined

  if (isExport) {
    const account: Json | undefined = json.accounts.find(isOpenAIOAuth)
    if (!account) return { error: 'noEligibleAccount' }
    const credentials: Json = account.credentials || {}
    tokens = { ...credentials, account_id: credentials.chatgpt_account_id }
    lastRefresh = account.extra?.last_refresh
    email = credentials.email
    expiresAt = credentials.expires_at
  } else if (json.tokens || !json.access_token) {
    tokens = json.tokens
  } else {
    tokens = json
    email = json.email
  }

  if (!tokens?.access_token) return { error: 'noAccessToken' }
  if (!tokens.account_id || typeof tokens.account_id !== 'string') return { error: 'noAccountId' }
  // An export can leave out the refresh token. The channel then works until the access token expires.
  if (!tokens.refresh_token && !isExport) return { error: 'noRefreshToken' }
  return {
    tokens: {
      access_token: tokens.access_token,
      account_id: tokens.account_id,
      id_token: tokens.id_token,
      refresh_token: tokens.refresh_token,
      last_refresh: lastRefresh
    },
    email: email || emailOfIdToken(tokens.id_token),
    expiresAt: tokens.refresh_token ? undefined : expiresAt || 'unknown'
  }
}

// Reads the login of an OpenAI account from
// - the auth.json of the Codex CLI: { tokens: {...}, last_refresh }
// - the tokens alone: { access_token, ... }
// - an export of accounts: { accounts: [{ platform, type, credentials, extra }] }
export const parseOAuthTokens = (text: string): OAuthImport => {
  try {
    return parse(text)
  } catch {
    return { error: 'invalidJson' }
  }
}
