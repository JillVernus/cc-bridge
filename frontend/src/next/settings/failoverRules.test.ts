import { describe, expect, test } from 'bun:test'
import type { FailoverConfig } from '../../services/api'
import {
  addStep,
  failoverProblem,
  repeatedCodes,
  setAction,
  toConfig,
  toDraft,
  waitingText,
  type StepDraft
} from './failoverRules'

const retry = (maxAttempts: number, waitSeconds: number) => ({ action: 'retry' as const, maxAttempts, waitSeconds })
const config: FailoverConfig = {
  enabled: true,
  modelMismatchCooldownSeconds: 60,
  rules: [
    { errorCodes: '401, 403', actionChain: [{ action: 'failover' }] },
    { errorCodes: '429', actionChain: [retry(3, 5), { action: 'failover' }] },
    { errorCodes: 'others', actionChain: [{ action: 'none' }] }
  ]
}
const draftWith = (steps: StepDraft[], codes = ['429']) => ({
  skipsUnhealthy: true,
  cooldown: 0,
  rules: [{ codes, isRest: false, steps }]
})

describe('failover rules', () => {
  test('are sent as they came, apart from spaces', () => {
    const draft = toDraft(config)
    expect(draft.skipsUnhealthy).toBe(false) // `enabled` turns the circuit breaker off
    expect(draft.rules.map(rule => rule.isRest)).toEqual([false, false, true])
    expect(toConfig(draft)).toEqual({
      ...config,
      rules: [{ ...config.rules[0], errorCodes: '401,403' }, ...config.rules.slice(1)]
    })
  })

  test('from before action chains become steps', () => {
    const stepsOf = (rule: object) =>
      toDraft({ enabled: false, rules: [{ errorCodes: '500', ...rule }] }).rules[0].steps
    expect(stepsOf({ action: 'suspend_channel' })).toEqual([{ action: 'suspend' }])
    expect(stepsOf({ action: 'failover_immediate' })).toEqual([{ action: 'failover' }])
    expect(stepsOf({ action: 'failover_threshold', threshold: 3 })).toEqual([retry(3, 0), { action: 'failover' }])
    expect(stepsOf({ action: 'retry_wait', waitSeconds: 20 })).toEqual([retry(99, 20), { action: 'failover' }])
  })

  test('a new step goes before the one that ends the rule', () => {
    const rule = draftWith([{ action: 'failover' }]).rules[0]
    addStep(rule)
    expect(rule.steps.map(step => step.action)).toEqual(['retry', 'failover'])
  })

  test('nothing comes after a step that ends the rule', () => {
    const rule = draftWith([retry(3, 5), { action: 'failover' }]).rules[0]
    setAction(rule, 1, 'suspend')
    expect(rule.steps.map(step => step.action)).toEqual(['retry', 'suspend'])
    setAction(rule, 0, 'none')
    expect(rule.steps).toEqual([{ action: 'none' }])
  })

  test('say how long they wait', () => {
    expect(waitingText([{ action: 'failover' }])).toBe('')
    expect(waitingText([retry(5, 20), { action: 'failover' }])).toContain('1 min 40 s')
    expect(waitingText([retry(3, 0)])).toContain('as long as the provider asks')
    expect(waitingText([retry(99, 20)])).toContain('no practical limit')
  })

  test('name what is wrong', () => {
    expect(failoverProblem(draftWith([{ action: 'failover' }]))).toBe('')
    expect(failoverProblem(draftWith([{ action: 'failover' }], []))).toContain('no error code')
    expect(failoverProblem(draftWith([{ action: 'failover' }], ['5xx']))).toContain('5xx')
    expect(failoverProblem(draftWith([{ action: 'retry', maxAttempts: '', waitSeconds: 5 }]))).toContain(
      'at least once'
    )
    expect(failoverProblem(draftWith([retry(1, -1)]))).toContain('whole number')
    const rules = [...draftWith([{ action: 'failover' }]).rules, ...draftWith([{ action: 'none' }]).rules]
    expect(repeatedCodes(rules, 1)).toEqual([{ code: '429', rule: 0 }])
    expect(repeatedCodes(rules, 0)).toEqual([])
  })
})
