import type { ForwardProxyConfig } from '../../services/api'

export interface ProxyDomain {
  domain: string
  alias: string
}

// The intercepted domains with their names.
export const domainNames = ({ interceptDomains, domainAliases }: ForwardProxyConfig) =>
  new Map([...(interceptDomains ?? []).map(domain => [domain, ''] as const), ...Object.entries(domainAliases ?? {})])

const toNames = (rows: ProxyDomain[]) =>
  new Map(
    rows.map(({ domain, alias }) => [domain.trim().toLowerCase(), alias.trim()] as const).filter(([domain]) => domain)
  )

// The changes between two lists, made to the list that the server has now.
export const mergedDomains = (before: ProxyDomain[], after: ProxyDomain[], current: Map<string, string>) => {
  const [old, changed, merged] = [toNames(before), toNames(after), new Map(current)]
  for (const domain of old.keys()) if (!changed.has(domain)) merged.delete(domain)
  for (const [domain, alias] of changed) if (old.get(domain) !== alias) merged.set(domain, alias)
  return merged
}
