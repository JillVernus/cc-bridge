<template>
  <div class="tabs" role="tablist" @keydown.left="move(-1)" @keydown.right="move(1)">
    <button
      v-for="tab in tabs"
      :key="tab.id"
      ref="buttons"
      type="button"
      role="tab"
      :aria-selected="tab.id === current"
      :tabindex="tab.id === current ? 0 : -1"
      @click="current = tab.id"
    >
      {{ tab.label }}<i v-if="tab.marked" />
    </button>
  </div>
</template>

<script setup lang="ts" generic="T extends string">
import { useTemplateRef } from 'vue'

const props = defineProps<{ tabs: { id: T; label: string; marked?: boolean }[] }>()
const current = defineModel<T>({ required: true })

const buttons = useTemplateRef<HTMLButtonElement[]>('buttons')
const move = (step: number) => {
  const { tabs } = props
  const next = (tabs.findIndex(tab => tab.id === current.value) + step + tabs.length) % tabs.length
  current.value = tabs[next].id
  buttons.value?.[next]?.focus()
}
</script>

<style scoped>
.tabs {
  display: flex;
  flex: none;
  gap: 2px;
  padding: 0 10px;
  overflow-x: auto;
  border-bottom: 1px solid var(--line);
}

button {
  height: 40px;
  padding: 0 10px;
  border-bottom: 3px solid transparent;
  color: var(--soft);
  white-space: nowrap;
}

button:hover {
  color: var(--text);
}

button[aria-selected='true'] {
  border-color: var(--brand);
  color: var(--text);
  font-weight: 600;
}

button:focus-visible {
  outline-offset: -3px;
}

i {
  display: inline-block;
  width: 7px;
  height: 7px;
  margin-left: 6px;
  background: var(--bad);
}
</style>
