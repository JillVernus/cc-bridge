import { describe, expect, test } from 'bun:test'
import {
  DEFAULT_INVOICE_CURRENCY,
  INVOICE_CURRENCY_PRESETS,
  formatInvoiceAmount,
  invoiceCurrencyPrefix,
  normalizeInvoiceCurrency
} from './invoiceCurrency'

describe('invoiceCurrency utilities', () => {
  test('normalizes valid currency codes and falls back to HKD', () => {
    expect(DEFAULT_INVOICE_CURRENCY).toBe('HKD')
    expect(INVOICE_CURRENCY_PRESETS).toContain('HKD')
    expect(INVOICE_CURRENCY_PRESETS).toContain('USD')
    expect(normalizeInvoiceCurrency(undefined)).toBe('HKD')
    expect(normalizeInvoiceCurrency('')).toBe('HKD')
    expect(normalizeInvoiceCurrency(' usd ')).toBe('USD')
    expect(normalizeInvoiceCurrency('myr')).toBe('MYR')
    expect(normalizeInvoiceCurrency('123')).toBe('HKD')
    expect(normalizeInvoiceCurrency('US$')).toBe('HKD')
  })

  test('formats known currency prefixes and custom ISO prefixes', () => {
    expect(invoiceCurrencyPrefix('HKD')).toBe('HK$')
    expect(invoiceCurrencyPrefix('USD')).toBe('US$')
    expect(invoiceCurrencyPrefix('CNY')).toBe('CN¥')
    expect(invoiceCurrencyPrefix('JPY')).toBe('JP¥')
    expect(invoiceCurrencyPrefix('EUR')).toBe('€')
    expect(invoiceCurrencyPrefix('SGD')).toBe('S$')
    expect(invoiceCurrencyPrefix('MYR')).toBe('MYR ')
    expect(formatInvoiceAmount('1,000.00', 'HKD')).toBe('HK$1,000.00')
    expect(formatInvoiceAmount('500.00', 'USD')).toBe('US$500.00')
    expect(formatInvoiceAmount('88.00', 'CNY')).toBe('CN¥88.00')
    expect(formatInvoiceAmount('250.00', 'MYR')).toBe('MYR 250.00')
  })
})
