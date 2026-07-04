import type { CurrentUser } from '../services/api'

export type NavTab =
  'messages' | 'responses' | 'gemini' | 'chat' | 'logs' | 'apikeys' | 'report' | 'forward-proxy-discovery'
export type PortalRole = CurrentUser['role']

export const adminTabs: NavTab[] = [
  'logs',
  'responses',
  'messages',
  'gemini',
  'chat',
  'apikeys',
  'report',
  'forward-proxy-discovery'
]

export const userTabs: NavTab[] = ['logs', 'apikeys', 'report']

export const getAvailableTabs = (user: CurrentUser | null): NavTab[] => {
  if (!user) return []
  return user.role === 'admin' ? adminTabs : userTabs
}

export const canAccessTab = (user: CurrentUser | null, tab: NavTab): boolean => getAvailableTabs(user).includes(tab)

export const canLoadForwardProxyConfig = (role: PortalRole | undefined): boolean => role === 'admin'
