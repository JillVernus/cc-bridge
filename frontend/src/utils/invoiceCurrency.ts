export const DEFAULT_INVOICE_CURRENCY = 'HKD'

export const INVOICE_CURRENCY_PRESETS = ['HKD', 'USD', 'CNY', 'SGD', 'EUR', 'GBP', 'JPY', 'TWD', 'AUD', 'CAD'] as const

const CURRENCY_PREFIX_MAP: Record<string, string> = {
  HKD: 'HK$',
  USD: 'US$',
  CNY: 'CN¥',
  JPY: 'JP¥',
  SGD: 'S$',
  EUR: '€',
  GBP: '£',
  TWD: 'NT$',
  AUD: 'A$',
  CAD: 'CA$'
}

export const normalizeInvoiceCurrency = (currency?: string): string => {
  const cleaned = (currency || '').trim().toUpperCase()
  return /^[A-Z]{2,10}$/.test(cleaned) ? cleaned : DEFAULT_INVOICE_CURRENCY
}

export const invoiceCurrencyPrefix = (currency?: string): string => {
  const normalized = normalizeInvoiceCurrency(currency)
  return CURRENCY_PREFIX_MAP[normalized] ?? `${normalized} `
}

export const formatInvoiceAmount = (amount: string, currency?: string): string =>
  `${invoiceCurrencyPrefix(currency)}${amount}`
