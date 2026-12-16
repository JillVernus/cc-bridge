export const DEFAULT_INVOICE_CURRENCY = 'HKD'
export const DEFAULT_CURRENCY_PER_CREDIT = '1'

const CURRENCY_RATE_SCALE = 1_000_000n
const MAX_CURRENCY_PER_CREDIT_WHOLE = 1_000_000n
const MAX_CURRENCY_PER_CREDIT_MICROS = MAX_CURRENCY_PER_CREDIT_WHOLE * CURRENCY_RATE_SCALE
const MAX_INVOICE_AMOUNT_CENTS = 99_999_999_999n
const MAX_CREDIT_QUANTITY = MAX_INVOICE_AMOUNT_CENTS / 100n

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

export interface ParsedCurrencyPerCredit {
  canonical: string
  micros: bigint
}

export type InvoiceTotalCalculation =
  { ok: true; amount: string; cents: bigint } | { ok: false; reason: 'invalid_credits' | 'too_small' | 'too_large' }

const formatThousands = (whole: bigint): string => {
  const digits = whole.toString()
  let out = ''
  for (let i = 0; i < digits.length; i += 1) {
    if (i > 0 && (digits.length - i) % 3 === 0) {
      out += ','
    }
    out += digits[i]
  }
  return out
}

const formatCents = (cents: bigint): string =>
  `${formatThousands(cents / 100n)}.${(cents % 100n).toString().padStart(2, '0')}`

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

export const parseCurrencyPerCredit = (raw?: string | null): ParsedCurrencyPerCredit | null => {
  const cleaned = String(raw ?? '').trim()
  if (cleaned === '') {
    return { canonical: DEFAULT_CURRENCY_PER_CREDIT, micros: CURRENCY_RATE_SCALE }
  }
  if (!/^\d+(?:\.\d{1,6})?$/.test(cleaned)) {
    return null
  }
  const [wholeStr, fracStr = ''] = cleaned.split('.')
  const whole = BigInt(wholeStr)
  if (whole > MAX_CURRENCY_PER_CREDIT_WHOLE) {
    return null
  }
  const fracMicros = fracStr ? BigInt(fracStr.padEnd(6, '0')) : 0n
  const micros = whole * CURRENCY_RATE_SCALE + fracMicros
  if (micros <= 0n || micros > MAX_CURRENCY_PER_CREDIT_MICROS) {
    return null
  }
  const canonical =
    fracMicros === 0n
      ? whole.toString()
      : `${whole.toString()}.${fracMicros.toString().padStart(6, '0').replace(/0+$/, '')}`
  return { canonical, micros }
}

export const isValidCurrencyPerCredit = (raw?: string | null): boolean => parseCurrencyPerCredit(raw) !== null

export const normalizeCurrencyPerCredit = (raw?: string | null): string =>
  parseCurrencyPerCredit(raw)?.canonical ?? DEFAULT_CURRENCY_PER_CREDIT

export const formatCurrencyPerCreditDisplay = (raw?: string | null): string => {
  const parsed = parseCurrencyPerCredit(raw) ?? {
    canonical: DEFAULT_CURRENCY_PER_CREDIT,
    micros: CURRENCY_RATE_SCALE
  }
  const whole = parsed.micros / CURRENCY_RATE_SCALE
  let frac = (parsed.micros % CURRENCY_RATE_SCALE).toString().padStart(6, '0')
  while (frac.length > 2 && frac.endsWith('0')) {
    frac = frac.slice(0, -1)
  }
  return `${formatThousands(whole)}.${frac}`
}

export const calculateInvoiceTotal = (
  rawCredits: string | number,
  rawRate?: string | null
): InvoiceTotalCalculation => {
  const cleaned = String(rawCredits ?? '').trim()
  if (!/^\d+$/.test(cleaned)) {
    return { ok: false, reason: 'invalid_credits' }
  }
  const credits = BigInt(cleaned)
  if (credits <= 0n) {
    return { ok: false, reason: 'invalid_credits' }
  }
  if (credits > MAX_CREDIT_QUANTITY) {
    return { ok: false, reason: 'too_large' }
  }
  const parsedRate = parseCurrencyPerCredit(rawRate) ?? {
    canonical: DEFAULT_CURRENCY_PER_CREDIT,
    micros: CURRENCY_RATE_SCALE
  }
  const cents = (credits * parsedRate.micros + 5_000n) / 10_000n
  if (cents <= 0n) {
    return { ok: false, reason: 'too_small' }
  }
  if (cents > MAX_INVOICE_AMOUNT_CENTS) {
    return { ok: false, reason: 'too_large' }
  }
  return { ok: true, amount: formatCents(cents), cents }
}
