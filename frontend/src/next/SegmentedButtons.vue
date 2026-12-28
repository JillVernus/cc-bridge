<template>
  <div class="segments" role="group" :aria-label="label">
    <button
      v-for="option in options"
      :key="option.value"
      type="button"
      :aria-pressed="option.value === chosen"
      @click="chosen = option.value"
    >
      {{ option.label
      }}<span v-if="option.count !== undefined" class="count">{{ option.count.toLocaleString('en') }}</span>
    </button>
  </div>
</template>

<script setup lang="ts" generic="T extends string">
defineProps<{ label: string; options: { value: T; label: string; count?: number }[] }>()
const chosen = defineModel<T>({ required: true })
</script>

<style scoped>
.segments {
  display: flex;
  overflow: hidden;
  border: 1px solid var(--line);
  border-radius: 3px;
}

button {
  height: 30px;
  padding: 0 11px;
  color: var(--soft);
  white-space: nowrap;
}

button:hover {
  color: var(--text);
}

button[aria-pressed='true'] {
  background: var(--raise);
  color: var(--text);
  font-weight: 600;
}

button:focus-visible {
  outline-offset: -2px;
}

.count {
  margin-left: 6px;
  color: var(--faint);
  font: 12.5px var(--mono);
}

@media (max-width: 1100px) {
  button {
    height: 38px;
  }
}

@media (max-width: 760px) {
  button {
    flex: 1;
    padding: 0 8px;
  }
}
</style>
