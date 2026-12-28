<template>
  <FormField :label="t('nextChannels.rpm')" :hint="t('nextChannels.rpmHint')">
    <input
      v-model.number="form.rateLimitRpm"
      class="input number"
      type="number"
      min="0"
      placeholder="0"
      :aria-label="t('nextChannels.rpm')"
    />
    <span class="unit">{{ t('nextChannels.zeroNoLimit') }}</span>
    <template v-if="Number(form.rateLimitRpm) > 0">
      <ToggleSwitch v-model="form.queueEnabled" class="line" :label="t('nextChannels.rpmQueue')" />
      <label v-if="form.queueEnabled" class="line">
        {{ t('nextChannels.waitUpTo') }}
        <input v-model.number="form.queueTimeout" class="input number" type="number" min="1" max="300" />
        {{ t('nextForm.seconds') }}
      </label>
    </template>
  </FormField>
  <FormField :label="t('nextChannels.atOnce')" :hint="t('nextChannels.atOnceHint')">
    <input
      v-model.number="form.maxConcurrent"
      class="input number"
      type="number"
      min="0"
      placeholder="0"
      :aria-label="t('nextChannels.atOnce')"
    />
    <span class="unit">{{ t('nextChannels.zeroNoLimit') }}</span>
    <template v-if="Number(form.maxConcurrent) > 0">
      <ToggleSwitch v-model="form.concurrencyQueueEnabled" class="line" :label="t('nextChannels.atOnceQueue')" />
      <label v-if="form.concurrencyQueueEnabled" class="line">
        {{ t('nextChannels.waitUpTo') }}
        <input v-model.number="form.concurrencyQueueTimeout" class="input number" type="number" min="1" />
        {{ t('nextForm.seconds') }}
      </label>
    </template>
  </FormField>

  <template v-if="editor.options.value.quota">
    <FormField :label="t('nextChannels.quota')" :hint="t('nextChannels.quotaHint')">
      <select v-model="form.quotaType" class="select" :aria-label="t('nextChannels.quota')">
        <option value="">{{ t('nextChannels.quotaTypes.none') }}</option>
        <option value="requests">{{ t('nextChannels.quotaTypes.requests') }}</option>
        <option value="credit">{{ t('nextChannels.quotaTypes.credit') }}</option>
      </select>
      <label v-if="form.quotaType" class="amount">
        <span v-if="form.quotaType === 'credit'" class="unit">$</span>
        <input
          v-model.number="form.quotaLimit"
          class="input number"
          type="number"
          min="0"
          :step="form.quotaType === 'credit' ? 0.01 : 1"
          :aria-label="t('nextChannels.quotaLimit')"
        />
        <span v-if="form.quotaType === 'requests'" class="unit">{{ t('nextChannels.requests') }}</span>
      </label>
    </FormField>
    <template v-if="form.quotaType">
      <FormField :label="t('nextChannels.renews')" :hint="t(`nextChannels.resetModes.${form.quotaResetMode}Hint`)">
        <span class="unit">{{ t('nextChannels.every') }}</span>
        <input
          v-model.number="form.quotaResetInterval"
          class="input number"
          type="number"
          min="1"
          :aria-label="t('nextChannels.every')"
        />
        <select v-model="form.quotaResetUnit" class="select" :aria-label="t('nextChannels.unit')">
          <option v-for="unit in RESET_UNITS" :key="unit" :value="unit">
            {{ t(`nextChannels.resetUnits.${unit}`) }}
          </option>
        </select>
        <select v-model="form.quotaResetMode" class="select" :aria-label="t('nextChannels.resetMode')">
          <option value="fixed">{{ t('nextChannels.resetModes.fixed') }}</option>
          <option value="rolling">{{ t('nextChannels.resetModes.rolling') }}</option>
        </select>
      </FormField>
      <FormField :label="t('nextChannels.firstReset')" :hint="t('nextChannels.firstResetHint')">
        <input
          v-model="form.quotaResetAt"
          class="input"
          type="datetime-local"
          :aria-label="t('nextChannels.firstReset')"
        />
      </FormField>
      <FormField :label="t('nextChannels.countOnly')" :hint="t('nextChannels.countOnlyHint')">
        <ChipsInput
          v-model="form.quotaModels"
          :label="t('nextChannels.countOnly')"
          :placeholder="t('nextChannels.typeAndEnter')"
          :suggestions="editor.knownModels.value"
        />
      </FormField>
    </template>
  </template>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import type { ChannelEditor } from './useChannelEditor'

const RESET_UNITS = ['hours', 'days', 'weeks', 'months'] as const

const props = defineProps<{ editor: ChannelEditor }>()

const { t } = useI18n()
const { form } = props.editor
</script>

<style scoped>
.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  width: 100%;
  color: var(--soft);
}

.amount {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
</style>
