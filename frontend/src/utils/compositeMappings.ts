import i18n from '../plugins/i18n'
import type { Channel, CompositeMapping, CompositeTargetPool, CompositeTargetRef } from '../services/api'

const { t } = i18n.global

// A composite of the Messages pool has one rule for each of these.
export const COMPOSITE_PATTERNS = ['haiku', 'sonnet', 'opus'] as const

// The service types a composite can send to, by the pool of the target.
export const COMPOSITE_TARGET_TYPES: Record<CompositeTargetPool, Channel['serviceType'][]> = {
  messages: ['claude', 'openai_chat', 'openai', 'gemini', 'openaiold', 'responses'],
  responses: ['responses', 'openai-oauth']
}

export type FindTarget = (pool: CompositeTargetPool, channelId: string) => Channel | undefined

export const toCompositePool = (pool?: string): CompositeTargetPool => (pool === 'responses' ? 'responses' : 'messages')

const trimmed = (text?: string) => String(text || '').trim()

// The backups of a rule. `failoverChain` is the older form, without a pool.
export const failoverTargetsOf = (mapping: CompositeMapping): Required<CompositeTargetRef>[] => {
  const targets: CompositeTargetRef[] = mapping.failoverTargets?.length
    ? mapping.failoverTargets
    : (mapping.failoverChain ?? []).map(channelId => ({ channelId }))
  return targets
    .map(({ pool, channelId }) => ({
      pool: toCompositePool(pool || mapping.targetPool),
      channelId: trimmed(channelId)
    }))
    .filter(target => target.channelId)
}

// The rules as they are saved. A field that is missing here is lost without a message.
export const normalizeCompositeMappings = (mappings: CompositeMapping[]): CompositeMapping[] =>
  mappings.map(mapping => {
    // Rules with a match type belong to the Responses pool and stay in it.
    const targetPool = mapping.matchType ? 'responses' : toCompositePool(mapping.targetPool)
    const failoverTargets = failoverTargetsOf({ ...mapping, targetPool })
    const acceptedResponseModels = (mapping.acceptedResponseModels ?? []).map(trimmed).filter(Boolean)
    return {
      pattern: mapping.matchType === 'fallback' ? '' : trimmed(mapping.pattern),
      matchType: mapping.matchType,
      targetChannelId: trimmed(mapping.targetChannelId),
      targetPool,
      failoverTargets,
      failoverChain: failoverTargets.map(target => target.channelId),
      targetModel: mapping.targetModel?.trim() || undefined,
      acceptedResponseModels: acceptedResponseModels.length ? acceptedResponseModels : undefined
    }
  })

const targetError = (
  targets: Required<CompositeTargetRef>[],
  findTarget: FindTarget,
  missingChannel: string
): string => {
  for (const { pool, channelId } of targets) {
    const channel = findTarget(pool, channelId)
    if (!channel) return t(missingChannel)
    if (!COMPOSITE_TARGET_TYPES[pool].includes(channel.serviceType)) {
      return t('addChannel.compositeInvalidServiceType', { channel: channel.name })
    }
  }
  return ''
}

// What is wrong with the rules of a Messages composite, or ''.
export const messagesCompositeError = (mappings: CompositeMapping[], findTarget: FindTarget): string => {
  const seen = new Set<string>()
  for (const mapping of mappings) {
    const pattern = mapping.pattern.trim()
    if (!pattern) return t('addChannel.compositeEmptyPattern')
    if (pattern === '*') return t('addChannel.compositeWildcardMultiple')
    if (!(COMPOSITE_PATTERNS as readonly string[]).includes(pattern) || seen.has(pattern)) {
      return t('addChannel.compositeDuplicatePattern', { pattern })
    }
    seen.add(pattern)

    const channelId = trimmed(mapping.targetChannelId)
    if (!channelId) return t('addChannel.compositeTargetRequired')
    const primary = { pool: toCompositePool(mapping.targetPool), channelId }
    const primaryError = targetError([primary], findTarget, 'addChannel.compositeMissingTargetChannel')
    if (primaryError) return primaryError
    const backups = failoverTargetsOf(mapping)
    if (backups.length === 0) return t('addChannel.compositeMinFailover', { pattern })
    const backupError = targetError(backups, findTarget, 'addChannel.compositeMissingTargetChannel')
    if (backupError) return backupError
  }
  const missing = COMPOSITE_PATTERNS.find(pattern => !seen.has(pattern))
  return missing ? t('addChannel.compositePatternRequired', { pattern: missing }) : ''
}

// What is wrong with the rules of a Responses composite, or ''.
export const responsesCompositeError = (mappings: CompositeMapping[], findTarget: FindTarget): string => {
  if (mappings.length === 0) return t('responsesComposite.errorNoRules')
  // Rules from before the match types stay as they are until all of them are converted.
  const isLegacy = mappings.every(mapping => !mapping.matchType)
  if (!isLegacy && mappings.some(mapping => !mapping.matchType)) return t('responsesComposite.errorMixedLegacy')

  const seen = new Set<string>()
  for (const mapping of mappings) {
    const { matchType } = mapping
    if (matchType && !['exact', 'prefix', 'fallback'].includes(matchType)) {
      return t('responsesComposite.errorMatchTypeRequired')
    }
    const pattern = trimmed(mapping.pattern)
    if (matchType !== 'fallback' && !pattern) return t('responsesComposite.errorEmptyPattern')
    if (matchType) {
      const rule = matchType === 'fallback' ? matchType : `${matchType}:${pattern.toLowerCase()}`
      if (seen.has(rule)) {
        return matchType === 'fallback'
          ? t('responsesComposite.errorMultipleFallback')
          : t('responsesComposite.errorDuplicateRule', { pattern })
      }
      seen.add(rule)
    }

    const channelId = trimmed(mapping.targetChannelId)
    if (!channelId) return t('responsesComposite.errorChannelRequired')
    // A legacy rule can point to the Messages pool, and has to stay editable.
    const poolOf = (pool?: string) => (matchType ? 'responses' : toCompositePool(pool))
    const targets = [{ pool: mapping.targetPool, channelId }, ...failoverTargetsOf(mapping)].map(target => ({
      ...target,
      pool: poolOf(target.pool)
    }))
    const error = targetError(targets, findTarget, 'responsesComposite.errorMissingChannel')
    if (error) return error
  }
  return ''
}
