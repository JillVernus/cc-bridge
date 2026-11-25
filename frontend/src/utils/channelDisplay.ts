export const FORWARD_PROXY_CHANNEL_UID = 'subscription:forward-proxy'
export const FORWARD_PROXY_CHANNEL_NAME = 'Forward Proxied'
// Rows written before migration 005 added channel_uid can only be identified by name, and
// they still carry the label used before v1.5.84, so the fallback has to match it too or
// those rows lose their forward-proxy rendering.
export const FORWARD_PROXY_CHANNEL_NAME_LEGACY = 'Subscription (Forward Proxy)'

export interface ChannelDisplayLogItem {
  channelId?: number
  channelUid?: string
  channelName?: string
  providerName?: string
  domain?: string
  type?: string
  subscriptionAccountKey?: string
}

export interface ResolveChannelDisplayNameOptions {
  isForwardProxy: boolean
  displaySubscriptionAccount: (key: string, includeType?: boolean) => string
  getDomainAlias: (host?: string) => string | null
}

export const isPlaceholderForwardProxyChannelName = (channelName: string): boolean => {
  return !channelName || channelName === FORWARD_PROXY_CHANNEL_NAME || channelName === FORWARD_PROXY_CHANNEL_NAME_LEGACY
}

export const isForwardProxyLogItem = (
  item: Pick<ChannelDisplayLogItem, 'channelId' | 'channelUid' | 'channelName'>
): boolean => {
  if (item.channelUid) {
    return item.channelUid === FORWARD_PROXY_CHANNEL_UID
  }
  if (item.channelId !== 0) return false
  const channelName = item.channelName?.trim() || ''
  return channelName === FORWARD_PROXY_CHANNEL_NAME || channelName === FORWARD_PROXY_CHANNEL_NAME_LEGACY
}

// Mirrors backend providerGroupExpr so live incremental updates land in the same stats bucket.
export const resolveProviderGroupKey = (item: ChannelDisplayLogItem): string => {
  const channelName = item.channelName?.trim() || ''
  const providerName = item.providerName?.trim() || ''
  const domain = item.domain?.trim() || ''
  const fallback = item.type?.trim() || ''

  if (isForwardProxyLogItem(item)) {
    const accountKey = item.subscriptionAccountKey?.trim()
    if (accountKey) return accountKey
    if (!isPlaceholderForwardProxyChannelName(channelName)) return channelName
    const nonPlaceholderProvider = isPlaceholderForwardProxyChannelName(providerName) ? '' : providerName
    return domain || nonPlaceholderProvider || fallback || 'unknown'
  }

  return providerName || fallback || 'unknown'
}

export const resolveRequestLogChannelDisplayName = (
  item: ChannelDisplayLogItem,
  options: ResolveChannelDisplayNameOptions
): string => {
  if (options.isForwardProxy && item.subscriptionAccountKey) {
    const label = options.displaySubscriptionAccount(item.subscriptionAccountKey, false)
    const plan = item.channelName?.match(/^ChatGPT \(([^)]+)\)$/)?.[1]
    return plan ? `${label} [${plan}]` : label
  }

  const channelName = item.channelName?.trim() || ''
  const providerName = item.providerName?.trim() || ''
  const domain = item.domain?.trim() || ''
  const fallback = item.type?.trim() || ''

  if (!options.isForwardProxy) {
    return providerName || channelName || fallback || '—'
  }

  const host = domain || providerName
  const domainAlias = options.getDomainAlias(host)
  if (domainAlias) return domainAlias

  if (!isPlaceholderForwardProxyChannelName(channelName)) {
    return channelName
  }

  return host || fallback || '—'
}
