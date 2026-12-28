<template>
  <template v-if="draft">
    <div class="box fields">
      <FormField
        v-for="kind in ['api', 'portal'] as const"
        :key="kind"
        :label="t(`nextSettings.limits.${kind}`)"
        :hint="t(`nextSettings.limits.${kind}Hint`)"
      >
        <ToggleSwitch v-model="draft[kind].enabled" :label="t('nextSettings.limits.limit')" />
        <label class="line">
          <input
            v-model.number="draft[kind].requestsPerMinute"
            class="input number"
            type="number"
            min="1"
            max="10000"
            :disabled="!draft[kind].enabled"
            :aria-label="t('nextSettings.limits.perMinuteOf', { name: t(`nextSettings.limits.${kind}`) })"
          />
          {{ t('nextSettings.limits.perMinute') }}
        </label>
      </FormField>
      <FormField :label="t('nextSettings.limits.signIns')" :hint="t('nextSettings.limits.signInsHint')">
        <ToggleSwitch v-model="draft.authFailure.enabled" :label="t('nextSettings.limits.block')" />
        <template v-if="draft.authFailure.enabled">
          <div v-for="(level, index) in draft.authFailure.thresholds" :key="index" class="line level">
            {{ t('nextSettings.limits.after') }}
            <input
              v-model.number="level.failures"
              class="input number"
              type="number"
              min="1"
              :aria-label="t('nextSettings.limits.failures')"
            />
            {{ t('nextSettings.limits.failuresBlock') }}
            <input
              v-model.number="level.blockMinutes"
              class="input number"
              type="number"
              min="1"
              max="1440"
              :aria-label="t('nextForm.minutes')"
            />
            {{ t('nextForm.minutes') }}
            <button
              type="button"
              class="icon-button"
              :aria-label="t('nextSettings.limits.removeLevel')"
              :title="t('nextSettings.limits.removeLevel')"
              @click="draft.authFailure.thresholds.splice(index, 1)"
            >
              <v-icon size="16">mdi-close</v-icon>
            </button>
          </div>
          <button type="button" class="link-button" @click="addLevel">
            <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.limits.addLevel') }}
          </button>
        </template>
      </FormField>
    </div>
    <div class="actions">
      <ResetButton
        :text="t('nextSettings.limits.resetText')"
        :run="run"
        :reset="async () => keep((await api.resetRateLimitConfig()).config)"
      />
    </div>
  </template>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { api, type RateLimitConfig } from '../../services/api'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import ResetButton from './ResetButton.vue'
import { useSettings } from './useSettings'

const { t } = useI18n()

const isWhole = (value: unknown, max: number) => Number.isInteger(value) && Number(value) >= 1 && Number(value) <= max

const { draft, keep, run } = useSettings<RateLimitConfig>('limits', {
  load: async () => {
    const config = await api.getRateLimitConfig()
    config.authFailure.thresholds ??= []
    return config
  },
  save: async value => (await api.updateRateLimitConfig(value)).config,
  problem: ({ api: calls, portal, authFailure }) => {
    if ([calls, portal].some(limit => limit.enabled && !isWhole(limit.requestsPerMinute, 10_000))) {
      return t('nextSettings.limits.wrongLimit')
    }
    const { thresholds } = authFailure
    if (thresholds.some(level => !isWhole(level.failures, Infinity) || !isWhole(level.blockMinutes, 1440))) {
      return t('nextSettings.limits.wrongLevel')
    }
    return thresholds.some((level, i) => i > 0 && level.failures <= thresholds[i - 1].failures)
      ? t('nextSettings.limits.wrongOrder')
      : ''
  }
})

const addLevel = () => {
  const { thresholds } = draft.value!.authFailure
  const last = thresholds[thresholds.length - 1] as (typeof thresholds)[number] | undefined
  thresholds.push(
    last
      ? { failures: Number(last.failures) + 10, blockMinutes: Math.min(1440, Number(last.blockMinutes) * 2) }
      : { failures: 5, blockMinutes: 1 }
  )
}
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.level {
  width: 100%;
}

.level .input.number {
  width: 68px;
}
</style>
