<template>
  <PageHeader :title="t('next.settings')" />
  <div class="layout">
    <nav :aria-label="t('next.settings')">
      <template v-for="group in settingsGroups" :key="group.id">
        <h2>{{ t(`nextSettings.groups.${group.id}`) }}</h2>
        <a
          v-for="id in group.parts"
          :key="id"
          :href="`#settings/${id}`"
          :aria-current="id === part ? 'page' : undefined"
        >
          {{ nameOf(id) }}<i v-if="states[id]?.isDirty" role="img" :aria-label="t('nextSettings.unsaved')" />
        </a>
      </template>
    </nav>
    <select class="select picker" :value="part" :aria-label="t('next.settings')" @change="open($event)">
      <optgroup v-for="group in settingsGroups" :key="group.id" :label="t(`nextSettings.groups.${group.id}`)">
        <option v-for="id in group.parts" :key="id" :value="id">
          {{ nameOf(id) }}{{ states[id]?.isDirty ? ` (${t('nextSettings.unsaved')})` : '' }}
        </option>
      </optgroup>
    </select>

    <!-- What is typed during a save would be lost. -->
    <div class="part" :inert="state?.isDirty && state.isBusy">
      <h2>{{ nameOf(part) }}</h2>
      <p>{{ t(`nextSettings.parts.${part}.about`) }}</p>
      <div v-if="state?.loadError" class="failed">
        <span class="problem">{{ state.loadError }}</span>
        <button type="button" class="button" @click="state.load">{{ t('nextSettings.retry') }}</button>
      </div>
      <!-- Parts stay alive, so that unsaved changes are still there after a look at another part. -->
      <KeepAlive>
        <component :is="PARTS[part]" :key="part" />
      </KeepAlive>
    </div>
  </div>

  <div v-if="state?.isDirty" class="save-bar" role="region" :aria-label="t('nextSettings.unsaved')">
    <span v-if="state.problem" class="problem">{{ state.problem }}</span>
    <span v-else>{{ t('nextSettings.unsavedIn', { name: nameOf(part) }) }}</span>
    <button type="button" class="button" :disabled="state.isBusy" @click="state.discard">
      {{ t('nextSettings.discard') }}
    </button>
    <button type="button" class="button primary" :disabled="state.isBusy || !!state.problem" @click="state.save">
      {{ t('nextForm.save') }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, provide, shallowReactive, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import PageHeader from './PageHeader.vue'
import AgentSettings from './settings/AgentSettings.vue'
import AliasSettings from './settings/AliasSettings.vue'
import BackupSettings from './settings/BackupSettings.vue'
import DebugSettings from './settings/DebugSettings.vue'
import FailoverSettings from './settings/FailoverSettings.vue'
import HeaderSettings from './settings/HeaderSettings.vue'
import InvoiceSettings from './settings/InvoiceSettings.vue'
import LimitSettings from './settings/LimitSettings.vue'
import PriceSettings from './settings/PriceSettings.vue'
import ProxySettings from './settings/ProxySettings.vue'
import { settingsGroups, type SettingsPart } from './settings/settingsGroups'
import { forgetSettingsKey, settingsStateKey, type SettingsState } from './settings/useSettings'

const PARTS: Record<SettingsPart, Component> = {
  failover: FailoverSettings,
  limits: LimitSettings,
  agents: AgentSettings,
  headers: HeaderSettings,
  prices: PriceSettings,
  aliases: AliasSettings,
  debug: DebugSettings,
  proxy: ProxySettings,
  invoices: InvoiceSettings,
  backups: BackupSettings
}

const props = defineProps<{ part: SettingsPart }>()

const { t } = useI18n()
const nameOf = (part: SettingsPart) => t(`nextSettings.parts.${part}.name`)

const states = shallowReactive<Partial<Record<SettingsPart, SettingsState>>>({})
provide(settingsStateKey, (part, state) => (states[part] = state))
provide(forgetSettingsKey, () =>
  Object.entries(states).forEach(([part, { forget }]) => {
    if (part !== props.part) forget()
  })
)
const state = computed(() => states[props.part])

const open = (event: Event) => {
  window.location.hash = `#settings/${(event.target as HTMLSelectElement).value}`
}
</script>

<style scoped>
.layout {
  display: grid;
  grid-template-columns: 176px minmax(0, 1fr);
  align-items: start;
  gap: 28px;
  margin-top: 8px;
}

nav {
  position: sticky;
  top: 14px;
}

nav h2 {
  margin: 14px 10px 3px;
  color: var(--faint);
  font-size: 12px;
  font-weight: 500;
}

nav h2:first-child {
  margin-top: 0;
}

a {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 32px;
  padding: 0 10px;
  border-radius: 3px;
  color: var(--soft);
}

a:hover {
  background: var(--panel);
  color: var(--text);
}

a[aria-current] {
  background: var(--raise);
  color: var(--text);
  font-weight: 600;
}

i {
  width: 7px;
  height: 7px;
  background: var(--warn);
}

.picker {
  display: none;
}

.part {
  max-width: 920px;
  padding-bottom: 80px;
}

.part > h2 {
  margin: 0 0 2px;
  font-size: 18px;
  font-weight: 650;
}

.part > p {
  max-width: 72ch;
  margin: 0 0 16px;
  color: var(--soft);
}

.failed {
  display: flex;
  align-items: center;
  gap: 12px;
}

.save-bar {
  position: fixed;
  bottom: 18px;
  left: calc(50% + 100px);
  z-index: 900;
  display: flex;
  align-items: center;
  gap: 12px;
  max-width: calc(100vw - 24px);
  padding: 10px 14px;
  border: 2px solid var(--text);
  background: var(--panel);
  box-shadow: 5px 5px 0 var(--shadow);
  transform: translateX(-50%);
}

:global([data-theme='new'] .v-application:has(.save-bar) .toasts) {
  bottom: 88px;
}

@media (max-width: 1100px) {
  .save-bar {
    left: 50%;
  }
}

@media (max-width: 900px) {
  .layout {
    grid-template-columns: minmax(0, 1fr);
    gap: 14px;
  }

  nav {
    display: none;
  }

  .picker {
    display: block;
    width: 100%;
  }
}

@media (max-width: 760px) {
  .save-bar {
    right: 0;
    bottom: 0;
    left: 0;
    max-width: none;
    border-width: 2px 0 0;
    box-shadow: none;
    transform: none;
  }

  .save-bar span {
    flex: 1;
  }
}
</style>
