<template>
  <div v-if="draft" class="box fields">
    <FormField
      v-for="{ key, prefix } in AGENTS"
      :key="key"
      :label="t(`nextSettings.agents.${key}`)"
      :hint="t('nextSettings.agents.starts', { prefix })"
    >
      <input
        v-model="draft[key].latest"
        class="input mono"
        :aria-label="t(`nextSettings.agents.${key}`)"
        :aria-invalid="!isValid(key, draft[key].latest)"
        spellcheck="false"
      />
      <span class="unit seen">{{
        draft[key].lastCapturedAt
          ? t('nextSettings.agents.seen', { time: dateTime(draft[key].lastCapturedAt) })
          : t('nextSettings.agents.neverSeen')
      }}</span>
    </FormField>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { api, type UserAgentConfig } from '../../services/api'
import FormField from '../form/FormField.vue'
import { dateTime } from '../time'
import { useSettings } from './useSettings'

const AGENTS = [
  { key: 'messages', prefix: 'claude-cli/' },
  { key: 'responses', prefix: 'codex_cli_rs/' }
] as const
type AgentKey = (typeof AGENTS)[number]['key']

const { t } = useI18n()

const isValid = (key: AgentKey, text: string) => {
  const { prefix } = AGENTS.find(agent => agent.key === key)!
  return text.trim().toLowerCase().startsWith(prefix) && /^\d/.test(text.trim().slice(prefix.length))
}

const { draft } = useSettings<UserAgentConfig>('agents', {
  load: () => api.getUserAgentConfig(),
  save: value => api.updateUserAgentConfig(value),
  problem: value => {
    const wrong = AGENTS.find(({ key }) => !isValid(key, value[key].latest))
    return wrong ? t('nextSettings.agents.wrong', { name: t(`nextSettings.agents.${wrong.key}`), ...wrong }) : ''
  }
})
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.box .input {
  max-width: none;
}

.seen {
  font-size: 13px;
}
</style>
