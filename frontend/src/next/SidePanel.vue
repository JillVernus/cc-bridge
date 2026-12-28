<template>
  <v-dialog :model-value="open" content-class="side-panel" transition="side-panel" @update:model-value="emit('close')">
    <section class="panel" role="dialog" aria-modal="true" :aria-labelledby="id">
      <header>
        <h2 :id="id">{{ title }}</h2>
        <slot name="header" />
        <button type="button" class="icon-button" :aria-label="t('common.close')" @click="emit('close')">
          <v-icon size="20">mdi-close</v-icon>
        </button>
      </header>
      <slot name="tabs" />
      <div class="body"><slot /></div>
      <footer v-if="$slots.footer"><slot name="footer" /></footer>
    </section>
  </v-dialog>
</template>

<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'

// `close` is a wish: the page decides, because there can be unsaved changes.
defineProps<{ open: boolean; title: string }>()
const emit = defineEmits<{ close: [] }>()

const { t } = useI18n()
const id = useId()
</script>

<style scoped>
.panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  border-left: 2px solid var(--text);
  background: var(--panel);
  color: var(--text);
}

header {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 12px 14px 8px 20px;
}

h2 {
  flex: 1;
  min-width: 0;
  margin: 0;
  font-size: 18px;
  font-weight: 650;
  overflow-wrap: anywhere;
}

.body {
  flex: 1;
  min-height: 0;
  padding: 4px 20px 24px;
  overflow: auto;
}

footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding: 12px 20px;
  border-top: 1px solid var(--line);
}

@media (max-width: 760px) {
  .panel {
    border-left: 0;
  }

  header {
    padding-left: 14px;
  }

  .body {
    padding: 0 14px 20px;
  }

  footer {
    padding: 10px 14px;
  }
}
</style>
