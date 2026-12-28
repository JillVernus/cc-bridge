<template>
  <PageHeader :title="t('next.discovery')">
    <button type="button" class="button" :disabled="isLoading" @click="load">
      <v-icon size="16">mdi-refresh</v-icon>{{ t('common.refresh') }}
    </button>
    <button
      type="button"
      class="button"
      :disabled="isBusy || isLoading || !entries.length || !isOn"
      @click="asksClear = true"
    >
      {{ t('nextDiscovery.clear') }}
    </button>
  </PageHeader>
  <p v-if="loadError" class="problem">{{ loadError }}</p>
  <section class="box switch">
    <ToggleSwitch
      :model-value="isOn"
      :label="t('nextDiscovery.record')"
      :disabled="isBusy || isLoading || !config?.running"
      @update:model-value="setOn"
    />
    <p>{{ t(config && !config.running ? 'forwardProxy.notRunning' : 'nextDiscovery.hint') }}</p>
  </section>

  <div class="tools">
    <label class="search-field">
      <v-icon size="16">mdi-magnify</v-icon>
      <input
        v-model="search"
        type="search"
        :placeholder="t('nextDiscovery.search')"
        :aria-label="t('nextDiscovery.search')"
      />
    </label>
    <label class="sort">
      {{ t('nextAccess.keys.sort') }}
      <select v-model="order" class="select">
        <option v-for="id in ORDERS" :key="id" :value="id">{{ t(`nextDiscovery.orders.${id}`) }}</option>
      </select>
    </label>
  </div>
  <div class="box table-box">
    <table>
      <thead>
        <tr>
          <th>{{ t('nextDiscovery.host') }}</th>
          <th class="right">{{ t('nextDiscovery.seen') }}</th>
          <th>{{ t('nextDiscovery.lastRequest') }}</th>
          <th>{{ t('nextDiscovery.logged') }}</th>
          <th>{{ t('nextDiscovery.first') }}</th>
          <th>{{ t('nextDiscovery.last') }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <template v-for="entry in shown" :key="keyOf(entry)">
          <tr>
            <td>
              <b>{{ entry.host }}</b><span class="port">:{{ entry.port }}</span>
              <small>{{ [aliasOf(entry.host), entry.transport].filter(Boolean).join(' · ') }}</small>
            </td>
            <td class="right">{{ entry.seenCount.toLocaleString('en') }}</td>
            <td class="request">
              {{ entry.lastMethod }} <span>{{ entry.lastPath }}</span>
              <button
                v-if="headersOf(entry).length"
                type="button"
                class="link-button"
                :aria-expanded="openKey === keyOf(entry)"
                @click="toggle(entry)"
              >
                {{ t('nextDiscovery.headers', { count: headersOf(entry).length }, headersOf(entry).length) }}
              </button>
              <template v-else-if="!entry.lastMethod && !entry.lastPath">–</template>
            </td>
            <td :title="t('forwardProxy.discoveryCapturedTooltip')">
              {{
                t(entry.lastCaptured ? 'common.yes' : entry.intercepted ? 'nextDiscovery.onlyIntercepted' : 'common.no')
              }}
            </td>
            <td>{{ dateTime(entry.firstSeenAt) }}</td>
            <td>{{ dateTime(entry.lastSeenAt) }}</td>
            <td class="buttons">
              <span v-if="isIntercepted(entry.host)" class="done">{{
                t(config?.enabled ? 'nextDiscovery.intercepted' : 'nextDiscovery.interceptOff')
              }}</span>
              <button
                v-else
                type="button"
                class="button"
                :disabled="isBusy || isLoading"
                @click="intercept(entry.host)"
              >
                {{ t('nextDiscovery.intercept') }}
              </button>
            </td>
          </tr>
          <tr v-if="openKey === keyOf(entry)" class="detail">
            <td colspan="7">
              <HeaderList :headers="entry.lastRequestHeaders" :raw="entry.lastRequestHeadersRaw" />
            </td>
          </tr>
        </template>
        <tr v-if="!shown.length">
          <td colspan="7" class="empty">{{ emptyText }}</td>
        </tr>
      </tbody>
    </table>
  </div>
  <ConfirmDialog
    v-model="asksClear"
    :title="t('nextDiscovery.clearTitle')"
    :text="t('nextDiscovery.clearText')"
    :action="t('nextDiscovery.clear')"
    danger
    @confirm="clear"
  />
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type ForwardProxyConfig, type ForwardProxyDiscoveryEntry } from '../services/api'
import ConfirmDialog from './ConfirmDialog.vue'
import ToggleSwitch from './form/ToggleSwitch.vue'
import HeaderList from './HeaderList.vue'
import PageHeader from './PageHeader.vue'
import { dateTime } from './time'
import { errorText, useAction } from './useAction'

const ORDERS = ['last', 'first', 'seen', 'host'] as const

const { t } = useI18n()
const { isBusy, run } = useAction()

const config = ref<ForwardProxyConfig | null>(null)
const entries = ref<ForwardProxyDiscoveryEntry[]>([])
const isOn = ref(false)
const isLoading = ref(false)
const loadError = ref('')

const load = async () => {
  isLoading.value = true
  try {
    const [proxy, discovery] = await Promise.all([api.getForwardProxyConfig(), api.getForwardProxyDiscovery()])
    config.value = proxy
    entries.value = discovery.entries ?? []
    isOn.value = discovery.discoveryEnabled
    loadError.value = ''
  } catch (error) {
    loadError.value = errorText(error)
  } finally {
    isLoading.value = false
  }
}
onMounted(load)

const setOn = (on: boolean) =>
  run(async () => {
    config.value = await api.updateForwardProxyConfig({ discoveryEnabled: on })
    isOn.value = config.value.discoveryEnabled
  })
const asksClear = ref(false)
const clear = () => {
  asksClear.value = false
  return run(async () => {
    entries.value = (await api.clearForwardProxyDiscovery()).entries ?? []
  })
}

const nameOf = (host: string) => host.trim().toLowerCase()
const aliasOf = (host: string) => config.value?.domainAliases?.[nameOf(host)]
const isIntercepted = (host: string) =>
  !!config.value?.interceptDomains?.some(domain => nameOf(domain) === nameOf(host))
const intercept = (host: string) =>
  run(async () => {
    // Settings can have changed the list since this page was opened.
    const { interceptDomains, enabled } = await api.getForwardProxyConfig()
    const domains = new Set([...(interceptDomains ?? []), host])
    config.value = await api.updateForwardProxyConfig({
      enabled,
      interceptDomains: [...domains].sort((a, b) => a.localeCompare(b))
    })
    return t('nextDiscovery.interceptDone', { host })
  })

const search = ref('')
const order = ref<(typeof ORDERS)[number]>('last')
const shown = computed(() => {
  const words = search.value.trim().toLowerCase()
  return entries.value
    .filter(({ host, lastPath }) => [host, aliasOf(host), lastPath].some(text => text?.toLowerCase().includes(words)))
    .sort((a, b) => {
      if (order.value === 'host') return a.host.localeCompare(b.host)
      if (order.value === 'seen') return b.seenCount - a.seenCount
      const field = order.value === 'first' ? 'firstSeenAt' : 'lastSeenAt'
      return Date.parse(b[field]) - Date.parse(a[field])
    })
})
const emptyText = computed(() => {
  if (!config.value) return loadError.value ? '' : t('common.loading')
  return t(entries.value.length ? 'nextDiscovery.noMatch' : 'nextDiscovery.none')
})

const keyOf = ({ host, port }: ForwardProxyDiscoveryEntry) => `${host}:${port}`
const headersOf = ({ lastRequestHeaders }: ForwardProxyDiscoveryEntry) => Object.keys(lastRequestHeaders ?? {})
const openKey = ref<string | null>(null)
const toggle = (entry: ForwardProxyDiscoveryEntry) => {
  openKey.value = openKey.value === keyOf(entry) ? null : keyOf(entry)
}
</script>

<style scoped>
.switch {
  padding: 12px 16px;
}

.switch p {
  margin: 6px 0 0;
  color: var(--soft);
}

.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 16px 0 10px;
}

.sort {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
  color: var(--soft);
}

td {
  white-space: nowrap;
}

.port,
.done {
  color: var(--soft);
}

td.request {
  min-width: 200px;
  white-space: normal;
}

.request span {
  color: var(--soft);
  overflow-wrap: anywhere;
}

.request .link-button {
  margin-left: 6px;
}

tr.detail td {
  padding: 12px 16px;
  background: var(--bg);
  white-space: normal;
}
</style>
