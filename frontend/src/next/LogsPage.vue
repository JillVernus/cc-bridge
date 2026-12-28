<template>
  <PageHeader :title="t('next.logs')">
    <button type="button" class="button" :aria-expanded="showTraffic" @click="showTraffic = !showTraffic">
      <v-icon size="18">mdi-chart-line</v-icon>
      {{ t(showTraffic ? 'next.hideTraffic' : 'next.showTraffic') }}
    </button>
  </PageHeader>
  <v-card v-if="showTraffic" class="mb-4">
    <GlobalStatsChart
      :from="range?.from"
      :to="range?.to"
      :auto-refresh="isPolling"
      current-user-role="admin"
      :admin-scope="scope"
    />
  </v-card>
  <RequestLogTable
    v-model:admin-scope="scope"
    current-user-role="admin"
    @date-range-change="range = $event"
    @polling-enabled-change="isPolling = $event"
  />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import GlobalStatsChart from '../components/GlobalStatsChart.vue'
import RequestLogTable from '../components/RequestLogTable.vue'
import type { PortalDataScope } from '../services/api'
import PageHeader from './PageHeader.vue'

const scope = defineModel<PortalDataScope>('scope', { required: true })
const showTraffic = defineModel<boolean>('showTraffic', { required: true })

const { t } = useI18n()
const range = ref<{ from: string; to: string } | null>(null)
// The chart asks for new numbers itself only while the log does not get them live.
const isPolling = ref(false)
</script>
