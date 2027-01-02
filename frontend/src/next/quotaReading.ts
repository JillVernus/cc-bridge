import { ref, watch } from 'vue'
import { loadStored, saveStored } from '../utils/storage'

export const READINGS = ['remaining', 'used'] as const

const KEY = 'newUiQuotaReading'

// Whether quotas show what is left or what is used. One choice for every page, so that an account reads the same.
export const quotaReading = ref<(typeof READINGS)[number]>(loadStored(KEY) === 'used' ? 'used' : 'remaining')
watch(quotaReading, value => saveStored(KEY, value))

export const shownPercent = (left: number) => (quotaReading.value === 'used' ? 100 - left : left)
