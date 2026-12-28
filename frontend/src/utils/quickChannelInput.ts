const looksLikeKey = (token: string) =>
  /^(sk-|cr_|ms-|key-|api-|AIza)/i.test(token) || (token.length >= 32 && /^[a-zA-Z0-9_-]+$/.test(token))

// The first address and all keys in a pasted text.
export const parseQuickInput = (text: string): { baseUrl: string; apiKeys: string[] } => {
  const tokens = text.split(/[\s,;]+/)
  const isUrl = (token: string) => /^https?:\/\//i.test(token)
  return {
    baseUrl: tokens.find(isUrl)?.replace(/\/$/, '') ?? '',
    apiKeys: [...new Set(tokens.filter(token => !isUrl(token) && looksLikeKey(token)))]
  }
}

// The name without subdomains and ending: https://api.relay.example/v1 is "relay".
export const channelNameOfUrl = (url: string): string => {
  try {
    const parts = new URL(url).hostname.replace(/^www\./, '').split('.')
    return parts.length > 1 ? parts[parts.length - 2] : parts[0]
  } catch {
    return 'channel'
  }
}

const SUFFIX_CHARACTERS = 'abcdefghijklmnopqrstuvwxyz0123456789'
export const randomSuffix = (length: number) =>
  Array.from({ length }, () => SUFFIX_CHARACTERS[Math.floor(Math.random() * SUFFIX_CHARACTERS.length)]).join('')
