<template>
  <v-menu location="top">
    <template #activator="{ props: activator }">
      <button
        v-bind="activator"
        type="button"
        class="icon-button"
        :title="t('theme.title')"
        :aria-label="t('theme.title')"
      >
        <v-icon size="18">mdi-theme-light-dark</v-icon>
      </button>
    </template>
    <v-list density="compact">
      <v-list-item
        v-for="option in newThemes"
        :key="option"
        :title="t(option === 'light' ? 'theme.newLight' : 'theme.newDark')"
        :active="theme === option"
        @click="emit('update:theme', option)"
      />
      <v-divider class="my-1" />
      <v-list-item
        v-for="option in classicThemes"
        :key="option"
        :title="t(classicNames[option])"
        @click="showClassic(option)"
      />
    </v-list>
  </v-menu>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { NewUiTheme } from '../composables/useUiVersion'
import { classicThemes, storeClassicTheme, type ClassicTheme } from '../utils/classicTheme'

defineProps<{ theme: NewUiTheme }>()
const emit = defineEmits<{ 'update:theme': [theme: NewUiTheme]; classic: [] }>()

const { t } = useI18n()

const newThemes: NewUiTheme[] = ['light', 'dark']
const classicNames: Record<ClassicTheme, string> = {
  'retro-light': 'theme.retroLight',
  'retro-dark': 'theme.retroDark',
  'retro-deep-dark': 'theme.retroDeepDark',
  'minimal-dark': 'theme.minimalDark'
}

const showClassic = (theme: ClassicTheme) => {
  storeClassicTheme(theme)
  emit('classic')
}
</script>
