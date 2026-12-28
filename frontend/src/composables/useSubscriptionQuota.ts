import { computed, ref, type Ref } from 'vue'
import { api, type ForwardProxyClaudeUsageAccount, type ForwardProxyCodexUsageAccount } from '../services/api'
import {
  isQuotaAccountHidden,
  mergeHiddenQuotaAccounts,
  mergeSubscriptionQuotaAccounts
} from '../utils/subscriptionQuota'
import type { SubscriptionQuotaPayload } from './useLogStream'
import {
  applyForwardProxyConfig,
  applySubscriptionAccountProfiles,
  applySubscriptionAliases,
  captureSubscriptionMetadata
} from './useSubscriptionAccounts'

// The same limits as in the backend.
const MAX_CODEX_ACCOUNTS = 16
const MAX_CLAUDE_ACCOUNTS = 8

// Usage of the subscriptions behind the forward proxy. Admins only: it is the usage of a whole subscription, not of
// the requests of one user.
export const useSubscriptionQuota = (isAdmin: Ref<boolean>) => {
  const codexAccounts = ref<ForwardProxyCodexUsageAccount[]>([])
  const claudeAccounts = ref<ForwardProxyClaudeUsageAccount[]>([])
  const hiddenAccounts = ref<Record<string, string>>({})
  const hiding = ref(new Set<string>())
  const hideFailed = ref(false)

  const receive = (payload: SubscriptionQuotaPayload) => {
    if (!isAdmin.value) return
    applySubscriptionAliases(payload.aliases)
    hiddenAccounts.value = mergeHiddenQuotaAccounts(hiddenAccounts.value, payload.hiddenAccounts)
    if (payload.provider === 'codex') {
      applySubscriptionAccountProfiles(payload.accounts)
      codexAccounts.value = mergeSubscriptionQuotaAccounts(
        codexAccounts.value,
        payload.accounts,
        account => account.accountId,
        MAX_CODEX_ACCOUNTS
      )
    } else if (payload.provider === 'claude') {
      claudeAccounts.value = mergeSubscriptionQuotaAccounts(
        claudeAccounts.value,
        payload.accounts,
        account => account.organizationId,
        MAX_CLAUDE_ACCOUNTS
      )
    }
  }

  // Live changes arrive through receive(), this is for the first load, after a reconnect and while polling.
  const refresh = async () => {
    if (!isAdmin.value) {
      codexAccounts.value = []
      claudeAccounts.value = []
      hiddenAccounts.value = {}
      applyForwardProxyConfig(null)
      return
    }
    const revision = captureSubscriptionMetadata()
    try {
      const usage = await api.getForwardProxyCodexUsage()
      if (!isAdmin.value) return
      applySubscriptionAliases(usage.aliases, revision.aliases)
      receive({ provider: 'codex', accounts: usage.accounts ?? [], hiddenAccounts: usage.hiddenAccounts })
      receive({ provider: 'claude', accounts: usage.claudeAccounts ?? [] })
    } catch (error) {
      console.warn('Failed to load forward proxy subscription usage:', error)
    }
  }

  // An account stays hidden until it is used again.
  const hide = async (provider: 'codex' | 'claude', accountId: string) => {
    const key = `${provider}:${accountId}`
    if (!isAdmin.value || hiding.value.has(key)) return
    hiding.value.add(key)
    hideFailed.value = false
    try {
      const result = await api.hideForwardProxySubscriptionAccount(provider, accountId)
      if (isAdmin.value) hiddenAccounts.value = mergeHiddenQuotaAccounts(hiddenAccounts.value, result.hiddenAccounts)
    } catch (error) {
      console.error('Failed to hide subscription account:', error)
      hideFailed.value = true
    } finally {
      hiding.value.delete(key)
    }
  }

  const accounts = computed(() => {
    if (!isAdmin.value) return []
    return [
      ...claudeAccounts.value.map(({ organizationId, maskedOrganizationId, quota, updatedAt }) => ({
        provider: 'claude' as const,
        accountId: organizationId,
        maskedAccountId: maskedOrganizationId,
        plan: undefined,
        quota,
        updatedAt
      })),
      ...codexAccounts.value.map(({ accountId, maskedAccountId, planType, quota, updatedAt }) => ({
        provider: 'codex' as const,
        accountId,
        maskedAccountId,
        plan: planType || quota?.plan_type,
        quota,
        updatedAt
      }))
    ]
      .map(account => ({ ...account, key: `${account.provider}:${account.accountId}` }))
      .filter(account => account.quota && !isQuotaAccountHidden(account.updatedAt, hiddenAccounts.value[account.key]))
      .sort((a, b) => b.provider.localeCompare(a.provider) || a.accountId.localeCompare(b.accountId))
  })

  return { accounts, hiding, hideFailed, receive, refresh, hide }
}

export type SubscriptionQuotaAccount = ReturnType<typeof useSubscriptionQuota>['accounts']['value'][number]
