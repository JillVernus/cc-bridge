type RequestLogModelSource = {
  type?: string
  reasoningEffort?: string
}

/**
 * Devin (codeium) bakes the reasoning effort into the model uid ("swe-2-high"), and the backend
 * copies that suffix into `reasoningEffort`. Drop the suffix from the displayed name so the effort
 * shows once, as the badge, like every other provider ("swe-2" + high). The stored model keeps the
 * full uid, and a model whose suffix is not that effort is shown unchanged.
 */
export const stripModelEffortSuffix = (item: RequestLogModelSource, model: string): string => {
  const effort = item.reasoningEffort?.trim().toLowerCase()
  if (item.type !== 'codeium' || !effort) return model
  const suffix = `-${effort}`
  if (model.length <= suffix.length || !model.toLowerCase().endsWith(suffix)) return model
  return model.slice(0, -suffix.length)
}
