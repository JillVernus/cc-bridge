<template>
  <FormField v-if="!channel" :label="t('nextChannels.quickFill')" :hint="t('nextChannels.quickFillHint')">
    <textarea
      v-model="editor.quick.text"
      class="input mono"
      rows="3"
      spellcheck="false"
      :aria-label="t('nextChannels.quickFill')"
      placeholder="https://api.example.com/v1
sk-your-key"
    />
    <span v-if="editor.quick.text" class="unit">{{
      t('nextChannels.quickFound', {
        url: editor.quick.baseUrl || t('nextChannels.noUrl'),
        keys: t('nextChannels.keys', { count: editor.quick.apiKeys.length }, editor.quick.apiKeys.length)
      })
    }}</span>
  </FormField>
  <FormField :label="t('nextChannels.name')">
    <input v-model="form.name" class="input" :aria-label="t('nextChannels.name')" autocomplete="off" />
  </FormField>
  <FormField :label="t('nextChannels.type')" :hint="t('nextChannels.typeHint')">
    <select v-model="form.serviceType" class="select" :aria-label="t('nextChannels.type')">
      <option v-for="type in types" :key="type" :value="type">{{ t(`nextChannels.types.${type}`) }}</option>
    </select>
  </FormField>

  <FormField v-if="editor.isOAuth.value" :label="t('nextChannels.account')" :hint="t('nextChannels.accountHint')">
    <p v-if="editor.oauth.account" class="account">
      <v-icon size="16">mdi-check</v-icon>
      {{ editor.oauth.account.email || t('nextChannels.signedIn') }}
      <small>{{ editor.oauth.account.accountId }}</small>
    </p>
    <textarea
      v-model="editor.oauth.text"
      class="input mono"
      rows="5"
      spellcheck="false"
      :aria-label="t('nextChannels.account')"
      :aria-invalid="!!editor.oauth.error"
      :placeholder="channel ? t('nextChannels.replaceLogin') : t('nextChannels.pasteLogin')"
      @input="editor.oauth.read"
    />
    <span v-if="editor.oauth.error" class="problem">{{ editor.oauth.error }}</span>
    <span v-if="editor.oauth.warning" class="warning">{{ editor.oauth.warning }}</span>
  </FormField>

  <template v-else-if="!editor.isComposite.value">
    <FormField
      v-if="editor.options.value.responsesImport"
      :label="t('nextChannels.copyFrom')"
      :hint="t('nextChannels.copyFromHint')"
    >
      <select v-model="form.importFromResponsesChannelId" class="select" :aria-label="t('nextChannels.copyFrom')">
        <option value="">{{ t('nextChannels.copyFromNone') }}</option>
        <option v-for="source in sources" :key="source.id" :value="source.id">{{ source.name }}</option>
      </select>
    </FormField>
    <FormField :label="t('nextChannels.url')">
      <input
        v-model.trim="form.baseUrl"
        class="input mono"
        type="url"
        :aria-label="t('nextChannels.url')"
        :placeholder="urlExample"
        :disabled="editor.importsKeys.value"
      />
    </FormField>
    <FormField :label="t('nextChannels.apiKeys')" :hint="t('nextChannels.apiKeysHint')">
      <p v-if="editor.importsKeys.value" class="unit">{{ t('nextChannels.copiedOnSave') }}</p>
      <template v-else>
        <ol v-if="keys.existingKeys.length" class="keys">
          <li v-for="(key, position) in keys.existingKeys" :key="`${key.index}:${key.masked}`">
            <code>{{ key.masked }}</code>
            <button
              v-if="keys.canMoveExisting && position > 0"
              type="button"
              class="link-button"
              :disabled="!canMove"
              @click="keys.moveExisting(key.index, 'top')"
            >
              {{ t('nextChannels.useFirst') }}
            </button>
            <button
              type="button"
              class="icon-button"
              :title="t('nextChannels.removeKey')"
              :aria-label="t('nextForm.remove', { name: key.masked })"
              :disabled="keys.movingIndex !== null"
              @click="keys.removeExisting(key.index)"
            >
              <v-icon size="18">mdi-delete-outline</v-icon>
            </button>
          </li>
        </ol>
        <p v-if="keys.removedKeys.length" class="warning">
          {{ t('nextChannels.removedOnSave', { count: keys.removedKeys.length }, keys.removedKeys.length) }}
        </p>
        <textarea
          v-model="editor.newKeys.value"
          class="input mono"
          rows="2"
          spellcheck="false"
          autocomplete="off"
          :aria-label="t('nextChannels.newKeys')"
          :placeholder="t('nextChannels.newKeysHint')"
        />
        <label v-if="keys.total > 1" class="order">
          {{ t('nextChannels.keyOrder') }}
          <select v-model="form.keyLoadBalance" class="select">
            <option value="">{{ t('nextChannels.sameAsChannels') }}</option>
            <option value="failover">{{ t('nextChannels.firstKeyFirst') }}</option>
            <option value="round-robin">{{ t('loadBalance.roundRobin') }}</option>
            <option value="random">{{ t('loadBalance.random') }}</option>
          </select>
        </label>
      </template>
    </FormField>
  </template>

  <FormField v-if="!editor.isComposite.value" :label="t('nextChannels.website')" :hint="t('nextChannels.websiteHint')">
    <input
      v-model.trim="form.website"
      class="input mono"
      type="url"
      :aria-label="t('nextChannels.website')"
      placeholder="https://"
    />
  </FormField>
  <FormField :label="t('nextChannels.description')" :hint="t('nextChannels.descriptionHint')">
    <textarea v-model="form.description" class="input" rows="2" :aria-label="t('nextChannels.description')" />
  </FormField>
  <FormField v-if="!channel" :label="t('nextChannels.afterAdding')">
    <ToggleSwitch
      v-model="editor.putFirst.value"
      :label="canBoost ? t('nextChannels.putFirstAndBoost') : t('nextChannels.putFirst')"
    />
  </FormField>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { isFullChannelPool, type Channel, type ChannelPool } from '../../services/api'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import { serviceTypesOf } from './serviceTypes'
import type { ChannelEditor } from './useChannelEditor'

const props = defineProps<{
  editor: ChannelEditor
  pool: ChannelPool
  channel: Channel | null
  responsesChannels: Channel[]
}>()

const { t } = useI18n()
const { form, keys } = props.editor

const types = computed(() => serviceTypesOf(props.pool, props.channel?.serviceType))
const sources = computed(() => props.responsesChannels.filter(({ id, apiKeyCount }) => id && apiKeyCount))
const urlExample = computed(() => {
  if (form.serviceType === 'claude') return 'https://api.anthropic.com'
  if (form.serviceType === 'gemini') return 'https://generativelanguage.googleapis.com/v1'
  return 'https://api.openai.com/v1'
})
// The positions that are sent with a move would be wrong while keys are marked for removal.
const canMove = computed(() => keys.movingIndex === null && keys.removedKeys.length === 0)
const canBoost = computed(() => isFullChannelPool(props.pool))
</script>

<style scoped>
.keys {
  width: 100%;
  list-style: none;
}

.keys li {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 36px;
  border-bottom: 1px solid var(--line);
}

code {
  flex: 1;
  overflow: hidden;
  font: 13px var(--mono);
  text-overflow: ellipsis;
}

.account {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  width: 100%;
}

.account .v-icon {
  color: var(--good);
}

small {
  color: var(--faint);
  font: 12px var(--mono);
}

.warning {
  width: 100%;
  color: var(--warn);
  font-size: 13px;
}

.order {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  color: var(--soft);
}
</style>
