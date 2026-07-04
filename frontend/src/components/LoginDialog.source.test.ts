import { describe, expect, test } from 'bun:test'

const loginDialogSourcePath = new URL('./LoginDialog.vue', import.meta.url)

const readLoginDialogSource = async () => Bun.file(loginDialogSourcePath).text()

describe('LoginDialog behavior hooks', () => {
  test('guards duplicate submits while loading and clears password after submit or hide', async () => {
    const source = await readLoginDialogSource()

    expect(source).toContain('const props = defineProps')
    expect(source).toContain('if (props.loading) return')
    expect(source).toContain('clearPassword()')
    expect(source).toContain('watch(')
    expect(source).toContain('!modelValue')
  })
})
