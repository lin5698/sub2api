import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { toRaw } from 'vue'
import CreativeCanvas from '../CreativeCanvas.vue'
import type { Project } from '../projects'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'

const fixtures = vi.hoisted(() => ({
  generate: vi.fn(), save: vi.fn(), load: vi.fn(), lastId: vi.fn(), showError: vi.fn(),
  auth: { user: { id: 21, balance: 100 }, isSimpleMode: false, refreshUser: vi.fn() }
}))
vi.mock('@/stores', () => ({ useAuthStore: () => fixtures.auth, useAppStore: () => ({ showError: fixtures.showError, showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', async (actual) => ({
  ...await actual<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('../projects', () => ({ openProjects: async () => ({
  list: async () => [], save: fixtures.save, lastId: fixtures.lastId, load: fixtures.load, close: vi.fn()
}) }))
vi.mock('../generate', async (actual) => ({ ...await actual<typeof import('../generate')>(), generateImage: fixtures.generate }))

const img = (n: number) => 'data:image/png;base64,' + btoa('image-' + n)
const props = {
  refreshDirect: async () => true, keyId: 7, apiKey: 'fixture-private-key', model: 'image', limit: 1, busy: false, platform: 'openai',
  batch: false, subscription: false, pricing: {
    group: { rate_multiplier: 1 } as ModelPlazaGroup,
    model: { name: 'image', pricing: { per_request_price: 1 } } as PlazaModel
  }
}
let wrapper: VueWrapper<InstanceType<typeof CreativeCanvas>>
let saved: Project | undefined
async function render() {
  wrapper = mount(CreativeCanvas, { props, global: { stubs: ['RouterLink', 'Teleport'] } })
  await flushPromises()
}
async function submit() {
  await wrapper.get('.action-bar button').trigger('click')
  await flushPromises()
}
function button(text: string) {
  const el = wrapper.findAll('button').find(b => b.text().includes('portal.' + text))
  if (!el) throw new Error('Missing button ' + text)
  return el
}
beforeEach(async () => {
  vi.resetAllMocks()
  saved = undefined
  fixtures.save.mockImplementation(async (p: Project, options?: {activate?: boolean}) => {
    if (options?.activate !== false) saved = JSON.parse(JSON.stringify(toRaw(p)))
  })
  fixtures.load.mockImplementation(async () => saved && structuredClone(saved))
  fixtures.lastId.mockImplementation(async () => saved?.id)
  fixtures.generate.mockResolvedValueOnce(img(1)).mockResolvedValueOnce(img(2)).mockResolvedValueOnce(img(3))
  await render()
  await wrapper.get('textarea').setValue('Glass mountain')
})
afterEach(() => { wrapper.unmount(); vi.useRealTimers() })

describe('unified shot workflow', () => {
  it('keeps the editor a named region and leaves the page heading to AppLayout', () => {
    expect(wrapper.get('section.studio').attributes('aria-label')).toBe('portal.canvas')
    expect(wrapper.find('h1').exists()).toBe(false)
  })
  it('retains the chosen cover across later generation, batch delivery and reload', async () => {
    await submit()
    await submit()
    await wrapper.get('button[aria-label="portal.addResult 2"]').trigger('click')
    await submit()
    expect(wrapper.get('button[aria-label="portal.addResult 2"]').attributes('aria-pressed')).toBe('true')
    expect(saved?.shots[0].coverIndex).toBe(1)
    const { id, shots } = saved!
    const receive = () => wrapper.vm.receiveBatchResult(id, shots[0].localId, 'b:04', img(4), 'Old prompt')
    expect(await receive()).toBe(true)
    expect(await receive()).toBe(true)
    expect(saved!.shots[0].outputs).toEqual([img(1), img(2), img(3), img(4)])
    expect(saved!.shots[0].outputPrompts?.[3]).toBe('Old prompt')
    wrapper.unmount()
    await render()
    expect(wrapper.get('button[aria-label="portal.addResult 2"]').attributes('aria-pressed')).toBe('true')
    expect(fixtures.generate).toHaveBeenCalledTimes(3)
    expect(JSON.stringify(saved)).not.toContain(props.apiKey)
  })
  it('clears a new shot’s preview when its last reference is removed', async () => {
    await submit()
    await button('nextRef').trigger('click')
    await flushPromises()
    expect(wrapper.find('.preview img').exists()).toBe(true)
    await wrapper.get('button[title="portal.remove"]').trigger('click')
    expect(wrapper.find('.preview img').exists()).toBe(false)
    expect(fixtures.generate).toHaveBeenCalledTimes(1)
  })
  it('saves edits on idle and restores the active shot, without generating on undo or redo', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    await button('add').trigger('click')
    await wrapper.get('textarea').setValue('Clouds')
    await vi.advanceTimersByTimeAsync(800)
    expect(saved?.shots).toHaveLength(2)
    expect(saved?.selectedId).toBe(saved?.shots[1].localId)
    await button('undo').trigger('click')
    expect(wrapper.get('textarea').element.value).toBe('Glass mountain')
    await button('redo').trigger('click')
    expect(wrapper.get('textarea').element.value).toBe('Clouds')
    expect(fixtures.generate).not.toHaveBeenCalled()
  })
  it('flushes the final gesture before page hide, save and project switch', async () => {
    wrapper.unmount()
    let latest: number | undefined
    const ShotBoard = {
      name: 'ShotBoard', template: '<div />', emits: ['viewport'], expose: ['flushViewport'],
      methods: {
        flushViewport(this: { $emit: (event: string, value: object) => void }) {
          if (latest == null) return
          this.$emit('viewport', { x: 10, y: 20, zoom: latest })
          latest = undefined
        }
      }
    }
    wrapper = mount(CreativeCanvas, { props, global: { stubs: { RouterLink: true, Teleport: true, ShotBoard } } })
    await flushPromises()
    await button('board').trigger('click')
    await button('save').trigger('click')
    await flushPromises()
    latest = .83
    window.dispatchEvent(new Event('pagehide'))
    await flushPromises()
    expect(saved?.zoom).toBe(.83)
    latest = .77
    await button('save').trigger('click')
    await flushPromises()
    expect(saved?.zoom).toBe(.77)
    latest = .61
    const previousId = saved?.id
    await button('newProject').trigger('click')
    await flushPromises()
    expect(fixtures.save.mock.calls.some(([p]) => p.id === previousId && p.zoom === .61)).toBe(true)
    expect(saved?.id).not.toBe(previousId)
    expect(saved?.zoom).toBe(1)
  })
  it('saves the in-flight request and never resubmits an uncertain synchronous result', async () => {
    fixtures.generate.mockReset().mockImplementation(async () => {
      expect(saved?.shots[0].run?.pending).toBe(true)
      throw new TypeError('fetch interrupted')
    })
    await submit()
    expect(saved?.shots[0].run?.uncertain).toBe(true)
    wrapper.unmount()
    await render()
    expect(wrapper.text()).toContain('portal.checkUsage')
    expect(wrapper.get<HTMLButtonElement>('.action-bar button').element.disabled).toBe(true)
    expect(fixtures.generate).toHaveBeenCalledTimes(1)
  })
  it('refuses a paid request when its snapshot cannot be saved and allows a manual save retry', async () => {
    fixtures.save.mockRejectedValueOnce(new DOMException('storage full', 'QuotaExceededError'))
    await submit()
    expect(fixtures.generate).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('portal.saveError')
    await button('save').trigger('click')
    await flushPromises()
    expect(saved?.shots[0].prompt).toBe('Glass mountain')
    expect(saved?.shots[0].run?.pending).toBeFalsy()
  })
  it('allows editing a different shot while generation is pending and returns the result to the original', async () => {
    let deliver!: (url: string) => void
    fixtures.generate.mockReset().mockImplementation(() => new Promise(resolve => { deliver = resolve }))
    await submit()
    await button('add').trigger('click')
    await wrapper.get('textarea').setValue('Different shot')
    deliver(img(1))
    await flushPromises()
    expect(saved?.shots).toHaveLength(2)
    expect(saved?.shots[0].outputs).toEqual([img(1)])
    expect(saved?.shots[1].prompt).toBe('Different shot')
    expect(saved?.shots[1].outputs).toBeUndefined()
  })
})
