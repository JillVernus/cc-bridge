import { expect, mock, test } from 'bun:test'
import { nextTick, reactive } from 'vue'
import { showPage } from '../../../test/page'
import LogAliasDialog from './LogAliasDialog.vue'

const show = async (save = async (_userId: string, _alias: string) => {}) => {
  const aliases = reactive({
    names: { user_aaaa: 'Laptop', user_bbbb: 'Desk' } as Record<string, string>,
    isTaken: (alias: string, userId: string) => userId !== 'user_bbbb' && alias === 'Desk',
    save: mock(save),
    remove: mock(async (_userId: string) => {})
  })
  const page = await showPage(LogAliasDialog, { aliases })
  const open = async (userId: string) => {
    ;(page.instance.open as (userId: string) => void)(userId)
    await nextTick()
  }
  const enter = (alias: string) => page.find('v-text-field').emit('update:modelValue', alias)
  const confirm = () => page.find('v-btn', 'mdi-check')
  return { page, aliases, open, enter, confirm }
}

test('opens with the present alias and saves the new one', async () => {
  const { page, aliases, open, enter, confirm } = await show()
  await open('user_aaaa')
  expect(page.find('.user-id-display').text).toBe('aaaa')
  expect(page.find('v-text-field').props.modelValue).toBe('Laptop')
  await enter(' Work ')
  await confirm().click()
  expect(aliases.save).toHaveBeenCalledWith('user_aaaa', 'Work')
  await nextTick()
  expect(page.has('v-dialog')).toBe(false)
})

test('does not offer to save an empty alias or one that another client has', async () => {
  const { page, open, enter, confirm } = await show()
  await open('user_aaaa')
  expect(confirm().props.disabled).toBe(false)
  await enter('Desk')
  expect(page.find('v-text-field').props['error-messages']).toBe('This alias is already in use')
  expect(confirm().props.disabled).toBe(true)
  await enter(' ')
  expect(page.find('v-text-field').props['error-messages']).toBe('')
  expect(confirm().props.disabled).toBe(true)
})

test('stays open and says why when saving fails', async () => {
  const { page, open, confirm } = await show(async () => {
    throw new Error('alias already in use')
  })
  await open('user_aaaa')
  await confirm().click()
  await nextTick()
  expect(page.find('v-text-field').props['error-messages']).toBe('This alias is already in use')
})

test('offers to remove only an existing alias', async () => {
  const { page, aliases, open } = await show()
  await open('user_cccc')
  expect(page.text).not.toContain('Remove')
  await open('user_bbbb')
  await page.find('v-btn', 'Remove').click()
  expect(aliases.remove).toHaveBeenCalledWith('user_bbbb')
})
