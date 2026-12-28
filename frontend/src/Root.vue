<template>
  <component
    :is="newUi"
    v-if="shown === 'new'"
    :theme="newUiTheme"
    @update:theme="setNewUiTheme"
    @classic="chooseClassic"
    @portal-user="showClassic"
  />
  <App v-else-if="shown === 'classic'" @new-ui="chooseNew" />
</template>

<script setup lang="ts">
import App from './App.vue'
import { useUiVersion } from './composables/useUiVersion'

const { shown, newUi, newUiTheme, setNewUiTheme, chooseNew, chooseClassic, showClassic } = useUiVersion({
  load: async () => (await import('./next/NextApp.vue')).default,
  reload: () => window.location.reload()
})
</script>
