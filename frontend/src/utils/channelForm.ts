import type { NewChannel } from '../composables/useChannels'
import type { Channel, ChannelPool, ContentFilter, ContentFilterRule } from '../services/api'
import { normalizeCompositeMappings } from './compositeMappings'

// The fields of a number input: it is '' or NaN when the input was emptied.
type NumberInput = number | undefined

const CODEX_OAUTH_URL = 'https://chatgpt.com/backend-api/codex/responses'
const DEFAULT_FILTER_STATUS = 429
const DEFAULT_QUEUE_SECONDS = 60
const DEFAULT_CONCURRENCY_QUEUE_SECONDS = 300

export const emptyFilterRule = (): Required<ContentFilterRule> => ({ keyword: '', statusCode: DEFAULT_FILTER_STATUS })

export const emptyChannelForm = () => ({
  name: '',
  serviceType: '' as Channel['serviceType'] | '',
  baseUrl: '',
  website: '',
  insecureSkipVerify: false,
  responseHeaderTimeout: undefined as NumberInput,
  description: '',
  apiKeys: [] as string[], // only new ones, the server does not send those it has
  importFromResponsesChannelId: '',
  modelMapping: {} as NonNullable<Channel['modelMapping']>,
  priceMultipliers: {} as NonNullable<Channel['priceMultipliers']>,
  oauthTokens: undefined as Channel['oauthTokens'],
  codexPriorityStandardBilling: false,
  codexServiceTierOverride: 'off' as NonNullable<Channel['codexServiceTierOverride']>,
  responsesEncryptedReasoningMode: 'auto' as NonNullable<Channel['responsesEncryptedReasoningMode']>,
  streamUsageUnsupported: false,
  responsesWebSocketEnabled: false,
  responsesWebSocketKeyRotation: false,
  continueThinkingEnabled: false,
  degradeCheck: { enabled: false, rules: [] } as NonNullable<Channel['degradeCheck']>,
  compositeMappings: [] as NonNullable<Channel['compositeMappings']>,
  quotaType: '' as NonNullable<Channel['quotaType']>,
  quotaLimit: undefined as NumberInput,
  quotaResetAt: undefined as string | undefined, // Singapore time, as the input wants it
  quotaResetInterval: undefined as NumberInput,
  quotaResetUnit: 'days' as NonNullable<Channel['quotaResetUnit']>,
  quotaModels: [] as string[],
  quotaResetMode: 'fixed' as NonNullable<Channel['quotaResetMode']>,
  rateLimitRpm: undefined as NumberInput,
  queueEnabled: false,
  queueTimeout: DEFAULT_QUEUE_SECONDS,
  maxConcurrent: undefined as NumberInput,
  concurrencyQueueEnabled: false,
  concurrencyQueueTimeout: DEFAULT_CONCURRENCY_QUEUE_SECONDS,
  keyLoadBalance: '' as NonNullable<Channel['keyLoadBalance']>,
  contentFilterEnabled: false,
  contentFilterRules: [emptyFilterRule()]
})

export type ChannelForm = ReturnType<typeof emptyChannelForm>

// The settings that exist for this pool and service type. Others are not shown and not saved.
export const channelOptions = (form: ChannelForm, pool: ChannelPool) => {
  const { serviceType } = form
  const isResponsesPool = pool === 'responses'
  const isNative = isResponsesPool && serviceType === 'responses'
  const isNativeOrOAuth = isNative || (isResponsesPool && serviceType === 'openai-oauth')
  // The check needs one plain HTTP answer per request, so the server turns WebSocket and continue-thinking off.
  const isChecked = isNative && form.degradeCheck.enabled
  const webSocket = isResponsesPool && serviceType !== '' && !isChecked
  return {
    // The server keeps no quota usage for the Chat pool.
    quota: pool !== 'chat',
    responsesImport: pool === 'messages' && serviceType === 'responses',
    serviceTierOverride: isNativeOrOAuth,
    encryptedReasoning: isNative,
    degradeCheck: isNative,
    // The service types whose requests carry stream_options.
    streamUsage:
      serviceType === 'openai' || serviceType === 'openai_chat' || (serviceType === 'openaiold' && !isResponsesPool),
    webSocket,
    // OAuth channels have no API keys to rotate.
    webSocketKeyRotation: webSocket && form.responsesWebSocketEnabled && serviceType !== 'openai-oauth',
    continueThinking: isNativeOrOAuth && !isChecked
  }
}

const filterStatus = (status?: number) => {
  const rounded = Math.floor(typeof status === 'number' ? status : NaN)
  return rounded >= 400 && rounded <= 599 ? rounded : DEFAULT_FILTER_STATUS
}
export const cleanFilterRules = (rules: ContentFilterRule[]): Required<ContentFilterRule>[] =>
  rules
    .map(({ keyword, statusCode }) => ({ keyword: String(keyword ?? '').trim(), statusCode: filterStatus(statusCode) }))
    .filter(rule => rule.keyword)

// Older channels have one status for all keywords.
const loadFilterRules = ({ rules, keywords, statusCode }: Partial<ContentFilter>) => {
  const loaded = cleanFilterRules(rules?.length ? rules : (keywords ?? []).map(keyword => ({ keyword, statusCode })))
  return loaded.length ? loaded : [emptyFilterRule()]
}

// The time in Singapore, as an input for a date and time wants it.
const SINGAPORE_MS = 8 * 3_600_000
const toTimeInput = (iso: string) => new Date(Date.parse(iso) + SINGAPORE_MS).toISOString().slice(0, 16)
const fromTimeInput = (text: string) => new Date(`${text}+08:00`).toISOString()

export const channelToForm = (channel: Channel): ChannelForm => {
  const empty = emptyChannelForm()
  return {
    name: channel.name,
    serviceType: channel.serviceType,
    baseUrl: channel.baseUrl,
    website: channel.website || '',
    insecureSkipVerify: !!channel.insecureSkipVerify,
    responseHeaderTimeout: channel.responseHeaderTimeout,
    description: channel.description || '',
    apiKeys: [],
    importFromResponsesChannelId: '',
    modelMapping: { ...channel.modelMapping },
    priceMultipliers: { ...channel.priceMultipliers },
    oauthTokens: channel.oauthTokens ? { ...channel.oauthTokens } : undefined,
    codexPriorityStandardBilling: !!channel.codexPriorityStandardBilling,
    codexServiceTierOverride: channel.codexServiceTierOverride || empty.codexServiceTierOverride,
    responsesEncryptedReasoningMode: channel.responsesEncryptedReasoningMode || empty.responsesEncryptedReasoningMode,
    streamUsageUnsupported: !!channel.streamUsageUnsupported,
    responsesWebSocketEnabled: !!channel.responsesWebSocketEnabled,
    responsesWebSocketKeyRotation: !!channel.responsesWebSocketKeyRotation,
    continueThinkingEnabled: !!channel.continueThinkingEnabled,
    degradeCheck: {
      enabled: !!channel.degradeCheck?.enabled,
      checkMinutes: channel.degradeCheck?.checkMinutes,
      searchLimit: channel.degradeCheck?.searchLimit,
      rules: (channel.degradeCheck?.rules ?? []).map(({ model }) => ({ model }))
    },
    compositeMappings: normalizeCompositeMappings(channel.compositeMappings ?? []),
    quotaType: channel.quotaType || '',
    quotaLimit: channel.quotaLimit,
    quotaResetAt: channel.quotaResetAt ? toTimeInput(channel.quotaResetAt) : undefined,
    quotaResetInterval: channel.quotaResetInterval,
    quotaResetUnit: channel.quotaResetUnit || empty.quotaResetUnit,
    quotaModels: [...(channel.quotaModels ?? [])],
    quotaResetMode: channel.quotaResetMode || empty.quotaResetMode,
    rateLimitRpm: channel.rateLimitRpm ?? undefined,
    queueEnabled: !!channel.queueEnabled,
    queueTimeout: channel.queueTimeout || empty.queueTimeout,
    maxConcurrent: channel.maxConcurrent ?? undefined,
    concurrencyQueueEnabled: !!channel.concurrencyQueueEnabled,
    concurrencyQueueTimeout: channel.concurrencyQueueTimeout || empty.concurrencyQueueTimeout,
    keyLoadBalance: channel.keyLoadBalance || '',
    contentFilterEnabled: !!channel.contentFilter?.enabled,
    contentFilterRules: loadFilterRules(channel.contentFilter ?? {})
  }
}

const isNumber = (value: NumberInput): value is number => typeof value === 'number' && !Number.isNaN(value)

// A limit per channel (0 is none) and the queue of the requests above it.
const limitWithQueue = (limit: NumberInput, queued: boolean, seconds: NumberInput, defaultSeconds: number) => {
  const isLimited = isNumber(limit) && limit > 0
  return {
    limit: isLimited ? Math.floor(limit) : 0,
    queued: isLimited ? queued : undefined,
    seconds: isLimited && queued ? (isNumber(seconds) && seconds > 0 ? Math.floor(seconds) : defaultSeconds) : undefined
  }
}

const quotaFields = (form: ChannelForm): Partial<Channel> => {
  if (!form.quotaType) return { quotaType: '' } // removes the quota
  return {
    quotaType: form.quotaType,
    quotaLimit: isNumber(form.quotaLimit) ? form.quotaLimit : 0,
    quotaResetAt: form.quotaResetAt ? fromTimeInput(form.quotaResetAt) : undefined,
    quotaResetInterval: isNumber(form.quotaResetInterval) ? form.quotaResetInterval : 0,
    quotaResetUnit: form.quotaResetUnit,
    quotaModels: form.quotaModels,
    quotaResetMode: form.quotaResetMode
  }
}

const contentFilter = (form: ChannelForm): ContentFilter => {
  const rules = cleanFilterRules(form.contentFilterRules)
  return {
    enabled: form.contentFilterEnabled,
    rules,
    // For older versions of the server
    keywords: rules.map(rule => rule.keyword),
    statusCode: rules[0]?.statusCode ?? DEFAULT_FILTER_STATUS
  }
}

// Whether the channel has a login or an address of its own instead of keys.
export const hasOwnKeys = (form: ChannelForm, pool: ChannelPool) =>
  form.serviceType !== 'openai-oauth' &&
  form.serviceType !== 'composite' &&
  !(channelOptions(form, pool).responsesImport && form.importFromResponsesChannelId)

const baseUrlOf = ({ serviceType, baseUrl }: ChannelForm) => {
  if (serviceType === 'openai-oauth') return CODEX_OAUTH_URL
  if (serviceType === 'composite') return '' // the server refuses another one
  return baseUrl.trim().replace(/\/$/, '')
}

// What is sent to the server. It keeps the saved value of a field that is left out (undefined), so what was turned off or
// emptied is sent as such. Left out are only the settings that the channel does not have.
export const formToChannel = (form: ChannelForm, pool: ChannelPool): NewChannel => {
  const options = channelOptions(form, pool)
  const rate = limitWithQueue(form.rateLimitRpm, form.queueEnabled, form.queueTimeout, DEFAULT_QUEUE_SECONDS)
  const concurrency = limitWithQueue(
    form.maxConcurrent,
    form.concurrencyQueueEnabled,
    form.concurrencyQueueTimeout,
    DEFAULT_CONCURRENCY_QUEUE_SECONDS
  )
  return {
    name: form.name.trim(),
    serviceType: form.serviceType as Channel['serviceType'],
    baseUrl: baseUrlOf(form),
    website: form.website.trim(),
    insecureSkipVerify: form.insecureSkipVerify,
    responseHeaderTimeout: form.responseHeaderTimeout || 0,
    description: form.description.trim(),
    apiKeys: hasOwnKeys(form, pool) ? form.apiKeys.filter(key => key.trim()) : [],
    importFromResponsesChannelId: (options.responsesImport && form.importFromResponsesChannelId) || undefined,
    modelMapping: form.modelMapping,
    priceMultipliers: form.priceMultipliers,
    oauthTokens: form.serviceType === 'openai-oauth' ? form.oauthTokens : undefined,
    codexPriorityStandardBilling: form.codexPriorityStandardBilling,
    codexServiceTierOverride: options.serviceTierOverride ? form.codexServiceTierOverride : undefined,
    responsesEncryptedReasoningMode: options.encryptedReasoning ? form.responsesEncryptedReasoningMode : undefined,
    streamUsageUnsupported: options.streamUsage ? form.streamUsageUnsupported : undefined,
    responsesWebSocketEnabled: options.webSocket ? form.responsesWebSocketEnabled : undefined,
    responsesWebSocketKeyRotation: options.webSocketKeyRotation ? form.responsesWebSocketKeyRotation : undefined,
    continueThinkingEnabled: options.continueThinking ? form.continueThinkingEnabled : undefined,
    degradeCheck: options.degradeCheck
      ? { ...form.degradeCheck, rules: form.degradeCheck.rules.filter(rule => rule.model) }
      : undefined,
    compositeMappings:
      form.serviceType === 'composite' ? normalizeCompositeMappings(form.compositeMappings) : undefined,
    ...quotaFields(form),
    rateLimitRpm: rate.limit,
    queueEnabled: rate.queued,
    queueTimeout: rate.seconds,
    maxConcurrent: concurrency.limit,
    concurrencyQueueEnabled: concurrency.queued,
    concurrencyQueueTimeout: concurrency.seconds,
    keyLoadBalance: form.keyLoadBalance,
    contentFilter: contentFilter(form)
  }
}

const NO_TIME = '0001-01-01T00:00:00Z' // removes the stored time

// What was changed since the form was opened. Only that is sent, so that a save does not undo what happened to the
// channel in the meantime: a change in another tab, a renewed login or quota.
export const changedFields = (opened: Channel, pool: ChannelPool, edited: Partial<NewChannel>): Partial<NewChannel> => {
  const before: Partial<NewChannel> = formToChannel(channelToForm(opened), pool)
  const isChanged = (field: string) =>
    JSON.stringify(edited[field as keyof NewChannel]) !== JSON.stringify(before[field as keyof NewChannel])
  // The settings of a quota belong together: the form shows a default where the server has none.
  const isQuota = (field: string) => field.startsWith('quota') && field !== 'quotaResetAt'
  const quotaChanged = Object.keys(edited).some(field => field.startsWith('quota') && isChanged(field))
  const changes: Partial<NewChannel> = Object.fromEntries(
    Object.entries(edited).filter(([field]) => isChanged(field) || (quotaChanged && isQuota(field)))
  )
  if (opened.quotaResetAt && edited.quotaType && !edited.quotaResetAt) changes.quotaResetAt = NO_TIME
  return changes
}
