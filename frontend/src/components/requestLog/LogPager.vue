<template>
  <div class="d-flex align-center">
    <v-btn variant="text" size="small" :disabled="requests.offset === 0" @click="requests.previousPage">
      {{ t('requestLog.prevPage') }}
    </v-btn>
    <span class="text-caption mx-2" :class="textClass">
      {{ requests.offset + 1 }} - {{ Math.min(requests.offset + requests.pageSize, requests.total) }} /
      {{ requests.total }}
    </span>
    <v-btn variant="text" size="small" :disabled="!requests.hasMore" @click="requests.nextPage">
      {{ t('requestLog.nextPage') }}
    </v-btn>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { RequestLogs } from '../../composables/useRequestLogs'

defineProps<{ requests: RequestLogs; textClass?: string }>()

const { t } = useI18n()
</script>
