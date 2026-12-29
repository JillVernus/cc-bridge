<template>
  <div class="log">
    <div class="waiting">
      <button v-if="requests.waitingRows.length > 0" type="button" class="button primary" @click="emit('showWaiting')">
        {{ t('nextLogs.showNew', { count: requests.waitingRows.length }, requests.waitingRows.length) }}
      </button>
    </div>
    <table :aria-busy="requests.loading" :class="{ stale: requests.loading }">
      <thead>
        <tr>
          <th v-for="{ id, isNumber } in columns" :key="id" scope="col" :class="[id, { number: isNumber }]">
            {{ t(`nextLogs.columns.${id}`) }}
          </th>
        </tr>
      </thead>
      <TransitionGroup tag="tbody" :name="requests.newIds.size > 0 ? 'glide' : 'still'">
        <template v-for="item in requests.hasFailed ? [] : requests.logs" :key="item.id">
          <LogRow
            :item="item"
            :columns="columns"
            :names="names"
            :open="item.id === openId"
            :with-date="withDate"
            @toggle="openId = item.id === openId ? null : item.id"
          />
          <LogDetail
            v-if="item.id === openId"
            :key="`${item.id} detail`"
            :item="item"
            :column-count="columns.length"
            :names="names"
            @open-request="emit('openRequest', item)"
            @edit-alias="emit('editAlias', $event)"
          />
        </template>
        <tr v-if="requests.hasFailed || requests.logs.length === 0" key="none" class="none">
          <td :colspan="columns.length">
            <template v-if="requests.loading">{{ t('nextLogs.loading') }}</template>
            <template v-else-if="requests.hasFailed">
              {{ t('nextLogs.loadFailed') }}
              <button type="button" class="link-button" @click="requests.refresh">{{ t('nextSettings.retry') }}</button>
            </template>
            <template v-else-if="isFiltered">
              {{ t('nextLogs.noMatch') }}
              <button type="button" class="link-button" @click="requests.clearFilters">
                {{ t('nextLogs.clearFilters') }}
              </button>
            </template>
            <template v-else>{{ t('nextLogs.noRequests') }}</template>
          </td>
        </tr>
      </TransitionGroup>
    </table>
    <div v-if="requests.logs.length > 0 && !requests.hasFailed" class="pages">
      <span>{{ t('nextLogs.shownOf', shown) }}</span>
      <button
        type="button"
        class="icon-button"
        :disabled="requests.offset === 0"
        :aria-label="t('requestLog.prevPage')"
        @click="requests.previousPage"
      >
        <v-icon size="20">mdi-chevron-left</v-icon>
      </button>
      <button
        type="button"
        class="icon-button"
        :disabled="!requests.hasMore"
        :aria-label="t('requestLog.nextPage')"
        @click="requests.nextPage"
      >
        <v-icon size="20">mdi-chevron-right</v-icon>
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLogs } from '../../composables/useRequestLogs'
import type { RequestLog } from '../../services/api'
import type { LogNames } from '../../utils/requestLogDisplay'
import type { LogColumn } from './columns'
import LogDetail from './LogDetail.vue'
import LogRow from './LogRow.vue'

const props = defineProps<{ requests: RequestLogs; columns: LogColumn[]; names: LogNames; withDate: boolean }>()
const emit = defineEmits<{ openRequest: [item: RequestLog]; editAlias: [userId: string]; showWaiting: [] }>()
const openId = defineModel<string | null>('openId', { required: true })

const { t } = useI18n()

const isFiltered = computed(() => {
  const { channel, model, search, view } = props.requests.filters
  return !!(channel || model || search) || view !== 'all'
})
const shown = computed(() => {
  const { offset, logs, total, waitingRows } = props.requests
  const first = offset + waitingRows.length + 1
  return {
    first: first.toLocaleString('en'),
    last: (first + logs.length - 1).toLocaleString('en'),
    total: total.toLocaleString('en')
  }
})
</script>

<style scoped>
.log {
  container: log / inline-size;
}

.waiting {
  position: sticky;
  top: 54px;
  z-index: 6;
  height: 0;
  text-align: center;
}

.waiting .button {
  margin-top: 42px;
}

table {
  width: 100%;
  border-collapse: separate;
  border-spacing: 0;
  background: var(--panel);
  font-size: 13px;
  overflow-anchor: none;
}

.stale tbody {
  opacity: 0.45;
}

th {
  position: sticky;
  top: 54px;
  z-index: 4;
  height: 34px;
  padding: 0 8px;
  border: solid var(--line);
  border-width: 1px 0;
  background: var(--panel);
  color: var(--soft);
  font-weight: 500;
  text-align: left;
  white-space: nowrap;
}

th:first-child {
  padding-left: 14px;
}

th:last-child {
  padding-right: 14px;
}

.number {
  text-align: right;
}

.none td {
  padding: 34px;
  color: var(--soft);
  text-align: center;
}

.pages {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
  padding: 10px 2px;
  color: var(--soft);
}

.pages span {
  margin-right: auto;
}

.glide-move,
.glide-enter-active {
  transition:
    transform 0.42s cubic-bezier(0.22, 0.8, 0.3, 1),
    opacity 0.42s;
}

.glide-enter-from {
  opacity: 0;
  transform: translateY(-42px);
}

/* A narrow table leaves out the less important columns. */
@container log (max-width: 1380px) {
  :deep(.session) {
    display: none;
  }
}

@container log (max-width: 1260px) {
  :deep(.apiKey) {
    display: none;
  }
}

@container log (max-width: 1120px) {
  :deep(.client) {
    display: none;
  }
}

@container log (max-width: 1024px) {
  :deep(.speed) {
    display: none;
  }
}

@container log (max-width: 940px) {
  :deep(.firstToken) {
    display: none;
  }
}

@media (max-width: 1100px) {
  th,
  .waiting {
    top: 0;
  }
}

@media (max-width: 900px) {
  table,
  tbody {
    display: block;
  }

  thead {
    display: none;
  }

  .none,
  .none td {
    display: block;
  }

  .waiting .button {
    margin-top: 10px;
  }
}
</style>
