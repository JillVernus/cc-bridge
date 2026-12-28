import { expect, test } from 'bun:test'
import type { ModelPricing } from '../../services/api'
import { cachePrice, priceProblem, toPrice, toPriceDraft } from './priceForm'

const full: ModelPricing = {
  inputPrice: 5,
  outputPrice: 25,
  cacheReadPrice: 0,
  description: 'Large',
  exportToModels: false,
  baseRateOnly: true,
  longContextTiers: [{ aboveInputTokens: 200_000, inputPrice: 10 }],
  priority: { inputPrice: 12, longContextTiers: [{ aboveInputTokens: 200_000, outputPrice: 60 }] }
}

test('prices that were only looked at stay the same', () => {
  const { ultrafast, ...price } = toPrice(toPriceDraft('opus', full))
  expect(price).toEqual(full)
  expect(ultrafast).toBeUndefined()
})

test('an empty cache price is not a free one', () => {
  const price = toPrice(toPriceDraft('opus', { inputPrice: 4, outputPrice: 20, cacheCreationPrice: null }))
  expect(price.cacheCreationPrice).toBeUndefined()
  expect(cachePrice(price, 'cacheCreationPrice')).toEqual({ amount: 5, isDerived: true })
  expect(cachePrice(price, 'cacheReadPrice')).toEqual({ amount: 0.4, isDerived: true })
  expect(cachePrice(full, 'cacheReadPrice')).toEqual({ amount: 0, isDerived: false })
})

test('long context prices are sent from low to high', () => {
  const draft = toPriceDraft('opus', full)
  draft.groups.standard.tiers.push({ ...draft.groups.standard.tiers[0], aboveInputTokens: 100_000 })
  expect(toPrice(draft).longContextTiers?.map(tier => tier.aboveInputTokens)).toEqual([100_000, 200_000])
})

test('names what is wrong', () => {
  const draft = toPriceDraft('opus', full)
  expect(priceProblem(draft, [])).toBeNull()
  expect(priceProblem(draft, ['opus'])).toBe('taken')
  expect(priceProblem({ ...draft, name: ' ' }, [])).toBe('noName')
  expect(priceProblem(toPriceDraft('new'), [])).toBe('noPrice')
  draft.groups.priority.outputPrice = -1
  expect(priceProblem(draft, [])).toBe('negative')
  draft.groups.priority.outputPrice = ''
  draft.groups.priority.tiers[0].aboveInputTokens = ''
  expect(priceProblem(draft, [])).toBe('noThreshold')
})
