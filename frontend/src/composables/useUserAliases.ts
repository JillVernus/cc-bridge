import { onMounted, ref, type Ref, type UnwrapNestedRefs } from 'vue'
import { api } from '../services/api'
import { loadStored } from '../utils/storage'

const LOCAL_ALIASES_KEY = 'requestlog-user-aliases' // where aliases were before the backend stored them

// Names that admins give to client IDs.
export const useUserAliases = (isAdmin: Ref<boolean>) => {
  const names = ref<Record<string, string>>({})

  const moveLocalAliases = async () => {
    const local = loadStored<Record<string, string>>(LOCAL_ALIASES_KEY)
    if (!local || Object.keys(local).length === 0) return
    try {
      await api.importUserAliases(local)
      localStorage.removeItem(LOCAL_ALIASES_KEY)
    } catch (e) {
      console.warn('Failed to migrate aliases to backend:', e)
    }
  }

  const load = async () => {
    if (!isAdmin.value) return
    await moveLocalAliases()
    try {
      names.value = await api.getUserAliases()
    } catch (e) {
      console.error('Failed to load user aliases:', e)
      names.value = loadStored<Record<string, string>>(LOCAL_ALIASES_KEY) ?? {}
    }
  }

  const isTaken = (alias: string, exceptUserId: string) => {
    const normalize = (name: string) => name.toLowerCase().trim()
    return Object.entries(names.value).some(
      ([userId, name]) => userId !== exceptUserId && normalize(name) === normalize(alias)
    )
  }

  const save = async (userId: string, alias: string) => {
    await api.setUserAlias(userId, alias)
    names.value[userId] = alias
  }
  const remove = async (userId: string) => {
    await api.deleteUserAlias(userId)
    delete names.value[userId]
  }

  onMounted(load)

  return { names, isTaken, save, remove }
}

export type UserAliases = UnwrapNestedRefs<ReturnType<typeof useUserAliases>>
