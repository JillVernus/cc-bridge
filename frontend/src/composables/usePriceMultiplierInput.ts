import { reactive, type Ref } from 'vue'
import type { TokenPriceMultipliers } from '../services/api'

const KINDS = ['inputMultiplier', 'outputMultiplier', 'cacheCreationMultiplier', 'cacheReadMultiplier'] as const

// 1 is the normal price
const isSet = (multiplier?: number) => multiplier !== undefined && multiplier !== 1
export const hasPriceMultiplier = (multipliers: TokenPriceMultipliers) => KINDS.some(kind => isSet(multipliers[kind]))

// The price multipliers in the channel form, and the inputs for a new one.
export const usePriceMultiplierInput = (priceMultipliers: Ref<Record<string, TokenPriceMultipliers>>) => {
  const empty = () => ({ model: '', ...Object.fromEntries(KINDS.map(kind => [kind, undefined])) })
  const typed = reactive<{ model: string } & TokenPriceMultipliers>(empty())
  const reset = () => Object.assign(typed, empty())

  const add = () => {
    const model = typed.model.trim()
    if (!model || priceMultipliers.value[model]) return
    priceMultipliers.value[model] = Object.fromEntries(
      KINDS.filter(kind => isSet(typed[kind])).map(kind => [kind, typed[kind]])
    )
    reset()
  }
  const remove = (model: string) => {
    delete priceMultipliers.value[model]
  }

  return { typed, add, remove, reset }
}
