import type { ForwardProxyConfig, RequestLog } from '../services/api'

export const maskSubscriptionAccountID = (id: string): string =>
  id.length > 12 ? `${id.slice(0, 8)}...${id.slice(-4)}` : id

export const subscriptionAccountLabel = (key: string, aliases: Record<string, string>): string => {
  const separator = key.indexOf(':')
  const provider = key.slice(0, separator)
  if (separator < 0 || (provider !== 'codex' && provider !== 'claude')) return key
  const id = key.slice(separator + 1)
  const alias = aliases[key]?.trim()
  const duplicate =
    alias &&
    Object.entries(aliases).some(
      ([other, name]) => other !== key && other.startsWith(`${provider}:`) && name.trim() === alias
    )
  const name = alias
    ? `${alias}${duplicate ? ` · ${maskSubscriptionAccountID(id)}` : ''}`
    : maskSubscriptionAccountID(id)
  return `${provider === 'codex' ? 'Codex' : 'Claude'} · ${name}`
}

export const canShowSubscriptionUsage = (
  config: ForwardProxyConfig | null,
  isAdmin: boolean,
  accountCount: number
): boolean =>
  isAdmin && !!config?.available && config.forwardingEnabled && config.enabled && config.running && accountCount > 0

export const matchesChannelFilter = (
  record: Pick<RequestLog, 'subscriptionAccountKey' | 'channelName' | 'providerName' | 'type'>,
  selected: string | null
): boolean =>
  !selected || [record.subscriptionAccountKey, record.channelName, record.providerName, record.type].includes(selected)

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
