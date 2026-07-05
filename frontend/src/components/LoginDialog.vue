<template>
  <v-dialog :model-value="modelValue" persistent max-width="420">
    <v-card class="login-card" rounded="lg">
      <v-card-title class="d-flex align-center px-5 pt-5 pb-2">
        <v-icon class="mr-3" size="24">mdi-shield-account</v-icon>
        <span class="text-h6">{{ t('auth.loginTitle') }}</span>
      </v-card-title>

      <v-card-text class="px-5 pb-5">
        <v-alert v-if="error" type="error" variant="tonal" density="comfortable" class="mb-4">
          {{ error }}
        </v-alert>

        <v-form @submit.prevent="submit">
          <v-text-field
            v-model="username"
            :label="t('auth.username')"
            variant="outlined"
            prepend-inner-icon="mdi-account"
            autocomplete="username"
            :rules="[value => !!value || t('auth.enterUsername')]"
            required
            autofocus
          />

          <v-text-field
            v-model="password"
            :label="t('auth.password')"
            type="password"
            variant="outlined"
            prepend-inner-icon="mdi-lock"
            autocomplete="current-password"
            :rules="[value => !!value || t('auth.enterPassword')]"
            required
            @keyup.enter="submit"
          />

          <v-btn type="submit" color="primary" block size="large" class="mt-2" :loading="loading">
            {{ t('auth.login') }}
          </v-btn>
        </v-form>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  modelValue: boolean
  loading?: boolean
  error?: string
}>()

const emit = defineEmits<{
  (e: 'submit', payload: { username: string; password: string }): void
}>()

const { t } = useI18n()

const username = ref('')
const password = ref('')

const clearPassword = () => {
  password.value = ''
}

const submit = () => {
  if (props.loading) return
  if (!username.value.trim() || !password.value) return
  emit('submit', { username: username.value.trim(), password: password.value })
}

watch(
  () => props.modelValue,
  modelValue => {
    if (!modelValue) {
      clearPassword()
    }
  }
)

watch(
  () => props.loading,
  loading => {
    if (!loading && props.modelValue) {
      clearPassword()
    }
  }
)
</script>

<style scoped>
.login-card {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}
</style>
