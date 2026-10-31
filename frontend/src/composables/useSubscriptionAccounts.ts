import { ref, watch } from 'vue'
import api, { type ForwardProxyConfig } from '../services/api'
import { subscriptionAccountLabel } from '../utils/subscriptionAccounts'

export const forwardProxyConfig = ref<ForwardProxyConfig | null>(null)
export const subscriptionAliases = ref<Record<string, string>>({})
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
  if (!config) applySubscriptionAliases({})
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

export const displaySubscriptionAccount = (key: string): string =>
  subscriptionAccountLabel(key, subscriptionAliases.value)

// Reports and charts can mount without the log table, which otherwise loads this configuration.
export const useSubscriptionAccountLabels = (role: () => string | undefined) => {
  watch(
    role,
    async (current, _previous, onCleanup) => {
      let stale = false
      onCleanup(() => {
        stale = true
      })
      if (current !== 'admin') {
        applyForwardProxyConfig(null)
        return
      }
      const revision = captureSubscriptionMetadata()
      try {
        const config = await api.getForwardProxyConfig()
        if (!stale && role() === 'admin') receiveForwardProxyConfig(config, revision)
      } catch (error) {
        console.warn('Failed to load subscription labels:', error)
      }
    },
    { immediate: true }
  )
  return displaySubscriptionAccount
}
