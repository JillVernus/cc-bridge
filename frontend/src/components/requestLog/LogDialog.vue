<template>
  <v-dialog v-model="shown" :max-width="width">
    <v-card class="modal-card" :style="{ maxHeight }">
      <v-card-title class="d-flex align-center modal-header pa-4" :class="color && `text-${color}`">
        <v-icon v-if="icon" class="mr-2" :color="color">{{ icon }}</v-icon>
        {{ title }}
        <v-spacer />
        <v-btn icon variant="text" size="small" class="modal-action-btn" @click="shown = false">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          v-if="confirmColor"
          icon
          variant="flat"
          size="small"
          :color="confirmColor"
          :loading="confirming"
          :disabled="confirmDisabled"
          class="modal-action-btn"
          @click="emit('confirm')"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">
        <slot />
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
withDefaults(defineProps<{
  title: string
  width: number
  maxHeight?: string
  icon?: string
  color?: string // of the title and its icon
  confirmColor?: string // shows a confirm button
  confirming?: boolean
  confirmDisabled?: boolean
}>(), { maxHeight: '85vh' })
const emit = defineEmits<{ confirm: [] }>()
const shown = defineModel<boolean>({ required: true })
</script>

<style scoped>
/* Modal card structure */
.modal-card {
  display: flex;
  flex-direction: column;
}

.modal-header {
  flex-shrink: 0;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}

.modal-content {
  flex: 1;
  overflow-y: auto;
  min-height: 0;
  padding: 16px;
}

/* iOS-style action buttons */
.modal-action-btn {
  width: 36px;
  height: 36px;
}
</style>
