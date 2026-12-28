<template>
  <button type="button" class="button reset" @click="asks = true">{{ t('nextSettings.reset') }}</button>
  <ConfirmDialog
    v-model="asks"
    :title="t('nextSettings.resetTitle')"
    :text="text"
    :action="t('nextSettings.reset')"
    danger
    @confirm="confirm"
  />
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ConfirmDialog from '../ConfirmDialog.vue'

const props = defineProps<{
  text: string
  run: (action: () => Promise<string>) => Promise<boolean>
  reset: () => Promise<void>
}>()

const { t } = useI18n()
const asks = ref(false)
const confirm = async () => {
  asks.value = false
  await props.run(async () => {
    await props.reset()
    return t('nextSettings.resetDone')
  })
}
</script>

<style scoped>
.reset {
  margin-left: auto;
}
</style>
