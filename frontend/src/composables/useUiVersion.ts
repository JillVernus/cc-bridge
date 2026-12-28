import { onMounted, ref, shallowRef, type Component } from 'vue'
import i18n from '../plugins/i18n'
import { showToast } from './useToasts'

export type UiVersion = 'classic' | 'new'
export type NewUiTheme = 'light' | 'dark'

const VERSION_KEY = 'uiVersion'
const THEME_KEY = 'newUiTheme'
const RELOADED_KEY = 'newUiReloaded'

// Without storage the choice is lost on the next visit, but the page works.
const store = (key: string, value: string) => {
  try {
    localStorage.setItem(key, value)
  } catch (e) {
    console.error(`Failed to save ${key}:`, e)
  }
}
const stored = (key: string) => {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

// True once per failure. A browser tab without storage never reloads, because it could not tell when to stop.
const mayReload = () => {
  try {
    if (sessionStorage.getItem(RELOADED_KEY)) return false
    sessionStorage.setItem(RELOADED_KEY, 'true')
    return true
  } catch {
    return false
  }
}
const forgetReload = () => {
  try {
    sessionStorage.removeItem(RELOADED_KEY)
  } catch {
    // Nothing was stored.
  }
}

interface UseUiVersionOptions {
  load: () => Promise<Component>
  reload: () => void
}

// Which of the two UIs this browser shows. The new one is only loaded when it is needed.
export const useUiVersion = ({ load, reload }: UseUiVersionOptions) => {
  const shown = ref<UiVersion | null>(null) // null until the first one can be shown
  const newUi = shallowRef<Component | null>(null)
  const newUiTheme = ref<NewUiTheme>(stored(THEME_KEY) === 'light' ? 'light' : 'dark')

  const showNew = async () => {
    try {
      newUi.value ??= await load()
      forgetReload()
      shown.value = 'new'
    } catch (error) {
      console.error('Failed to load the new UI:', error)
      // A tab that was opened before a deploy asks for files that are gone. The current page knows the new ones.
      if (mayReload()) return reload()
      forgetReload()
      shown.value = 'classic'
      showToast(i18n.global.t('theme.newUiFailed'), 'error')
    }
  }

  const setNewUiTheme = (theme: NewUiTheme) => {
    newUiTheme.value = theme
    store(THEME_KEY, theme)
  }
  const chooseNew = (theme: NewUiTheme) => {
    setNewUiTheme(theme)
    store(VERSION_KEY, 'new')
    return showNew()
  }
  const chooseClassic = () => {
    store(VERSION_KEY, 'classic')
    shown.value = 'classic'
  }
  // For a portal user. The choice stays, because an admin can share the browser.
  const showClassic = () => {
    shown.value = 'classic'
  }

  onMounted(() => {
    if (stored(VERSION_KEY) === 'new') void showNew()
    else shown.value = 'classic'
  })

  return { shown, newUi, newUiTheme, setNewUiTheme, chooseNew, chooseClassic, showClassic }
}
