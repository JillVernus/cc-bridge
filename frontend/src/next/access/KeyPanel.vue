<template>
  <EditPanel
    :open="open"
    :title="apiKey ? t('nextAccess.keys.editTitle', { name: apiKey.name }) : t('nextAccess.keys.add')"
    :action="apiKey ? t('nextForm.save') : t('nextAccess.keys.add')"
    :draft="draft"
    :problem="problem && t(`nextAccess.keys.problems.${problem}`)"
    :busy="busy"
    @close="emit('close')"
    @save="save"
  >
    <FormField :label="t('nextAccess.name')">
      <input v-model="draft.name" class="input" :aria-label="t('nextAccess.name')" />
    </FormField>
    <FormField :label="t('nextAccess.keys.description')">
      <input v-model="draft.description" class="input" :aria-label="t('nextAccess.keys.description')" />
    </FormField>
    <template v-if="!apiKey">
      <FormField :label="t('nextAccess.keys.owner')" :hint="t('nextAccess.keys.ownerHint')">
        <select v-model="draft.ownerUserId" class="select" :aria-label="t('nextAccess.keys.owner')">
          <option v-for="user in owners" :key="user.id" :value="user.id">{{ user.username }}</option>
        </select>
      </FormField>
      <FormField :label="t('nextAccess.keys.admin')" :hint="t('nextAccess.keys.adminHint')">
        <ToggleSwitch v-model="draft.isAdmin" :label="t('nextAccess.keys.adminOn')" />
      </FormField>
    </template>
    <FormField :label="t('nextAccess.keys.limit')">
      <input
        v-model.number="draft.rateLimitRpm"
        class="input number"
        type="number"
        min="0"
        :aria-label="t('nextAccess.keys.limit')"
      />
      <span class="unit">{{ t('nextAccess.keys.limitUnit') }}</span>
    </FormField>
    <FormField :label="t('nextAccess.endpointsTitle')" :hint="t('nextAccess.keys.endpointsHint')">
      <EndpointChoice v-model="draft.endpoints" :endpoints="[...POOLS, CURRENT_CHANNEL]" />
    </FormField>
    <FormField :label="t('nextAccess.models')" :hint="t('nextAccess.modelsHint')">
      <ChipsInput
        v-model="draft.models"
        :label="t('nextAccess.models')"
        :placeholder="t('nextAccess.modelsPlaceholder')"
        :suggestions="models"
      />
    </FormField>
    <FormField :label="t('nextAccess.keys.channels')" :hint="t('nextAccess.keys.channelsHint')">
      <div v-for="pool in usablePools(draft.endpoints)" :key="pool" class="pool">
        <span>{{ t(`nextAccess.endpoints.${pool}.name`) }}</span>
        <div>
          <PickList
            v-model="draft.channels[pool]"
            :label="t('nextAccess.keys.addChannel')"
            :options="channels[pool].map(({ id = '', name }) => ({ value: id, label: name }))"
          />
        </div>
      </div>
    </FormField>
    <FormField wide :label="t('nextAccess.keys.routes')" :hint="t('nextAccess.keys.routesHint')">
      <div v-for="(route, index) in draft.assignments" :key="index" class="route">
        <select
          v-model="route.pool"
          class="select"
          :aria-label="t('nextAccess.keys.endpoint')"
          @change="route.channelId = ''"
        >
          <option v-for="pool in POOLS" :key="pool" :value="pool">
            {{ t(`nextAccess.endpoints.${pool}.name`) }}
          </option>
        </select>
        <SuggestInput
          v-model="route.model"
          :suggestions="models"
          :placeholder="t('nextAccess.keys.model')"
          :aria-label="t('nextAccess.keys.model')"
        />
        <select v-model="route.channelId" class="select" :aria-label="t('nextAccess.keys.channel')">
          <option value="" disabled>{{ t('nextAccess.keys.channel') }}</option>
          <option v-for="channel in targets(route)" :key="channel.id" :value="channel.id">{{ channel.name }}</option>
        </select>
        <button
          type="button"
          class="icon-button"
          :aria-label="t('nextAccess.keys.removeRoute')"
          :title="t('nextAccess.keys.removeRoute')"
          @click="draft.assignments.splice(index, 1)"
        >
          <v-icon size="18">mdi-close</v-icon>
        </button>
      </div>
      <button
        type="button"
        class="link-button"
        @click="draft.assignments.push({ pool: 'responses', model: '', channelId: '' })"
      >
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextAccess.keys.addRoute') }}
      </button>
    </FormField>
  </EditPanel>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  APIKey,
  Channel,
  CreateAPIKeyRequest,
  ModelAssignment,
  PortalUser,
  UpdateAPIKeyRequest
} from '../../services/api'
import EditPanel from '../EditPanel.vue'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import PickList from '../form/PickList.vue'
import SuggestInput from '../form/SuggestInput.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import EndpointChoice from './EndpointChoice.vue'
import { CURRENT_CHANNEL, POOLS, type Pool } from './endpoints'
import { keyProblem, toKeyCreate, toKeyDraft, toKeyUpdate, usablePools } from './keyForm'

const props = defineProps<{
  open: boolean
  apiKey: APIKey | null // none for a new one
  defaultOwner: string
  users: PortalUser[]
  channels: Record<Pool, Channel[]>
  models: string[]
  busy: boolean
}>()
const emit = defineEmits<{
  close: []
  create: [request: CreateAPIKeyRequest]
  update: [request: UpdateAPIKeyRequest]
}>()

const { t } = useI18n()

const draft = ref(toKeyDraft())
watch(
  () => props.open,
  open => {
    if (open) draft.value = toKeyDraft(props.apiKey ?? undefined, props.defaultOwner)
  },
  { immediate: true }
)
const problem = computed(() => keyProblem(draft.value))
const owners = computed(() => props.users.filter(user => user.status === 'active'))

// A composite channel only points to others. A chosen channel that is gone keeps a row, so that nothing changes unseen.
const targets = ({ pool, channelId }: ModelAssignment) => {
  const channels = props.channels[pool]
    .filter(({ serviceType }) => serviceType !== 'composite')
    .map(({ id = '', name }) => ({ id, name }))
  const isKnown = !channelId || channels.some(({ id }) => id === channelId)
  return isKnown ? channels : [...channels, { id: channelId, name: channelId }]
}

const save = () => {
  if (props.apiKey) emit('update', toKeyUpdate(draft.value, props.apiKey))
  else emit('create', toKeyCreate(draft.value))
}
</script>

<style scoped>
.pool {
  display: grid;
  grid-template-columns: 90px minmax(0, 1fr);
  gap: 8px;
  width: 100%;
  line-height: 32px;
}

.pool > div {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  line-height: normal;
}

.route {
  display: grid;
  grid-template-columns: 120px minmax(0, 1fr) minmax(0, 1fr) auto;
  gap: 8px;
  width: 100%;
}

@media (max-width: 760px) {
  .route {
    grid-template-columns: minmax(0, 1fr) auto;
    padding-bottom: 10px;
    border-bottom: 1px solid var(--line);
  }

  .route > :not(.icon-button) {
    grid-column: 1;
  }

  .route .icon-button {
    grid-row: 1;
    grid-column: 2;
  }
}
</style>
