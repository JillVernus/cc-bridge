import { describe, expect, test } from 'bun:test'

const userManagementSourcePath = new URL('./UserManagement.vue', import.meta.url)

const readUserManagementSource = async () => Bun.file(userManagementSourcePath).text()

describe('UserManagement credit UI', () => {
  test('user management exposes admin credit grant UI', async () => {
    const source = await readUserManagementSource()

    expect(source).toContain("{ title: t('credits.balance'), key: 'creditBalance', sortable: true }")
    expect(source).toContain('mdi-cash-plus')
    expect(source).toContain('v-model.number="creditForm.amount"')
    expect(source).toContain('<v-textarea v-model="creditForm.remark" :label="t(\'credits.remark\')" :rules="[requiredRule]" />')
    expect(source).toContain('api.grantUserCredit')
  })
})
