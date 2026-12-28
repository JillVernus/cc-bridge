import { expect, test } from 'bun:test'
import { isValidPaymentUrl } from './paymentUrl'

test('payment links are http or https, without a password or spaces', () => {
  for (const url of ['', 'https://pay.example/a?b=1', 'http://pay.example']) expect(isValidPaymentUrl(url)).toBe(true)
  for (const url of [
    'pay.example',
    'javascript:alert(1)',
    'ftp://pay.example',
    'https://me:secret@pay.example',
    'https://pay.example/a b',
    'https://pay.example/\u0085',
    `https://pay.example/${'a'.repeat(1000)}`
  ]) {
    expect(isValidPaymentUrl(url)).toBe(false)
  }
})
