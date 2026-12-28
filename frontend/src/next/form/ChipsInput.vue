<template>
  <div class="chips">
    <span v-for="(chip, index) in chips" :key="chip" class="chip">
      {{ chip }}
      <button type="button" :aria-label="t('nextForm.remove', { name: chip })" @click="remove(index)">
        <v-icon size="14">mdi-close</v-icon>
      </button>
    </span>
    <input
      v-model="typed"
      class="input mono"
      :list="id"
      :aria-label="label"
      :placeholder="placeholder"
      autocomplete="off"
      spellcheck="false"
      @keydown.enter.prevent="add"
      @keydown.backspace="typed || remove(chips.length - 1)"
      @blur="add"
    />
    <datalist :id="id">
      <option v-for="suggestion in suggestions" :key="suggestion" :value="suggestion" />
    </datalist>
  </div>
</template>

<script setup lang="ts">
import { ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps<{ label: string; placeholder?: string; suggestions?: string[] }>()
const chips = defineModel<string[]>({ required: true })

const { t } = useI18n()
const id = useId()
const typed = ref('')

// Leaving the field adds the text as well, so that it is not lost.
const add = () => {
  const added = typed.value
    .split(',')
    .map(text => text.trim())
    .filter(Boolean)
  typed.value = ''
  const all = [...chips.value, ...added]
  const unique = all.filter((chip, i) => all.findIndex(other => other.toLowerCase() === chip.toLowerCase()) === i)
  if (unique.length !== chips.value.length) chips.value = unique
}
const remove = (index: number) => {
  if (index >= 0) chips.value = chips.value.filter((_, i) => i !== index)
}
</script>

<style scoped>
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  width: 100%;
}

.chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  height: 32px;
  padding: 0 4px 0 10px;
  border-radius: 3px;
  background: var(--raise);
  font: 13px var(--mono);
}

button {
  display: grid;
  flex: none;
  place-items: center;
  width: 24px;
  height: 24px;
  color: var(--soft);
}

button:hover {
  color: var(--text);
}

.input {
  flex: 1 1 200px;
  width: auto;
}
</style>
