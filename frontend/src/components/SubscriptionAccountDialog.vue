<template>
  <v-dialog v-model="open" max-width="560" :persistent="saving">
    <v-card>
      <v-card-title class="text-wrap">{{
        t(editingKey ? 'forwardProxy.renameAccount' : 'forwardProxy.identifyAccount')
      }}</v-card-title>
      <v-card-text>
        <template v-if="!editingKey">
          <p class="mb-3">{{ t('forwardProxy.identifyAccountHint') }}</p>
          <v-alert v-if="!observing" type="warning" variant="tonal" class="mb-3">
            {{ t('forwardProxy.identifyDisconnected') }}
            <v-btn :disabled="!connected" variant="text" @click="identify">{{
              t('forwardProxy.identifyRestart')
            }}</v-btn>
          </v-alert>
          <p v-else-if="!candidates.length" role="status" class="text-medium-emphasis mb-3">
            {{ t('forwardProxy.identifyWaiting') }}
          </p>
          <v-alert v-if="candidates.length > 1" type="warning" variant="tonal" class="mb-3">
            {{ t('forwardProxy.identifyMultiple') }}
          </v-alert>
          <v-list v-if="candidates.length" class="subscription-identification-list">
            <v-list-item v-for="candidate in candidates" :key="candidate.key" class="px-0">
              <v-list-item-title class="text-wrap">{{ displaySubscriptionAccount(candidate.key) }}</v-list-item-title>
              <div class="text-caption text-medium-emphasis text-break">{{ candidate.key }}</div>
              <div class="text-caption text-medium-emphasis">
                {{ candidate.model }} ·
                {{ candidate.initialTime ? new Date(candidate.initialTime).toLocaleTimeString() : '' }} ·
                {{ t('forwardProxy.identifyRequestCount', { count: candidate.requests }) }}
              </div>
              <v-btn size="small" variant="tonal" class="mt-2" @click="rename(candidate.key)">
                {{ t('forwardProxy.nameThisAccount') }}
              </v-btn>
            </v-list-item>
          </v-list>
        </template>
        <template v-else>
          <p class="mb-1 text-break">{{ displaySubscriptionAccount(editingKey) }}</p>
          <p class="text-caption text-medium-emphasis text-break mb-4">{{ editingKey }}</p>
          <v-form id="subscription-account-label-form" @submit.prevent="save">
            <v-text-field
              v-model="label"
              :label="t('forwardProxy.codexUsageAliasLabel')"
              :placeholder="t('forwardProxy.codexUsageAliasPlaceholder')"
              :hint="t('forwardProxy.accountLabelFallbackHint')"
              persistent-hint
              maxlength="64"
              autofocus
              :disabled="saving"
              :error-messages="error"
              @update:model-value="error = ''"
            />
          </v-form>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn :disabled="saving" @click="open = false">{{ t('common.cancel') }}</v-btn>
        <v-btn
          v-if="editingKey"
          type="submit"
          form="subscription-account-label-form"
          color="primary"
          variant="tonal"
          :loading="saving"
        >
          {{ t('forwardProxy.saveAccountLabel') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../services/api'
import {
  applySubscriptionAliases,
  displaySubscriptionAccount,
  subscriptionAliases
} from '../composables/useSubscriptionAccounts'
import {
  SubscriptionIdentification,
  type ObservedSubscriptionAccount,
  type SubscriptionRequestEvent
} from '../utils/subscriptionIdentification'

const props = defineProps<{ connected: boolean }>()
const { t } = useI18n()
const open = ref(false)
const editingKey = ref('')
const label = ref('')
const saving = ref(false)
const error = ref('')
const observing = ref(false)
const candidates = ref<ObservedSubscriptionAccount[]>([])
let identification = new SubscriptionIdentification()
let mounted = true
onUnmounted(() => {
  mounted = false
})

const identify = () => {
  if (!props.connected) return
  identification = new SubscriptionIdentification()
  candidates.value = []
  editingKey.value = ''
  observing.value = true
  open.value = true
}

const rename = (key: string) => {
  observing.value = false
  editingKey.value = key
  label.value = subscriptionAliases.value[key] ?? ''
  error.value = ''
  open.value = true
}

const observe = (kind: 'created' | 'updated', event: SubscriptionRequestEvent) => {
  if (!open.value || !observing.value) return
  identification.observe(kind, event)
  candidates.value = [...identification.accounts.values()]
}

watch(
  () => props.connected,
  connected => {
    if (!connected) observing.value = false
  }
)

const save = async () => {
  if (saving.value || !editingKey.value) return
  const separator = editingKey.value.indexOf(':')
  const provider = editingKey.value.slice(0, separator) as 'codex' | 'claude'
  const accountId = editingKey.value.slice(separator + 1)
  saving.value = true
  error.value = ''
  try {
    const result = await api.setForwardProxySubscriptionAlias(provider, accountId, label.value)
    if (!mounted) return
    applySubscriptionAliases(result.aliases)
    open.value = false
  } catch (e) {
    console.error('Failed to save account label:', e)
    if (mounted) error.value = t('forwardProxy.saveAccountLabelFailed')
  } finally {
    saving.value = false
  }
}

defineExpose({ identify, rename, observe })
</script>
