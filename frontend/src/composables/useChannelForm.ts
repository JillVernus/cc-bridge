import { computed, reactive, toRef, watch, type Ref } from 'vue'
import type { Channel, ChannelPool, MaskedKey } from '../services/api'
import {
  channelOptions,
  channelToForm,
  cleanFilterRules,
  emptyChannelForm,
  emptyFilterRule,
  formToChannel,
  hasOwnKeys
} from '../utils/channelForm'
import {
  messagesCompositeError,
  normalizeCompositeMappings,
  responsesCompositeError,
  type FindTarget
} from '../utils/compositeMappings'
import { useChannelKeys } from './useChannelKeys'
import type { NewChannel } from './useChannels'
import { useModelMappingInput } from './useModelMappingInput'
import { useOAuthImport } from './useOAuthImport'
import { usePriceMultiplierInput } from './usePriceMultiplierInput'

interface UseChannelFormOptions {
  pool: Ref<ChannelPool>
  channel: Ref<Channel | null | undefined> // the edited channel, none for a new one
  messagesChannels: Ref<Channel[]> // a composite sends to these
  responsesChannels: Ref<Channel[]> // ... or these. A Messages channel can import from them, too
}

const isUrl = (text: string) => {
  try {
    new URL(text)
    return true
  } catch {
    return false
  }
}

// The channel that is added or edited: what is in the form, what is wrong with it, and what is saved.
export const useChannelForm = ({ pool, channel, messagesChannels, responsesChannels }: UseChannelFormOptions) => {
  const form = reactive(emptyChannelForm())
  const options = computed(() => channelOptions(form, pool.value))
  const isEditing = computed(() => !!channel.value)
  const isOAuth = computed(() => form.serviceType === 'openai-oauth')
  const isComposite = computed(() => form.serviceType === 'composite')

  const keys = useChannelKeys({ pool, channel, newKeys: toRef(form, 'apiKeys') })
  const mapping = useModelMappingInput({ pool, channel, modelMapping: toRef(form, 'modelMapping') })
  const multipliers = usePriceMultiplierInput(toRef(form, 'priceMultipliers'))
  const oauth = useOAuthImport(toRef(form, 'oauthTokens'))

  let ownBaseUrl = '' // while that of another channel is shown
  const load = () => {
    const edited = channel.value ?? null
    Object.assign(form, edited ? channelToForm(edited) : emptyChannelForm())
    ownBaseUrl = form.baseUrl
    keys.load(edited)
    mapping.reset()
    multipliers.reset()
    oauth.load(edited)
  }

  const findTarget: FindTarget = (targetPool, id) =>
    (targetPool === 'responses' ? responsesChannels : messagesChannels).value.find(target => target.id === id)
  const compositeError = (mappings = form.compositeMappings) => {
    if (!isComposite.value) return ''
    const check = pool.value === 'responses' ? responsesCompositeError : messagesCompositeError
    return check(mappings, findTarget)
  }

  const importsKeys = computed(() => options.value.responsesImport && !!form.importFromResponsesChannelId)
  watch(
    () => options.value.responsesImport,
    canImport => {
      if (!canImport) form.importFromResponsesChannelId = ''
    }
  )
  watch(
    () => form.importFromResponsesChannelId,
    (id, before) => {
      if (!before) ownBaseUrl = form.baseUrl
      // The keys of the channel do not belong to the address that was copied.
      if (!id && before) form.baseUrl = ownBaseUrl
      if (!importsKeys.value) return
      const source = findTarget('responses', id)
      if (source?.baseUrl) form.baseUrl = source.baseUrl
      form.apiKeys = []
    }
  )

  const isValid = computed(() => {
    if (!form.name.trim() || !form.serviceType) return false
    if (isOAuth.value) return isEditing.value || !!form.oauthTokens
    if (isComposite.value) return form.compositeMappings.length > 0 && !compositeError()
    if (options.value.degradeCheck && form.degradeCheck.enabled && !form.degradeCheck.rules.some(rule => rule.model)) {
      return false
    }
    return isUrl(form.baseUrl) && (importsKeys.value || keys.total.value > 0)
  })

  const addFilterRule = () => {
    form.contentFilterRules.push(emptyFilterRule())
  }
  const removeFilterRule = (index: number) => {
    form.contentFilterRules.splice(index, 1)
    if (form.contentFilterRules.length === 0) addFilterRule()
  }

  // The channel to save and the keys to remove, or null when the rules of a composite are wrong.
  const build = (): { channel: NewChannel; removeExistingKeys: MaskedKey[] } | null => {
    if (!isComposite.value) mapping.add() // a mapping that was typed but not added
    if (compositeError(normalizeCompositeMappings(form.compositeMappings))) return null
    return {
      channel: formToChannel(form, pool.value),
      removeExistingKeys: hasOwnKeys(form, pool.value) ? keys.removedKeys.value : []
    }
  }

  return {
    form,
    options,
    isEditing,
    isOAuth,
    isComposite,
    importsKeys,
    isValid,
    compositeError: computed(() => compositeError()),
    keys: reactive(keys),
    mapping: reactive(mapping),
    multipliers,
    oauth: reactive(oauth),
    filterRules: computed(() => cleanFilterRules(form.contentFilterRules)),
    addFilterRule,
    removeFilterRule,
    load,
    build
  }
}
