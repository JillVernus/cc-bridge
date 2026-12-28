<template>
  <section aria-labelledby="reserve">
    <div class="heading">
      <h2 id="reserve">
        {{ t('nextChannels.reserve') }}<span class="count">{{ channels.length }}</span>
      </h2>
      <span>{{ t('nextChannels.reserveHint') }}</span>
    </div>
    <template v-if="channels.length">
      <div class="controls">
        <label class="search-field">
          <v-icon size="18">mdi-magnify</v-icon>
          <input
            v-model="search"
            type="search"
            :aria-label="t('nextChannels.searchReserve')"
            :placeholder="t('nextChannels.searchReserve')"
          />
        </label>
        <SegmentedButtons
          v-if="types.length > 2"
          v-model="type"
          class="types"
          :label="t('nextChannels.type')"
          :options="types"
        />
        <label class="sort">
          {{ t('nextChannels.sortBy') }}
          <select v-model="sort" class="select">
            <option value="name">{{ t('nextChannels.sorts.name') }}</option>
            <option value="recent">{{ t('nextChannels.sorts.recent') }}</option>
            <option value="oldest">{{ t('nextChannels.sorts.oldest') }}</option>
          </select>
        </label>
      </div>
      <ul v-if="shown.length" class="box">
        <li v-for="{ channel, used } in shown" :key="channel.id || channel.index">
          <button
            type="button"
            class="name"
            :title="t('nextChannels.editTitle', { name: channel.name })"
            @click="emit('edit', channel)"
          >
            <v-icon size="15" :icon="serviceIcon(channel.serviceType)" />
            <span>{{ channel.name }}</span>
          </button>
          <small :title="used ? t('nextChannels.lastUsed', { time: dateTime(used) }) : undefined">{{
            ago(used)
          }}</small>
          <button
            type="button"
            class="button"
            :aria-label="t('nextChannels.enableName', { name: channel.name })"
            @click="emit('enable', channel)"
          >
            {{ t('nextChannels.enable') }}
          </button>
          <v-menu location="bottom end">
            <template #activator="{ props: menu }">
              <button
                v-bind="menu"
                type="button"
                class="icon-button"
                :aria-label="t('nextChannels.moreFor', { name: channel.name })"
              >
                <v-icon size="18">mdi-dots-vertical</v-icon>
              </button>
            </template>
            <v-list density="compact">
              <v-list-item prepend-icon="mdi-pencil-outline" :title="t('common.edit')" @click="emit('edit', channel)" />
              <v-list-item
                v-if="channel.serviceType === 'openai-oauth'"
                prepend-icon="mdi-shield-account-outline"
                :title="t('nextChannels.accountStatus')"
                @click="emit('account', channel)"
              />
              <v-list-item
                prepend-icon="mdi-delete-outline"
                base-color="error"
                :title="t('common.delete')"
                @click="emit('delete', channel)"
              />
            </v-list>
          </v-menu>
        </li>
      </ul>
      <p v-else class="box none">{{ t('nextChannels.noMatch') }}</p>
    </template>
    <p v-else class="box none">{{ t('nextChannels.reserveEmpty') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Channel, ChannelMetrics } from '../../services/api'
import SegmentedButtons from '../SegmentedButtons.vue'
import { ago, dateTime } from '../time'
import { serviceIcon } from './serviceTypes'

const props = defineProps<{ channels: Channel[]; metricsOf: (channel: Channel) => ChannelMetrics | undefined }>()
const emit = defineEmits<{
  enable: [channel: Channel]
  edit: [channel: Channel]
  account: [channel: Channel]
  delete: [channel: Channel]
}>()

const { t } = useI18n()

const search = ref('')
const sort = ref<'name' | 'recent' | 'oldest'>('name')

const chosenType = ref('all')
const types = computed(() => {
  const count = (type: string) => props.channels.filter(({ serviceType }) => serviceType === type).length
  const used = [...new Set(props.channels.map(({ serviceType }) => serviceType))]
  return [
    { value: 'all', label: t('nextChannels.allTypes'), count: props.channels.length },
    ...used.map(value => ({ value: value as string, label: t(`nextChannels.types.${value}`), count: count(value) }))
  ]
})
// The last channel of a type can leave the list.
const type = computed({
  get: () => (types.value.some(({ value }) => value === chosenType.value) ? chosenType.value : 'all'),
  set: value => (chosenType.value = value)
})

const lastUse = (metrics?: ChannelMetrics) =>
  [metrics?.lastSuccessAt, metrics?.lastFailureAt, metrics?.recentCalls?.slice(-1)[0]?.timestamp]
    .filter(time => time !== undefined && Date.parse(time) > 0)
    .sort((a, b) => Date.parse(b!) - Date.parse(a!))[0]

const shown = computed(() => {
  const text = search.value.trim().toLowerCase()
  const entries = props.channels
    .filter(({ name, serviceType }) => {
      return (type.value === 'all' || serviceType === type.value) && name.toLowerCase().includes(text)
    })
    .map(channel => ({ channel, used: lastUse(props.metricsOf(channel)) }))
  if (sort.value === 'name') return entries // they come in this order
  const age = ({ used }: { used?: string }) => (used ? Date.parse(used) : 0)
  const direction = sort.value === 'recent' ? -1 : 1
  return entries.sort((a, b) => (age(a) - age(b)) * direction)
})
</script>

<style scoped>
.controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.types {
  max-width: 100%;
  overflow-x: auto;
}

.sort {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
  color: var(--soft);
  white-space: nowrap;
}

ul {
  margin: 0;
  padding: 4px 14px;
  columns: 3 300px;
  column-gap: 28px;
  column-rule: 1px solid var(--line);
  list-style: none;
}

li {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 36px;
  break-inside: avoid;
}

.name {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 9px;
  min-width: 0;
  height: 100%;
  text-align: left;
}

.name:hover span {
  text-decoration: underline;
}

.name span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.name .v-icon {
  flex: none;
  color: var(--soft);
}

small {
  color: var(--faint);
  font-size: 12px;
  white-space: nowrap;
}

li .button {
  height: 26px;
  padding: 0 9px;
  color: var(--text);
  font-size: 13px;
}

li .button:hover {
  border-color: var(--brand);
  background: var(--brand);
  color: var(--brand-ink);
}

li .icon-button {
  width: 26px;
  height: 26px;
}

.none {
  margin: 0;
  padding: 26px;
  color: var(--soft);
  text-align: center;
}

@media (max-width: 760px) {
  ul {
    padding: 0 12px;
    columns: 1;
  }

  li {
    height: 48px;
  }

  li + li {
    border-top: 1px solid var(--line);
  }

  li .button {
    height: 36px;
  }

  li .icon-button {
    width: 38px;
    height: 38px;
  }

  .controls .search-field {
    flex: 1 0 100%;
  }

  .sort {
    margin-left: 0;
  }
}
</style>
