<template>
  <template v-if="draft && info">
    <div class="box fields">
      <FormField
        :label="t('nextSettings.proxy.proxy')"
        :hint="info.available ? t('nextSettings.proxy.proxyHint') : t('nextSettings.proxy.setUp')"
      >
        <span class="state" :class="status.tone">{{ status.text }}</span>
        <ToggleSwitch
          v-if="info.available"
          v-model="draft.proxy.forwardingEnabled"
          class="whole"
          :label="t('nextSettings.proxy.accept')"
        />
      </FormField>
      <FormField v-if="info.available" :label="t('nextSettings.proxy.read')" :hint="t('nextSettings.proxy.readHint')">
        <ToggleSwitch v-model="draft.proxy.enabled" :label="t('nextSettings.proxy.readOn')" />
      </FormField>
    </div>

    <template v-if="info.available">
      <div class="heading">
        <h2>{{ t('nextSettings.proxy.domains') }}</h2>
        {{ t('nextSettings.proxy.domainsHint') }}
      </div>
      <div class="box fields">
        <FormField :label="t('nextSettings.proxy.domainList')" :hint="t('nextSettings.proxy.domainHint')">
          <div v-for="(row, index) in draft.proxy.domains" :key="index" class="domain">
            <input
              v-model="row.domain"
              class="input mono"
              placeholder="api.example.com"
              :aria-label="t('nextSettings.proxy.domain')"
              spellcheck="false"
            />
            <input
              v-model="row.alias"
              class="input"
              :placeholder="t('nextSettings.proxy.shownAs')"
              :aria-label="t('nextSettings.proxy.shownAs')"
            />
            <button
              type="button"
              class="icon-button"
              :title="t('common.delete')"
              :aria-label="t('nextForm.remove', { name: row.domain })"
              @click="draft.proxy.domains.splice(index, 1)"
            >
              <v-icon size="16">mdi-close</v-icon>
            </button>
          </div>
          <button type="button" class="link-button" @click="draft.proxy.domains.push({ domain: '', alias: '' })">
            <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.proxy.addDomain') }}
          </button>
        </FormField>
        <FormField :label="t('nextSettings.proxy.certificate')" :hint="t('nextSettings.proxy.certificateHint')">
          <button type="button" class="button" :disabled="isBusy" @click="downloadCertificate">
            {{ t('nextSettings.proxy.download') }}
          </button>
        </FormField>
      </div>
    </template>

    <template v-if="accounts.length">
      <div class="heading">
        <h2>{{ t('nextSettings.proxy.names') }}</h2>
        {{ t('nextSettings.proxy.namesHint') }}
      </div>
      <div class="box fields">
        <FormField v-for="account in accounts" :key="account.key" :label="account.label" :hint="account.about">
          <input
            v-model="draft.aliases[account.key]"
            class="input"
            maxlength="64"
            :placeholder="account.detected"
            :aria-label="t('nextSettings.proxy.nameOf', { name: `${account.label} ${account.about}` })"
          />
        </FormField>
      </div>
    </template>

    <template v-if="info.available">
      <div class="heading">
        <h2>X-Initiator</h2>
        {{ t('nextSettings.proxy.initiatorHint') }}
      </div>
      <div class="box fields">
        <FormField :label="t('nextSettings.proxy.override')">
          <ToggleSwitch v-model="override.enabled" :label="t('nextSettings.proxy.overrideOn')" />
        </FormField>
        <FormField
          v-if="override.enabled"
          :label="t('nextSettings.proxy.ends')"
          :hint="t(`nextSettings.proxy.modes.${override.mode}.hint`)"
        >
          <select v-model="override.mode" class="select" :aria-label="t('nextSettings.proxy.ends')">
            <option v-for="mode in MODES" :key="mode" :value="mode">
              {{ t(`nextSettings.proxy.modes.${mode}.name`) }}
            </option>
          </select>
          <label class="line">
            <input v-model.number="override.durationSeconds" class="input number" type="number" min="1" />
            {{ t('nextForm.seconds') }}
          </label>
          <label v-if="override.mode === 'windowed_quota'" class="line">
            <input v-model.number="override.overrideTimes" class="input number" type="number" min="1" />
            {{ t('nextSettings.proxy.requests') }}
          </label>
          <label v-if="override.mode === 'windowed_cost'" class="line">
            $
            <input
              v-model.number="override.totalCost"
              class="input number"
              type="number"
              min="0.01"
              step="0.01"
              :aria-label="t('nextSettings.proxy.cost')"
            />
          </label>
        </FormField>
      </div>

      <div class="heading">
        <h2>{{ t('nextSettings.proxy.start') }}</h2>
        {{ t('nextSettings.proxy.startHint') }}
      </div>
      <pre>
HTTPS_PROXY=http://localhost:{{ info.port }} \
NODE_EXTRA_CA_CERTS=~/{{ CERTIFICATE_FILE }} \
NO_PROXY=localhost,127.0.0.1,::1,.local claude</pre>
      <p class="after">{{ t('nextSettings.proxy.otherClients') }}</p>
    </template>
  </template>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  applyForwardProxyConfig,
  applySubscriptionAccountProfiles,
  applySubscriptionAliases,
  captureSubscriptionMetadata,
  receiveForwardProxyConfig,
  subscriptionAliases
} from '../../composables/useSubscriptionAccounts'
import {
  api,
  type ForwardProxyClaudeUsageAccount,
  type ForwardProxyCodexUsageAccount,
  type ForwardProxyConfig,
  type XInitiatorOverrideConfig
} from '../../services/api'
import { maskSubscriptionAccountID } from '../../utils/subscriptionAccounts'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import { domainNames, mergedDomains, type ProxyDomain } from './proxyDomains'
import { useSettings } from './useSettings'

type ForwardProxyConfigUpdate = Parameters<typeof api.updateForwardProxyConfig>[0]

const CERTIFICATE_FILE = 'ccbridge-ca.pem'
const MODES = ['fixed_window', 'relative_countdown', 'windowed_quota', 'windowed_cost'] as const

interface ProxyDraft {
  proxy: {
    enabled: boolean
    forwardingEnabled: boolean
    domains: ProxyDomain[]
    override: XInitiatorOverrideConfig
  }
  aliases: Record<string, string> // 'codex:id' or 'claude:id'
}

const { t } = useI18n()

const info = ref<ForwardProxyConfig | null>(null)
const codexAccounts = ref<ForwardProxyCodexUsageAccount[]>([])
const claudeAccounts = ref<ForwardProxyClaudeUsageAccount[]>([])

const accountKeys = () =>
  [
    ...new Set([
      ...codexAccounts.value.map(account => `codex:${account.accountId}`),
      ...claudeAccounts.value.map(account => `claude:${account.organizationId}`),
      ...Object.keys(subscriptionAliases.value).filter(key => /^(codex|claude):/.test(key))
    ])
  ].sort((a, b) => b.localeCompare(a)) // Codex first

const toDraft = (config: ForwardProxyConfig): ProxyDraft => {
  return {
    proxy: {
      enabled: config.enabled,
      forwardingEnabled: config.forwardingEnabled,
      domains: [...domainNames(config)]
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([domain, alias]) => ({ domain, alias })),
      override: config.xInitiatorOverride
    },
    aliases: Object.fromEntries(accountKeys().map(key => [key, subscriptionAliases.value[key] ?? '']))
  }
}

const loadAccounts = async () => {
  const revision = captureSubscriptionMetadata()
  const usage = await api.getForwardProxyCodexUsage()
  codexAccounts.value = usage.accounts ?? []
  claudeAccounts.value = usage.claudeAccounts ?? []
  applySubscriptionAccountProfiles(codexAccounts.value)
  applySubscriptionAliases(usage.aliases, revision.aliases)
}

const { draft, isBusy, run } = useSettings<ProxyDraft>('proxy', {
  load: async () => {
    const revision = captureSubscriptionMetadata()
    const config = await api.getForwardProxyConfig()
    receiveForwardProxyConfig(config, revision)
    await loadAccounts().catch(error => console.warn('Failed to load the subscription accounts:', error))
    info.value = config
    return toDraft(config)
  },
  // Domains and names can also be changed in Proxy discovery and in the logs. Only what was changed here is sent.
  save: async ({ proxy, aliases }, before, store) => {
    const isChanged = (field: keyof ProxyDraft['proxy']) =>
      JSON.stringify(proxy[field]) !== JSON.stringify(before.proxy[field])
    const change: ForwardProxyConfigUpdate = {}
    if (isChanged('enabled')) change.enabled = proxy.enabled
    if (isChanged('forwardingEnabled')) change.forwardingEnabled = proxy.forwardingEnabled
    if (isChanged('override')) change.xInitiatorOverride = proxy.override
    if (isChanged('domains')) {
      const names = mergedDomains(before.proxy.domains, proxy.domains, domainNames(await api.getForwardProxyConfig()))
      change.interceptDomains = [...names.keys()].sort((a, b) => a.localeCompare(b))
      change.domainAliases = Object.fromEntries([...names].filter(([, alias]) => alias))
    }
    if (Object.keys(change).length > 0) {
      info.value = await api.updateForwardProxyConfig(change)
      applyForwardProxyConfig(info.value)
      before.proxy = toDraft(info.value).proxy
      store(before)
    }
    for (const [key, alias] of Object.entries(aliases)) {
      if (alias.trim() === before.aliases[key]) continue
      const [provider, id] = [key.slice(0, key.indexOf(':')), key.slice(key.indexOf(':') + 1)]
      const result = await api.setForwardProxySubscriptionAlias(provider as 'codex' | 'claude', id, alias.trim())
      applySubscriptionAliases(result.aliases)
      before.aliases[key] = alias.trim()
      store(before)
    }
    return toDraft(info.value!)
  },
  problem: ({ proxy: { domains, override } }) => {
    if (domains.some(({ domain, alias }) => !domain.trim() && alias.trim())) return t('nextSettings.proxy.noDomain')
    if (!override.enabled) return ''
    if (!Number.isInteger(override.durationSeconds) || override.durationSeconds < 1) {
      return t('nextSettings.proxy.wrongSeconds')
    }
    if (
      override.mode === 'windowed_quota' &&
      !(Number.isInteger(override.overrideTimes) && override.overrideTimes > 0)
    ) {
      return t('nextSettings.proxy.wrongRequests')
    }
    return override.mode === 'windowed_cost' && !(Number(override.totalCost) > 0)
      ? t('nextSettings.proxy.wrongCost')
      : ''
  }
})
const override = computed(() => draft.value!.proxy.override)

const status = computed(() => {
  const { available, forwardingEnabled, running, port } = info.value!
  if (!available) return { tone: '', text: t('nextSettings.proxy.notSetUp') }
  if (!forwardingEnabled) return { tone: '', text: t('nextSettings.proxy.off') }
  return running
    ? { tone: 'good', text: t('nextSettings.proxy.listening', { port }) }
    : { tone: 'bad', text: t('nextSettings.proxy.notListening') }
})

const accounts = computed(() =>
  Object.keys(draft.value?.aliases ?? {}).map(key => {
    const id = key.slice(key.indexOf(':') + 1)
    if (key.startsWith('claude:')) {
      return { key, label: 'Claude', about: maskSubscriptionAccountID(id), detected: '' }
    }
    const account = codexAccounts.value.find(({ accountId }) => accountId === id)
    const plan = account?.planType || account?.quota?.plan_type
    return {
      key,
      label: plan ? `Codex, ${plan[0].toUpperCase()}${plan.slice(1)}` : 'Codex',
      about: [account?.maskedEmail, maskSubscriptionAccountID(id)].filter(Boolean).join(' · '),
      detected: account?.name || account?.maskedEmail || ''
    }
  })
)

const downloadCertificate = () =>
  run(async () => {
    const url = URL.createObjectURL(await api.downloadForwardProxyCACert())
    const link = document.createElement('a')
    link.href = url
    link.download = CERTIFICATE_FILE
    link.click()
    URL.revokeObjectURL(url)
    return t('nextSettings.proxy.downloaded')
  })
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.whole {
  flex-basis: 100%;
}

.domain {
  display: grid;
  grid-template-columns: minmax(0, 3fr) minmax(0, 2fr) auto;
  gap: 8px;
  width: 100%;
}

pre {
  margin: 0;
  padding: 10px 14px;
  overflow-x: auto;
  border: 1px solid var(--line);
  border-radius: 4px;
  background: var(--panel);
  font: 13px/1.55 var(--mono);
}

.after {
  margin: 8px 0 0;
  color: var(--soft);
  font-size: 13px;
}
</style>
