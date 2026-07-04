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

      <template v-slot:item.actions="{ item }">
        <div class="d-flex gap-1 justify-end">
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
import { api, type CurrentUser, type PortalUser } from '../services/api'

const { t } = useI18n()
const emit = defineEmits<{ (e: 'users-updated'): void }>()

const users = ref<PortalUser[]>([])
const loading = ref(false)
const saving = ref(false)
const createDialogOpen = ref(false)
const resetDialogOpen = ref(false)
const createFormValid = ref(false)
const resetFormValid = ref(false)
const selectedUser = ref<PortalUser | null>(null)
const resetPasswordValue = ref('')
const createForm = ref({
  username: '',
  password: '',
  role: 'user' as CurrentUser['role']
})
const snackbar = ref({ show: false, text: '', color: 'success' })

const headers = computed(() => [
  { title: t('auth.username'), key: 'username', sortable: true },
  { title: t('users.role'), key: 'role', sortable: true },
  { title: t('users.status.label'), key: 'status', sortable: true },
  { title: t('common.actions'), key: 'actions', sortable: false, align: 'end' as const }
])

const roleOptions = computed(() => [
  { title: t('auth.roleUser'), value: 'user' },
  { title: t('auth.roleAdmin'), value: 'admin' }
])

const requiredRule = (value: string) => !!value || t('common.required')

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

const createUser = async () => {
  if (!createFormValid.value) return
  saving.value = true
  try {
    await api.createUser(createForm.value)
    createDialogOpen.value = false
    showSnackbar(t('users.createSuccess'), 'success')
    await loadUsers()
  } catch (error: any) {
    showSnackbar(error.message || t('users.saveError'), 'error')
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
  } catch (error: any) {
    showSnackbar(error.message || t('users.saveError'), 'error')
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
