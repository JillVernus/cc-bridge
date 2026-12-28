// Display formats shared by several views.

// 1234567 → "1.2M", 1234 → "1.2K", 999 → "999".
export const formatNumber = (value: number | undefined, digits = 1): string => {
  const n = value ?? 0
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(digits)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(digits)}K`
  return n.toFixed(0)
}

// Date and time in the browser's locale. A value that is not a date is shown as it is.
export const formatDateTime = (value: string | null | undefined, missing = '-'): string => {
  if (!value) return missing
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

export const formatFileSize = (bytes: number): string => {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

// Average response times: "850ms", "1.5s", "12s". Zero means nothing was measured.
export const formatAverageDuration = (ms: number): string => {
  if (!ms || ms <= 0) return '--'
  if (ms >= 10_000) return `${(ms / 1_000).toFixed(0)}s`
  if (ms >= 1_000) return `${(ms / 1_000).toFixed(1)}s`
  return `${Math.round(ms)}ms`
}
