// A model can carry a reasoning effort, for example "gpt-5.2(high)".
export const THINKING_SUFFIX_LEVELS = ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'] as const

export const splitModelSuffix = (model: string): { base: string; suffix: string } => {
  const trimmed = model.trim()
  const [, base, suffix] = /^(.+)\(([^()]*)\)$/s.exec(trimmed) ?? []
  return base === undefined ? { base: trimmed, suffix: '' } : { base, suffix }
}

export const normalizeSuffix = (suffix: string) => suffix.trim().toLowerCase()

// Others are passed on too, but the server may refuse or change them.
export const isKnownSuffix = (suffix: string) =>
  (THINKING_SUFFIX_LEVELS as readonly string[]).includes(normalizeSuffix(suffix))

export const withSuffix = (model: string, level: string) => {
  const base = splitModelSuffix(model).base.trim()
  return base && level ? `${base}(${level})` : base
}
