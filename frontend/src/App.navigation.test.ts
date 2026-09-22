import { describe, expect, test } from 'bun:test'
import { canAccessTab, canLoadForwardProxyConfig, getAvailableTabs } from './utils/authNavigation'

const appSourcePath = new URL('./App.vue', import.meta.url)
const apiSourcePath = new URL('./services/api.ts', import.meta.url)
const logStreamSourcePath = new URL('./composables/useLogStream.ts', import.meta.url)

const readAppSource = async () => Bun.file(appSourcePath).text()
const readApiSource = async () => Bun.file(apiSourcePath).text()
const readLogStreamSource = async () => Bun.file(logStreamSourcePath).text()

const extractButtonValues = (source: string, marker?: string) => {
  const toggleMatch = source.match(/<v-btn-toggle[\s\S]*?<\/v-btn-toggle>/)
  expect(toggleMatch).not.toBeNull()

  const target = marker ? toggleMatch![0].slice(toggleMatch![0].indexOf(marker)) : toggleMatch![0]

  return Array.from(target.matchAll(/<v-btn[\s\S]*?value="([^"]+)"/g), match => match[1])
}

const extractInitialActiveTab = (source: string) => {
  const activeTabMatch = source.match(/const activeTab = ref<[\s\S]*?>\('([^']+)'\)/)
  expect(activeTabMatch).not.toBeNull()

  return activeTabMatch![1]
}

describe('App navigation tabs', () => {
  test('shows Logs first, then Codex and Claude, while preserving the remaining tab order', async () => {
    const source = await readAppSource()

    expect(extractButtonValues(source)).toEqual([
      'logs',
      'responses',
      'messages',
      'gemini',
      'chat',
      'apikeys',
      'report',
      'credits',
      'models',
      'forward-proxy-discovery'
    ])
  })

  test('collapses every tab to its icon and unfurls the label on hover', async () => {
    const source = await readAppSource()
    const navStyles = source.slice(
      source.indexOf('.nav-toggle .nav-btn {'),
      source.indexOf('.theme-retro .version-badge {')
    )

    // Clipped, not removed: the label still has to reach screen readers.
    expect(navStyles).toMatch(/\.nav-toggle \.nav-btn \.nav-label \{[^}]*max-width: 0;/)
    expect(navStyles).toMatch(
      /\.nav-toggle \.nav-btn:hover \.nav-label,\s*\.nav-toggle \.nav-btn:focus-visible \.nav-label \{/
    )
    expect(navStyles).not.toContain('display: none')

    // Collapsing on a bare span also hides the four custom vendor icons: they render as spans and
    // VIcon makes them its root, so they carry App.vue's scope attribute like the labels do.
    expect(navStyles).not.toMatch(/\.nav-toggle \.nav-btn span[\s,{]/)

    // Every tab still ships a label, so hover has something to reveal.
    const toggle = source.match(/<v-btn-toggle[\s\S]*?<\/v-btn-toggle>/)![0]
    const buttons = toggle.match(/<v-btn[\s\S]*?<\/v-btn>/g)!
    expect(buttons).toHaveLength(10)
    for (const button of buttons) {
      expect(button).toMatch(/<span class="nav-label">.+<\/span>/)
    }
  })

  test('defaults to the Logs tab', async () => {
    const source = await readAppSource()

    expect(extractInitialActiveTab(source)).toBe('logs')
  })

  test('does not mount protected main content before authentication', async () => {
    const source = await readAppSource()

    expect(source).toContain('<v-container v-if="isAuthenticated"')
  })

  test('renders the portal login dialog when /auth/me cannot load a current user', async () => {
    const source = await readAppSource()

    expect(source).toContain('<LoginDialog')
    expect(source).toContain('api.getMe()')
    expect(source).toContain('currentUser.value = null')
    expect(source).toContain('v-if="showLoginDialog"')
    expect(source).toContain(':model-value="true"')
  })

  test('does not keep portal login credential fields mounted after authentication', async () => {
    const source = await readAppSource()

    expect(source).toContain('<LoginDialog v-if="showLoginDialog"')
    expect(source).toContain(':model-value="true"')
  })

  test('login submits credentials to /api/auth/login through the auth service', async () => {
    const appSource = await readAppSource()
    const apiSource = await readApiSource()

    expect(appSource).toContain('@submit="handleLogin"')
    expect(apiSource).toContain('async login(username: string, password: string)')
    expect(apiSource).toContain("'/auth/login'")
  })

  test('admin users can access the full navigation', async () => {
    const source = await readAppSource()

    expect(getAvailableTabs({ id: 'admin-1', username: 'admin', role: 'admin', status: 'active' })).toEqual([
      'logs',
      'responses',
      'messages',
      'gemini',
      'chat',
      'apikeys',
      'report',
      'credits',
      'models',
      'forward-proxy-discovery'
    ])
    expect(canAccessTab({ id: 'admin-1', username: 'admin', role: 'admin', status: 'active' }, 'messages')).toBe(true)
    expect(canAccessTab({ id: 'admin-1', username: 'admin', role: 'admin', status: 'active' }, 'credits')).toBe(true)
    expect(extractButtonValues(source)).toEqual([
      'logs',
      'responses',
      'messages',
      'gemini',
      'chat',
      'apikeys',
      'report',
      'credits',
      'models',
      'forward-proxy-discovery'
    ])
  })

  test('regular users can access only Logs, API Keys, Report, Credit History, and Models', async () => {
    expect(getAvailableTabs({ id: 'user-1', username: 'user', role: 'user', status: 'active' })).toEqual([
      'logs',
      'apikeys',
      'report',
      'credits',
      'models'
    ])
    expect(canAccessTab({ id: 'user-1', username: 'user', role: 'user', status: 'active' }, 'logs')).toBe(true)
    expect(canAccessTab({ id: 'user-1', username: 'user', role: 'user', status: 'active' }, 'credits')).toBe(true)
    expect(canAccessTab({ id: 'user-1', username: 'user', role: 'user', status: 'active' }, 'messages')).toBe(false)
  })

  test('renders the credit history page for the credits tab', async () => {
    const source = await readAppSource()

    expect(source).toContain("import CreditHistory from './components/CreditHistory.vue'")
    expect(source).toContain('value="credits"')
    expect(source).toContain('mdi-wallet-outline')
    expect(source).toContain('<CreditHistory v-if="activeTab === \'credits\'" :current-user="currentUser" />')
  })

  // The catalog is the only page where a non-admin can see what their keys are
  // billed at, so it has to stay reachable for the user role, not just admins.
  test('renders the model catalog page for the models tab, for users as well as admins', async () => {
    const source = await readAppSource()

    expect(source).toContain("import ModelCatalog from './components/ModelCatalog.vue'")
    expect(source).toContain('value="models"')
    expect(source).toContain('<ModelCatalog v-if="activeTab === \'models\'" />')
    expect(canAccessTab({ id: 'user-1', username: 'user', role: 'user', status: 'active' }, 'models')).toBe(true)
    expect(canAccessTab({ id: 'admin-1', username: 'admin', role: 'admin', status: 'active' }, 'models')).toBe(true)
  })

  test('the model catalog reads the portal-session catalog endpoint, not the admin pricing route', async () => {
    const apiSource = await readApiSource()
    const catalogSource = await Bun.file(new URL('./components/ModelCatalog.vue', import.meta.url)).text()

    expect(apiSource).toContain("return this.request('/models/catalog')")
    expect(catalogSource).toContain('api.getModelCatalog()')
    expect(catalogSource).not.toContain('getPricing')
  })

  test('unauthenticated users have no navigation tabs', () => {
    expect(getAvailableTabs(null)).toEqual([])
    expect(canAccessTab(null, 'logs')).toBe(false)
  })

  test('regular users do not load admin-only forward proxy config on allowed pages', () => {
    expect(canLoadForwardProxyConfig('admin')).toBe(true)
    expect(canLoadForwardProxyConfig('user')).toBe(false)
    expect(canLoadForwardProxyConfig(undefined)).toBe(false)
  })

  test('passes the current role into log views that need role-aware controls', async () => {
    const source = await readAppSource()

    const logsTab = source.slice(source.indexOf('<template v-if="activeTab === \'logs\'">'), source.indexOf('<CodexPage'))
    expect(logsTab).toContain(':current-user-role="currentUser?.role"')
    expect(logsTab).toContain('<GlobalStatsChart')
    expect(logsTab).toContain('<RequestLogTable')
  })

  test('portal auth does not read or write raw proxy access keys in sessionStorage', async () => {
    const appSource = await readAppSource()
    const apiSource = await readApiSource()
    const logStreamSource = await readLogStreamSource()
    const combinedSource = `${appSource}\n${apiSource}\n${logStreamSource}`

    expect(combinedSource).not.toContain("sessionStorage.getItem('proxyAccessKey')")
    expect(combinedSource).not.toContain("sessionStorage.setItem('proxyAccessKey'")
    expect(combinedSource).not.toContain("sessionStorage.removeItem('proxyAccessKey')")
    expect(logStreamSource).not.toContain('?key=')
  })
})
