import { afterAll, afterEach, describe, expect, it, vi } from 'vitest'

// Vitest 使用与生产相同的 vue-i18n 运行时，但不会自动带入 Vite 的 JIT 开关。
vi.hoisted(() => { vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true) })
afterAll(() => vi.unstubAllGlobals())
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { effectScope, nextTick } from 'vue'
import { useAdminSettingsStore, useAppStore } from '@/stores'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import type { PublicSettings } from '@/types'
import AppLayout from '../AppLayout.vue'
import AuthLayout from '../AuthLayout.vue'
import HomeView from '@/views/HomeView.vue'
import DocsView from '@/views/public/DocsView.vue'
import ModelPlazaView from '@/views/ModelPlazaView.vue'
import { initScene, choose, manual, theme } from '@/composables/useScene'
import { isClassic, setClassic } from '@/composables/useInterface'

const auth = vi.hoisted(() => ({
  isAdmin: false, isSimpleMode: false, checkAuth: vi.fn(),
  user: { role: 'user', username: 'Reader', balance: 28.5 }
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/modelPlaza', () => ({ getModelPlaza: async () => ({ groups: [] }) }))
vi.mock('@/composables/useOnboardingTour', () => ({ useOnboardingTour: () => ({ replayTour: vi.fn() }) }))

let wrapper: VueWrapper
async function renderPortal({ admin = false, simple = false, backend = false, portal = true, locale = 'zh' } = {}) {
  auth.isAdmin = admin
  auth.user.role = admin ? 'admin' : 'user'
  auth.isSimpleMode = simple
  const pinia = createPinia()
  setActivePinia(pinia)
  const app = useAppStore()
  app.siteName = 'Custom Cloud'
  app.cachedPublicSettings = {
    backend_mode_enabled: backend, model_plaza_enabled: true, subscription_enabled: false,
    channel_monitor_enabled: false, payment_enabled: false, risk_control_enabled: false,
    custom_menu_items: [{ id: 'guide', visibility: 'user', label: 'Studio Docs', sort_order: 0, icon_svg: '', url: '/guide' }]
  } as PublicSettings
  const settings = useAdminSettingsStore()
  vi.spyOn(settings, 'fetch').mockResolvedValue()
  settings.opsMonitoringEnabled = false
  settings.paymentEnabled = false
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' }, meta: { title: 'Dashboard' } }]
  })
  await router.push(admin ? '/admin/dashboard' : '/dashboard')
  wrapper = mount(AppLayout, {
    attachTo: document.body, props: { portal },
    global: {
      plugins: [pinia, router, createI18n({ legacy: false, locale, messages: { zh, en } })],
      stubs: { AnnouncementBell: true, VersionBadge: true, LocaleSwitcher: true, SubscriptionProgressMini: true }
    }
  })
  await flushPromises()
  return { app, router }
}

const links = (selector: string) => Array.from(document.querySelectorAll(`${selector} a`), a => a.getAttribute('href'))
const dialog = '[role=dialog]'
const search = 'header button[aria-haspopup=dialog]'
afterEach(() => {
  wrapper?.unmount()
  vi.restoreAllMocks()
})

describe('Portal navigation', () => {
  it.each([false, true])('shows only the native plaza in the sidebar and service search (admin: %s)', async (admin) => {
    const { app } = await renderPortal({ admin, locale: 'en' })
    const items = app.cachedPublicSettings!.custom_menu_items
    items.push({ ...items[0], id: 'legacy', label: '模型广场', url: window.location.origin + '/model-plaza' })
    items.push({ ...items[1], id: 'help', label: 'Model Plaza help' })
    await wrapper.get(search).trigger('click')
    await flushPromises()
    for (const selector of ['.sidebar-nav', dialog]) {
      expect(links(selector)).toContain('/model-plaza?embedded=1')
      expect(links(selector)).not.toContain('/custom/legacy')
      expect(links(selector)).toContain('/custom/help')
    }
    app.cachedPublicSettings!.model_plaza_enabled = false
    await nextTick()
    expect(links('.sidebar-nav')).not.toContain('/model-plaza?embedded=1')
    expect(links('.sidebar-nav')).toContain('/custom/legacy')
    expect(links(dialog)).toContain('/custom/legacy')
  })

  it('keeps an existing plaza menu when simple mode hides the native entry', async () => {
    const { app } = await renderPortal({ simple: true })
    Object.assign(app.cachedPublicSettings!.custom_menu_items[0], { label: 'Model Plaza', url: '/model-plaza?embedded=1' })
    await nextTick()
    expect(links('.sidebar-nav')).not.toContain('/model-plaza?embedded=1')
    expect(links('.sidebar-nav')).toContain('/custom/guide')
  })

  it('filters shortcuts and live directory results through the same menu, including custom pages', async () => {
    const { app, router } = await renderPortal()
    expect(wrapper.get('.sidebar-brand-title').text()).toBe('Custom Cloud')
    expect(links('main nav')).toContain('/model-plaza?embedded=1')
    expect(links('header')).toContain('/model-plaza?embedded=1')
    expect(links('main nav')).not.toContain('/subscriptions')
    await wrapper.get(search).trigger('click')
    await flushPromises()
    const input = document.querySelector<HTMLInputElement>(`${dialog} input[type=search]`)!
    expect(input.placeholder).toBe('搜索服务')
    expect(document.activeElement).toBe(input)
    expect(links(dialog)).toEqual(links('.sidebar-nav'))
    expect(links(dialog)).toContain('/model-plaza?embedded=1')
    expect(links(dialog).filter(path => path === '/canvas')).toHaveLength(1)
    expect(links(dialog)).not.toContain('/media-canvas')
    expect(links(dialog)).toContain('/video-tasks')
    expect(links(dialog).indexOf('/canvas')).toBe(links(dialog).indexOf('/video-tasks') - 1)
    expect(links(dialog)).not.toContain('/admin/dashboard')
    expect(document.querySelector(`${dialog} a[href="/canvas"]`)?.textContent).toContain(zh.portal.canvas)
    input.value = '模型广场'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    expect(links(dialog)).toEqual(['/model-plaza?embedded=1'])
    app.cachedPublicSettings!.model_plaza_enabled = false
    await nextTick()
    expect(document.querySelector('a[href^="/model-plaza"]')).toBeNull()
    input.value = '  STUDIO  '
    input.dispatchEvent(new Event('input'))
    await nextTick()
    expect(links(dialog)).toEqual(['/custom/guide'])
    document.querySelector<HTMLAnchorElement>(`${dialog} a`)!.click()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/custom/guide')
    await vi.waitFor(() => expect(document.querySelector(dialog)).toBeNull())
  })

  it('searches in English, announces no matches and returns focus after Escape', async () => {
    await renderPortal({ locale: 'en', portal: false })
    expect(wrapper.find('main nav').exists()).toBe(false)
    const opener = wrapper.get<HTMLButtonElement>(search)
    opener.element.focus()
    await opener.trigger('click')
    await flushPromises()
    const input = document.querySelector<HTMLInputElement>(`${dialog} input`)!
    expect(document.querySelector(`${dialog} a[href="/canvas"]`)?.textContent).toContain(en.portal.canvas)
    input.value = 'wont-match'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    expect(document.querySelector(`${dialog} [role=status]`)?.textContent).toBe('No matching services')
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(document.activeElement).toBe(opener.element)
    await vi.waitFor(() => expect(document.querySelector(dialog)).toBeNull())
    await opener.trigger('click')
    expect(document.querySelector<HTMLInputElement>(`${dialog} input`)?.value).toBe('')
  })

  it('includes allowed administration children but not group toggles or hidden services', async () => {
    await renderPortal({ admin: true })
    await wrapper.get('main button[aria-haspopup=dialog]').trigger('click')
    expect(links(dialog)).toEqual(expect.arrayContaining(['/admin/channels/pricing', '/admin/groups', '/keys']))
    expect(links('main nav')).toContain('/admin/channels/pricing')
    for (const path of ['/admin/channels', '/admin/channels/monitor', '/admin/ops', '/admin/orders', '/batch-image']) {
      expect(links(dialog)).not.toContain(path)
      expect(links('main nav')).not.toContain(path)
    }
  })

  it.each([false, true])('does not reintroduce simple mode exclusions on the mobile dock (admin=%s)', async admin => {
    await renderPortal({ simple: true, admin })
    const excluded = admin ? '/admin/users' : '/usage'
    expect(links('.mobile-dock')).not.toContain(excluded)
    expect(links('.mobile-dock')).toContain(admin ? '/admin/dashboard' : '/keys')
    await wrapper.get(search).trigger('click')
    expect(links(dialog)).not.toContain(excluded)
    expect(document.querySelector(`${dialog} a[href^="/model-plaza"]`)).toBeNull()
    expect(links(dialog)).not.toContain('/media-canvas')
    expect(links('.sidebar-nav')).not.toContain('/media-canvas')
    expect(links(dialog)).not.toContain('/canvas')
    expect(links('.sidebar-nav')).not.toContain('/canvas')
    expect(links('main nav')).not.toContain(excluded)
  })

  it('does not expose services to non-admins on backend-only sites', async () => {
    await renderPortal({ backend: true })
    expect(links('.mobile-dock')).toEqual([])
    expect(links('header')).toEqual([])
    expect(wrapper.find(search).exists()).toBe(false)
    expect(links('main nav')).toEqual([])
  })

  it('keeps drawer labels accessible after collapsing the desktop sidebar', async () => {
    const media = window.matchMedia('(min-width: 1024px)')
    vi.spyOn(window, 'matchMedia').mockReturnValue({ ...media, matches: false })
    const { app } = await renderPortal({ admin: true })
    app.sidebarCollapsed = true
    const opener = wrapper.get<HTMLButtonElement>('.mobile-dock button')
    opener.element.focus()
    await opener.trigger('click')
    await flushPromises()
    const drawer = wrapper.get('aside')
    expect(drawer.attributes('inert')).toBeUndefined()
    expect(drawer.attributes('role')).toBe('dialog')
    expect(wrapper.get('.portal-content').attributes()).toHaveProperty('inert')
    expect(drawer.get('.sidebar-brand').attributes('aria-hidden')).not.toBe('true')
    await drawer.trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(app.mobileOpen).toBe(false)
    expect(document.activeElement).toBe(opener.element)
  })
})

describe('Portal scenes and classic interface', () => {
  afterEach(() => {
    setClassic(false)
    choose('blue')
    localStorage.removeItem('sub2.home.scene')
    localStorage.removeItem('sub2.scene.time')
    document.documentElement.classList.remove('classic')
    delete document.documentElement.dataset.scene
    delete document.documentElement.dataset.frame
  })

  it('shares one wallpaper across the dashboard and keeps the sheet header free of images', async () => {
    await renderPortal()
    for (const scene of ['blue', 'sunset', 'horizon', 'tide'] as const) {
      choose(scene)
      await nextTick()
      expect(wrapper.findAll('.portal-scene-bg')).toHaveLength(1)
      expect(wrapper.get('.portal-scene-bg').find('.bg-' + scene).exists()).toBe(true)
      expect(wrapper.find('.lake-wall, .scene-sheet-head img, .scene-head').exists()).toBe(false)
      expect(wrapper.get('.scene-sheet-head h1').text()).toBe('Dashboard')
      expect(wrapper.find('.scene-clock').exists()).toBe(scene === 'tide')
    }
    choose('lake')
    manual.value = 315
    await nextTick()
    expect(wrapper.find('.portal-scene-bg').exists()).toBe(false)
    expect(wrapper.get('.scene-clock.glass-inset').text()).toBe('05:15')
    expect(wrapper.findAll('.lake-wall img').map(img => img.attributes('src'))).toEqual([
      '/gateway/lake0.webp', '/gateway/lake1.webp'
    ])
    setClassic(true)
    await nextTick()
    expect(wrapper.find('.scene-sheet-head, .portal-scene-bg, .lake-wall').exists()).toBe(false)
  })

  it.each(['home', 'login', 'docs', 'model-plaza'])('renders the current scene on the public %s view only in portal mode', async (page) => {
    const pinia = createPinia()
    setActivePinia(pinia)
    vi.spyOn(useAppStore(), 'fetchPublicSettings').mockResolvedValue(null)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/:pathMatch(.*)*', component: { template: '<div />' } }]
    })
    await router.push('/' + page)
    const global = {
      plugins: [pinia, router, createI18n({ legacy: false, locale: 'zh', messages: { zh, en } })],
      stubs: { ScenePicker: true, LocaleSwitcher: true, ModelPlazaContent: true, PlazaNavBar: true, DeveloperResources: true }
    }
    if (page === 'home') wrapper = mount(HomeView, { global })
    else if (page === 'login') wrapper = mount(AuthLayout, { global, props: { login: true } })
    else if (page === 'docs') wrapper = mount(DocsView, { global })
    else wrapper = mount(ModelPlazaView, { global })
    // text-white follows --surface, so it turns dark on a night scene.
    if (page === 'docs') expect(wrapper.get('.scene.compact + strong').classes()).toContain('text-on-signal')
    const selector = page === 'home' ? '.gateway-hero .scene' : '.scene.compact'
    for (const scene of ['blue', 'sunset', 'horizon', 'tide'] as const) {
      choose(scene)
      await nextTick()
      const banner = wrapper.get(page === 'login' ? '.login-themed > .login-art' : selector + ' .scene-bg')
      expect(banner.find('.bg-' + scene).exists()).toBe(true)
      if (page === 'login') {
        expect(wrapper.find('.scene.compact').exists()).toBe(false)
        expect(wrapper.get('header h1').classes()).not.toContain('text-on-signal')
        expect(wrapper.get('.auth-panel').classes()).toContain('card')
      }
      expect(banner.find('img').exists()).toBe(false)
    }
    choose('lake')
    manual.value = 315
    await nextTick()
    expect(wrapper.find('.scene-bg').exists()).toBe(false)
    if (page === 'login') expect(wrapper.get('header h1').classes()).toContain('text-on-signal')
    const images = wrapper.get(selector).findAll<HTMLImageElement>('img')
    expect(images.map(img => [img.attributes('src'), img.element.style.opacity])).toEqual([
      ['/gateway/lake0.webp', '1'], ['/gateway/lake1.webp', '0.5']
    ])
    setClassic(true)
    await nextTick()
    expect(wrapper.find(selector).exists()).toBe(false)
    expect(wrapper.find('.login-art').exists()).toBe(false)
  })

  it('switches the live shell both ways without replacing the active route or previous scene', async () => {
    const scope = effectScope()
    scope.run(initScene)
    try {
      choose('sunset')
      const { router } = await renderPortal()
      const picker = wrapper.get('dialog')
      Object.defineProperty(picker.element, 'close', { value: vi.fn() })
      const classic = picker.get('button[data-interface="classic"]')
      expect(isClassic.value).toBe(false)
      expect(classic.attributes('aria-pressed')).toBe('false')
      expect(wrapper.find('.portal-services').exists()).toBe(true)
      const routes = links('.sidebar-nav')
      await classic.trigger('click')
      expect(classic.attributes('aria-pressed')).toBe('true')
      expect(localStorage.getItem('sub2.interface')).toBe('classic')
      expect(localStorage.getItem('sub2.home.scene')).toBe('sunset')
      expect(theme.value).toBe('sunset')
      expect(document.documentElement.classList.contains('classic')).toBe(true)
      expect(document.documentElement.dataset.scene).toBeUndefined()
      expect(wrapper.find('.classic-layout .bg-mesh-gradient').exists()).toBe(true)
      expect(wrapper.find('header h1').exists()).toBe(true)
      expect(wrapper.get('header').text()).toContain('28.50 Credit')
      expect(wrapper.find('.portal-services, .mobile-dock, .scene-sheet-head, .portal-scene-bg').exists()).toBe(false)
      expect(links('.sidebar-nav')).toEqual(routes)
      await picker.get('button[data-scene="horizon"]').trigger('click')
      expect(localStorage.getItem('sub2.interface')).toBeNull()
      expect(document.documentElement.classList.contains('classic')).toBe(false)
      expect(document.documentElement.dataset.scene).toBe('horizon')
      expect(wrapper.find('.portal-scene-bg .bg-horizon').exists()).toBe(true)
      expect(wrapper.find('.scene-sheet-head h1').exists()).toBe(true)
      expect(wrapper.find('.portal-services').exists()).toBe(true)
      expect(router.currentRoute.value.path).toBe('/dashboard')
    } finally {
      scope.stop()
    }
  })

  it('respects restricted navigation and keeps the mobile drawer accessible in classic mode', async () => {
    const media = window.matchMedia('(min-width: 1024px)')
    vi.spyOn(window, 'matchMedia').mockReturnValue({ ...media, matches: false })
    setClassic(true)
    const { app } = await renderPortal({ admin: true, simple: true, locale: 'en' })
    expect(links('.sidebar-nav')).toContain('/admin/dashboard')
    expect(links('.sidebar-nav')).not.toContain('/admin/users')
    expect(wrapper.find(search).exists()).toBe(false)
    await wrapper.get('header button[aria-controls="portal-sidebar"]').trigger('click')
    await flushPromises()
    expect(app.mobileOpen).toBe(true)
    expect(wrapper.get('aside').attributes('role')).toBe('dialog')
    expect(wrapper.get('.classic-content').attributes()).toHaveProperty('inert')
    await wrapper.get('aside dialog').trigger('keydown', { key: 'Escape' })
    expect(app.mobileOpen).toBe(true)
    await wrapper.get('aside').trigger('keydown', { key: 'Escape' })
    expect(app.mobileOpen).toBe(false)
  })
})
