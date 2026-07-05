import { describe, expect, test } from 'bun:test'

const loginDialogSourcePath = new URL('./LoginDialog.vue', import.meta.url)

const readLoginDialogSource = async () => Bun.file(loginDialogSourcePath).text()

describe('LoginDialog behavior hooks', () => {
  test('guards duplicate submits while loading and defers password clearing until completion or hide', async () => {
    const source = await readLoginDialogSource()
    const submitBlock = source.match(/const submit = \(\) => \{[\s\S]*?\n\}/)?.[0] ?? ''

    expect(source).toContain('const props = defineProps')
    expect(source).toContain('if (props.loading) return')
    expect(submitBlock).not.toContain('clearPassword()')
    expect(source).toContain('() => props.loading')
    expect(source).toContain('!loading && props.modelValue')
    expect(source).toContain('watch(')
    expect(source).toContain('!modelValue')
  })
})
