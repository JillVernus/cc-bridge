<template>
  <header class="page-header">
    <button
      type="button"
      class="icon-button menu-button"
      :aria-label="t('next.openMenu')"
      :aria-expanded="menuOpen"
      @click="menuOpen = true"
    >
      <v-icon size="20">mdi-menu</v-icon>
    </button>
    <h1>{{ title }}</h1>
    <slot />
  </header>
</template>

<script setup lang="ts">
import { inject, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { menuOpenKey } from './menu'

defineProps<{ title: string }>()

const { t } = useI18n()
const menuOpen = inject(menuOpenKey, ref(false))
</script>

<style scoped>
.page-header {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 12px;
  min-height: 34px;
  margin-bottom: 12px;
}

h1 {
  margin: 0 auto 0 0;
  font-size: 20px;
  font-weight: 650;
}

.page-header .menu-button {
  display: none;
}

@media (max-width: 1100px) {
  .page-header .menu-button {
    display: inline-grid;
  }
}
</style>
