<template>
  <PageHeader :title="t('next.settings')" />
  <p class="hint">{{ t('next.settingsHint') }}</p>
  <ul class="settings">
    <li v-for="id in [...Object.keys(dialogs), 'backups']" :key="id">
      <button type="button" @click="open = id">
        <span class="name">{{ t(`next.${id}`) }}</span>
        <span class="about">{{ t(`next.${id}Hint`) }}</span>
        <v-icon size="18">mdi-chevron-right</v-icon>
      </button>
    </li>
  </ul>

  <component
    :is="dialog"
    v-for="(dialog, id) in dialogs"
    :key="id"
    :model-value="open === id"
    @update:model-value="open = $event ? id : null"
  />
  <BackupRestoreDialog
    :model-value="open === 'backups'"
    @update:model-value="open = $event ? 'backups' : null"
    @notify="showToast"
  />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BackupRestoreDialog from '../components/BackupRestoreDialog.vue'
import DebugLogSettings from '../components/DebugLogSettings.vue'
import FailoverSettings from '../components/FailoverSettings.vue'
import ForwardProxySettings from '../components/ForwardProxySettings.vue'
import InvoiceSettings from '../components/InvoiceSettings.vue'
import ModelAliasSettings from '../components/ModelAliasSettings.vue'
import OutboundHeaderSettings from '../components/OutboundHeaderSettings.vue'
import PricingSettings from '../components/PricingSettings.vue'
import RateLimitSettings from '../components/RateLimitSettings.vue'
import UserAgentSettings from '../components/UserAgentSettings.vue'
import { showToast } from '../composables/useToasts'
import PageHeader from './PageHeader.vue'

const { t } = useI18n()

const dialogs = {
  failover: FailoverSettings,
  limits: RateLimitSettings,
  prices: PricingSettings,
  aliases: ModelAliasSettings,
  agents: UserAgentSettings,
  headers: OutboundHeaderSettings,
  proxy: ForwardProxySettings,
  debug: DebugLogSettings,
  invoices: InvoiceSettings
}
const open = ref<string | null>(null)
</script>

<style scoped>
.hint {
  margin-bottom: 12px;
  color: var(--soft);
}

.settings {
  max-width: 920px;
  border: 1px solid var(--line);
  border-radius: 4px;
  background: var(--panel);
  list-style: none;
}

li + li {
  border-top: 1px solid var(--line);
}

button {
  display: grid;
  grid-template-columns: 180px minmax(0, 1fr) auto;
  align-items: center;
  gap: 2px 16px;
  width: 100%;
  min-height: 48px;
  padding: 10px 16px;
  text-align: left;
}

button:hover {
  background: var(--raise);
}

.name {
  font-weight: 600;
}

.about {
  color: var(--soft);
}

@media (max-width: 760px) {
  button {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .about {
    grid-row: 2;
  }

  .v-icon {
    grid-row: 1 / 3;
    grid-column: 2;
  }
}
</style>
