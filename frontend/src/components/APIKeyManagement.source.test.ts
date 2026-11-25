import { describe, expect, test } from 'bun:test'

const apiKeyManagementSourcePath = new URL('./APIKeyManagement.vue', import.meta.url)
const userManagementSourcePath = new URL('./UserManagement.vue', import.meta.url)

const readAPIKeyManagementSource = async () => Bun.file(apiKeyManagementSourcePath).text()
const readUserManagementSource = async () => Bun.file(userManagementSourcePath).text()

describe('APIKeyManagement role-aware UI', () => {
  test('shows admin user management and owner controls only for admins', async () => {
    const source = await readAPIKeyManagementSource()

    expect(source).toContain('<UserManagement v-if="isAdminUser"')
    expect(source).toContain("import UserManagement from './UserManagement.vue'")
    expect(source).toContain('currentUserId?: string')
    expect(source).toContain('const visibleHeaders = computed(() =>')
    expect(source).toContain("h.key !== 'ownerUsername'")
    expect(source).toContain('<v-select')
    expect(source).toContain('v-model="form.ownerUserId"')
    expect(source).toContain(':items="ownerOptions"')
    expect(source).toContain('const buildUserCreateRequest = (): CreateAPIKeyRequest =>')
    expect(source).toContain('const buildAdminCreateRequest = (allowedModels: string[]): CreateAPIKeyRequest =>')
  })

  test('normal users submit only self-owned key fields', async () => {
    const source = await readAPIKeyManagementSource()

    expect(source).toContain('if (!isAdminUser.value) return buildUserCreateRequest()')
    expect(source).toContain('const buildUserUpdateRequest = (): UpdateAPIKeyRequest =>')
    expect(source).toContain('name: form.value.name')
    expect(source).toContain('description: form.value.description')
    expect(source).not.toContain('api.setApiKey(response.key)')
  })
})

describe('UserManagement admin UI', () => {
  test('supports create, role/status changes, password reset, and session revocation', async () => {
    const source = await readUserManagementSource()

    expect(source).toContain('api.listUsers()')
    expect(source).toContain('api.createUser(')
    expect(source).toContain('api.setUserRole(')
    expect(source).toContain('api.disableUser(')
    expect(source).toContain('api.enableUser(')
    expect(source).toContain('api.setUserPermissions(')
    expect(source).toContain('api.resetUserPassword(')
    expect(source).toContain('api.revokeUserSessions(')
    expect(source).toContain("defineEmits<{ (e: 'users-updated'): void }>()")
  })
})

describe('API key model routing', () => {
  test('keeps assignments separate from permission controls and submits them only as admin', async () => {
    const source = await readAPIKeyManagementSource()
    expect(source).toContain('v-model="assignment.pool"')
    expect(source).toContain('v-model="assignment.model"')
    expect(source).toContain('v-model="assignment.channelId"')
    expect(source).toContain(".filter(c => c.serviceType !== 'composite')")
    expect(source).toContain("${c.status || 'active'}")
    expect(source).toContain('(key.modelAssignments || []).map(a => ({ ...a }))')
    expect(source.match(/modelAssignments: form.value.modelAssignments/g)?.length).toBe(2)
    const userCreate = source.split('const buildUserCreateRequest')[1].split('const buildAdminCreateRequest')[0]
    const userUpdate = source.split('const buildUserUpdateRequest')[1].split('const buildAdminUpdateRequest')[0]
    expect(userCreate).not.toContain('modelAssignments')
    expect(userUpdate).not.toContain('modelAssignments')
  })
})
