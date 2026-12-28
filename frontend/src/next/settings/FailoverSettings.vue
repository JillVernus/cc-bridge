<template>
  <template v-if="draft">
    <div class="box fields">
      <FormField :label="t('nextSettings.failover.breaker')" :hint="t('nextSettings.failover.breakerHint')">
        <ToggleSwitch v-model="draft.skipsUnhealthy" :label="t('nextSettings.failover.breakerOn')" />
      </FormField>
      <FormField :label="t('nextSettings.failover.wrongModel')" :hint="t('nextSettings.failover.wrongModelHint')">
        <label class="line">
          <input v-model.number="draft.cooldown" class="input number" type="number" min="0" placeholder="0" />
          {{ t('nextSettings.failover.wrongModelUnit') }}
        </label>
      </FormField>
    </div>

    <div class="heading">
      <h2>{{ t('nextSettings.failover.rules') }}</h2>
      {{ t('nextSettings.failover.rulesHint') }}
    </div>
    <p v-if="!draft.rules.length" class="box none">{{ t('nextSettings.failover.noRules') }}</p>
    <ol v-else class="box rules">
      <li
        v-for="(rule, index) in draft.rules"
        :key="index"
        :aria-label="t('nextSettings.failover.rule', { index: index + 1 })"
      >
        <div class="codes">
          <span class="word">{{ t('nextSettings.failover.when') }}</span>
          <span v-if="rule.isRest" class="rest">{{ t('nextSettings.failover.anyOther') }}</span>
          <ChipsInput
            v-else
            v-model="rule.codes"
            :label="t('nextSettings.failover.codes')"
            :placeholder="t('nextSettings.failover.codesPlaceholder')"
            :suggestions="KNOWN_CODES"
          />
          <button
            type="button"
            class="icon-button"
            :title="t('nextSettings.failover.deleteRule')"
            :aria-label="t('nextSettings.failover.deleteRule')"
            :disabled="draft.rules.length === 1"
            @click="draft.rules.splice(index, 1)"
          >
            <v-icon size="18">mdi-delete-outline</v-icon>
          </button>
        </div>
        <div v-for="(step, stepIndex) in rule.steps" :key="stepIndex" class="step">
          <span class="word">{{ t(stepIndex ? 'nextSettings.failover.then' : 'nextSettings.failover.do') }}</span>
          <select
            class="select"
            :value="step.action"
            :aria-label="t('nextSettings.failover.action')"
            @change="setAction(rule, stepIndex, ($event.target as HTMLSelectElement).value as FailoverActionType)"
          >
            <option v-for="action in actionsOf(rule, step)" :key="action" :value="action">
              {{ t(`nextSettings.failover.actions.${action}`) }}
            </option>
          </select>
          <template v-if="step.action === 'retry'">
            <label>
              {{ t('nextSettings.failover.upTo') }}
              <input v-model.number="step.maxAttempts" class="input number" type="number" min="1" max="99" />
              {{ t('nextSettings.failover.times') }}
            </label>
            <label>
              {{ t('nextSettings.failover.waiting') }}
              <input v-model.number="step.waitSeconds" class="input number" type="number" min="0" max="300" />
              {{ t('nextForm.seconds') }}
            </label>
          </template>
          <button
            v-if="rule.steps.length > 1"
            type="button"
            class="icon-button"
            :title="t('nextSettings.failover.deleteStep')"
            :aria-label="t('nextSettings.failover.deleteStep')"
            @click="rule.steps.splice(stepIndex, 1)"
          >
            <v-icon size="16">mdi-close</v-icon>
          </button>
        </div>
        <div class="foot">
          <button v-if="rule.steps.length < MAX_STEPS" type="button" class="link-button" @click="addStep(rule)">
            <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.failover.addStep') }}
          </button>
          <span v-if="waitingText(rule.steps)">{{ waitingText(rule.steps) }}</span>
        </div>
        <p v-for="note in repeated(index)" :key="note" class="note">{{ note }}</p>
      </li>
    </ol>
    <div class="actions">
      <button type="button" class="link-button" @click="addRule">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.failover.addRule') }}
      </button>
      <button v-if="!draft.rules.some(rule => rule.isRest)" type="button" class="link-button" @click="addRest">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.failover.addRest') }}
      </button>
      <ResetButton
        :text="t('nextSettings.failover.resetText')"
        :run="run"
        :reset="async () => keep(toDraft(await api.resetFailoverConfig()))"
      />
    </div>
  </template>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { api, type FailoverActionType } from '../../services/api'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import {
  KNOWN_CODES,
  MAX_STEPS,
  addStep,
  failoverProblem,
  repeatedCodes,
  setAction,
  toConfig,
  toDraft,
  waitingText,
  type RuleDraft,
  type StepDraft
} from './failoverRules'
import ResetButton from './ResetButton.vue'
import { useSettings } from './useSettings'

const { t } = useI18n()

const { draft, keep, run } = useSettings('failover', {
  load: async () => toDraft(await api.getFailoverConfig()),
  save: async value => toDraft(await api.updateFailoverConfig(toConfig(value))),
  problem: failoverProblem
})

// The server never sends errors that no rule names to the next channel, and turns that step into "return the error".
const actionsOf = (rule: RuleDraft, step: StepDraft) =>
  (['retry', 'failover', 'suspend', 'none'] as const).filter(
    action => action !== 'failover' || !rule.isRest || step.action === 'failover'
  )
const repeated = (index: number) =>
  repeatedCodes(draft.value!.rules, index).map(({ code, rule }) =>
    t('nextSettings.failover.repeated', { code, index: rule + 1 })
  )

const addRule = () => {
  const { rules } = draft.value!
  const rest = rules.findIndex(rule => rule.isRest)
  rules.splice(rest < 0 ? rules.length : rest, 0, { codes: [], isRest: false, steps: [{ action: 'failover' }] })
}
const addRest = () => {
  draft.value!.rules.push({
    codes: [],
    isRest: true,
    steps: [{ action: 'retry', maxAttempts: 3, waitSeconds: 5 }, { action: 'none' }]
  })
}
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.rules {
  margin: 0;
  padding: 0;
  list-style: none;
}

.none {
  margin: 0;
  padding: 14px 18px;
  color: var(--soft);
}

li {
  padding: 14px 12px 12px 18px;
}

li + li {
  border-top: 1px solid var(--line);
}

.codes,
.step,
.foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.codes {
  flex-wrap: nowrap;
  align-items: flex-start;
}

.step,
.foot {
  margin-top: 8px;
}

.word {
  flex: 0 0 44px;
  color: var(--soft);
  line-height: 32px;
}

.rest {
  flex: 1;
  font-weight: 600;
  line-height: 32px;
}

.step .select {
  flex: 0 1 200px;
}

.step label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: var(--soft);
  white-space: nowrap;
}

.step .input.number {
  width: 64px;
}

.foot {
  gap: 4px 16px;
  padding-left: 52px;
  color: var(--soft);
  font-size: 13px;
}

.note {
  margin: 6px 0 0 52px;
  color: var(--warn);
  font-size: 13px;
}

@media (max-width: 760px) {
  li {
    padding-left: 12px;
  }

  .step .select {
    flex: 0 1 calc(100% - 100px);
  }

  .foot {
    padding-left: 0;
  }

  .note {
    margin-left: 0;
  }
}
</style>
