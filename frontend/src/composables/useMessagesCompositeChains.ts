import { computed, reactive, watch, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import type { Channel, CompositeMapping, CompositeTargetPool, CompositeTargetRef } from '../services/api'
import {
  COMPOSITE_PATTERNS,
  COMPOSITE_TARGET_TYPES,
  failoverTargetsOf,
  toCompositePool
} from '../utils/compositeMappings'

export type CompositeTargetOption = {
  key: string
  pool: CompositeTargetPool
  poolLabel: string
  channelId: string
  name: string
  displayName: string
  status: string
  serviceType: Channel['serviceType']
  index: number
}

interface UseMessagesCompositeChainsOptions {
  mappings: Ref<CompositeMapping[]>
  messagesChannels: Ref<Channel[]>
  responsesChannels: Ref<Channel[]>
  onChange: (mappings: CompositeMapping[]) => void
}

// The channels of a Messages composite while an admin edits them: for each kind of model, in the order they are tried.
export const useMessagesCompositeChains = ({
  mappings,
  messagesChannels,
  responsesChannels,
  onChange
}: UseMessagesCompositeChainsOptions) => {
  const { t } = i18n.global

  const buildTargetKey = (pool: CompositeTargetPool, channelId: string): string => `${pool}|${channelId}`

  const parseTargetKey = (key: string): CompositeTargetRef | null => {
    const [poolPart, channelIdPart] = String(key || '').split('|', 2)
    const channelId = String(channelIdPart || '').trim()
    if (!channelId) return null
    return {
      pool: toCompositePool(poolPart),
      channelId
    }
  }

  // Local state: per-model channel chains (array of pool-aware keys)
  const modelChains = reactive<Record<string, string[]>>({
    haiku: [''],
    sonnet: [''],
    opus: ['']
  })

  // Sync prop -> local state
  watch(
    mappings,
    newMappings => {
      for (const pattern of COMPOSITE_PATTERNS) {
        const mapping = newMappings.find(m => m.pattern === pattern)
        if (mapping) {
          const chain: string[] = []
          const targetChannelId = String(mapping.targetChannelId || '').trim()
          const targetPool = toCompositePool(mapping.targetPool)
          if (targetChannelId) {
            chain.push(buildTargetKey(targetPool, targetChannelId))
          }
          for (const target of failoverTargetsOf(mapping)) {
            chain.push(buildTargetKey(toCompositePool(target.pool || targetPool), target.channelId))
          }
          // Ensure at least one slot
          if (chain.length === 0) {
            chain.push('')
          }
          modelChains[pattern] = chain
        } else {
          modelChains[pattern] = ['']
        }
      }
    },
    { immediate: true, deep: true }
  )

  // Emit changes to parent
  const emitChanges = () => {
    const changed: CompositeMapping[] = COMPOSITE_PATTERNS.map(pattern => {
      const chain = modelChains[pattern]
        .filter(key => key !== '')
        .map(parseTargetKey)
        .filter((target): target is CompositeTargetRef => !!target)
      const existing = mappings.value.find(m => m.pattern === pattern)
      const primary = chain[0]
      const failovers = chain.slice(1)

      return {
        pattern,
        targetChannelId: primary?.channelId || '',
        targetPool: toCompositePool(primary?.pool),
        failoverTargets: failovers.map(target => ({
          pool: toCompositePool(target.pool),
          channelId: target.channelId
        })),
        failoverChain: failovers.map(target => target.channelId),
        targetModel: existing?.targetModel
      }
    })
    onChange(changed)
  }

  // No watcher needed - we emit directly from mutation functions

  const availableCompositeTargets = computed<CompositeTargetOption[]>(() => {
    const messagesTargets = messagesChannels.value
      .filter(ch => !!ch.id && COMPOSITE_TARGET_TYPES.messages.includes(ch.serviceType))
      .map(ch => {
        const channelId = ch.id as string
        return {
          key: buildTargetKey('messages', channelId),
          pool: 'messages' as const,
          poolLabel: 'messages',
          channelId,
          name: ch.name,
          displayName: `${ch.name} - messages`,
          status: ch.status || 'active',
          serviceType: ch.serviceType,
          index: ch.index
        }
      })

    const responsesTargets = responsesChannels.value
      .filter(ch => !!ch.id && COMPOSITE_TARGET_TYPES.responses.includes(ch.serviceType))
      .map(ch => {
        const channelId = ch.id as string
        return {
          key: buildTargetKey('responses', channelId),
          pool: 'responses' as const,
          poolLabel: 'responses',
          channelId,
          name: ch.name,
          displayName: `${ch.name} - responses`,
          status: ch.status || 'active',
          serviceType: ch.serviceType,
          index: ch.index
        }
      })

    return [...messagesTargets, ...responsesTargets].sort((a, b) => a.displayName.localeCompare(b.displayName))
  })

  const targetOptionsByKey = computed(() => {
    const map = new Map<string, CompositeTargetOption>()
    for (const option of availableCompositeTargets.value) {
      map.set(option.key, option)
    }
    return map
  })

  // Get available targets for a specific position (exclude already used in this pattern)
  const getAvailableTargetsFor = (model: string, position: number) => {
    const chain = modelChains[model] || []
    const usedKeys = new Set(chain.filter((key, idx) => key !== '' && idx !== position))
    return availableCompositeTargets.value.filter(option => !usedKeys.has(option.key))
  }

  // Update channel at specific position
  const updateChannelAt = (model: string, index: number, targetKey: string | null) => {
    if (!modelChains[model]) return
    modelChains[model][index] = targetKey || ''
    emitChanges()
  }

  // Remove channel at specific position
  const removeChannelAt = (model: string, index: number) => {
    if (!modelChains[model]) return
    // Always keep at least one slot
    if (modelChains[model].length <= 1) {
      modelChains[model] = ['']
      emitChanges()
      return
    }
    modelChains[model].splice(index, 1)
    emitChanges()
  }

  // Add new channel slot (don't emit - empty slots are local-only until user selects a channel)
  const addChannelSlot = (model: string) => {
    if (!modelChains[model]) return
    modelChains[model].push('')
    // Don't call emitChanges() here - empty slots shouldn't be persisted
  }

  // Handle drag reorder
  const onDragEnd = (model: string, newOrder: string[]) => {
    if (!modelChains[model]) return
    modelChains[model] = newOrder
    emitChanges()
  }

  // Validation
  const isModelValid = (model: string): boolean => {
    const chain = modelChains[model]?.filter(key => key !== '') || []
    // Must have at least 2 channels (1 primary + 1 failover)
    return chain.length >= 2
  }

  const getModelError = (model: string): string => {
    const chain = modelChains[model]?.filter(key => key !== '') || []
    if (chain.length === 0) {
      return t('addChannel.compositePatternRequired', { pattern: model })
    }
    if (chain.length < 2) {
      return t('addChannel.compositeMinFailover', { pattern: model })
    }
    return ''
  }

  const validationError = computed(() => {
    for (const pattern of COMPOSITE_PATTERNS) {
      const error = getModelError(pattern)
      if (error) return error

      // Validate each target exists in allowed pool/type options
      const chain = modelChains[pattern]?.filter(key => key !== '') || []
      for (const targetKey of chain) {
        const target = targetOptionsByKey.value.get(targetKey)
        if (!target) {
          return t('addChannel.compositeMissingTargetChannel')
        }
      }
    }
    return ''
  })

  return {
    modelChains,
    availableCompositeTargets,
    getAvailableTargetsFor,
    updateChannelAt,
    removeChannelAt,
    addChannelSlot,
    onDragEnd,
    isModelValid,
    getModelError,
    validationError
  }
}
