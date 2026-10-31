// Go observations retain nanoseconds; Date.parse alone makes rapid updates look simultaneous.
const compareObservedAt = (a: string, b: string): number =>
  Date.parse(a) - Date.parse(b) ||
  (a.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0').localeCompare((b.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0'))

export const mergeHiddenQuotaAccounts = (
  current: Record<string, string>,
  incoming: Record<string, string> = {}
): Record<string, string> => {
  const hidden = { ...current }
  for (const [key, hiddenAt] of Object.entries(incoming)) {
    if (!hidden[key] || compareObservedAt(hiddenAt, hidden[key]) > 0) hidden[key] = hiddenAt
  }
  return hidden
}

export const isQuotaAccountHidden = (updatedAt: string, hiddenAt?: string): boolean =>
  !!hiddenAt && compareObservedAt(updatedAt, hiddenAt) <= 0

// A reconnect fetch or cross-instance event can arrive after a newer live observation.
export const mergeSubscriptionQuotaAccounts = <T extends { updatedAt: string }>(
  current: T[],
  incoming: T[],
  identity: (account: T) => string,
  limit: number
): T[] => {
  const accounts = new Map(current.map(account => [identity(account), account]))
  for (const account of incoming) {
    const previous = accounts.get(identity(account))
    if (!previous || compareObservedAt(account.updatedAt, previous.updatedAt) >= 0) {
      accounts.set(identity(account), account)
    }
  }
  return [...accounts.values()]
    .sort((a, b) => compareObservedAt(b.updatedAt, a.updatedAt) || identity(a).localeCompare(identity(b)))
    .slice(0, limit)
}
