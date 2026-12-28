<template>
  <v-app>
    <LoginDialog
      v-if="isChecked && !isSignedIn"
      :model-value="true"
      :loading="isSigningIn"
      :error="loginMessage"
      @submit="login"
    />

    <div v-if="user && isAdmin" class="shell">
      <SideBar
        v-model:menu-open="menuOpen"
        :current="section.id"
        :username="user.username"
        :version="version"
        :theme="theme"
        @update:theme="emit('update:theme', $event)"
        @classic="emit('classic')"
        @logout="logout"
      />
      <main>
        <!-- Kept, so that unsaved settings survive a look at another page. -->
        <KeepAlive>
          <SettingsPage v-if="section.id === 'settings'" :part="settingsPart" />
        </KeepAlive>
        <LogsPage v-if="section.id === 'logs'" v-model:scope="logScope" />
        <ChannelsPage
          v-else-if="section.pool"
          :key="section.pool"
          :pool="section.pool"
          :name="title"
          :is-signed-in="isSignedIn"
          @error="reportError"
        />
        <template v-else-if="section.id !== 'settings'">
          <PageHeader :title="title" />
          <ReportView v-if="section.id === 'report'" :current-user-role="user.role" />
          <APIKeyManagement
            v-else-if="section.id === 'users'"
            :current-user-role="user.role"
            :current-user-id="user.id"
          />
          <CreditHistory v-else-if="section.id === 'credits'" :current-user="user" />
          <ModelCatalog v-else-if="section.id === 'models'" />
          <ForwardProxyDiscoveryView v-else-if="section.id === 'discovery'" />
        </template>
      </main>
    </div>

    <div class="toasts" role="status">
      <div v-for="toast in toasts" :key="toast.id" class="toast" :class="toast.type">{{ toast.message }}</div>
    </div>
  </v-app>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, provide, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import APIKeyManagement from '../components/APIKeyManagement.vue'
import CreditHistory from '../components/CreditHistory.vue'
import ForwardProxyDiscoveryView from '../components/ForwardProxyDiscoveryView.vue'
import LoginDialog from '../components/LoginDialog.vue'
import ModelCatalog from '../components/ModelCatalog.vue'
import ReportView from '../components/ReportView.vue'
import { usePortalSession } from '../composables/usePortalSession'
import { useToasts } from '../composables/useToasts'
import type { NewUiTheme } from '../composables/useUiVersion'
import type { PortalDataScope } from '../services/api'
import ChannelsPage from './ChannelsPage.vue'
import LogsPage from './LogsPage.vue'
import { menuOpenKey } from './menu'
import PageHeader from './PageHeader.vue'
import { sectionAt } from './sections'
import { settingsPartAt } from './settings/settingsGroups'
import SettingsPage from './SettingsPage.vue'
import SideBar from './SideBar.vue'
import './next.css'

const props = defineProps<{ theme: NewUiTheme }>()
const emit = defineEmits<{ 'update:theme': [theme: NewUiTheme]; classic: []; 'portal-user': [] }>()

const { t } = useI18n()

const vuetifyTheme = useTheme()
watch(
  () => props.theme,
  theme => {
    vuetifyTheme.global.name.value = theme === 'light' ? 'newLight' : 'newDark'
    document.documentElement.dataset.theme = 'new'
    document.documentElement.dataset.scheme = theme
  },
  { immediate: true }
)

const menuOpen = ref(false)
provide(menuOpenKey, menuOpen)

const { toasts } = useToasts()
const { user, isSignedIn, isAdmin, isChecked, isSigningIn, loginMessage, version, login, logout, reportError } =
  usePortalSession({
    onEnd: () => {
      menuOpen.value = false
    }
  })
// Only admins get the new UI. The server decides what each role may do.
watch(user, signedIn => {
  if (signedIn && signedIn.role !== 'admin') emit('portal-user')
})

const section = ref(sectionAt(window.location.hash))
const settingsPart = ref(settingsPartAt(window.location.hash))
const title = computed(() => t(`next.${section.value.id}`))
const followAddress = () => {
  section.value = sectionAt(window.location.hash)
  if (section.value.id === 'settings') settingsPart.value = settingsPartAt(window.location.hash)
  menuOpen.value = false
  window.scrollTo(0, 0)
}
onMounted(() => window.addEventListener('hashchange', followAddress))
onUnmounted(() => window.removeEventListener('hashchange', followAddress))

// Kept while other pages are open.
const logScope = ref<PortalDataScope>('all')
</script>

<style scoped>
.shell {
  display: grid;
  grid-template-columns: 200px minmax(0, 1fr);
  min-height: 100vh;
}

main {
  min-width: 0;
  padding: 14px 20px 40px;
}

.toasts {
  position: fixed;
  bottom: 22px;
  left: 50%;
  z-index: 3000;
  display: grid;
  justify-items: center;
  gap: 8px;
  max-width: 90vw;
  transform: translateX(-50%);
  pointer-events: none;
}

.toast {
  padding: 9px 14px;
  border-radius: 3px;
  background: var(--text);
  color: var(--bg);
  overflow-wrap: anywhere;
}

.toast.error {
  border-left: 6px solid var(--bad);
}

.toast.warning {
  border-left: 6px solid var(--warn);
}

@media (max-width: 1100px) {
  .shell {
    display: block;
  }
}

@media (max-width: 760px) {
  main {
    padding: 8px 12px 30px;
  }
}
</style>
