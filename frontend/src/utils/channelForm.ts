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
  quotaResetAt: undefined as string | undefined, // local time, as the input wants it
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

const twoDigits = (value: number) => String(value).padStart(2, '0')
const toLocalInput = (iso: string) => {
  const date = new Date(iso)
  const day = `${date.getFullYear()}-${twoDigits(date.getMonth() + 1)}-${twoDigits(date.getDate())}`
  return `${day}T${twoDigits(date.getHours())}:${twoDigits(date.getMinutes())}`
}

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
    quotaResetAt: channel.quotaResetAt ? toLocalInput(channel.quotaResetAt) : undefined,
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
    limit: isNumber(limit) && limit >= 0 ? Math.floor(limit) : undefined,
    queued: isLimited ? queued : undefined,
    seconds:
      isLimited && queued ? (isNumber(seconds) && seconds > 0 ? Math.floor(seconds) : defaultSeconds) : undefined
  }
}

const quotaFields = (form: ChannelForm): Partial<Channel> => {
  if (!form.quotaType) return { quotaType: '' } // removes the quota
  return {
    quotaType: form.quotaType,
    quotaLimit: isNumber(form.quotaLimit) ? form.quotaLimit : undefined,
    quotaResetAt: form.quotaResetAt ? new Date(form.quotaResetAt).toISOString() : undefined,
    quotaResetInterval: isNumber(form.quotaResetInterval) ? form.quotaResetInterval : undefined,
    quotaResetUnit: form.quotaResetUnit,
    quotaModels: form.quotaModels.length ? form.quotaModels : undefined,
    quotaResetMode: form.quotaResetMode
  }
}

const contentFilter = (form: ChannelForm): ContentFilter | undefined => {
  if (!form.contentFilterEnabled) return undefined
  const rules = cleanFilterRules(form.contentFilterRules)
  return {
    enabled: true,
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

// What is sent to the server. Fields that are undefined are not sent.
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
    website: form.website.trim() || undefined,
    insecureSkipVerify: form.insecureSkipVerify || undefined,
    responseHeaderTimeout: form.responseHeaderTimeout || undefined,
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
    keyLoadBalance: form.keyLoadBalance || undefined,
    contentFilter: contentFilter(form)
  }
}
