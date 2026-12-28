import { computed, onMounted, onUnmounted, ref } from 'vue'
import i18n from '../plugins/i18n'
import { api, ApiError, type CurrentUser } from '../services/api'
import { showToast } from './useToasts'

const isAuthFailure = (error: unknown) =>
  error instanceof ApiError &&
  (error.status === 401 || (error.status === 403 && JSON.stringify(error.payload).toLowerCase().includes('csrf')))

// Who is signed in to the portal. onEnd is called when the session ends, by logout or because it expired.
export const usePortalSession = ({ onEnd }: { onEnd: () => void }) => {
  const { t } = i18n.global

  const user = ref<CurrentUser | null>(null)
  const isSignedIn = computed(() => user.value !== null)
  const isAdmin = computed(() => user.value?.role === 'admin')
  const isChecked = ref(false) // whether it is known if there is a session
  const isSigningIn = ref(false)
  const loginMessage = ref('')
  const version = ref('')

  const end = (message = t('auth.sessionExpired')) => {
    user.value = null
    version.value = ''
    loginMessage.value = message
    onEnd()
  }

  const loadVersion = async () => {
    if (!isAdmin.value) return
    try {
      version.value = (await api.getVersion()).version
    } catch (e) {
      console.warn('Failed to fetch version:', e)
    }
  }

  const login = async (credentials: { username: string; password: string }) => {
    isSigningIn.value = true
    loginMessage.value = ''
    try {
      user.value = await api.login(credentials.username, credentials.password)
      await loadVersion()
    } catch {
      user.value = null
      loginMessage.value = t('auth.invalidCredentials')
    } finally {
      isSigningIn.value = false
    }
  }

  const logout = async () => {
    try {
      await api.logout()
    } catch (error) {
      console.warn('Logout failed:', error)
    }
    end(t('auth.enterCredentialsToContinue'))
    showToast(t('app.loggedOut'), 'info')
  }

  const reportError = (error: unknown) => {
    if (isAuthFailure(error)) end()
    else showToast(`${t('common.error')}: ${error instanceof Error ? error.message : t('common.unknown')}`, 'error')
  }

  let stopListening: (() => void) | null = null
  onMounted(async () => {
    stopListening = api.onAuthInvalidated(() => end())
    try {
      user.value = await api.getMe()
    } catch {
      loginMessage.value = t('auth.enterCredentialsToContinue')
    }
    isChecked.value = true
    await loadVersion()
  })
  onUnmounted(() => stopListening?.())

  return { user, isSignedIn, isAdmin, isChecked, isSigningIn, loginMessage, version, login, logout, reportError }
}
