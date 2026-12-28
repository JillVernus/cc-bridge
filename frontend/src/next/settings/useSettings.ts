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
}

// How a part tells the page about its unsaved changes. The page has one bar to save them.
export const settingsStateKey: InjectionKey<(part: SettingsPart, state: SettingsState) => void> = Symbol('settings')

// For what replaces all settings on the server: drafts from before would undo it.
export const discardSettingsKey: InjectionKey<() => void> = Symbol('discard settings')

interface UseSettingsOptions<T> {
  load: () => Promise<T>
  save?: (draft: T, before: T) => Promise<T> // answers with what the server stored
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
        const sent = JSON.stringify(draft.value)
        const answer = await save!(JSON.parse(sent), JSON.parse(stored.value))
        // What was typed in the meantime stays, as an unsaved change.
        if (JSON.stringify(draft.value) === sent) keep(answer)
        else stored.value = JSON.stringify(answer)
        return t('nextSettings.saved', { name: t(`nextSettings.parts.${part}.name`) })
      })
    },
    discard: () => {
      draft.value = JSON.parse(stored.value)
    }
  })
  inject(settingsStateKey)?.(part, state)

  // Also when the reader comes back. Unsaved changes stay.
  onActivated(() => {
    if (!isDirty.value) void reload()
  })

  return { draft, isBusy, isDirty, keep, reload, run }
}
