import i18n from '../../plugins/i18n'
import type { ActionStep, FailoverActionType, FailoverConfig, FailoverRule } from '../../services/api'

export const MAX_STEPS = 5
const NO_LIMIT = 99 // attempts
export const KNOWN_CODES = [
  '429:QUOTA_EXHAUSTED',
  '429:model_cooldown',
  '429:RESOURCE_EXHAUSTED',
  '403:CREDIT_EXHAUSTED',
  '401',
  '403',
  '429',
  '500',
  '502',
  '503',
  '504'
]

// Cleared number inputs hold ''.
export interface StepDraft {
  action: FailoverActionType
  maxAttempts?: number | ''
  waitSeconds?: number | ''
}
export interface RuleDraft {
  codes: string[]
  isRest: boolean // matches what no other rule names ("others")
  steps: StepDraft[]
}
export interface FailoverDraft {
  skipsUnhealthy: boolean
  cooldown: number | ''
  rules: RuleDraft[]
}

// Rules from before action chains.
const legacySteps = ({ action, threshold, waitSeconds }: FailoverRule): ActionStep[] => {
  if (action === 'suspend_channel') return [{ action: 'suspend' }]
  if (action === 'failover_threshold') {
    return [{ action: 'retry', waitSeconds: 0, maxAttempts: Math.max(1, threshold ?? 1) }, { action: 'failover' }]
  }
  if (action === 'retry_wait') {
    return [{ action: 'retry', waitSeconds: waitSeconds ?? 0, maxAttempts: NO_LIMIT }, { action: 'failover' }]
  }
  return [{ action: 'failover' }]
}

// `enabled` means that only the rules decide, so the circuit breaker is off.
export const toDraft = (config: FailoverConfig): FailoverDraft => ({
  skipsUnhealthy: !config.enabled,
  cooldown: config.modelMismatchCooldownSeconds ?? 0,
  rules: (config.rules ?? []).map(rule => {
    const codes = rule.errorCodes
      .split(',')
      .map(code => code.trim())
      .filter(Boolean)
    const isRest = codes.length === 1 && codes[0].toLowerCase() === 'others'
    return {
      codes: isRest ? [] : codes,
      isRest,
      steps: (rule.actionChain?.length ? rule.actionChain : legacySteps(rule)).map(step =>
        step.action === 'retry'
          ? { action: step.action, maxAttempts: step.maxAttempts ?? 1, waitSeconds: step.waitSeconds ?? 0 }
          : { action: step.action }
      )
    }
  })
})

export const toConfig = ({ skipsUnhealthy, cooldown, rules }: FailoverDraft): FailoverConfig => ({
  enabled: !skipsUnhealthy,
  modelMismatchCooldownSeconds: Number(cooldown) || 0,
  rules: rules.map(({ codes, isRest, steps }) => ({
    errorCodes: isRest ? 'others' : codes.join(','),
    actionChain: steps.map(({ action, maxAttempts, waitSeconds }) =>
      action === 'retry'
        ? { action, maxAttempts: Number(maxAttempts), waitSeconds: Number(waitSeconds) || 0 }
        : { action }
    )
  }))
})

export const setAction = ({ steps }: RuleDraft, index: number, action: FailoverActionType) => {
  const step = steps[index]
  if (action !== 'retry') steps.splice(index + 1) // only a retry has a next step
  step.action = action
  delete step.maxAttempts
  delete step.waitSeconds
  if (action === 'retry') Object.assign(step, { maxAttempts: 3, waitSeconds: 5 })
}

// A new step goes before the step that ends the rule.
export const addStep = ({ steps }: RuleDraft) => {
  const endsAt = steps.findIndex(step => step.action !== 'retry')
  steps.splice(endsAt < 0 ? steps.length : endsAt, 0, { action: 'retry', maxAttempts: 3, waitSeconds: 5 })
}

export const repeatedCodes = (rules: RuleDraft[], index: number) =>
  rules[index].codes.flatMap(code => {
    const rule = rules.findIndex(other => other.codes.includes(code))
    return rule < index ? [{ code, rule }] : []
  })

export const waitingText = (steps: StepDraft[]) => {
  const { t } = i18n.global
  const retries = steps.filter(step => step.action === 'retry')
  if (!retries.length) return ''
  if (retries.some(step => Number(step.maxAttempts) >= NO_LIMIT)) return t('nextSettings.failover.noLimit')
  if (retries.some(step => !Number(step.waitSeconds))) return t('nextSettings.failover.asAsked')
  const seconds = retries.reduce((sum, step) => sum + Number(step.maxAttempts) * Number(step.waitSeconds), 0)
  const minutes = Math.floor(seconds / 60)
  const rest = seconds % 60
  const time = [minutes && `${minutes} min`, rest && `${rest} s`].filter(Boolean).join(' ')
  return time && t('nextSettings.failover.waitsUpTo', { time })
}

export const failoverProblem = ({ cooldown, rules }: FailoverDraft) => {
  const { t } = i18n.global
  if (Number(cooldown) < 0 || !Number.isInteger(Number(cooldown))) return t('nextSettings.failover.wholeSeconds')
  for (const [i, { codes, isRest, steps }] of rules.entries()) {
    const index = i + 1
    if (!isRest && !codes.length) return t('nextSettings.failover.noCodes', { index })
    const wrong = codes.find(code => !/^\d{3}(:\S+)?$/.test(code))
    if (wrong) return t('nextSettings.failover.wrongCode', { code: wrong, index })
    const retries = steps.filter(step => step.action === 'retry')
    if (retries.some(step => !Number.isInteger(step.maxAttempts) || Number(step.maxAttempts) < 1)) {
      return t('nextSettings.failover.wrongTimes', { index })
    }
    if (retries.some(step => !Number.isInteger(Number(step.waitSeconds)) || Number(step.waitSeconds) < 0)) {
      return t('nextSettings.failover.wrongWait', { index })
    }
  }
  return ''
}
