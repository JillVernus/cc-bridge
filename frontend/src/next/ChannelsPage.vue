<template>
  <PageHeader :title="t('next.channelsOf', { name })">
    <label class="strategy">
      {{ t('next.strategy') }}
      <select
        class="select"
        :value="currentChannels.loadBalance"
        @change="setLoadBalance(($event.target as HTMLSelectElement).value)"
      >
        <option value="failover">{{ t('loadBalance.failover') }}</option>
        <option value="round-robin">{{ t('loadBalance.roundRobin') }}</option>
        <option value="random">{{ t('loadBalance.random') }}</option>
      </select>
    </label>
    <button type="button" class="button primary" @click="openForm(null)">
      <v-icon size="18">mdi-plus</v-icon>
      {{ t('actions.addChannel') }}
    </button>
  </PageHeader>

  <ChannelOrchestration
    v-if="currentChannels.channels?.length"
    ref="orchestration"
    :channels="currentChannels.channels"
    :current-channel-index="currentChannels.current"
    :channel-type="pool"
    @edit="openForm"
    @delete="askDelete"
    @refresh="refresh"
    @error="showToast($event, 'error')"
    @success="showToast($event)"
  />
  <p v-else class="empty">{{ t('channel.noChannelsDesc') }}</p>

  <AddChannelModal
    v-model:show="showForm"
    :channel="editing"
    :channel-type="pool"
    :all-channels="channelsByPool.messages.channels"
    :responses-channels="channelsByPool.responses.channels"
    :saving="isSaving"
    @save="save"
  />

  <v-dialog v-model="showDelete" max-width="420">
    <v-card :title="t('confirm.deleteChannel')" :text="t('channel.deleteConfirm')">
      <v-card-actions>
        <v-spacer />
        <v-btn :disabled="isDeleting" @click="closeDelete">{{ t('common.cancel') }}</v-btn>
        <v-btn color="error" variant="flat" :loading="isDeleting" @click="confirmDelete">
          {{ t('common.delete') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import AddChannelModal from '../components/AddChannelModal.vue'
import ChannelOrchestration from '../components/ChannelOrchestration.vue'
import { useChannelDialogs } from '../composables/useChannelDialogs'
import { useChannelRefresh } from '../composables/useChannelRefresh'
import { useChannels } from '../composables/useChannels'
import { showToast } from '../composables/useToasts'
import type { ChannelPool } from '../services/api'
import PageHeader from './PageHeader.vue'

const props = defineProps<{ pool: ChannelPool; name: string; isSignedIn: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()

const { t } = useI18n()
const pool = toRef(props, 'pool')

const channels = useChannels({
  pool: computed<ChannelPool | null>(() => props.pool),
  notify: showToast,
  onError: error => emit('error', error)
})
const { channelsByPool, currentPool, currentChannels, isSaving, refresh, setLoadBalance } = channels
const { showForm, editing, openForm, save, showDelete, isDeleting, askDelete, closeDelete, confirmDelete } =
  useChannelDialogs({ currentPool, channels, isSignedIn: toRef(props, 'isSignedIn') })

const orchestration = ref<InstanceType<typeof ChannelOrchestration> | null>(null)
useChannelRefresh({
  pool,
  enabled: toRef(props, 'isSignedIn'),
  refreshChannels: refresh,
  refreshMetrics: async () => {
    if (orchestration.value)
      await Promise.all([orchestration.value.refreshMetrics(), orchestration.value.fetchOAuthQuotas()])
  }
})
</script>

<style scoped>
.strategy {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--soft);
}

.empty {
  padding: 34px;
  border: 1px solid var(--line);
  border-radius: 4px;
  background: var(--panel);
  color: var(--soft);
  text-align: center;
}
</style>
