import { expect, test } from 'bun:test'

const source = await Bun.file(new URL('./PricingSettings.vue', import.meta.url)).text()

test('price refresh uses returned persisted prices and shows success or failure', () => {
  expect(source).toContain('await api.refreshPricing()')
  expect(source).toContain('pricingConfig.value = result.config')
  expect(source).toContain('v-if="errorMessage"')
  expect(source).toContain('v-if="refreshSummary"')
})

test('context switch updates only the switch, and editing retains imported tiers', () => {
  expect(source).toContain('await api.setBaseRateOnly(model, !enabled)')
  expect(source).toContain('pricing.baseRateOnly = !enabled')
  expect(source).toContain('longContextTiers: modelForm.value.longContextTiers')
  expect(source).toContain('baseRateOnly: modelForm.value.baseRateOnly')
  expect(source).toContain("t('pricing.contextSwitchLabel', { model })")
})
