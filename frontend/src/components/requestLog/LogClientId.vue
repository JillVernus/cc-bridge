<template>
  <span class="client-id-with-transport">
    <v-chip v-if="sessionCheck" size="x-small" variant="flat" color="info" class="session-check-chip">
      <v-icon start size="12">mdi-shield-search</v-icon>
      {{ t(`requestLog.sessionCheck.${sessionCheck}`) }}
    </v-chip>
    <span
      v-else
      class="text-caption mono-text id-cell"
      :class="{ 'clickable-id': canEditAlias }"
      @click.stop="canEditAlias && emit('editAlias', item.clientId!)"
    >
      {{ alias || shortenUserId(item.clientId) }}
    </span>
    <v-tooltip v-if="transport" location="top">
      <template v-slot:activator="{ props: tooltip }">
        <v-icon v-bind="tooltip" class="transport-icon" :color="transport.color" size="13" @click.stop>
          {{ transport.icon }}
        </v-icon>
      </template>
      <span>{{ transport.label }}</span>
    </v-tooltip>
    <v-icon v-for="{ icon, color } in marks" :key="icon" class="transport-icon" :color="color" size="13" @click.stop>
      {{ icon }}
    </v-icon>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { sessionCheckKind } from '../../utils/checkedSessions'
import {
  continueThinkingMark,
  degradeCheckMark,
  shortenUserId,
  transportMark,
  type LogMark
} from '../../utils/requestLogDisplay'

const props = defineProps<{ item: RequestLog; alias?: string; canEditAlias: boolean }>()
const emit = defineEmits<{ editAlias: [userId: string] }>()

const { t } = useI18n()

const sessionCheck = computed(() => sessionCheckKind(props.item))
const transport = computed(() => transportMark(props.item))
const marks = computed(() =>
  [continueThinkingMark(props.item), degradeCheckMark(props.item)].filter((mark): mark is LogMark => !!mark?.icon)
)
</script>

<style scoped src="./shared.css"></style>

<style scoped>
.client-id-with-transport {
  display: inline-flex;
  align-items: center;
  min-width: 0;
  max-width: 240px;
  vertical-align: middle;
}

.client-id-with-transport .id-cell {
  min-width: 0;
}

.transport-icon {
  flex: 0 0 auto;
  margin-left: 3px;
  opacity: 0.9;
}

.session-check-chip {
  flex-shrink: 0;
}
</style>
