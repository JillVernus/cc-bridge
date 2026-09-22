import type { CurrentUser } from '../services/api'

export type NavTab =
  | 'messages'
  | 'responses'
  | 'gemini'
  | 'chat'
  | 'logs'
  | 'apikeys'
  | 'credits'
  | 'report'
  | 'models'
  | 'forward-proxy-discovery'
export type PortalRole = CurrentUser['role']

export const adminTabs: NavTab[] = [
  'logs',
  'responses',
  'messages',
  'gemini',
  'chat',
  'apikeys',
  'report',
  'credits',
  'models',
  'forward-proxy-discovery'
]

// Pricing is read-only here, so a normal user sees the catalog too: it is the
// only place they can find out what their own keys are billed at.
export const userTabs: NavTab[] = ['logs', 'apikeys', 'report', 'credits', 'models']

export const getAvailableTabs = (user: CurrentUser | null): NavTab[] => {
  if (!user) return []
  return user.role === 'admin' ? adminTabs : userTabs
}

export const canAccessTab = (user: CurrentUser | null, tab: NavTab): boolean => getAvailableTabs(user).includes(tab)

export const canLoadForwardProxyConfig = (role: PortalRole | undefined): boolean => role === 'admin'
