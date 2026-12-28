<template>
  <input v-bind="$attrs" v-model.trim="text" class="input mono" :list="id" autocomplete="off" spellcheck="false" />
  <datalist :id="id">
    <option v-for="suggestion in suggestions" :key="suggestion" :value="suggestion" />
  </datalist>
</template>

<script setup lang="ts">
import { useId } from 'vue'

defineOptions({ inheritAttrs: false })
defineProps<{ suggestions?: string[] }>()
const text = defineModel<string>({ default: '' })

const id = useId()
</script>
