<template>
  <v-icon v-if="isAccelerated(item)" size="12" class="ml-1" color="warning">mdi-flash</v-icon>
  <v-icon v-if="item.serviceTierOverridden" size="12" class="ml-1" color="info">mdi-auto-fix</v-icon>
  <v-icon v-if="xInitiator" size="12" class="ml-1" :color="xInitiator.color">{{ xInitiator.icon }}</v-icon>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { RequestLog } from '../../services/api'
import { isAccelerated, xInitiatorMark } from '../../utils/requestLogDisplay'

const props = defineProps<{ item: RequestLog }>()

const xInitiator = computed(() => xInitiatorMark(props.item))
</script>
