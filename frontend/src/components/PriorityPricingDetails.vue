<template>
  <details class="text-caption mt-1">
    <summary class="cursor-pointer">{{ t(ultrafast ? 'pricing.ultrafastRates' : 'pricing.priorityRates') }}</summary>
    <div v-for="field in fields" :key="field">
      {{ t('pricing.' + field) }}: {{ pricing?.[field] == null ? t('pricing.standardRateFallback') : '$' + pricing[field] }}
    </div>
    <ContextPricingDetails
      v-if="pricing?.longContextTiers?.length"
      :tiers="pricing.longContextTiers"
      :base-rate-only="baseRateOnly"
    />
  </details>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { PriorityPricing } from '../services/api'
import ContextPricingDetails from './ContextPricingDetails.vue'

defineProps<{ ultrafast?: boolean; pricing?: PriorityPricing; baseRateOnly?: boolean }>()
const { t } = useI18n()
const fields = ['inputPrice', 'outputPrice', 'cacheCreationPrice', 'cacheReadPrice'] as const
</script>
