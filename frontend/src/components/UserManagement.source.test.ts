import { describe, expect, test } from 'bun:test'

const userManagementSourcePath = new URL('./UserManagement.vue', import.meta.url)

const readUserManagementSource = async () => Bun.file(userManagementSourcePath).text()

describe('UserManagement credit UI', () => {
  test('user management exposes admin credit grant UI', async () => {
    const source = await readUserManagementSource()
    const compactSource = source.replace(/\s+/g, ' ')

    expect(source).toContain("{ title: t('credits.balance'), key: 'creditBalance', sortable: true }")
    expect(source).toContain('mdi-cash-plus')
    expect(source).toContain('v-model.number="creditForm.amount"')
    expect(source).toContain(':rules="[positiveAmountRule]"')
    expect(source).toContain(
      '<v-textarea v-model="creditForm.remark" :label="t(\'credits.remark\')" :rules="[requiredRule]" />'
    )
    expect(source).toContain("typeof value === 'string' ? value.trim().length > 0 : !!value")
    expect(source).toContain('const resetCreditForm = () =>')
    expect(source).toContain('const closeCreditDialog = () =>')
    expect(source).toContain('api.grantUserCredit')
    expect(compactSource).toContain(
      'if ( !selectedUser.value || !canGrantCredit(selectedUser.value) || !creditFormValid.value || !hasPositiveCreditAmount.value )'
    )
  })
})
