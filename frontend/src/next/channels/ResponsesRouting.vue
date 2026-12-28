<template>
  <p class="intro">{{ t('nextChannels.routing.intro') }}</p>
  <p v-if="!availableTargets.length" class="problem">{{ t('responsesComposite.noTargets') }}</p>
  <p v-if="hasLegacyRules" class="intro">{{ t('responsesComposite.legacyNotice') }}</p>

  <section v-for="(rule, index) in rules" :key="rule.uid" class="box rule">
    <div class="step">
      <span>{{ t('nextChannels.routing.model') }}</span>
      <select
        class="select"
        :value="rule.matchType"
        :aria-label="t('nextChannels.routing.match')"
        @change="setMatchType(index, valueOf($event) as EditableMatchType)"
      >
        <option v-if="!rule.matchType" value="">{{ t('nextChannels.routing.contains') }}</option>
        <option value="exact">{{ t('nextChannels.routing.is') }}</option>
        <option value="prefix">{{ t('nextChannels.routing.startsWith') }}</option>
        <option v-if="rule.matchType === 'fallback' || !fallbackChannelId" value="fallback">
          {{ t('nextChannels.routing.anyOther') }}
        </option>
      </select>
      <SuggestInput
        v-if="rule.matchType !== 'fallback'"
        :model-value="rule.pattern"
        :suggestions="models"
        :readonly="!rule.matchType"
        :aria-label="t('nextChannels.model')"
        :placeholder="t('nextChannels.model')"
        @update:model-value="setPattern(index, $event ?? '')"
      />
      <span class="space" />
      <!-- Only these rules are tried in their order. -->
      <button
        v-if="!rule.matchType && index"
        type="button"
        class="icon-button"
        :title="t('nextForm.moveUp')"
        :aria-label="t('nextForm.moveUp')"
        @click="moveRule(index, -1)"
      >
        <v-icon size="18">mdi-arrow-up</v-icon>
      </button>
      <button
        type="button"
        class="icon-button"
        :title="t('responsesComposite.removeRule')"
        :aria-label="t('responsesComposite.removeRule')"
        @click="removeRule(index)"
      >
        <v-icon size="18">mdi-delete-outline</v-icon>
      </button>
    </div>
    <p v-if="!rule.matchType" class="note">
      {{ oldTarget(rule.targetChannelId) }}. {{ t('responsesComposite.legacyReadOnly') }}
    </p>
    <template v-else>
      <div class="step">
        <span>{{ t('nextChannels.routing.sendTo') }}</span>
        <select
          class="select"
          :value="rule.targetChannelId"
          :aria-label="t('nextChannels.routing.channel')"
          @change="setRuleChannel(index, valueOf($event))"
        >
          <option value="" disabled>{{ t('nextChannels.routing.choose') }}</option>
          <option v-for="target in targetOptions" :key="target.channelId" :value="target.channelId">
            {{ target.name }}
          </option>
          <option v-if="isMissing(rule.targetChannelId)" :value="rule.targetChannelId">
            {{ t('responsesComposite.missingChannel') }}
          </option>
        </select>
        <SuggestInput
          :model-value="rule.targetModel"
          :suggestions="models"
          :aria-label="t('nextChannels.sentAs')"
          :title="t('responsesComposite.targetModelHint')"
          :placeholder="t('nextChannels.routing.sameModel')"
          @update:model-value="setTargetModel(index, $event ?? '')"
        />
      </div>
      <div v-for="(backup, position) in rule.backupChannelIds" :key="position" class="step">
        <span>{{ t('nextChannels.routing.then') }}</span>
        <select
          class="select"
          :value="backup"
          :aria-label="t('nextChannels.routing.backup')"
          @change="setBackup(index, position, valueOf($event))"
        >
          <option v-for="target in backupOptionsFor(rule, position)" :key="target.channelId" :value="target.channelId">
            {{ target.name }}
          </option>
          <option v-if="isMissing(backup)" :value="backup">{{ t('responsesComposite.missingChannel') }}</option>
        </select>
        <button
          type="button"
          class="icon-button"
          :disabled="!position"
          :aria-label="t('responsesComposite.moveBackupUp')"
          @click="moveBackup(index, position, -1)"
        >
          <v-icon size="18">mdi-arrow-up</v-icon>
        </button>
        <button
          type="button"
          class="icon-button"
          :aria-label="t('responsesComposite.removeBackup')"
          @click="removeBackup(index, position)"
        >
          <v-icon size="18">mdi-close</v-icon>
        </button>
      </div>
      <div class="step">
        <span />
        <button type="button" class="link-button" :disabled="!canAddBackup(rule)" @click="addBackup(index)">
          <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.routing.addBackup') }}
        </button>
      </div>
      <div class="step wide" :title="t('responsesComposite.acceptedModelsHint')">
        <span>{{ t('nextChannels.routing.accept') }}</span>
        <ChipsInput
          :model-value="rule.acceptedResponseModels"
          :suggestions="models"
          :label="t('nextChannels.routing.acceptLabel')"
          :placeholder="t('nextChannels.routing.anyAnswer')"
          @update:model-value="setAcceptedModels(index, $event)"
        />
      </div>
      <p v-if="rule.acceptedResponseModels.length" class="note">{{ t('nextChannels.routing.acceptHint') }}</p>
    </template>
  </section>

  <button type="button" class="link-button" :disabled="!availableTargets.length" @click="addRule">
    <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.routing.addRule') }}
  </button>
  <p v-if="rules.length && !fallbackChannelId && !hasLegacyRules" class="intro">
    {{ t('nextChannels.routing.othersRefused') }}
  </p>

  <div v-if="channelIndexForPreview" class="test">
    <h3>{{ t('nextChannels.routing.test') }}</h3>
    <div class="step">
      <SuggestInput
        v-model="previewModel"
        :suggestions="models"
        :aria-label="t('nextChannels.routing.testModel')"
        :placeholder="t('nextChannels.routing.testModel')"
        @keydown.enter.prevent="runPreview"
      />
      <button type="button" class="button" :disabled="!canPreview || previewLoading" @click="runPreview">
        {{ t('nextChannels.routing.runTest') }}
      </button>
      <span class="unit">{{
        isDirty ? t('nextChannels.routing.saveFirst') : t('nextChannels.routing.savedRules')
      }}</span>
    </div>
    <p v-if="previewError" class="problem">{{ previewError }}</p>
    <p v-else-if="preview?.matched" class="answer" role="status">
      {{
        t('nextChannels.routing.answer', {
          channel: preview.target?.name || preview.target?.channelId || '–',
          model: preview.resolvedModel
        })
      }}
    </p>
    <p v-else-if="preview" class="problem" role="status">
      {{ preview.message || t('responsesComposite.previewRejected') }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useResponsesCompositeRules, type EditableMatchType } from '../../composables/useResponsesCompositeRules'
import type { Channel, CompositeMapping } from '../../services/api'
import ChipsInput from '../form/ChipsInput.vue'
import SuggestInput from '../form/SuggestInput.vue'

const props = defineProps<{
  channels: Channel[]
  messagesChannels: Channel[] // that rules from before the match types can send to
  channelIndex?: number
  models: string[]
}>()
const mappings = defineModel<CompositeMapping[]>({ required: true })

const { t } = useI18n()
const valueOf = (event: Event) => (event.target as HTMLSelectElement).value

const {
  rules,
  availableTargets,
  targetLabel,
  hasLegacyRules,
  targetOptions,
  addRule,
  removeRule,
  moveRule,
  setMatchType,
  setPattern,
  setAcceptedModels,
  setTargetModel,
  setRuleChannel,
  backupOptionsFor,
  addBackup,
  setBackup,
  removeBackup,
  moveBackup,
  canAddBackup,
  fallbackChannelId,
  previewModel,
  preview,
  previewError,
  previewLoading,
  isDirty,
  channelIndexForPreview,
  canPreview,
  runPreview
} = useResponsesCompositeRules({
  mappings,
  channels: toRef(props, 'channels'),
  channelIndex: toRef(props, 'channelIndex'),
  onChange: changed => (mappings.value = changed)
})

const oldTarget = (id: string) => props.messagesChannels.find(channel => channel.id === id)?.name ?? targetLabel(id)
const isMissing = (id: string) => !!id && !targetOptions.value.some(target => target.channelId === id)
</script>

<style scoped src="./routing.css"></style>
