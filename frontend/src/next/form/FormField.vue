<template>
  <div class="field" :class="{ wide }" role="group" :aria-labelledby="id">
    <div>
      <div :id="id" class="label">{{ label }}</div>
      <p v-if="hint">{{ hint }}</p>
    </div>
    <div class="controls"><slot /></div>
  </div>
</template>

<script setup lang="ts">
import { useId } from 'vue'

// `wide` puts the controls below the label.
defineProps<{ label: string; hint?: string; wide?: boolean }>()

const id = useId()
</script>

<style scoped>
.field {
  display: grid;
  grid-template-columns: minmax(0, 200px) minmax(0, 1fr);
  gap: 6px 28px;
  padding: 14px 0;
}

.field + .field {
  border-top: 1px solid var(--line);
}

.field.wide {
  grid-template-columns: minmax(0, 1fr);
}

.label {
  font-weight: 600;
}

p {
  margin: 3px 0 0;
  color: var(--soft);
  font-size: 13px;
}

.controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  align-content: flex-start;
  gap: 8px 10px;
  min-width: 0;
  min-height: 32px;
}

@media (max-width: 760px) {
  .field {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
