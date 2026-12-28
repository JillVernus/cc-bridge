<template>
  <span ref="element">{{ value }}</span>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'

// A value that lights up when it changes.
const props = defineProps<{ value: string }>()

const element = ref<HTMLElement | null>(null)
watch(
  () => props.value,
  () => {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return
    element.value?.animate(
      [{ background: 'color-mix(in srgb, var(--brand) 38%, transparent)' }, { background: 'transparent' }],
      { duration: 1100, easing: 'ease-out' }
    )
  },
  { flush: 'post' }
)
</script>
