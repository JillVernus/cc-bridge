export const settingsGroups = [
  { id: 'routing', parts: ['failover', 'limits'] },
  { id: 'upstream', parts: ['agents', 'headers'] },
  { id: 'models', parts: ['prices', 'aliases'] },
  { id: 'system', parts: ['debug', 'proxy', 'invoices', 'backups'] }
] as const

export type SettingsPart = (typeof settingsGroups)[number]['parts'][number]

const parts: SettingsPart[] = settingsGroups.flatMap(group => [...group.parts])

// The address of a part is #settings/failover.
export const settingsPartAt = (hash: string) => parts.find(part => hash === `#settings/${part}`) ?? parts[0]
