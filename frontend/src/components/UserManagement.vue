<template>
  <v-card class="user-management-card">
    <v-card-title class="d-flex align-center pa-4">
      <v-icon class="mr-2">mdi-account-multiple-outline</v-icon>
      {{ t('users.title') }}
      <v-spacer />
      <v-btn color="primary" variant="tonal" prepend-icon="mdi-account-plus" @click="openCreateDialog">
        {{ t('users.create') }}
      </v-btn>
    </v-card-title>

    <v-data-table :headers="headers" :items="users" :loading="loading" :items-per-page="10" density="compact">
      <template v-slot:item.role="{ item }">
        <v-chip :color="item.role === 'admin' ? 'warning' : 'primary'" size="small" variant="tonal">
          {{ t(item.role === 'admin' ? 'auth.roleAdmin' : 'auth.roleUser') }}
        </v-chip>
      </template>

      <template v-slot:item.status="{ item }">
        <v-chip :color="item.status === 'active' ? 'success' : 'error'" size="small" variant="flat">
          {{ t(item.status === 'active' ? 'users.status.active' : 'users.status.disabled') }}
        </v-chip>
      </template>

      <template v-slot:item.creditBalance="{ item }">
        <span v-if="item.creditUnlimited">{{ t('credits.unlimited') }}</span>
        <span v-else>{{ formatCredit(item.creditBalance ?? 0) }}</span>
      </template>

      <template v-slot:item.billingCompanyName="{ item }">
        <span v-if="item.role === 'admin'" class="text-medium-emphasis">-</span>
        <span v-else-if="item.billingCompanyName">{{ item.billingCompanyName }}</span>
        <span v-else class="text-medium-emphasis">-</span>
      </template>

      <template v-slot:item.accessPolicy="{ item }">
        <div class="d-flex flex-wrap gap-1">
          <v-chip size="x-small" variant="tonal" color="primary">
            {{ permissionSummary(item.allowedEndpoints, t('users.allEndpoints'), t('users.restrictedEndpoints')) }}
          </v-chip>
          <v-chip size="x-small" variant="tonal" color="secondary">
            {{ permissionSummary(item.allowedModels, t('users.allModels'), t('users.restrictedModels')) }}
          </v-chip>
        </div>
      </template>

      <template v-slot:item.actions="{ item }">
        <div class="d-flex gap-1 justify-end">
          <v-tooltip v-if="canGrantCredit(item)" :text="t('credits.addCredit')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn
                v-bind="props"
                icon="mdi-cash-plus"
                size="small"
                variant="text"
                color="success"
                @click="openCreditDialog(item)"
              />
            </template>
          </v-tooltip>

          <v-tooltip v-if="item.role === 'user'" :text="t('users.billing')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn
                v-bind="props"
                icon="mdi-domain"
                size="small"
                variant="text"
                color="info"
                @click="openBillingDialog(item)"
              />
            </template>
          </v-tooltip>

          <v-tooltip :text="t('users.permissions')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn
                v-bind="props"
                icon="mdi-key-chain"
                size="small"
                variant="text"
                color="primary"
                @click="openPermissionsDialog(item)"
              />
            </template>
          </v-tooltip>

          <v-tooltip :text="item.role === 'admin' ? t('users.makeUser') : t('users.makeAdmin')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn
                v-bind="props"
                icon="mdi-shield-account-outline"
                size="small"
                variant="text"
                :color="item.role === 'admin' ? 'primary' : 'warning'"
                @click="setRole(item, item.role === 'admin' ? 'user' : 'admin')"
              />
            </template>
          </v-tooltip>

          <v-tooltip :text="item.status === 'active' ? t('users.disable') : t('users.enable')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn
                v-bind="props"
                :icon="item.status === 'active' ? 'mdi-account-off-outline' : 'mdi-account-check-outline'"
                size="small"
                variant="text"
                :color="item.status === 'active' ? 'error' : 'success'"
                @click="item.status === 'active' ? disableUser(item) : enableUser(item)"
              />
            </template>
          </v-tooltip>

          <v-tooltip :text="t('users.resetPassword')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn v-bind="props" icon="mdi-lock-reset" size="small" variant="text" @click="openResetDialog(item)" />
            </template>
          </v-tooltip>

          <v-tooltip :text="t('users.revokeSessions')" location="top">
            <template v-slot:activator="{ props }">
              <v-btn
                v-bind="props"
                icon="mdi-logout-variant"
                size="small"
                variant="text"
                color="warning"
                @click="revokeSessions(item)"
              />
            </template>
          </v-tooltip>
        </div>
      </template>
    </v-data-table>

    <v-dialog v-model="createDialogOpen" max-width="460">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          {{ t('users.createTitle') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="createDialogOpen = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="primary"
            :disabled="!createFormValid"
            :loading="saving"
            @click="createUser"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <v-form v-model="createFormValid">
            <v-text-field
              v-model="createForm.username"
              :label="t('auth.username')"
              :rules="[requiredRule]"
              autocomplete="off"
            />
            <v-text-field
              v-model="createForm.password"
              :label="t('auth.password')"
              :rules="[requiredRule]"
              type="password"
              autocomplete="new-password"
            />
            <v-select
              v-model="createForm.role"
              :items="roleOptions"
              item-title="title"
              item-value="value"
              :label="t('users.role')"
            />
          </v-form>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog :model-value="creditDialogOpen" max-width="460" @update:model-value="setCreditDialogOpen">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          {{ t('credits.addCredit') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="closeCreditDialog" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="primary"
            :disabled="!creditFormValid || !hasPositiveCreditAmount"
            :loading="saving"
            @click="grantCredit"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <v-form v-model="creditFormValid">
            <v-text-field :model-value="selectedUser?.username" :label="t('auth.username')" readonly />
            <v-text-field
              v-model.number="creditForm.amount"
              type="number"
              min="0"
              :label="t('credits.amount')"
              :rules="[positiveAmountRule]"
            />
            <v-textarea v-model="creditForm.remark" :label="t('credits.remark')" :rules="[requiredRule]" />
          </v-form>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-model="billingDialogOpen" max-width="520">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          {{ t('users.billing') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="billingDialogOpen = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="primary"
            :loading="saving"
            :disabled="saving"
            @click="saveBillingProfile"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <v-form>
            <v-text-field :model-value="selectedUser?.username" :label="t('auth.username')" readonly />
            <v-text-field v-model="billingForm.companyName" :label="t('users.billingCompanyName')" maxlength="200" />
            <v-textarea
              v-model="billingForm.address"
              :label="t('users.billingAddress')"
              :hint="t('users.billingAddressHint')"
              maxlength="1000"
              persistent-hint
              rows="3"
            />
            <v-text-field v-model="billingForm.attn" :label="t('users.billingAttn')" maxlength="200" class="mt-3" />
          </v-form>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-model="permissionsDialogOpen" max-width="520">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          {{ t('users.permissions') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="permissionsDialogOpen = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="primary"
            :loading="saving"
            :disabled="!permissionsFormValid"
            @click="savePermissions"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <v-form v-model="permissionsFormValid">
            <v-text-field :model-value="selectedUser?.username" :label="t('auth.username')" readonly />
            <v-select
              v-model="permissionsForm.allowedEndpoints"
              :items="endpointOptions"
              item-title="title"
              item-value="value"
              :label="t('users.allowedEndpoints')"
              :hint="t('users.allowedEndpointsHint')"
              multiple
              chips
              closable-chips
              clearable
              persistent-hint
            />
            <v-textarea
              v-model="permissionsModelsText"
              :label="t('users.allowedModels')"
              :hint="t('users.allowedModelsHint')"
              persistent-hint
              rows="4"
              class="mt-3"
            />
          </v-form>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-model="resetDialogOpen" max-width="460">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          {{ t('users.resetPassword') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="resetDialogOpen = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="primary"
            :disabled="!resetFormValid"
            :loading="saving"
            @click="resetPassword"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <v-form v-model="resetFormValid">
            <v-text-field :model-value="selectedUser?.username" :label="t('auth.username')" readonly />
            <v-text-field
              v-model="resetPasswordValue"
              :label="t('users.newPassword')"
              :rules="[requiredRule]"
              type="password"
              autocomplete="new-password"
            />
          </v-form>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar.show" :color="snackbar.color" :timeout="3000">
      {{ snackbar.text }}
    </v-snackbar>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, type CurrentUser, type GrantCreditRequest, type PortalUser } from '../services/api'

const { t } = useI18n()
const emit = defineEmits<{ (e: 'users-updated'): void }>()

const users = ref<PortalUser[]>([])
const loading = ref(false)
const saving = ref(false)
const createDialogOpen = ref(false)
const creditDialogOpen = ref(false)
const billingDialogOpen = ref(false)
const permissionsDialogOpen = ref(false)
const resetDialogOpen = ref(false)
const createFormValid = ref(false)
const creditFormValid = ref(false)
const permissionsFormValid = ref(false)
const resetFormValid = ref(false)
const selectedUser = ref<PortalUser | null>(null)
const resetPasswordValue = ref('')
const createForm = ref({
  username: '',
  password: '',
  role: 'user' as CurrentUser['role']
})
const creditForm = ref<GrantCreditRequest>({
  amount: 0,
  remark: ''
})
const billingForm = ref({
  companyName: '',
  address: '',
  attn: ''
})
const permissionsForm = ref({
  allowedEndpoints: [] as string[]
})
const permissionsModelsText = ref('')
const snackbar = ref({ show: false, text: '', color: 'success' })

const headers = computed(() => [
  { title: t('auth.username'), key: 'username', sortable: true },
  { title: t('users.role'), key: 'role', sortable: true },
  { title: t('users.status.label'), key: 'status', sortable: true },
  { title: t('credits.balance'), key: 'creditBalance', sortable: true },
  { title: t('users.billingColumn'), key: 'billingCompanyName', sortable: true },
  { title: t('users.accessPolicy'), key: 'accessPolicy', sortable: false },
  { title: t('common.actions'), key: 'actions', sortable: false, align: 'end' as const }
])

const roleOptions = computed(() => [
  { title: t('auth.roleUser'), value: 'user' },
  { title: t('auth.roleAdmin'), value: 'admin' }
])

const endpointOptions = computed(() => [
  { title: t('apiKeys.endpointMessages'), value: 'messages' },
  { title: t('apiKeys.endpointResponses'), value: 'responses' },
  { title: t('apiKeys.endpointGemini'), value: 'gemini' },
  { title: t('apiKeys.endpointChat'), value: 'chat' }
])

const requiredRule = (value: unknown) =>
  (typeof value === 'string' ? value.trim().length > 0 : !!value) || t('common.required')

const positiveAmountRule = (value: unknown) => {
  const amount = Number(value)
  return (Number.isFinite(amount) && amount > 0) || t('credits.amountPositive')
}

const creditFormatter = new Intl.NumberFormat(undefined, {
  minimumFractionDigits: 0,
  maximumFractionDigits: 2
})

const formatCredit = (value: number) => creditFormatter.format(value)

const canGrantCredit = (user: PortalUser | null) => !!user && user.role === 'user' && user.status === 'active'
const permissionSummary = (values: string[] | undefined, allLabel: string, restrictedLabel: string) =>
  values?.length ? restrictedLabel.replace('{count}', String(values.length)) : allLabel
const hasPositiveCreditAmount = computed(() => {
  const amount = Number(creditForm.value.amount)
  return Number.isFinite(amount) && amount > 0
})

const showSnackbar = (text: string, color: string) => {
  snackbar.value = { show: true, text, color }
}

const loadUsers = async () => {
  loading.value = true
  try {
    users.value = await api.listUsers()
    emit('users-updated')
  } catch (error: any) {
    showSnackbar(error.message || t('users.loadError'), 'error')
  } finally {
    loading.value = false
  }
}

const openCreateDialog = () => {
  createForm.value = { username: '', password: '', role: 'user' }
  createDialogOpen.value = true
}

const openCreditDialog = (user: PortalUser) => {
  if (!canGrantCredit(user)) return
  resetCreditForm()
  selectedUser.value = user
  creditDialogOpen.value = true
}

const openBillingDialog = (user: PortalUser) => {
  selectedUser.value = user
  billingForm.value = {
    companyName: user.billingCompanyName || '',
    address: user.billingAddress || '',
    attn: user.billingAttn || ''
  }
  billingDialogOpen.value = true
}

const openPermissionsDialog = (user: PortalUser) => {
  selectedUser.value = user
  permissionsForm.value = {
    allowedEndpoints: [...(user.allowedEndpoints || [])]
  }
  permissionsModelsText.value = (user.allowedModels || []).join('\n')
  permissionsFormValid.value = true
  permissionsDialogOpen.value = true
}

const resetCreditForm = () => {
  selectedUser.value = null
  creditForm.value = { amount: 0, remark: '' }
  creditFormValid.value = false
}

const closeCreditDialog = () => {
  creditDialogOpen.value = false
  resetCreditForm()
}

const setCreditDialogOpen = (open: boolean) => {
  if (open) {
    creditDialogOpen.value = true
    return
  }
  closeCreditDialog()
}

const parsePermissionModels = () =>
  permissionsModelsText.value
    .split('\n')
    .map(model => model.trim())
    .filter(Boolean)

const createUser = async () => {
  if (!createFormValid.value) return
  saving.value = true
  try {
    await api.createUser(createForm.value)
    createDialogOpen.value = false
    showSnackbar(t('users.createSuccess'), 'success')
    await loadUsers()
  } catch (error: unknown) {
    const serverMessage =
      error instanceof ApiError && error.payload && typeof error.payload === 'object' && 'message' in error.payload
        ? (error.payload as { message?: unknown }).message
        : undefined
    const message =
      typeof serverMessage === 'string' && serverMessage.trim()
        ? serverMessage
        : error instanceof Error
          ? error.message
          : ''
    showSnackbar(message || t('users.saveError'), 'error')
  } finally {
    saving.value = false
  }
}

const grantCredit = async () => {
  if (
    !selectedUser.value ||
    !canGrantCredit(selectedUser.value) ||
    !creditFormValid.value ||
    !hasPositiveCreditAmount.value
  )
    return
  saving.value = true
  try {
    creditForm.value.remark = creditForm.value.remark.trim()
    await api.grantUserCredit(selectedUser.value.id, creditForm.value)
    closeCreditDialog()
    showSnackbar(t('credits.grantSuccess'), 'success')
    await loadUsers()
  } catch (error: any) {
    showSnackbar(error.message || t('credits.grantError'), 'error')
  } finally {
    saving.value = false
  }
}

const saveBillingProfile = async () => {
  if (!selectedUser.value || saving.value) return
  saving.value = true
  try {
    await api.setUserBillingProfile(selectedUser.value.id, {
      companyName: billingForm.value.companyName.trim(),
      address: billingForm.value.address.trim(),
      attn: billingForm.value.attn.trim()
    })
    billingDialogOpen.value = false
    showSnackbar(t('users.billingSaveSuccess'), 'success')
    await loadUsers()
  } catch (error: unknown) {
    const serverMessage =
      error instanceof ApiError && error.payload && typeof error.payload === 'object' && 'message' in error.payload
        ? (error.payload as { message?: unknown }).message
        : undefined
    const message =
      typeof serverMessage === 'string' && serverMessage.trim()
        ? serverMessage
        : error instanceof Error
          ? error.message
          : ''
    showSnackbar(message || t('users.saveError'), 'error')
  } finally {
    saving.value = false
  }
}

const savePermissions = async () => {
  if (!selectedUser.value || !permissionsFormValid.value) return
  saving.value = true
  try {
    await api.setUserPermissions(selectedUser.value.id, {
      allowedEndpoints: permissionsForm.value.allowedEndpoints,
      allowedModels: parsePermissionModels()
    })
    permissionsDialogOpen.value = false
    showSnackbar(t('users.updateSuccess'), 'success')
    await loadUsers()
  } catch (error: unknown) {
    const serverMessage =
      error instanceof ApiError && error.payload && typeof error.payload === 'object' && 'message' in error.payload
        ? (error.payload as { message?: unknown }).message
        : undefined
    const message =
      typeof serverMessage === 'string' && serverMessage.trim()
        ? serverMessage
        : error instanceof Error
          ? error.message
          : ''
    showSnackbar(message || t('users.saveError'), 'error')
  } finally {
    saving.value = false
  }
}

const setRole = async (user: PortalUser, role: CurrentUser['role']) => {
  try {
    await api.setUserRole(user.id, role)
    showSnackbar(t('users.updateSuccess'), 'success')
    await loadUsers()
  } catch (error: any) {
    showSnackbar(error.message || t('users.saveError'), 'error')
  }
}

const disableUser = async (user: PortalUser) => {
  try {
    await api.disableUser(user.id)
    showSnackbar(t('users.updateSuccess'), 'success')
    await loadUsers()
  } catch (error: any) {
    showSnackbar(error.message || t('users.saveError'), 'error')
  }
}

const enableUser = async (user: PortalUser) => {
  try {
    await api.enableUser(user.id)
    showSnackbar(t('users.updateSuccess'), 'success')
    await loadUsers()
  } catch (error: any) {
    showSnackbar(error.message || t('users.saveError'), 'error')
  }
}

const openResetDialog = (user: PortalUser) => {
  selectedUser.value = user
  resetPasswordValue.value = ''
  resetDialogOpen.value = true
}

const resetPassword = async () => {
  if (!selectedUser.value || !resetFormValid.value) return
  saving.value = true
  try {
    await api.resetUserPassword(selectedUser.value.id, resetPasswordValue.value)
    resetDialogOpen.value = false
    showSnackbar(t('users.passwordResetSuccess'), 'success')
    await loadUsers()
  } catch (error: unknown) {
    const serverMessage =
      error instanceof ApiError && error.payload && typeof error.payload === 'object' && 'message' in error.payload
        ? (error.payload as { message?: unknown }).message
        : undefined
    const message =
      typeof serverMessage === 'string' && serverMessage.trim()
        ? serverMessage
        : error instanceof Error
          ? error.message
          : ''
    showSnackbar(message || t('users.saveError'), 'error')
  } finally {
    saving.value = false
  }
}

const revokeSessions = async (user: PortalUser) => {
  try {
    await api.revokeUserSessions(user.id)
    showSnackbar(t('users.sessionsRevoked'), 'success')
  } catch (error: any) {
    showSnackbar(error.message || t('users.saveError'), 'error')
  }
}

onMounted(loadUsers)
</script>

<style scoped>
.user-management-card {
  overflow: hidden;
}

.modal-card {
  display: flex;
  flex-direction: column;
  max-height: 85vh;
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

.modal-action-btn {
  width: 36px;
  height: 36px;
}

.gap-1 {
  gap: 4px;
}
</style>
