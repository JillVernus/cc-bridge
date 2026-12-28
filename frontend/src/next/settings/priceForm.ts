import type { ContextPriceTier, ModelPricing, PriorityPricing } from '../../services/api'

export const RATES = ['inputPrice', 'outputPrice', 'cacheCreationPrice', 'cacheReadPrice'] as const
export const GROUPS = ['standard', 'priority', 'ultrafast'] as const
export type RateGroup = (typeof GROUPS)[number]

// Empty inputs hold ''. An empty rate is not a free one: it follows another rate.
export type RateDraft = Record<(typeof RATES)[number], number | ''>
export type TierDraft = RateDraft & { aboveInputTokens: number | '' }
export interface PriceDraft {
  name: string
  description: string
  isListed: boolean
  baseRateOnly: boolean
  groups: Record<RateGroup, RateDraft & { tiers: TierDraft[] }>
}

const ratesOf = (rates?: PriorityPricing | ContextPriceTier): RateDraft =>
  Object.fromEntries(RATES.map(rate => [rate, rates?.[rate] ?? ''])) as RateDraft
const groupOf = (rates?: PriorityPricing) => ({
  ...ratesOf(rates),
  tiers: (rates?.longContextTiers ?? []).map(tier => ({ ...ratesOf(tier), aboveInputTokens: tier.aboveInputTokens }))
})

export const toPriceDraft = (name: string, price?: ModelPricing): PriceDraft => ({
  name,
  description: price?.description ?? '',
  isListed: price?.exportToModels !== false,
  baseRateOnly: price?.baseRateOnly ?? false,
  groups: { standard: groupOf(price), priority: groupOf(price?.priority), ultrafast: groupOf(price?.ultrafast) }
})

const givenRates = (rates: RateDraft) =>
  Object.fromEntries(RATES.filter(rate => rates[rate] !== '').map(rate => [rate, rates[rate]]))
const priceOf = ({ tiers, ...rates }: PriceDraft['groups'][RateGroup]) => {
  const longContextTiers = tiers
    .map(tier => ({ aboveInputTokens: Number(tier.aboveInputTokens), ...givenRates(tier) }))
    .sort((a, b) => a.aboveInputTokens - b.aboveInputTokens)
  const price: PriorityPricing = { ...givenRates(rates), ...(longContextTiers.length ? { longContextTiers } : {}) }
  return Object.keys(price).length ? price : undefined
}

export const toPrice = ({ description, isListed, baseRateOnly, groups }: PriceDraft): ModelPricing => ({
  ...priceOf(groups.standard),
  inputPrice: Number(groups.standard.inputPrice),
  outputPrice: Number(groups.standard.outputPrice),
  description: description.trim() || undefined,
  exportToModels: isListed,
  baseRateOnly,
  priority: priceOf(groups.priority),
  ultrafast: priceOf(groups.ultrafast)
})

export type PriceProblem = 'noName' | 'taken' | 'noPrice' | 'negative' | 'noThreshold'
export const priceProblem = ({ name, groups }: PriceDraft, taken: string[]): PriceProblem | null => {
  if (!name.trim()) return 'noName'
  if (taken.includes(name.trim())) return 'taken'
  if (groups.standard.inputPrice === '' || groups.standard.outputPrice === '') return 'noPrice'
  const tiers = Object.values(groups).flatMap(group => group.tiers)
  if ([...Object.values(groups), ...tiers].some(rates => RATES.some(rate => Number(rates[rate]) < 0))) return 'negative'
  return tiers.some(tier => !Number.isInteger(tier.aboveInputTokens) || Number(tier.aboveInputTokens) < 1)
    ? 'noThreshold'
    : null
}

export const hasLongContext = ({ longContextTiers, priority, ultrafast }: ModelPricing) =>
  [longContextTiers, priority?.longContextTiers, ultrafast?.longContextTiers].some(tiers => tiers?.length)

// What the server charges when a model has no price for the cache.
export const cachePrice = (price: ModelPricing, rate: 'cacheCreationPrice' | 'cacheReadPrice') => {
  const own = price[rate]
  const amount = own ?? Number((price.inputPrice * (rate === 'cacheReadPrice' ? 0.1 : 1.25)).toPrecision(6))
  return { amount, isDerived: own === null || own === undefined }
}
