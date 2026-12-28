<template>
  <span class="running-time">{{ elapsed }}</span>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'

// How long a request has been running.
const props = defineProps<{ since: string }>()

const now = ref(Date.now())
const elapsed = computed(() => `${(Math.max(0, now.value - Date.parse(props.since)) / 1000).toFixed(1)}s`)
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  timer = setInterval(() => {
    now.value = Date.now()
  }, 100)
})
onUnmounted(() => clearInterval(timer))
</script>
