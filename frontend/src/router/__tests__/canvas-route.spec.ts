import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { RouterView } from 'vue-router'
import router from '@/router'

const auth = vi.hoisted(() => ({
  user: { id: 21 }, checkAuth: vi.fn(), isAuthenticated: true, isSimpleMode: false, isAdmin: false
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => reactive(auth) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ siteName: 'Sub2API', backendModeEnabled: false }) }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ customMenuItems: [] }) }))
vi.mock('@/stores/adminCompliance', () => ({ useAdminComplianceStore: () => ({ initialized: true }) }))
vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({ startNavigation: vi.fn(), endNavigation: vi.fn() })
}))
vi.mock('@/composables/useRoutePrefetch', () => ({ useRoutePrefetch: () => ({ triggerPrefetch: vi.fn() }) }))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'Canvas' }))
vi.mock('@/views/user/BatchImageGuideView.vue', () => ({ default: { name: 'BatchImageGuideView', template: '<main />' } }))
vi.mock('@/views/user/VideoTasksView.vue', () => ({ default: { name: 'VideoTasksView' } }))
vi.mock('@/views/user/DashboardView.vue', () => ({ default: { name: 'DashboardView' } }))
vi.mock('@/views/admin/DashboardView.vue', () => ({ default: { name: 'AdminDashboardView' } }))
vi.mock('@/views/auth/LoginView.vue', () => ({ default: { name: 'LoginView' } }))

function canvasProps() {
  const route = router.currentRoute.value
  expect(route.name).toBe('Canvas')
  expect(route.meta.requiresAuth).toBe(true)
  const record = route.matched[0]
  expect(record.components?.default).toMatchObject({ name: 'BatchImageGuideView' })
  const props = record.props.default
  if (typeof props !== 'function') throw new Error('Expected canvas route props')
  return props(route)
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  auth.user.id = 21
  auth.isAuthenticated = true
  auth.isSimpleMode = false
  auth.isAdmin = false
})
afterEach(() => { vi.restoreAllMocks() })

describe('unified creation canvas', () => {
  it.each(['/canvas', '/batch-image'])('resets the entire key picker and job state when the signed-in user changes on %s', async path => {
    await router.push(path)
    const view = mount(RouterView, { global: { plugins: [router] } })
    try {
      await flushPromises()
      const workspace = () => view.getComponent({ name: 'BatchImageGuideView' }).vm
      const before = workspace()
      reactive(auth).user.id = 22
      await flushPromises()
      expect(workspace() === before).toBe(false)
      const after = workspace()
      await router.push(path + '?source=toolbar')
      await flushPromises()
      expect(workspace() === after).toBe(true)
    } finally { view.unmount() }
  })

  it('resolves old media bookmarks to the same image workspace in video mode and keeps query and fragment', async () => {
    expect(router.resolve('/media-canvas').matched[0].redirect).toBeTypeOf('function')
    await router.push('/media-canvas?group=15&model=grok-imagine-video&source=docs#jobs')
    expect(router.currentRoute.value).toMatchObject({
      path: '/canvas', query: { group: '15', model: 'grok-imagine-video', source: 'docs', mode: 'video' }, hash: '#jobs'
    })
    expect(canvasProps()).toEqual({ key: 'canvas-21', canvas: true, initialVideo: true, initialModel: 'grok-imagine-video', initialGroup: 15 })
  })

  it('passes the exact image model and group through to the image workspace', async () => {
    await router.push('/canvas?model=provider%2Fimage%2B1&group=31')
    expect(canvasProps()).toEqual({ key: 'canvas-21', canvas: true, initialVideo: false, initialModel: 'provider/image+1', initialGroup: 31 })
    await router.push('/canvas?model=a&model=b&group=-4')
    expect(canvasProps()).toEqual({ key: 'canvas-21', canvas: true, initialVideo: false, initialModel: undefined, initialGroup: undefined })
  })

  it('keeps the canonical media destination across sign-in', async () => {
    auth.isAuthenticated = false
    await router.push('/media-canvas?group=9#video')
    const login = router.currentRoute.value
    expect(login.path).toBe('/login')
    expect(router.resolve(String(login.query.redirect))).toMatchObject({
      path: '/canvas', query: { group: '9', mode: 'video' }, hash: '#video'
    })
  })

  it.each(['/media-canvas?mode=direct', '/canvas?mode=video', '/canvas/?mode=video', '/canvas?mode=video&model=alias%2Fclip&group=3'])(
    'blocks media access through %s in simple mode and leaves ordinary image access intact', async path => {
      auth.isSimpleMode = true
      await router.push('/canvas?model=gpt-image-1&group=2')
      expect(router.currentRoute.value.name).toBe('Canvas')
      await router.push(path)
      expect(router.currentRoute.value.path).toBe('/dashboard')
    }
  )

  it('lets the workspace check image group capabilities without guessing from a model alias', async () => {
    auth.isSimpleMode = true
    await router.push('/canvas?model=grok-imagine-image&group=31')
    expect(canvasProps()).toEqual({ key: 'canvas-21', canvas: true, initialVideo: false, initialModel: 'grok-imagine-image', initialGroup: 31 })
  })

  it('keeps both history pages independent from the workspace', async () => {
    await router.push('/batch-image')
    expect(router.currentRoute.value.name).toBe('BatchImageGuide')
    const batchProps = router.currentRoute.value.matched[0].props.default
    if (typeof batchProps !== 'function') throw new Error('Expected batch route props')
    expect(batchProps(router.currentRoute.value)).toEqual({ key: 'batch-image-21' })
    await router.push('/video-tasks')
    expect(router.currentRoute.value.name).toBe('VideoTasks')
  })

  it('sends a simple-mode administrator following a media bookmark to the administration dashboard', async () => {
    auth.isAdmin = true
    auth.isSimpleMode = true
    await router.push({ name: 'MediaCanvas' })
    expect(router.currentRoute.value.path).toBe('/admin/dashboard')
  })
})
