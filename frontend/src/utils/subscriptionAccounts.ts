import type { ForwardProxyConfig, RequestLog } from '../services/api'
import { FORWARD_PROXY_CHANNEL_UID } from './channelDisplay'

export const maskSubscriptionAccountID = (id: string): string =>
  id.length > 12 ? `${id.slice(0, 8)}...${id.slice(-4)}` : id

export const subscriptionAccountLabel = (
  key: string,
  aliases: Record<string, string>,
  capturedNames: Record<string, string> = {},
  accountTypes: Record<string, string> = {}
): string => {
  const separator = key.indexOf(':')
  const provider = key.slice(0, separator)
  const providerName =
    provider === 'codex' ? 'Codex' : provider === 'claude' ? 'Claude' : provider === 'devin' ? 'Devin' : ''
  if (separator < 0 || !providerName) return key
  const id = key.slice(separator + 1)
  const savedLabel = aliases[key]?.trim()
  const label = savedLabel || capturedNames[key]?.trim()
  const typeFor = (key: string) => accountTypes[key]?.trim().toLowerCase() || ''
  const duplicate =
    savedLabel &&
    Object.entries(aliases).some(
      ([other, alias]) =>
        other !== key &&
        other.startsWith(`${provider}:`) &&
        alias.trim() === savedLabel &&
        typeFor(other) === typeFor(key)
    )
  const name = label
    ? `${label}${duplicate ? ` · ${maskSubscriptionAccountID(id)}` : ''}`
    : maskSubscriptionAccountID(id)
  return `${providerName} · ${name}`
}

export const canShowSubscriptionUsage = (
  config: ForwardProxyConfig | null,
  isAdmin: boolean,
  accountCount: number
): boolean =>
  isAdmin && !!config?.available && config.forwardingEnabled && config.enabled && config.running && accountCount > 0

export const matchesChannelFilter = (
  record: Pick<
    RequestLog,
    'subscriptionAccountKey' | 'channelName' | 'providerName' | 'type' | 'domain' | 'channelUid'
  >,
  selected: string | null
): boolean =>
  !selected ||
  [record.subscriptionAccountKey, record.channelName, record.providerName, record.type].includes(selected) ||
  (record.channelUid === FORWARD_PROXY_CHANNEL_UID && record.domain === selected)

export const seedSubscriptionAliasDrafts = (
  drafts: Record<string, string>,
  aliases: Record<string, string>,
  provider: 'codex' | 'claude',
  observedIds: string[]
): Record<string, string> => {
  const seeded = { ...drafts }
  const prefix = `${provider}:`
  const ids = new Set([
    ...observedIds,
    ...Object.keys(aliases)
      .filter(key => key.startsWith(prefix))
      .map(key => key.slice(prefix.length))
  ])
  for (const id of ids) {
    if (seeded[id] === undefined) seeded[id] = aliases[`${prefix}${id}`] ?? ''
  }
  return seeded
}
