<template>
  <details class="text-caption mt-1">
    <summary class="cursor-pointer">{{ baseRateOnly ? t('pricing.baseRateOnly') : t('pricing.tierDetails') }}</summary>
    <div v-for="tier in tiers" :key="tier.aboveInputTokens" class="mt-1">
      <div class="font-weight-medium">
        {{ t('pricing.aboveTokens', { tokens: tier.aboveInputTokens.toLocaleString('en-US') }) }}
      </div>
      <div v-if="tier.inputPrice !== undefined">{{ t('pricing.inputPrice') }}: ${{ tier.inputPrice }}</div>
      <div v-if="tier.outputPrice !== undefined">{{ t('pricing.outputPrice') }}: ${{ tier.outputPrice }}</div>
      <div v-if="tier.cacheCreationPrice !== undefined">
        {{ t('pricing.cacheCreationPrice') }}: ${{ tier.cacheCreationPrice }}
      </div>
      <div v-if="tier.cacheReadPrice !== undefined">{{ t('pricing.cacheReadPrice') }}: ${{ tier.cacheReadPrice }}</div>
    </div>
  </details>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ContextPriceTier } from '../services/api'

defineProps<{ tiers: ContextPriceTier[]; baseRateOnly?: boolean }>()
const { t } = useI18n()
</script>
