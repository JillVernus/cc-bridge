<template>
  <template v-if="draft">
    <div class="box fields">
      <FormField :label="t('nextSettings.debug.bodies')" :hint="t('nextSettings.debug.bodiesHint')">
        <ToggleSwitch v-model="draft.enabled" :label="t('nextSettings.debug.bodiesOn')" />
      </FormField>
      <FormField :label="t('nextSettings.debug.full')" :hint="t('nextSettings.debug.fullHint')">
        <DurationInput v-model="draft.fullRetentionHours" :label="t('nextSettings.debug.full')" />
      </FormField>
      <FormField :label="t('nextSettings.debug.headers')">
        <DurationInput
          v-if="!draft.headerRetentionForever"
          v-model="draft.headerRetentionHours"
          :label="t('nextSettings.debug.headers')"
        />
        <ToggleSwitch v-model="draft.headerRetentionForever" :label="t('nextSettings.debug.forever')" />
      </FormField>
      <FormField :label="t('nextSettings.debug.largest')" :hint="t('nextSettings.debug.largestHint')">
        <label class="line">
          <input v-model.number="draft.maxBodyKB" class="input number" type="number" min="64" max="2048" step="64" />
          KB
        </label>
      </FormField>
    </div>

    <div class="heading">
      <h2>{{ t('nextSettings.debug.archive') }}</h2>
      {{ t('nextSettings.debug.archiveHint') }}
    </div>
    <div class="box fields">
      <FormField
        :label="t('nextSettings.debug.status')"
        :hint="info?.archiveConfigured ? undefined : t('nextSettings.debug.archiveSetUp')"
      >
        <span class="state" :class="archive.tone">{{ archive.text }}</span>
        <dl v-if="info?.archiveConfigured">
          <dt>{{ t('nextSettings.debug.waiting') }}</dt>
          <dd>{{ inventory.pendingText }}</dd>
          <dt>{{ t('nextSettings.debug.oldest') }}</dt>
          <dd>{{ inventory.oldestText }}</dd>
          <dt>{{ t('nextSettings.debug.lastSuccess') }}</dt>
          <dd>{{ timeText(info.archiveLastSuccessAt) }}</dd>
          <template v-if="info.archiveLastErrorCategory">
            <dt>{{ t('nextSettings.debug.lastError') }}</dt>
            <dd class="problem">{{ info.archiveLastErrorCategory }}</dd>
          </template>
        </dl>
      </FormField>
      <template v-if="info?.archiveConfigured || draft.archiveUserIds.length || draft.archiveKeyIds.length">
        <FormField :label="t('nextSettings.debug.users')" :hint="t('nextSettings.debug.usersHint')">
          <span v-for="id in draft.archiveUserIds" :key="id" class="chip">
            {{ userName(id) }}
            <button
              type="button"
              :aria-label="t('nextForm.remove', { name: userName(id) })"
              @click="draft.archiveUserIds = draft.archiveUserIds.filter(other => other !== id)"
            >
              <v-icon size="14">mdi-close</v-icon>
            </button>
          </span>
          <select
            class="select"
            value=""
            :aria-label="t('nextSettings.debug.addUser')"
            @change="addUser($event.target as HTMLSelectElement)"
          >
            <option value="">{{ t('nextSettings.debug.addUser') }}</option>
            <option v-for="user in otherUsers" :key="user.id" :value="user.id">{{ user.username }}</option>
          </select>
        </FormField>
        <FormField :label="t('nextSettings.debug.keys')" :hint="t('nextSettings.debug.keysHint')">
          <ChipsInput
            v-model="draft.archiveKeyIds"
            :label="t('nextSettings.debug.keys')"
            :placeholder="t('nextSettings.debug.keysPlaceholder')"
            :suggestions="['0', ...keys.map(({ id }) => String(id))]"
          />
          <span v-if="keyNames" class="unit">{{ keyNames }}</span>
        </FormField>
      </template>
    </div>

    <div class="heading">
      <h2>{{ t('nextSettings.debug.remove') }}</h2>
      <template v-if="count !== null">{{
        t('nextSettings.debug.stored', { count: count.toLocaleString('en') })
      }}</template>
      {{ t('nextSettings.debug.removeHint') }}
    </div>
    <div class="box fields danger-zone">
      <FormField
        v-for="kind in ['headers', 'all'] as const"
        :key="kind"
        :label="t(`nextSettings.debug.purge.${kind}.name`)"
        :hint="t(`nextSettings.debug.purge.${kind}.hint`)"
      >
        <button type="button" class="button danger" :disabled="isBusy" @click="asks = kind">
          {{ t(`nextSettings.debug.purge.${kind}.action`) }}
        </button>
      </FormField>
    </div>
    <ConfirmDialog
      v-for="kind in ['headers', 'all'] as const"
      :key="kind"
      :model-value="asks === kind"
      :title="t(`nextSettings.debug.purge.${kind}.title`)"
      :text="t(`nextSettings.debug.purge.${kind}.text`)"
      :action="t(`nextSettings.debug.purge.${kind}.action`)"
      danger
      @update:model-value="asks = null"
      @confirm="purge(kind)"
    />
  </template>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, type APIKey, type DebugLogConfig, type PortalUser } from '../../services/api'
import {
  buildDebugLogConfigUpdatePayload,
  formatArchiveInventoryDisplay,
  parseArchiveApiKeyIds
} from '../../utils/debugLogArchive'
import ConfirmDialog from '../ConfirmDialog.vue'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import { dateTime } from '../time'
import DurationInput from './DurationInput.vue'
import { useSettings } from './useSettings'

const WEEK = 168

interface DebugDraft {
  enabled: boolean
  fullRetentionHours: number | ''
  headerRetentionHours: number | ''
  headerRetentionForever: boolean
  maxBodyKB: number | ''
  archiveUserIds: string[]
  archiveKeyIds: string[]
}

const { t } = useI18n()

const info = ref<DebugLogConfig | null>(null) // with what cannot be changed here
const users = ref<PortalUser[]>([])
const keys = ref<APIKey[]>([])
const count = ref<number | null>(null)

const toDraft = (config: DebugLogConfig): DebugDraft => {
  const forever = !!config.headerRetentionForever || config.headerRetentionHours === 0
  return {
    enabled: config.enabled,
    fullRetentionHours: config.fullRetentionHours,
    headerRetentionHours: forever ? Math.max(config.fullRetentionHours, WEEK) : config.headerRetentionHours,
    headerRetentionForever: forever,
    maxBodyKB: Math.round(config.maxBodySize / 1024),
    archiveUserIds: config.archiveUserIds ?? [],
    archiveKeyIds: (config.archiveApiKeyIds ?? []).map(String)
  }
}
const receive = (config: DebugLogConfig) => {
  info.value = config
  return toDraft(config)
}
const loadCount = async () => {
  count.value = (await api.getDebugLogStats().catch(() => null))?.count ?? null
}

const { draft, isBusy, keep, run } = useSettings<DebugDraft>('debug', {
  load: async () => {
    void loadCount()
    void api
      .listUsers()
      .then(list => (users.value = list))
      .catch(() => {})
    void api
      .getAPIKeys({ limit: 1000 })
      .then(list => (keys.value = list.keys ?? []))
      .catch(() => {})
    return receive(await api.getDebugLogConfig())
  },
  save: async value => {
    // Every change of the configuration makes a new revision, so only a change of these settings is a conflict.
    const current = await api.getDebugLogConfig()
    if (JSON.stringify(toDraft(current)) !== JSON.stringify(toDraft(info.value!))) return changedElsewhere(current)
    const built = buildDebugLogConfigUpdatePayload(
      {
        ...current,
        enabled: value.enabled,
        fullRetentionHours: Number(value.fullRetentionHours),
        headerRetentionHours: value.headerRetentionForever ? 0 : Number(value.headerRetentionHours),
        headerRetentionForever: value.headerRetentionForever,
        maxBodySize: Number(value.maxBodyKB) * 1024
      },
      value.archiveUserIds,
      value.archiveKeyIds
    )
    if (!built.ok) throw new Error(built.error)
    try {
      return receive(await api.updateDebugLogConfig(built.payload))
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) return changedElsewhere(await api.getDebugLogConfig())
      throw error
    }
  },
  problem: ({ fullRetentionHours: full, headerRetentionHours: headers, headerRetentionForever, ...value }) => {
    if (!Number.isInteger(full) || Number(full) < 1 || Number(full) > WEEK) return t('nextSettings.debug.wrongFull')
    if (!headerRetentionForever && (!Number.isInteger(headers) || Number(headers) < Number(full))) {
      return t('nextSettings.debug.wrongHeaders')
    }
    const size = Number(value.maxBodyKB)
    if (!Number.isInteger(size) || size < 64 || size > 2048) return t('nextSettings.debug.wrongSize')
    return parseArchiveApiKeyIds(value.archiveKeyIds).error ?? ''
  }
})

const changedElsewhere = (config: DebugLogConfig): never => {
  keep(receive(config))
  throw new Error(t('nextSettings.debug.conflict'))
}

const timeText = (value?: string | null) => dateTime(value) || t('nextSettings.debug.never')
const inventory = computed(() =>
  formatArchiveInventoryDisplay(info.value ?? {}, {
    unavailable: t('nextSettings.debug.unknown'),
    unknown: t('nextSettings.debug.unknown'),
    none: t('nextSettings.debug.nothing'),
    formatTimestamp: timeText
  })
)
const archive = computed(() => {
  const { archiveConfigured, archiveConnected, archiveSchemaReady } = info.value ?? {}
  if (!archiveConfigured) return { tone: '', text: t('nextSettings.debug.notConfigured') }
  if (!archiveConnected) return { tone: 'bad', text: t('nextSettings.debug.notConnected') }
  if (!archiveSchemaReady) return { tone: 'warn', text: t('nextSettings.debug.notReady') }
  return { tone: 'good', text: t('nextSettings.debug.connected') }
})

const userName = (id: string) => users.value.find(user => user.id === id)?.username ?? id
const otherUsers = computed(() => users.value.filter(user => !draft.value?.archiveUserIds.includes(user.id)))
const addUser = (select: HTMLSelectElement) => {
  if (select.value) draft.value!.archiveUserIds.push(select.value)
  select.value = ''
}
const keyNames = computed(() =>
  (draft.value?.archiveKeyIds ?? [])
    .flatMap(id => {
      const name = id === '0' ? t('nextSettings.debug.masterKey') : keys.value.find(key => String(key.id) === id)?.name
      return name ? [`${id} = ${name}`] : []
    })
    .join(', ')
)

const asks = ref<'headers' | 'all' | null>(null)
const purge = async (kind: 'headers' | 'all') => {
  asks.value = null
  await run(async () => {
    if (kind === 'all') {
      const { deleted } = await api.purgeDebugLogs()
      return t('nextSettings.debug.purge.all.done', { count: deleted.toLocaleString('en') })
    }
    const { headersCleared } = await api.purgeDebugLogHeaders()
    return t('nextSettings.debug.purge.headers.done', { count: headersCleared.toLocaleString('en') })
  })
  await loadCount()
}
</script>

<style scoped src="./settings.css"></style>
<style scoped>
dl {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 3px 16px;
  width: 100%;
  margin: 0;
  font-size: 13px;
}

dt {
  color: var(--soft);
}

dd {
  margin: 0;
}

.chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 32px;
  padding: 0 4px 0 10px;
  border-radius: 3px;
  background: var(--raise);
}

.chip button {
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  color: var(--soft);
}

.unit {
  font-size: 13px;
}

.danger-zone {
  border-color: color-mix(in srgb, var(--bad) 55%, var(--line));
}
</style>
