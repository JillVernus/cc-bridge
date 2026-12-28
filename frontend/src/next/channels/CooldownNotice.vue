<template>
  <section class="notice" aria-labelledby="cooldowns">
    <h2 id="cooldowns">{{ t('nextChannels.avoiding', { count: entries.length }, entries.length) }}</h2>
    <p>{{ t('nextChannels.avoidingHint') }}</p>
    <ul>
      <li v-for="entry in entries" :key="`${entry.channelId}:${entry.model}`">
        <span>{{ nameOf(entry.channelId) }}</span>
        <code>{{ entry.model }}</code>
        <span class="left">{{
          t('orchestration.modelCooldownRemaining', { time: timeLeft(Date.parse(entry.until) - now) })
        }}</span>
        <button
          type="button"
          class="link-button"
          :disabled="busy"
          @click="emit('resume', entry.channelId, entry.model)"
        >
          {{ t('orchestration.modelCooldownResume') }}
        </button>
      </li>
    </ul>
    <button v-if="entries.length > 1" type="button" class="link-button" :disabled="busy" @click="emit('resume')">
      {{ t('orchestration.modelCooldownClearAll') }}
    </button>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Channel, ModelCooldownEntry } from '../../services/api'
import { timeLeft } from '../time'

const props = defineProps<{ entries: ModelCooldownEntry[]; channels: Channel[]; now: number; busy: boolean }>()
const emit = defineEmits<{ resume: [channelId?: string, model?: string] }>()

const { t } = useI18n()

const nameOf = (id: string) => props.channels.find(channel => channel.id === id)?.name ?? id
</script>

<style scoped>
.notice {
  margin-bottom: 16px;
  padding: 10px 14px;
  border: 1px solid var(--line);
  border-left: 4px solid var(--warn);
  background: var(--panel);
}

h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 650;
}

p {
  max-width: 80ch;
  margin: 2px 0 8px;
  color: var(--soft);
}

ul {
  max-width: 700px;
  margin: 0;
  padding: 0;
  list-style: none;
}

li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) 100px auto;
  gap: 2px 12px;
  align-items: center;
  min-height: 32px;
  border-top: 1px solid var(--line);
}

li > * {
  overflow-wrap: anywhere;
}

code {
  font: 13px var(--mono);
}

.left {
  color: var(--soft);
}

@media (max-width: 760px) {
  li {
    grid-template-columns: minmax(0, 1fr) auto;
    padding: 7px 0;
  }
}
</style>
