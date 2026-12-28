<template>
  <PageHeader :title="t('next.users')" />

  <div class="heading">
    <h2>
      {{ t('nextAccess.users.title') }}<span class="count">{{ users.length }}</span>
    </h2>
    <button type="button" class="button add" @click="openUserForm">
      <v-icon size="16">mdi-plus</v-icon>{{ t('nextAccess.users.add') }}
    </button>
  </div>
  <p v-if="loadError" class="problem">{{ loadError }}</p>
  <div class="box table-box">
    <table>
      <thead>
        <tr>
          <th>{{ t('nextAccess.name') }}</th>
          <th>{{ t('nextAccess.users.role') }}</th>
          <th class="right">{{ t('nextAccess.users.credit') }}</th>
          <th>{{ t('nextAccess.access') }}</th>
          <th class="right">{{ t('nextAccess.users.keys') }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr v-for="user in sortedUsers" :key="user.id" :class="{ off: user.status !== 'active' }">
          <td>
            <button type="button" class="name" @click="editUser(user)">{{ user.username }}</button>
            <span v-if="user.status !== 'active'" class="tag">{{ t('nextAccess.disabled') }}</span>
            <small v-if="user.role === 'user' && user.billingCompanyName">{{ user.billingCompanyName }}</small>
          </td>
          <td>{{ t(`nextAccess.users.roles.${user.role}`) }}</td>
          <td class="right">
            {{ user.creditUnlimited ? t('nextAccess.users.unlimited') : creditText(user.creditBalance ?? 0) }}
          </td>
          <td class="access">{{ accessText(user) }}</td>
          <td class="right">
            <button
              v-if="keyCounts.get(user.id)"
              type="button"
              class="link-button"
              :title="t('nextAccess.users.showKeys', { name: user.username })"
              @click="showKeysOf(user)"
            >
              {{ keyCounts.get(user.id) }}
            </button>
            <template v-else>0</template>
          </td>
          <td class="buttons">
            <button
              type="button"
              class="icon-button"
              :title="t('common.edit')"
              :aria-label="t('nextAccess.editOf', { name: user.username })"
              @click="editUser(user)"
            >
              <v-icon size="18">mdi-pencil-outline</v-icon>
            </button>
            <RowMenu :label="t('nextAccess.moreFor', { name: user.username })" :items="userMenu(user)" />
          </td>
        </tr>
      </tbody>
    </table>
  </div>

  <div ref="keysHeading" class="heading">
    <h2>
      {{ t('nextAccess.keys.title') }}<span class="count">{{ currentKeys.length }}</span>
    </h2>
    <button type="button" class="button add" @click="editKey(null)">
      <v-icon size="16">mdi-plus</v-icon>{{ t('nextAccess.keys.add') }}
    </button>
  </div>
  <div class="tools">
    <label class="search-field">
      <v-icon size="16">mdi-magnify</v-icon>
      <input
        v-model="search"
        type="search"
        :placeholder="t('nextAccess.keys.search')"
        :aria-label="t('nextAccess.keys.search')"
      />
    </label>
    <SegmentedButtons
      v-model="shownStatus"
      :label="t('nextAccess.keys.status')"
      :options="[
        { value: 'current', label: t('nextAccess.keys.current'), count: currentKeys.length },
        { value: 'revoked', label: t('nextAccess.keys.revoked'), count: keys.length - currentKeys.length }
      ]"
    />
    <label class="sort">
      {{ t('nextAccess.keys.sort') }}
      <select v-model="order" class="select">
        <option v-for="id in ORDERS" :key="id" :value="id">{{ t(`nextAccess.keys.orders.${id}`) }}</option>
      </select>
    </label>
  </div>
  <div class="box table-box">
    <table>
      <thead>
        <tr>
          <th>{{ t('nextAccess.name') }}</th>
          <th>{{ t('nextAccess.keys.owner') }}</th>
          <th>{{ t('nextAccess.access') }}</th>
          <th class="right">{{ t('nextAccess.keys.limitShort') }}</th>
          <th>{{ t('nextAccess.keys.lastUsed') }}</th>
          <th>{{ t('nextAccess.keys.created') }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr v-for="key in shownKeys" :key="key.id" :class="{ off: key.status !== 'active' }">
          <td>
            <button type="button" class="name" :title="key.description || undefined" @click="editKey(key)">
              {{ key.name }}
            </button>
            <span v-if="key.isAdmin" class="tag admin">{{ t('nextAccess.keys.admin') }}</span>
            <span v-if="key.status === 'disabled'" class="tag">{{ t('nextAccess.disabled') }}</span>
            <small class="mono">{{ key.keyPrefix }}</small>
          </td>
          <td>{{ ownerOf(key) }}</td>
          <td class="access">{{ accessText(key) }}</td>
          <td class="right">{{ key.rateLimitRpm || t('nextAccess.keys.server') }}</td>
          <td :title="dateTime(key.lastUsedAt)">{{ ago(key.lastUsedAt, now) || t('nextAccess.keys.never') }}</td>
          <td :title="dateTime(key.createdAt)">{{ dayOf(key.createdAt) }}</td>
          <td class="buttons">
            <button
              type="button"
              class="icon-button"
              :title="t('common.edit')"
              :aria-label="t('nextAccess.editOf', { name: key.name })"
              @click="editKey(key)"
            >
              <v-icon size="18">mdi-pencil-outline</v-icon>
            </button>
            <RowMenu :label="t('nextAccess.moreFor', { name: key.name })" :items="keyMenu(key)" />
          </td>
        </tr>
        <tr v-if="!shownKeys.length">
          <td colspan="7" class="empty">{{ t(isLoaded ? 'nextAccess.keys.none' : 'nextAccess.loading') }}</td>
        </tr>
      </tbody>
    </table>
  </div>

  <UserPanel
    :open="isEditingUser"
    :user="editedUser"
    :models="models"
    :busy="isBusy"
    @close="isEditingUser = false"
    @save="saveUser"
  />
  <KeyPanel
    :open="isEditingKey"
    :api-key="editedKey"
    :default-owner="defaultOwner"
    :users="users"
    :channels="channels"
    :models="models"
    :busy="isBusy"
    @close="isEditingKey = false"
    @create="createKey"
    @update="updateKey"
  />
  <ConfirmDialog
    v-if="question"
    v-model="asks"
    :title="question.title"
    :text="question.text"
    :action="question.action"
    :danger="question.danger"
    :busy="isBusy"
    @confirm="answer"
  />
  <ConfirmDialog
    v-if="userForm"
    v-model="isUserFormOpen"
    :title="t(`nextAccess.users.forms.${userForm.kind}`, { name: userForm.user?.username })"
    :text="t(`nextAccess.users.formTexts.${userForm.kind}`)"
    :action="t(`nextAccess.users.formActions.${userForm.kind}`)"
    :busy="isBusy"
    :incomplete="!isUserFormComplete"
    @confirm="submitUserForm"
  >
    <div class="dialog-fields">
      <label v-if="userForm.kind === 'create'">
        {{ t('nextAccess.name') }}
        <input v-model.trim="userForm.username" class="input" autocomplete="off" />
      </label>
      <label v-if="userForm.kind !== 'credit'">
        {{ t(userForm.kind === 'create' ? 'nextAccess.users.password' : 'nextAccess.users.newPassword') }}
        <input v-model="userForm.password" class="input" type="password" autocomplete="new-password" />
      </label>
      <label v-if="userForm.kind === 'create'">
        {{ t('nextAccess.users.role') }}
        <select v-model="userForm.role" class="select">
          <option v-for="role in ['user', 'admin'] as const" :key="role" :value="role">
            {{ t(`nextAccess.users.roles.${role}`) }}
          </option>
        </select>
      </label>
      <template v-if="userForm.kind === 'credit'">
        <label>
          {{ t('nextAccess.users.amount') }}
          <input v-model.number="userForm.amount" class="input number" type="number" min="0" step="any" />
        </label>
        <label>
          {{ t('nextAccess.users.remark') }}
          <input v-model="userForm.remark" class="input" />
        </label>
      </template>
    </div>
  </ConfirmDialog>
  <NewKeyDialog v-model="newKey" />
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClock } from '../composables/useClock'
import { showToast } from '../composables/useToasts'
import {
  api,
  type APIKey,
  type Channel,
  type CreateAPIKeyRequest,
  type CurrentUser,
  type PortalUser,
  type UpdateAPIKeyRequest
} from '../services/api'
import { CURRENT_CHANNEL, POOLS, type Pool } from './access/endpoints'
import { accessOf } from './access/keyForm'
import KeyPanel from './access/KeyPanel.vue'
import NewKeyDialog from './access/NewKeyDialog.vue'
import UserPanel, { type UserChanges } from './access/UserPanel.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import PageHeader from './PageHeader.vue'
import RowMenu, { type RowMenuItem } from './RowMenu.vue'
import SegmentedButtons from './SegmentedButtons.vue'
import { ago, dateTime, dayOf } from './time'
import { errorText, useAction } from './useAction'

const MIN_PASSWORD = 12
const ORDERS = ['newest', 'used', 'name'] as const

const props = defineProps<{ currentUserId: string }>()

const { t } = useI18n()
const now = useClock()
const { isBusy, run } = useAction()

const users = ref<PortalUser[]>([])
const keys = ref<APIKey[]>([])
const channels = ref<Record<Pool, Channel[]>>({ responses: [], messages: [], gemini: [], chat: [] })
const models = ref<string[]>([])
const isLoaded = ref(false)
const loadError = ref('')

const load = async () => {
  try {
    const [allUsers, list] = await Promise.all([api.listUsers(), api.getAPIKeys({ limit: 1000 })])
    users.value = allUsers
    keys.value = list.keys ?? []
    isLoaded.value = true
    loadError.value = ''
  } catch (error) {
    loadError.value = errorText(error)
  }
}
// Only for the choices in the panels.
const loadChoices = () =>
  Promise.all([
    ...POOLS.map(async pool => (channels.value[pool] = (await api.getChannels(pool)).channels ?? [])),
    api.getModelCatalog().then(catalog => (models.value = catalog.models.map(({ id }) => id)))
  ]).catch(error => showToast(errorText(error), 'error'))
onMounted(() => {
  void load()
  void loadChoices()
})

const act = async (action: () => Promise<unknown>, done: string) => {
  const isDone = await run(async () => {
    await action()
    return done
  })
  void load() // also after an error: a part can have been saved
  return isDone
}

// Texts of the tables
const creditFormat = new Intl.NumberFormat('en', { maximumFractionDigits: 2 })
const creditText = (credit: number) => creditFormat.format(credit)
const accessText = (item: APIKey | PortalUser) => {
  const { pools, isLimited, seesCurrentChannel, models: patterns, channels: count, assignments } = accessOf(item)
  const parts = [
    isLimited &&
      [...pools, ...(seesCurrentChannel ? [CURRENT_CHANNEL] : [])]
        .map(id => t(`nextAccess.endpoints.${id}.name`))
        .join(', '),
    patterns && t('nextAccess.modelCount', { count: patterns }, patterns),
    count && t('nextAccess.channelCount', { count }, count),
    assignments && t('nextAccess.routeCount', { count: assignments }, assignments)
  ].filter(Boolean)
  return parts.length ? parts.join(' · ') : t('nextAccess.everything')
}

// Users
const sortedUsers = computed(() =>
  [...users.value].sort(
    (a, b) => Number(b.status === 'active') - Number(a.status === 'active') || a.username.localeCompare(b.username)
  )
)
const keyCounts = computed(() => {
  const counts = new Map<string, number>()
  for (const { ownerUserId } of currentKeys.value) {
    if (ownerUserId) counts.set(ownerUserId, (counts.get(ownerUserId) ?? 0) + 1)
  }
  return counts
})
const isEditingUser = ref(false)
const editedUserId = ref('')
const editedUser = computed(() => users.value.find(({ id }) => id === editedUserId.value) ?? null)
const editUser = (user: PortalUser) => {
  editedUserId.value = user.id
  isEditingUser.value = true
}
const replaceUser = (saved: PortalUser) => {
  users.value = users.value.map(user => (user.id === saved.id ? saved : user))
}
const saveUser = async ({ access, billing }: UserChanges) => {
  const { id, username } = editedUser.value!
  const isDone = await act(
    async () => {
      // Shown at once: the panel compares with it when it is opened again, or when the second part fails.
      if (access) replaceUser(await api.setUserPermissions(id, access))
      if (billing) replaceUser(await api.setUserBillingProfile(id, billing))
    },
    t('nextAccess.savedOf', { name: username })
  )
  if (isDone) isEditingUser.value = false
}

type UserForm = {
  kind: 'create' | 'password' | 'credit'
  user?: PortalUser
  username: string
  password: string
  role: CurrentUser['role']
  amount: number | ''
  remark: string
}
const isUserFormOpen = ref(false)
const userForm = ref<UserForm | null>(null)
const showUserForm = (kind: UserForm['kind'], user?: PortalUser) => {
  userForm.value = { kind, user, username: '', password: '', role: 'user', amount: '', remark: '' }
  isUserFormOpen.value = true
}
const openUserForm = () => showUserForm('create')
const isUserFormComplete = computed(() => {
  const { kind, username, password, amount, remark } = userForm.value!
  if (kind === 'credit') return Number(amount) > 0 && !!remark.trim()
  return (kind === 'password' || !!username) && [...password].length >= MIN_PASSWORD
})
const submitUserForm = async () => {
  const { kind, user, username, password, role, amount, remark } = userForm.value!
  const isDone = await act(
    () => {
      if (kind === 'create') return api.createUser({ username, password, role })
      if (kind === 'password') return api.resetUserPassword(user!.id, password)
      return api.grantUserCredit(user!.id, { amount: Number(amount), remark: remark.trim() })
    },
    t(`nextAccess.users.formDone.${kind}`, { name: user?.username ?? username })
  )
  if (isDone) isUserFormOpen.value = false
}

// A question before what cannot be undone, or what stops someone from working
interface Question {
  title: string
  text: string
  action: string
  danger?: boolean
  act: () => Promise<unknown>
}
const asks = ref(false)
const question = ref<Question | null>(null)
const ask = (asked: Question) => {
  question.value = asked
  asks.value = true
}
const answer = async () => {
  asks.value = false
  await question.value!.act()
}

const userMenu = (user: PortalUser): (RowMenuItem | null)[] => {
  const { id, username: name } = user
  const isActive = user.status === 'active'
  const saved = t('nextAccess.savedOf', { name })
  const nextRole = user.role === 'admin' ? 'user' : 'admin'
  return [
    ...(user.role === 'user' && isActive
      ? [
          {
            title: t('nextAccess.users.addCredit'),
            icon: 'mdi-wallet-plus-outline',
            act: () => showUserForm('credit', user)
          }
        ]
      : []),
    { title: t('nextAccess.users.resetPassword'), icon: 'mdi-lock-reset', act: () => showUserForm('password', user) },
    {
      title: t('nextAccess.users.signOut'),
      icon: 'mdi-logout-variant',
      act: () => act(() => api.revokeUserSessions(id), t('nextAccess.users.signedOut', { name }))
    },
    {
      title: t(`nextAccess.users.make.${nextRole}`),
      icon: 'mdi-shield-account-outline',
      act: () =>
        ask({
          title: t(`nextAccess.users.makeTitle.${nextRole}`, { name }),
          text: t(`nextAccess.users.makeText.${nextRole}`),
          action: t(`nextAccess.users.make.${nextRole}`),
          act: () => act(() => api.setUserRole(id, nextRole), saved)
        })
    },
    null,
    isActive
      ? {
          title: t('nextAccess.disable'),
          icon: 'mdi-account-off-outline',
          danger: true,
          act: () =>
            ask({
              title: t('nextAccess.users.disableTitle', { name }),
              text: t('nextAccess.users.disableText'),
              action: t('nextAccess.disable'),
              danger: true,
              act: () => act(() => api.disableUser(id), saved)
            })
        }
      : {
          title: t('nextAccess.enable'),
          icon: 'mdi-account-check-outline',
          act: () => act(() => api.enableUser(id), saved)
        }
  ]
}

// Keys
const currentKeys = computed(() => keys.value.filter(key => key.status !== 'revoked'))
const usernames = computed(() => new Map(users.value.map(user => [user.id, user.username])))
// The list carries only the ID of the owner. A deleted owner has no name.
const ownerOf = ({ ownerUserId }: APIKey) =>
  usernames.value.get(ownerUserId ?? '') ?? (ownerUserId ? t('nextAccess.keys.deletedOwner') : '—')

const search = ref('')
const shownStatus = ref<'current' | 'revoked'>('current')
const order = ref<(typeof ORDERS)[number]>('newest')
const shownKeys = computed(() => {
  const words = search.value.trim().toLowerCase()
  return keys.value
    .filter(key => (key.status === 'revoked') === (shownStatus.value === 'revoked'))
    .filter(key =>
      [key.name, key.description, key.keyPrefix, ownerOf(key)].some(text => text?.toLowerCase().includes(words))
    )
    .sort((a, b) => {
      if (order.value === 'name') return a.name.localeCompare(b.name)
      if (order.value === 'used') return (b.lastUsedAt ?? '').localeCompare(a.lastUsedAt ?? '')
      return b.createdAt.localeCompare(a.createdAt)
    })
})
const keysHeading = useTemplateRef('keysHeading')
const showKeysOf = async (user: PortalUser) => {
  search.value = user.username
  shownStatus.value = 'current'
  await nextTick()
  keysHeading.value?.scrollIntoView({ block: 'start' })
}

const defaultOwner = computed(
  () =>
    (users.value.find(user => user.id === props.currentUserId) ?? users.value.find(user => user.status === 'active'))
      ?.id ?? ''
)
const isEditingKey = ref(false)
const editedKey = ref<APIKey | null>(null)
const editKey = (key: APIKey | null) => {
  editedKey.value = key
  isEditingKey.value = true
}
const newKey = ref<string | null>(null)
const createKey = async (request: CreateAPIKeyRequest) => {
  const isDone = await act(
    async () => (newKey.value = (await api.createAPIKey(request)).key),
    t('nextAccess.keys.createDone', { name: request.name })
  )
  if (isDone) isEditingKey.value = false
}
const updateKey = async (request: UpdateAPIKeyRequest) => {
  const { id, name } = editedKey.value!
  if (await act(() => api.updateAPIKey(id, request), t('nextAccess.savedOf', { name }))) isEditingKey.value = false
}

const keyMenu = (key: APIKey): (RowMenuItem | null)[] => {
  const { id, name } = key
  const saved = t('nextAccess.savedOf', { name })
  const remove = {
    title: t('common.delete'),
    icon: 'mdi-delete-outline',
    danger: true,
    act: () =>
      ask({
        title: t('nextAccess.keys.deleteTitle', { name }),
        text: t('nextAccess.keys.deleteText'),
        action: t('nextAccess.keys.delete'),
        danger: true,
        act: () => act(() => api.deleteAPIKey(id), t('nextAccess.keys.deleteDone', { name }))
      })
  }
  if (key.status === 'revoked') return [remove]
  return [
    {
      title: t('nextAccess.keys.rotate'),
      icon: 'mdi-sync',
      act: () =>
        ask({
          title: t('nextAccess.keys.rotateTitle', { name }),
          text: t('nextAccess.keys.rotateText'),
          action: t('nextAccess.keys.rotate'),
          act: () =>
            act(
              async () => (newKey.value = (await api.rotateAPIKey(id)).key),
              t('nextAccess.keys.rotateDone', { name })
            )
        })
    },
    key.status === 'active'
      ? {
          title: t('nextAccess.disable'),
          icon: 'mdi-pause-circle-outline',
          act: () => act(() => api.disableAPIKey(id), saved)
        }
      : {
          title: t('nextAccess.enable'),
          icon: 'mdi-check-circle-outline',
          act: () => act(() => api.enableAPIKey(id), saved)
        },
    null,
    {
      title: t('nextAccess.keys.revoke'),
      icon: 'mdi-cancel',
      danger: true,
      act: () =>
        ask({
          title: t('nextAccess.keys.revokeTitle', { name }),
          text: t('nextAccess.keys.revokeText'),
          action: t('nextAccess.keys.revoke'),
          danger: true,
          act: () => act(() => api.revokeAPIKey(id), saved)
        })
    },
    remove
  ]
}
</script>

<style scoped>
.heading .add {
  align-self: center;
  margin-left: auto;
}

.name {
  font-weight: 600;
}

.name:hover {
  text-decoration: underline;
}

.tag {
  margin-left: 8px;
  padding: 1px 6px;
  border-radius: 2px;
  background: var(--off);
  font-size: 12px;
}

.tag.admin {
  color: var(--warn);
}

.off td {
  color: var(--faint);
}

.off .name {
  color: var(--soft);
}

.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.sort {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
  color: var(--soft);
}

td {
  white-space: nowrap;
}

td.access {
  min-width: 180px;
  white-space: normal;
}
</style>
