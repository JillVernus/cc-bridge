<template>
  <div class="calls">
    <span class="blocks" role="img" :aria-label="summary">
      <i v-for="slot in SLOTS - shown.length" :key="`unused${slot}`" class="unused" />
      <v-tooltip v-for="(call, index) in shown" :key="index" location="top" :open-delay="120">
        <template #activator="{ props: tooltip }"><i v-bind="tooltip" :class="{ failed: !call.success }" /></template>
        <div v-for="line in describe(call)" :key="line">{{ line }}</div>
      </v-tooltip>
    </span>
    <span class="percent">{{ percent }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RecentCallStat } from '../../services/api'
import { dateTime } from '../time'

const SLOTS = 20

const props = defineProps<{ calls?: RecentCallStat[]; composite: boolean }>()

const { t } = useI18n()

const shown = computed(() => (props.calls ?? []).slice(-SLOTS))
const succeeded = computed(() => shown.value.filter(({ success }) => success).length)
const percent = computed(() =>
  shown.value.length ? `${Math.round((succeeded.value / shown.value.length) * 100)}%` : '–'
)
const summary = computed(() =>
  shown.value.length
    ? t('nextChannels.recentCalls', { count: succeeded.value, total: shown.value.length })
    : t('nextChannels.noCalls')
)
const describe = (call: RecentCallStat) =>
  [
    call.success
      ? t('nextChannels.callSucceeded')
      : call.statusCode
        ? t('nextChannels.callFailedWith', { status: call.statusCode })
        : t('nextChannels.callFailed'),
    dateTime(call.timestamp),
    call.model,
    props.composite ? call.routedChannelName || call.channelName : ''
  ].filter(line => !!line)
</script>

<style scoped>
.calls {
  display: flex;
  align-items: center;
  gap: 9px;
}

.blocks {
  display: flex;
}

/* The space between belongs to the blocks, so that the pointer always meets one. */
i {
  width: 7px;
  height: 14px;
  border-right: 2px solid transparent;
  background: var(--soft);
  background-clip: padding-box;
}

i:hover {
  background-color: var(--text);
}

.unused {
  background-color: var(--off);
  pointer-events: none;
}

.failed {
  background-color: var(--bad);
}

.percent {
  font: 13px var(--mono);
}

@media (max-width: 1330px) {
  i {
    width: 6px;
  }
}
</style>
