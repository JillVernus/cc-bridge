import { describe, expect, test } from 'bun:test'
import {
  DEFAULT_CURRENCY_PER_CREDIT,
  DEFAULT_INVOICE_CURRENCY,
  INVOICE_CURRENCY_PRESETS,
  calculateInvoiceTotal,
  formatCurrencyPerCreditDisplay,
  formatInvoiceAmount,
  invoiceCurrencyPrefix,
  isValidCurrencyPerCredit,
  normalizeCurrencyPerCredit,
  normalizeInvoiceCurrency,
  parseCurrencyPerCredit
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

  test('parses, validates, and formats currency-per-credit conversion rates', () => {
    expect(DEFAULT_CURRENCY_PER_CREDIT).toBe('1')
    expect(parseCurrencyPerCredit('')).toEqual({ canonical: '1', micros: 1_000_000n })
    expect(parseCurrencyPerCredit('7.80')).toEqual({ canonical: '7.8', micros: 7_800_000n })
    expect(parseCurrencyPerCredit('07.8000')).toEqual({ canonical: '7.8', micros: 7_800_000n })
    expect(parseCurrencyPerCredit('0.128200')).toEqual({ canonical: '0.1282', micros: 128_200n })
    expect(parseCurrencyPerCredit('0.000001')).toEqual({ canonical: '0.000001', micros: 1n })
    expect(parseCurrencyPerCredit('1000000')).toEqual({ canonical: '1000000', micros: 1_000_000_000_000n })
    expect(parseCurrencyPerCredit('1000000.000000')).toEqual({ canonical: '1000000', micros: 1_000_000_000_000n })

    for (const invalid of [
      '0',
      '0.00',
      '-1',
      '+1',
      '.5',
      '1.',
      '1.1234567',
      '1000000.000001',
      '1000000.01',
      '1,000',
      '1e2',
      'abc'
    ]) {
      expect(isValidCurrencyPerCredit(invalid)).toBe(false)
      expect(normalizeCurrencyPerCredit(invalid)).toBe('1')
    }

    expect(formatCurrencyPerCreditDisplay('1')).toBe('1.00')
    expect(formatCurrencyPerCreditDisplay('7.8')).toBe('7.80')
    expect(formatCurrencyPerCreditDisplay('0.1282')).toBe('0.1282')
    expect(formatCurrencyPerCreditDisplay('150')).toBe('150.00')
    expect(formatCurrencyPerCreditDisplay('1234.5')).toBe('1,234.50')
  })

  test('calculates exact invoice totals matching backend fixed-point rounding', () => {
    expect(calculateInvoiceTotal('100', '7.8')).toEqual({ ok: true, amount: '780.00', cents: 78_000n })
    expect(calculateInvoiceTotal('100', '1.15')).toEqual({ ok: true, amount: '115.00', cents: 11_500n })
    expect(calculateInvoiceTotal('1', '0.125')).toEqual({ ok: true, amount: '0.13', cents: 13n })
    expect(calculateInvoiceTotal('1', '0.1249')).toEqual({ ok: true, amount: '0.12', cents: 12n })
    expect(calculateInvoiceTotal('1', '0.005')).toEqual({ ok: true, amount: '0.01', cents: 1n })
    expect(calculateInvoiceTotal('1000', '0.1282')).toEqual({ ok: true, amount: '128.20', cents: 12_820n })
    expect(calculateInvoiceTotal('10', '0.001')).toEqual({ ok: true, amount: '0.01', cents: 1n })

    expect(calculateInvoiceTotal('1', '0.004999')).toEqual({ ok: false, reason: 'too_small' })
    expect(calculateInvoiceTotal('1', '0.001')).toEqual({ ok: false, reason: 'too_small' })
    expect(calculateInvoiceTotal('999999999', '1000000')).toEqual({ ok: false, reason: 'too_large' })
    expect(calculateInvoiceTotal('1000000000', '0.01')).toEqual({ ok: false, reason: 'too_large' })
    expect(calculateInvoiceTotal('0', '1')).toEqual({ ok: false, reason: 'invalid_credits' })
    expect(calculateInvoiceTotal('1.5', '1')).toEqual({ ok: false, reason: 'invalid_credits' })
    expect(calculateInvoiceTotal('1e3', '1')).toEqual({ ok: false, reason: 'invalid_credits' })
  })
})
