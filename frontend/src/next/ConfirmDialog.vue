<template>
  <v-dialog v-model="open" max-width="440" :persistent="persistent">
    <form class="ask" role="alertdialog" :aria-labelledby="id" @submit.prevent="emit('confirm')">
      <h2 :id="id">{{ title }}</h2>
      <p>{{ text }}</p>
      <slot />
      <div class="actions">
        <button type="button" class="button" :disabled="busy" @click="open = false">
          {{ cancel ?? t('common.cancel') }}
        </button>
        <button type="submit" class="button primary" :class="{ danger }" :disabled="busy || incomplete">
          {{ action }}
        </button>
      </div>
    </form>
  </v-dialog>
</template>

<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps<{
  title: string
  text: string
  action: string
  cancel?: string
  danger?: boolean
  busy?: boolean
  incomplete?: boolean // the inputs in the slot do not make sense yet
  persistent?: boolean // a click outside does not close it
}>()
const emit = defineEmits<{ confirm: [] }>()
const open = defineModel<boolean>({ required: true })

const { t } = useI18n()
const id = useId()
</script>

<style scoped>
.ask {
  padding: 18px 20px;
  border: 2px solid var(--text);
  background: var(--panel);
  box-shadow: 5px 5px 0 var(--shadow);
  color: var(--text);
}

h2 {
  margin: 0 0 6px;
  font-size: 17px;
  font-weight: 650;
  overflow-wrap: anywhere;
}

p {
  margin: 0;
  color: var(--soft);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 18px;
}
</style>
