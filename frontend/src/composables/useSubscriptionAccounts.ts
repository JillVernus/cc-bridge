import { computed, ref, watch } from 'vue'
import api, { type ForwardProxyConfig, type ForwardProxyCodexUsageAccount } from '../services/api'
import { subscriptionAccountLabel } from '../utils/subscriptionAccounts'
import { mergeSubscriptionQuotaAccounts } from '../utils/subscriptionQuota'

export const forwardProxyConfig = ref<ForwardProxyConfig | null>(null)
export const subscriptionAliases = ref<Record<string, string>>({})
type AccountProfile = Pick<
  ForwardProxyCodexUsageAccount,
  'accountId' | 'name' | 'maskedEmail' | 'planType' | 'updatedAt'
>
const capturedProfiles = ref<AccountProfile[]>([])
const capturedNames = computed(() =>
  Object.fromEntries(
    capturedProfiles.value.map(a => [`codex:${a.accountId}`, a.name?.trim() || a.maskedEmail?.trim() || ''])
  )
)
const capturedAccountTypes = computed(() =>
  Object.fromEntries(capturedProfiles.value.map(a => [`codex:${a.accountId}`, a.planType?.trim().toLowerCase() || '']))
)

export const applySubscriptionAccountProfiles = (accounts: ForwardProxyCodexUsageAccount[]) => {
  capturedProfiles.value = mergeSubscriptionQuotaAccounts(
    capturedProfiles.value,
    accounts.map(({ accountId, name, maskedEmail, planType, quota, updatedAt }) => ({
      accountId,
      name,
      maskedEmail,
      updatedAt,
      planType: planType?.trim() || quota?.plan_type
    })),
    account => account.accountId,
    16
  )
}
let configRevision = 0
let aliasesRevision = 0

export const captureSubscriptionMetadata = () => ({ config: configRevision, aliases: aliasesRevision })

export const applySubscriptionAliases = (aliases: Record<string, string> | null | undefined, revision?: number) => {
  if (!aliases || (revision !== undefined && revision !== aliasesRevision)) return
  aliasesRevision++
  subscriptionAliases.value = aliases
}

// Saving proxy switches does not make its accompanying alias snapshot authoritative.
export const applyForwardProxyConfig = (config: ForwardProxyConfig | null) => {
  configRevision++
  forwardProxyConfig.value = config
  if (!config) {
    applySubscriptionAliases({})
    capturedProfiles.value = []
  }
}

export const receiveForwardProxyConfig = (
  config: ForwardProxyConfig,
  revision: ReturnType<typeof captureSubscriptionMetadata>
) => {
  if (revision.config === configRevision) applyForwardProxyConfig(config)
  applySubscriptionAliases(
    Object.fromEntries([
      ...Object.entries(config.codexAccountAliases ?? {}).map(([id, alias]) => [`codex:${id}`, alias]),
      ...Object.entries(config.claudeAccountAliases ?? {}).map(([id, alias]) => [`claude:${id}`, alias])
    ]),
    revision.aliases
  )
}

export const getForwardProxyDomainAlias = (host?: string): string | null => {
  const normalizedHost = host?.trim().toLowerCase() || ''
  if (!normalizedHost) return null
  return forwardProxyConfig.value?.domainAliases?.[normalizedHost] || null
}

export const displaySubscriptionAccount = (key: string, includeType = true): string => {
  const label = subscriptionAccountLabel(
    key,
    subscriptionAliases.value,
    capturedNames.value,
    capturedAccountTypes.value
  )
  const type = includeType && capturedAccountTypes.value[key]
  return type ? `${label} [${type}]` : label
}

// Reports and charts can mount without the log table, which otherwise loads this configuration.
export const useSubscriptionAccountLabels = (role: () => string | undefined) => {
  watch(
    role,
    (current, _previous, onCleanup) => {
      let stale = false
      onCleanup(() => {
        stale = true
      })
      if (current !== 'admin') {
        applyForwardProxyConfig(null)
        return
      }
      const revision = captureSubscriptionMetadata()
      api
        .getForwardProxyConfig()
        .then(config => {
          if (!stale && role() === 'admin') receiveForwardProxyConfig(config, revision)
        })
        .catch(error => console.warn('Failed to load subscription labels:', error))
      api
        .getForwardProxyCodexUsage()
        .then(usage => {
          if (stale || role() !== 'admin') return
          applySubscriptionAccountProfiles(usage.accounts ?? [])
          applySubscriptionAliases(usage.aliases, revision.aliases)
        })
        .catch(error => console.warn('Failed to load subscription profiles:', error))
    },
    { immediate: true }
  )
  return displaySubscriptionAccount
}
