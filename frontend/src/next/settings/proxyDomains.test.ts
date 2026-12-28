import { expect, test } from 'bun:test'
import { mergedDomains } from './proxyDomains'

test('domains that were changed elsewhere stay as they are', () => {
  const before = [
    { domain: 'one.test', alias: '' },
    { domain: 'gone.test', alias: 'Gone' },
    { domain: 'same.test', alias: 'Old name' }
  ]
  const after = [
    { domain: 'one.test', alias: ' One ' },
    { domain: 'same.test', alias: 'Old name' },
    { domain: 'New.test', alias: '' },
    { domain: ' ', alias: '' }
  ]
  const current = new Map([
    ['one.test', ''],
    ['gone.test', 'Gone'],
    ['same.test', 'New name'],
    ['discovered.test', '']
  ])
  expect([...mergedDomains(before, after, current)]).toEqual([
    ['one.test', 'One'],
    ['same.test', 'New name'],
    ['discovered.test', ''],
    ['new.test', '']
  ])
})
