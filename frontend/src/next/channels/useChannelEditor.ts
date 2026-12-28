import { computed, reactive, ref, watch, type Ref } from 'vue'
import { useChannelForm } from '../../composables/useChannelForm'
import { useKnownModels } from '../../composables/useKnownModels'
import { useQuickChannel } from '../../composables/useQuickChannel'
import i18n from '../../plugins/i18n'
import type { Channel, ChannelPool, TokenPriceMultipliers } from '../../services/api'

export const PRICE_KINDS = [
  'inputMultiplier',
  'outputMultiplier',
  'cacheCreationMultiplier',
  'cacheReadMultiplier'
] as const
export const ALL_MODELS = '_default'

export interface RenameRow {
  from: string
  to: string
}
export type PriceRow = { model: string } & Partial<Record<(typeof PRICE_KINDS)[number], number | ''>>

export type ChannelTab = 'routing' | 'connection' | 'models' | 'limits' | 'advanced'

const isUrl = (text: string) => {
  try {
    new URL(text)
    return true
  } catch {
    return false
  }
}
const hasDuplicates = (names: string[]) => new Set(names).size !== names.length

interface UseChannelEditorOptions {
  pool: Ref<ChannelPool>
  channel: Ref<Channel | null>
  messagesChannels: Ref<Channel[]>
  responsesChannels: Ref<Channel[]>
}

// The channel panel: the form that both UIs share, with inputs that need no "Add" button, so nothing typed is lost.
export const useChannelEditor = (options: UseChannelEditorOptions) => {
  const { t } = i18n.global
  const { pool, channel } = options
  const shared = useChannelForm(options)
  const { form, isOAuth, isComposite, importsKeys } = shared
  const known = useKnownModels(pool)
  const quick = reactive(useQuickChannel(pool))

  const newKeys = ref('') // one per line
  watch(newKeys, text => {
    form.apiKeys = [...new Set(text.split(/[\s,]+/).filter(Boolean))]
  })
  watch(importsKeys, () => (newKeys.value = ''))

  const renames = ref<RenameRow[]>([])
  const usedRenames = computed(() => renames.value.filter(({ from, to }) => from.trim() || to.trim()))
  watch(
    renames,
    () => {
      form.modelMapping = Object.fromEntries(usedRenames.value.map(({ from, to }) => [from.trim(), to.trim()]))
    },
    { deep: true }
  )
  const prices = ref<PriceRow[]>([])
  const usedPrices = computed(() =>
    prices.value.filter(row => row.model.trim() || PRICE_KINDS.some(kind => typeof row[kind] === 'number'))
  )
  watch(
    prices,
    () => {
      form.priceMultipliers = Object.fromEntries(
        usedPrices.value.map(({ model, ...multipliers }) => [
          model.trim(),
          Object.fromEntries(Object.entries(multipliers).filter(([, value]) => value !== ''))
        ])
      ) as Record<string, TokenPriceMultipliers>
    },
    { deep: true }
  )

  // A new channel can be the first one that gets requests.
  const putFirst = ref(false)
  const nothing = { url: '', keys: '', name: '' }
  let filled = nothing // what came from the pasted text, and goes with it
  watch(
    () => quick.text,
    (text, before) => {
      const found = { url: quick.baseUrl, keys: quick.apiKeys.join('\n'), name: quick.baseUrl && quick.name }
      // A part that did not change keeps what was corrected in its field.
      const replaces = (part: 'url' | 'keys', current: string) =>
        found[part] !== filled[part] && (!!found[part] || current === filled[part])
      if (replaces('url', form.baseUrl)) form.baseUrl = found.url
      if (replaces('keys', newKeys.value)) newKeys.value = found.keys
      if (!form.name || form.name === filled.name) form.name = found.name
      if (!text !== !before) putFirst.value = !!text
      filled = found
    }
  )
  // The server does the same for every new account.
  watch(isOAuth, oauth => {
    if (!channel.value && oauth) form.responsesWebSocketEnabled = true
  })

  const saved = ref('')
  const state = () => {
    const { modelMapping: _renames, priceMultipliers: _prices, apiKeys: _keys, ...fields } = form // follow the inputs
    return JSON.stringify([
      fields,
      newKeys.value,
      shared.keys.removedKeys,
      usedRenames.value,
      usedPrices.value,
      shared.oauth.text
    ])
  }
  const isDirty = computed(() => state() !== saved.value)

  const load = () => {
    shared.load()
    quick.reset()
    newKeys.value = ''
    putFirst.value = false
    filled = nothing
    if (!channel.value) form.serviceType = quick.serviceType
    renames.value = Object.entries(form.modelMapping).map(([from, to]) => ({ from, to }))
    prices.value = Object.entries(form.priceMultipliers).map(([model, multipliers]) => ({ model, ...multipliers }))
    saved.value = state()
    void known.load()
  }

  // What keeps the channel from being saved, and where to change it.
  const problem = computed<{ tab: ChannelTab; text: string } | null>(() => {
    const at = (tab: ChannelTab, text: string) => ({ tab, text: t(`nextChannels.problems.${text}`) })
    if (!form.name.trim()) return at('connection', 'name')
    if (isComposite.value) {
      return shared.compositeError.value ? { tab: 'routing', text: shared.compositeError.value } : null
    }
    if (isOAuth.value) {
      if (shared.oauth.error) return { tab: 'connection', text: shared.oauth.error }
      if (channel.value?.serviceType !== 'openai-oauth' && !form.oauthTokens) return at('connection', 'login')
    } else {
      if (!isUrl(form.baseUrl)) return at('connection', 'url')
      if (!importsKeys.value && shared.keys.total === 0) return at('connection', 'key')
    }
    if (form.website && !isUrl(form.website)) return at('connection', 'website')
    if (usedRenames.value.some(({ from, to }) => !from.trim() || !to.trim())) return at('models', 'rename')
    if (hasDuplicates(usedRenames.value.map(({ from }) => from.trim()))) return at('models', 'renameTwice')
    if (usedPrices.value.some(({ model }) => !model.trim())) return at('models', 'price')
    if (hasDuplicates(usedPrices.value.map(({ model }) => model.trim()))) return at('models', 'priceTwice')
    if (usedPrices.value.some(row => PRICE_KINDS.some(kind => Number(row[kind]) < 0))) return at('models', 'negative')
    const { responseHeaderTimeout: timeout, quotaLimit, quotaResetInterval } = form
    if (form.quotaType && [quotaLimit, quotaResetInterval].some(value => Number(value) < 0))
      return at('limits', 'limit')
    const limits = [form.rateLimitRpm, form.maxConcurrent].map(value => Number(value || 0))
    if (limits.some(value => value < 0 || !Number.isInteger(value))) return at('limits', 'wholeNumber')
    if (timeout && (timeout < 10 || timeout > 300)) return at('advanced', 'timeout')
    if (!shared.isValid.value) return at('advanced', 'check')
    return null
  })

  return {
    ...shared,
    knownModels: computed(() => known.options.value.map(({ value }) => value)),
    quick,
    newKeys,
    renames,
    prices,
    putFirst,
    isDirty,
    problem,
    load
  }
}

export type ChannelEditor = ReturnType<typeof useChannelEditor>
