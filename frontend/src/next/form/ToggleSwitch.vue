<template>
  <label class="toggle" :class="{ disabled }">
    <input v-model="on" type="checkbox" role="switch" :disabled="disabled" />
    <span :class="{ 'visually-hidden': hideLabel }">{{ label }}</span>
  </label>
</template>

<script setup lang="ts">
defineProps<{ label: string; hideLabel?: boolean; disabled?: boolean }>()
const on = defineModel<boolean>({ default: false })
</script>

<style scoped>
.toggle {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  min-height: 32px;
  cursor: pointer;
}

.toggle.disabled {
  cursor: default;
  opacity: 0.6;
}

input {
  position: relative;
  flex: none;
  width: 38px;
  height: 20px;
  border-radius: 2px;
  background: var(--off);
  appearance: none;
  cursor: inherit;
}

input::before {
  position: absolute;
  top: 3px;
  left: 3px;
  width: 14px;
  height: 14px;
  background: var(--text);
  content: '';
  transition: transform 0.15s ease-out;
}

[data-scheme='light'] input::before {
  background: #fff;
}

input:checked {
  background: var(--brand);
}

input:checked::before {
  background: var(--brand-ink);
  transform: translateX(18px);
}

.visually-hidden {
  position: absolute;
  overflow: hidden;
  width: 1px;
  height: 1px;
  clip-path: inset(50%);
}
</style>
