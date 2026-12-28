<template>
  <!-- A composite sends to other channels, which have these. -->
  <template v-if="!editor.isComposite.value">
    <FormField :label="t('nextChannels.timeout')" :hint="t('nextChannels.timeoutHint')">
      <input
        v-model.number="timeout"
        class="input number"
        type="number"
        min="10"
        max="300"
        placeholder="120"
        :aria-label="t('nextChannels.timeout')"
      />
      <span class="unit">{{ t('nextForm.seconds') }}</span>
    </FormField>
    <FormField label="TLS" :hint="t('nextChannels.tlsHint')">
      <ToggleSwitch v-model="form.insecureSkipVerify" :label="t('nextChannels.tls')" />
    </FormField>
  </template>
  <FormField
    v-if="options.streamUsage"
    :label="t('nextChannels.streamUsage')"
    :hint="t('nextChannels.streamUsageHint')"
  >
    <ToggleSwitch v-model="form.streamUsageUnsupported" :label="t('nextChannels.streamUsageRejected')" />
  </FormField>
  <FormField v-if="options.serviceTierOverride" :label="t('nextChannels.tier')">
    <select v-model="form.codexServiceTierOverride" class="select" :aria-label="t('nextChannels.tier')">
      <option value="off">{{ t('nextChannels.tiers.off') }}</option>
      <option value="force_fast">{{ t('nextChannels.tiers.fast') }}</option>
      <option value="force_ultrafast">{{ t('nextChannels.tiers.ultrafast') }}</option>
      <option value="force_default">{{ t('nextChannels.tiers.default') }}</option>
    </select>
    <template v-if="form.codexServiceTierOverride === 'force_fast'">
      <ToggleSwitch v-model="form.codexPriorityStandardBilling" :label="t('nextChannels.standardPrices')" />
      <p class="note">{{ t('nextChannels.standardPricesHint') }}</p>
    </template>
  </FormField>
  <FormField
    v-if="options.encryptedReasoning"
    :label="t('nextChannels.reasoning')"
    :hint="t('nextChannels.reasoningHint')"
  >
    <select v-model="form.responsesEncryptedReasoningMode" class="select" :aria-label="t('nextChannels.reasoning')">
      <option value="auto">{{ t('nextChannels.reasoningModes.auto') }}</option>
      <option value="always">{{ t('nextChannels.reasoningModes.always') }}</option>
      <option value="off">{{ t('nextChannels.reasoningModes.off') }}</option>
    </select>
  </FormField>
  <FormField v-if="options.webSocket" label="WebSocket" :hint="t('nextChannels.webSocketHint')">
    <ToggleSwitch
      v-model="form.responsesWebSocketEnabled"
      :label="t('nextChannels.webSocket')"
      :disabled="!channel && editor.isOAuth.value"
    />
    <p v-if="!channel && editor.isOAuth.value" class="note">{{ t('nextChannels.webSocketNewAccount') }}</p>
    <template v-if="options.webSocketKeyRotation">
      <ToggleSwitch v-model="form.responsesWebSocketKeyRotation" :label="t('nextChannels.keyRotation')" />
      <p class="note">{{ t('nextChannels.keyRotationHint') }}</p>
    </template>
  </FormField>
  <FormField
    v-if="options.continueThinking"
    :label="t('nextChannels.continueThinking')"
    :hint="t('nextChannels.continueThinkingHint')"
  >
    <ToggleSwitch v-model="form.continueThinkingEnabled" :label="t('nextChannels.joinRounds')" />
  </FormField>

  <FormField v-if="options.degradeCheck" :label="t('nextChannels.check')" :hint="t('nextChannels.checkHint')">
    <ToggleSwitch v-model="form.degradeCheck.enabled" :label="t('nextChannels.checkOn')" />
    <template v-if="form.degradeCheck.enabled">
      <ChipsInput
        v-model="checkedModels"
        :label="t('nextChannels.checkedModels')"
        :placeholder="t('nextChannels.checkedModels')"
        :suggestions="checkSuggestions"
      />
      <p class="note">{{ t('nextChannels.checkedModelsHint') }}</p>
      <label class="line">
        {{ t('nextChannels.checkAgain') }}
        <input
          v-model.number="checkMinutes"
          class="input number"
          type="number"
          min="1"
          max="30"
          :title="t('degradeCheck.checkMinutesHint')"
        />
        {{ t('nextForm.minutes') }}
      </label>
      <label class="line">
        {{ t('nextChannels.searchLimit') }}
        <input
          v-model.number="searchLimit"
          class="input number"
          type="number"
          min="1"
          max="20"
          :title="t('degradeCheck.searchLimitHint')"
        />
      </label>
      <p class="note">{{ t('degradeCheck.transportNote') }}</p>
    </template>
  </FormField>

  <!-- The server applies it to Claude channels only. -->
  <FormField v-if="pool === 'messages'" :label="t('nextChannels.filter')" :hint="t('nextChannels.filterHint')">
    <ToggleSwitch v-model="form.contentFilterEnabled" :label="t('nextChannels.filterOn')" />
    <template v-if="form.contentFilterEnabled">
      <div v-for="(rule, index) in form.contentFilterRules" :key="index" class="line rule">
        <input
          v-model="rule.keyword"
          class="input mono"
          :aria-label="t('nextChannels.filterText')"
          :placeholder="t('nextChannels.filterText')"
        />
        <span>{{ t('nextChannels.countsAs') }}</span>
        <input
          v-model.number="rule.statusCode"
          class="input number"
          type="number"
          min="400"
          max="599"
          :aria-label="t('nextChannels.status')"
        />
        <button
          type="button"
          class="icon-button"
          :aria-label="t('nextForm.remove', { name: rule.keyword })"
          @click="editor.removeFilterRule(index)"
        >
          <v-icon size="18">mdi-close</v-icon>
        </button>
      </div>
      <button type="button" class="link-button" @click="editor.addFilterRule">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.addFilterText') }}
      </button>
      <p class="note">{{ t('nextChannels.filterOrder') }}</p>
    </template>
  </FormField>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Channel, ChannelPool } from '../../services/api'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import type { ChannelEditor } from './useChannelEditor'

const props = defineProps<{ editor: ChannelEditor; pool: ChannelPool; channel: Channel | null }>()

const { t } = useI18n()
const { form } = props.editor
const options = props.editor.options

// 0 is the default.
const timeout = computed({
  get: () => form.responseHeaderTimeout || undefined,
  set: value => (form.responseHeaderTimeout = value)
})
const checkedModels = computed({
  get: () => form.degradeCheck.rules.map(({ model }) => model).filter(Boolean),
  set: models => (form.degradeCheck.rules = models.map(model => ({ model })))
})
// First the models that answered the question of the check correctly at every effort they were tried at.
const checkSuggestions = computed(() => [
  ...new Set(['gpt-6.3-astra', 'gpt-6.2-sol', ...props.editor.knownModels.value])
])
// The server applies the same defaults and limits.
const checkNumber = (name: 'checkMinutes' | 'searchLimit', initial: number, max: number) =>
  computed({
    get: () => form.degradeCheck[name] ?? initial,
    set: value => (form.degradeCheck[name] = Math.min(Math.max(Math.floor(Number(value)) || initial, 1), max))
  })
const checkMinutes = checkNumber('checkMinutes', 1, 30)
const searchLimit = checkNumber('searchLimit', 8, 20)
</script>

<style scoped>
.note {
  width: 100%;
  margin: 0;
  color: var(--soft);
  font-size: 13px;
}

.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  width: 100%;
  color: var(--soft);
}

.rule .mono {
  flex: 1 1 180px;
  width: auto;
}
</style>
