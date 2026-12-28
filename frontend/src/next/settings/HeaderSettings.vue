<template>
  <div v-if="draft" class="box fields">
    <FormField :label="t('nextSettings.headers.remove')">
      <ToggleSwitch v-model="draft.enabled" :label="t('nextSettings.headers.removeOn')" />
    </FormField>
    <FormField :label="t('nextSettings.headers.names')" :hint="t('nextSettings.headers.namesHint')">
      <ChipsInput
        v-model="draft.stripRules"
        :label="t('nextSettings.headers.names')"
        :placeholder="t('nextSettings.headers.placeholder')"
        :suggestions="EXAMPLES"
      />
      <div v-if="missing.length" class="line">
        {{ t('nextSettings.headers.common') }}
        <button
          v-for="name in missing"
          :key="name"
          type="button"
          class="link-button"
          @click="draft.stripRules.push(name)"
        >
          <v-icon size="14">mdi-plus</v-icon>{{ name }}
        </button>
      </div>
    </FormField>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type OutboundHeaderPolicyConfig } from '../../services/api'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import { useSettings } from './useSettings'

const EXAMPLES = ['Cf-*', 'X-Forwarded-*', 'True-Client-IP', 'X-Real-IP', 'Forwarded']

const { t } = useI18n()

const asDraft = ({ enabled, stripRules }: OutboundHeaderPolicyConfig) => ({ enabled, stripRules: stripRules ?? [] })
const { draft } = useSettings<OutboundHeaderPolicyConfig>('headers', {
  load: async () => asDraft(await api.getOutboundHeaderPolicyConfig()),
  save: async value => {
    await api.updateOutboundHeaderPolicyConfig(value)
    return asDraft(await api.getOutboundHeaderPolicyConfig())
  }
})

const missing = computed(() => {
  const names = new Set(draft.value?.stripRules.map(name => name.toLowerCase()))
  return EXAMPLES.filter(name => !names.has(name.toLowerCase()))
})
</script>

<style scoped src="./settings.css"></style>
