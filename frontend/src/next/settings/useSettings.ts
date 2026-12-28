import { computed, inject, onActivated, reactive, ref, type InjectionKey, type Ref } from 'vue'
import { showToast } from '../../composables/useToasts'
import i18n from '../../plugins/i18n'
import { errorText, useAction } from '../useAction'
import type { SettingsPart } from './settingsGroups'

export interface SettingsState {
  isDirty: boolean
  isBusy: boolean
  problem: string // why this cannot be saved
  loadError: string
  load: () => Promise<void>
  save: () => Promise<void>
  discard: () => void
  forget: () => void // what was loaded, too
}

// How a part tells the page about its unsaved changes. The page has one bar to save them.
export const settingsStateKey: InjectionKey<(part: SettingsPart, state: SettingsState) => void> = Symbol('settings')

// For what replaces all settings on the server: what was loaded before would undo it.
export const forgetSettingsKey: InjectionKey<() => void> = Symbol('forget settings')

interface UseSettingsOptions<T> {
  load: () => Promise<T>
  // Answers with what the server stored. A save in several steps tells after each what is stored by then.
  save?: (draft: T, before: T, store: (value: T) => void) => Promise<T>
  problem?: (draft: T) => string
}

// One part of the settings: what is stored, and a draft that the inputs change.
export const useSettings = <T>(part: SettingsPart, { load, save, problem }: UseSettingsOptions<T>) => {
  const { t } = i18n.global
  const draft = ref(null) as Ref<T | null>
  const stored = ref('')
  const loadError = ref('')
  const { isBusy, run } = useAction()

  const keep = (value: T) => {
    stored.value = JSON.stringify(value)
    draft.value = JSON.parse(stored.value)
  }
  const isDirty = computed(() => draft.value !== null && JSON.stringify(draft.value) !== stored.value)

  const reload = async () => {
    loadError.value = ''
    try {
      const value = await load()
      if (!isDirty.value) keep(value)
    } catch (error) {
      if (draft.value === null) loadError.value = errorText(error)
      else showToast(errorText(error), 'error')
    }
  }

  const state: SettingsState = reactive({
    isDirty,
    isBusy,
    problem: computed(() => (draft.value === null ? '' : (problem?.(draft.value) ?? ''))),
    loadError,
    load: reload,
    save: async () => {
      await run(async () => {
        const store = (value: T) => {
          stored.value = JSON.stringify(value)
        }
        keep(await save!(JSON.parse(JSON.stringify(draft.value)), JSON.parse(stored.value), store))
        return t('nextSettings.saved', { name: t(`nextSettings.parts.${part}.name`) })
      })
    },
    discard: () => {
      draft.value = JSON.parse(stored.value)
    },
    forget: () => {
      draft.value = null
    }
  })
  inject(settingsStateKey)?.(part, state)

  // Also when the reader comes back. Unsaved changes stay.
  onActivated(() => {
    if (!isDirty.value) void reload()
  })

  return { draft, isBusy, isDirty, keep, reload, run }
}
