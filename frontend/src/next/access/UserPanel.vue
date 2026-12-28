<template>
  <EditPanel
    :open="open"
    :title="user?.username ?? ''"
    :action="t('nextForm.save')"
    :draft="draft"
    :busy="busy"
    @close="emit('close')"
    @save="save"
  >
    <FormField :label="t('nextAccess.endpointsTitle')" :hint="t('nextAccess.users.endpointsHint')">
      <EndpointChoice v-model="draft.access.allowedEndpoints" :endpoints="POOLS" />
    </FormField>
    <FormField :label="t('nextAccess.models')" :hint="t('nextAccess.modelsHint')">
      <ChipsInput
        v-model="draft.access.allowedModels"
        :label="t('nextAccess.models')"
        :placeholder="t('nextAccess.modelsPlaceholder')"
        :suggestions="models"
      />
    </FormField>
    <template v-if="user?.role === 'user'">
      <FormField :label="t('nextAccess.users.company')" :hint="t('nextAccess.users.companyHint')">
        <input
          v-model="draft.billing.companyName"
          class="input"
          maxlength="200"
          :aria-label="t('nextAccess.users.company')"
        />
      </FormField>
      <FormField :label="t('nextAccess.users.address')">
        <textarea
          v-model="draft.billing.address"
          class="input"
          rows="3"
          maxlength="1000"
          :aria-label="t('nextAccess.users.address')"
        />
      </FormField>
      <FormField :label="t('nextAccess.users.contact')">
        <input v-model="draft.billing.attn" class="input" maxlength="200" :aria-label="t('nextAccess.users.contact')" />
      </FormField>
    </template>
  </EditPanel>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PortalUser, UpdateUserBillingProfileRequest, UpdateUserPermissionsRequest } from '../../services/api'
import EditPanel from '../EditPanel.vue'
import ChipsInput from '../form/ChipsInput.vue'
import FormField from '../form/FormField.vue'
import EndpointChoice from './EndpointChoice.vue'
import { POOLS } from './endpoints'

export interface UserChanges {
  access?: UpdateUserPermissionsRequest
  billing?: UpdateUserBillingProfileRequest
}

const props = defineProps<{ open: boolean; user: PortalUser | null; models: string[]; busy: boolean }>()
const emit = defineEmits<{ close: []; save: [changes: UserChanges] }>()

const { t } = useI18n()

const toDraft = (user: PortalUser | null) => ({
  access: { allowedEndpoints: [...(user?.allowedEndpoints ?? [])], allowedModels: [...(user?.allowedModels ?? [])] },
  billing: {
    companyName: user?.billingCompanyName ?? '',
    address: user?.billingAddress ?? '',
    attn: user?.billingAttn ?? ''
  }
})
const draft = ref(toDraft(null))
watch(
  () => props.open,
  open => {
    if (open) draft.value = toDraft(props.user)
  },
  { immediate: true }
)

// The two parts are stored on their own, so only a changed one is sent.
const save = () => {
  const { access, billing } = draft.value
  const before = toDraft(props.user)
  const trimmed = {
    companyName: billing.companyName.trim(),
    address: billing.address.trim(),
    attn: billing.attn.trim()
  }
  emit('save', {
    ...(JSON.stringify(access) !== JSON.stringify(before.access) ? { access } : {}),
    ...(JSON.stringify(trimmed) !== JSON.stringify(before.billing) ? { billing: trimmed } : {})
  })
}
</script>
