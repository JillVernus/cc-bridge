<template>
  <v-tooltip :text="t('requestLog.filterByChannel')" location="top">
    <template v-slot:activator="{ props: tooltip }">
      <span v-bind="tooltip" class="channel-filter-tooltip-wrapper" @click.stop>
        <v-menu v-model="menuOpen" :close-on-content-click="false" location="bottom start">
          <template v-slot:activator="{ props: menu }">
            <v-btn
              v-bind="menu"
              icon
              variant="text"
              size="x-small"
              class="channel-filter-btn"
              :color="requests.channelFilter ? 'primary' : undefined"
              :aria-label="t('requestLog.filterByChannel')"
            >
              <v-icon size="16">{{ requests.channelFilter ? 'mdi-filter' : 'mdi-filter-outline' }}</v-icon>
            </v-btn>
          </template>
          <div class="channel-filter-menu" @click.stop>
            <v-autocomplete
              :model-value="requests.channelFilter"
              :items="options"
              item-title="label"
              item-value="value"
              :label="t('requestLog.filterByChannel')"
              density="compact"
              variant="outlined"
              clearable
              hide-details
              autofocus
              class="channel-filter-select"
              @update:model-value="choose"
            >
              <template v-slot:prepend-inner>
                <v-icon size="18">mdi-filter-outline</v-icon>
              </template>
            </v-autocomplete>
          </div>
        </v-menu>
      </span>
    </template>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLogs } from '../../composables/useRequestLogs'
import { displaySubscriptionAccount, getForwardProxyDomainAlias } from '../../composables/useSubscriptionAccounts'

const props = defineProps<{ requests: RequestLogs }>()

const { t } = useI18n()

const menuOpen = ref(false)
const options = computed(() => [
  { label: t('requestLog.allChannels'), value: null },
  ...props.requests.channels.map(channel => ({
    label: getForwardProxyDomainAlias(channel) || displaySubscriptionAccount(channel),
    value: channel
  }))
])
const choose = (channel: string | null) => {
  menuOpen.value = false
  props.requests.filterByChannel(channel)
}
</script>

<style scoped>
.channel-filter-tooltip-wrapper {
  display: inline-flex;
  align-items: center;
  flex: 0 0 auto;
}

.channel-filter-btn {
  width: 24px !important;
  height: 24px !important;
  margin-left: 2px;
}

.channel-filter-menu {
  width: min(320px, calc(100vw - 32px));
  padding: 8px;
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-theme-on-surface), 0.16);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.18);
}

.channel-filter-select {
  width: 100%;
}
</style>
