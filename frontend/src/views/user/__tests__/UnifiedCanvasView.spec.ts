import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { ref, toRaw } from 'vue'
import BatchImageGuideView from '../BatchImageGuideView.vue'
import type { Project } from '@/components/portal/projects'

const f = vi.hoisted(() => ({
  keys: { list: vi.fn(), getById: vi.fn() },
  auth: { user: { id: 12, balance: 50 }, refreshUser: vi.fn(), isSimpleMode: false },
  app: { showError: vi.fn(), showSuccess: vi.fn(), fetchPublicSettings: vi.fn() },
  fetch: vi.fn(), save: vi.fn(), revoke: vi.fn(), lastId: vi.fn(), load: vi.fn()
}))
vi.mock('@/api', () => ({ keysAPI: f.keys }))
vi.mock('@/api/keys', () => ({ keysAPI: f.keys }))
vi.mock('@/api/client', async () => ({ buildGatewayUrl: (await import('@/api/url')).buildGatewayUrl }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => f.auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => f.app }))
vi.mock('@/stores', () => ({ useAuthStore: () => f.auth, useAppStore: () => f.app }))
vi.mock('@/components/portal/projects', () => ({ openProjects: async () => ({
  list: async () => [], lastId: f.lastId, load: f.load, save: f.save, close: vi.fn()
}) }))
vi.mock('@/components/batchImage/storage', () => ({ batchStorage: () => ({
  pending: async () => [], active: async () => [], close: vi.fn()
}) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('vue-i18n', async actual => ({
  ...await actual<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key, locale: ref('en') })
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/layout/TablePageLayout.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: {
  props: ['show', 'title'], template: '<div v-if="show" role="dialog" :data-dialog="title"><slot/><slot name="footer"/></div>'
} }))

function entry(id: number, platform: string, groupId = id + 100) {
  return { id, name: 'Canvas ' + id, status: 'active', key: 'test-input-' + id, group_id: groupId,
    group: { id: groupId, name: 'Group ' + groupId, platform, allow_image_generation: true, allow_batch_image_generation: platform === 'gemini', status: 'active' } }
}
const image = entry(1, 'openai'), movie = entry(2, 'grok'), batch = entry(3, 'gemini')
function card(name: string, platform: string, mode = 'image', tier = '1K', price: number | null = .25) {
  return { name, platform, pricing: { billing_mode: mode, intervals: [{ tier_label: tier, per_request_price: price }] } }
}
function catalog(key: ReturnType<typeof entry>, models: ReturnType<typeof card>[]) {
  return Response.json({ key_id: key.id, id: key.group_id, platform: key.group.platform, rate_multiplier: 1, models })
}
const directUrl = location.origin + '/v1/sub2api/canvas-models'
let page: VueWrapper
let saved: Project | undefined
const authz = (key: ReturnType<typeof entry>) => 'Bearer ' + key.key
const keySelect = () => page.get<HTMLSelectElement>('select[aria-label="mediaCanvas.key"]')
const modelSelect = () => page.get<HTMLSelectElement>('select[aria-label="portal.model"]')
const names = () => [...modelSelect().element.options].map(o => o.value).filter(Boolean)
const action = () => page.get<HTMLButtonElement>('.action-bar button')
const refresh = () => page.get('[aria-label="mediaCanvas.refresh"]').trigger('click')
const button = (name: string) => {
  const b = page.findAll('button').find(el => el.text() === name)
  if (!b) throw new Error('Missing ' + name)
  return b
}
const keys = (...items: ReturnType<typeof entry>[]) => f.keys.list.mockResolvedValue({ items, pages: 1 })
async function render(props = {}) {
  page = mount(BatchImageGuideView, { props: { canvas: true, ...props }, global: { stubs: { RouterLink: { template: '<a><slot /></a>' }, Select: true, SearchInput: true, 'i18n-t': true, Teleport: true, Icon: true } } })
  await flushPromises()
}
function savedProject(kind: 'video' | 'direct' | 'batch', keyId: number, model: string): Project {
  return { id: 'saved', title: 'A project', x: 20, y: 30, zoom: 1, mode: 'studio',
    settings: { kind, model, keyId, size: '1K', ratio: '1:1' },
    shots: [{ localId: 'a', custom_id: 'a', x: 0, y: 0, duration: 3, prompt: 'A prompt', output_count: 1, reference_images: [] }] }
}

beforeEach(() => {
  vi.resetAllMocks()
  vi.stubGlobal('fetch', f.fetch)
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL = vi.fn(() => 'blob:local-video')
    static revokeObjectURL = f.revoke
  })
  saved = undefined
  f.save.mockImplementation(async (p: Project) => { saved = JSON.parse(JSON.stringify(toRaw(p))) })
  f.lastId.mockImplementation(async () => saved?.id)
  f.load.mockImplementation(async () => saved && structuredClone(saved))
  f.auth.isSimpleMode = false
  f.keys.getById.mockResolvedValue(movie)
  keys(image)
})
afterEach(() => {
  if (page?.exists()) page.unmount()
  vi.unstubAllGlobals()
})

describe('unified canvas reads only active key and group catalogs', () => {
  it('leaves the model unset, quotes only the available size and submits the chosen public name once', async () => {
    f.fetch.mockResolvedValueOnce(catalog(image, [
      card('gpt-image-studio', 'openai', 'image', '2K'), card('gpt-image-studio', 'openai', 'image', '2K'),
      card('not-priced', 'openai', 'image', '1K', null), card('other', 'gemini'), card('text', 'openai', 'token'), card('pattern*', 'openai')
    ])).mockResolvedValueOnce(catalog(image, [card('gpt-image-studio', 'openai', 'image', '2K')]))
      .mockResolvedValueOnce(Response.json({ data: [{ b64_json: 'iVBORw==' }] }))
    await render()
    expect(f.fetch).toHaveBeenCalledWith(directUrl, expect.objectContaining({
      method: 'GET', headers: { Authorization: authz(image) }, cache: 'no-store', redirect: 'error', credentials: 'omit'
    }))
    expect(page.html()).not.toContain(image.key)
    expect(page.text()).toContain('Canvas 1 · Group 101')
    expect(names()).toEqual(['gpt-image-studio'])
    expect(modelSelect().element.value).toBe('')
    await page.get('textarea').setValue('Sketch waves')
    expect(action().element.disabled).toBe(true)
    await modelSelect().setValue('gpt-image-studio')
    const size = page.get<HTMLSelectElement>('select[aria-label="portal.size"]')
    expect([...size.element.options].map(o => o.value)).toEqual(['2K'])
    expect(action().element.disabled).toBe(false)
    await Promise.all([action().trigger('click'), action().trigger('click')])
    await flushPromises()
    expect(f.fetch.mock.calls.map(([,init]) => init.method)).toEqual(['GET', 'GET', 'POST'])
    expect(JSON.parse(f.fetch.mock.calls[2][1].body)).toMatchObject({ model: 'gpt-image-studio', size: '2048x2048' })
    expect(page.get('.preview img').attributes('src')).toBe('data:image/png;base64,iVBORw==')
    expect(page.get('.preview a').attributes('download')).toBeDefined()
    await button('portal.previewImage').trigger('click')
    expect(page.get('[role="dialog"] img').attributes('src')).toBe('data:image/png;base64,iVBORw==')
    expect(page.get('[role="dialog"]').text()).toContain('Sketch waves')
    expect(JSON.stringify(saved)).not.toContain(image.key)
  })

  it.each(['removed', 'moved', 'offline', 'repriced', 'resized'])('rechecks the chosen image before charging when its catalog is %s', async reason => {
    let changed = false
    f.fetch.mockImplementation(async (url: string) => {
      if (url !== directUrl) return Response.json({ data: [{ b64_json: 'YQ==' }] })
      if (changed && reason === 'offline') throw new Error('Unavailable')
      const current = changed && reason === 'moved' ? entry(1, 'openai', 999) : image
      return catalog(current, changed && reason === 'removed' ? [] : [card('studio', 'openai', 'image',
        changed && reason === 'resized' ? '4K' : '1K', changed && reason === 'repriced' ? .9 : .25)])
    })
    await render({ initialGroup: image.group_id, initialModel: 'studio' })
    await page.get('textarea').setValue('Waterfall')
    expect(action().element.disabled).toBe(false)
    changed = true
    await action().trigger('click')
    await flushPromises()
    expect(f.fetch.mock.calls.filter(([, init]) => init.method === 'POST')).toHaveLength(0)
    expect(f.app.showError).toHaveBeenCalled()
    if (reason === 'repriced' || reason === 'resized') {
      expect(action().element.disabled).toBe(false)
      await action().trigger('click')
      await flushPromises()
      const sent = f.fetch.mock.calls.filter(([, init]) => init.method === 'POST')
      expect(sent).toHaveLength(1)
      expect(JSON.parse(sent[0][1].body).size).toBe(reason === 'resized' ? '3840x2160' : '1024x1024')
    } else {
      expect(action().element.disabled).toBe(true)
      expect(modelSelect().element.value).toBe('')
    }
  })

  it('rechecks a video model after confirmation and never creates a removed model', async () => {
    keys(movie)
    f.fetch.mockResolvedValueOnce(catalog(movie, [card('film', 'grok', 'video', '480p')]))
      .mockResolvedValueOnce(catalog(movie, []))
    await render({ initialVideo: true, initialGroup: movie.group_id, initialModel: 'film' })
    await page.get('textarea').setValue('Ocean')
    await action().trigger('click')
    await page.get('[data-dialog="portal.confirmVideo"] .btn-primary').trigger('click')
    await flushPromises()
    expect(f.fetch.mock.calls.map(([,init]) => init.method)).toEqual(['GET', 'GET'])
    expect(action().element.disabled).toBe(true)
    expect(modelSelect().element.value).toBe('')
    expect(f.keys.getById).not.toHaveBeenCalled()
  })

  it('clears old choices immediately and ignores a late reply even between two keys in the same group', async () => {
    const twin = entry(4, 'openai', image.group_id)
    keys(image, twin)
    let finish!: (res: Response) => void
    f.fetch.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce(catalog(twin, [card('one-off', 'openai')]))
      .mockResolvedValueOnce(catalog(image, []))
    await render()
    await keySelect().setValue(String(image.id))
    await keySelect().setValue(String(twin.id))
    await flushPromises()
    expect(f.fetch.mock.calls[0][1].signal.aborted).toBe(true)
    expect(f.fetch.mock.calls[1][1].headers.Authorization).toBe(authz(twin))
    finish(catalog(image, [card('late', 'openai')]))
    await flushPromises()
    expect(names()).toEqual(['one-off'])
    await modelSelect().setValue('one-off')
    await page.get('textarea').setValue('A leaf')
    expect(action().element.disabled).toBe(false)
    await keySelect().setValue(String(image.id))
    expect(modelSelect().element.value).toBe('')
    expect(action().element.disabled).toBe(true)
    await flushPromises()
    expect(names()).toEqual([])
    expect(page.text()).toContain('portal.noModels')
  })

  it('revalidates on refresh, refuses stale key or group response and does not expose errors', async () => {
    f.fetch.mockResolvedValueOnce(catalog(image, [card('current', 'openai')]))
      .mockResolvedValueOnce(catalog(image, [card('replacement', 'openai')]))
      .mockResolvedValueOnce(catalog(entry(1, 'openai', 999), [card('wrong group', 'openai')]))
      .mockResolvedValueOnce(catalog(entry(5, 'openai', 101), [card('wrong key', 'openai')]))
      .mockRejectedValueOnce(new Error('secret details'))
    await render({ initialGroup: 101, initialModel: 'current' })
    expect(modelSelect().element.value).toBe('current')
    await refresh()
    await flushPromises()
    expect(names()).toEqual(['replacement'])
    expect(modelSelect().element.value).toBe('')
    expect(page.text()).toContain('portal.modelMissing')
    for (let attempt = 0; attempt < 3; attempt++) {
      await refresh()
      await flushPromises()
      expect(names()).toEqual([])
      expect(page.text()).toContain('portal.modelsFailed')
      expect(page.text()).not.toContain('secret details')
    }
    keys()
    await refresh()
    await flushPromises()
    expect(page.text()).toContain('portal.imageKey')
    f.keys.list.mockRejectedValueOnce(new Error('secret details'))
    await refresh()
    await flushPromises()
    expect(page.text()).toContain('mediaCanvas.keyError')
    expect(page.text()).not.toContain('secret details')
    expect(action().element.disabled).toBe(true)
    expect(f.fetch.mock.calls.every(([, init]) => init.method === 'GET')).toBe(true)
  })

  it('honors only validated links and routes Gemini images inside a composite group to the right protocol', async () => {
    const composite = entry(6, 'composite')
    keys(image, composite)
    f.fetch.mockResolvedValueOnce(catalog(composite, [card('art-vNext', 'gemini', 'image', '1K', 0)]))
      .mockResolvedValueOnce(catalog(composite, [card('art-vNext', 'gemini', 'image', '1K', 0)]))
      .mockResolvedValueOnce(Response.json({ candidates: [{ content: { parts: [{ inlineData: { mimeType: 'image/png', data: 'YQ==' } }] } }] }))
    await render({ initialGroup: 106, initialModel: 'removed' })
    expect(modelSelect().element.value).toBe('')
    expect(names()).toEqual(['art-vNext'])
    expect(page.text()).toContain('portal.modelMissing')
    await modelSelect().setValue('art-vNext')
    await page.get('textarea').setValue('Lake')
    await action().trigger('click')
    await flushPromises()
    expect(f.fetch.mock.calls[2][0]).toBe(location.origin + '/v1beta/models/art-vNext:generateContent')
    expect(f.fetch.mock.calls[2][1].headers['x-goog-api-key']).toBe(composite.key)
  })

  it('waits for the saved project before querying a catalog with the wrong first key', async () => {
    saved = savedProject('video', movie.id, 'film-vNext')
    keys(image, movie)
    let finish!: (id: string) => void
    f.lastId.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    f.fetch.mockImplementation(async () => catalog(movie, [card('film-vNext', 'grok', 'video', '480p')]))
    await render()
    expect(f.fetch).not.toHaveBeenCalled()
    finish(saved.id)
    await flushPromises()
    expect(f.fetch).toHaveBeenCalledTimes(1)
    expect(f.fetch.mock.calls[0][1].headers.Authorization).toBe(authz(movie))
    expect(modelSelect().element.value).toBe('film-vNext')
  })

  it.each([
    { group: 'gemini', size: '4K', ratio: '1:1' },
    { group: 'composite', size: '2K', ratio: '4:3' }
  ] as const)('preserves a completed Gemini shot while the $group key and catalog load', async ({ group, size, ratio }) => {
    const key = entry(6, group)
    key.group.allow_batch_image_generation = false
    saved = savedProject('direct', key.id, 'studio')
    const settings = { model: 'studio', keyId: key.id, groupId: key.group_id, size, ratio }
    saved.settings = { kind: 'direct', ...settings }
    const shot = saved.shots[0]
    shot.run = { ...settings, prompt: shot.prompt, references: [], completed: 1 }
    shot.outputs = ['data:image/png;base64,YQ==']
    let finishKeys!: () => void
    let finishCatalog!: (response: Response) => void
    f.keys.list.mockImplementationOnce(() => new Promise(resolve => {
      finishKeys = () => resolve({ items: [key], pages: 1 })
    }))
    f.fetch.mockImplementationOnce(() => new Promise(resolve => { finishCatalog = resolve }))
    await render()
    expect(f.load).toHaveBeenCalledWith(saved.id)
    expect(f.fetch).not.toHaveBeenCalled()
    finishKeys()
    await flushPromises()
    expect(action().element.disabled).toBe(true)
    finishCatalog(catalog(key, [card('studio', 'gemini', 'image', size)]))
    await flushPromises()
    expect(page.get<HTMLSelectElement>('select[aria-label="portal.aspect"]').element.value).toBe(ratio)
    expect(action().text()).toContain('portal.repeat')
    await button('portal.save').trigger('click')
    await flushPromises()
    expect(saved.settings).toMatchObject(settings)
    expect(f.fetch.mock.calls.map(([, init]) => init.method)).toEqual(['GET'])
  })

  it('revalidates an unsupported saved ratio when the requested OpenAI model becomes available', async () => {
    saved = savedProject('direct', image.id, 'studio')
    Object.assign(saved.settings!, { size: '4K', ratio: '4:3' })
    let finish!: (response: Response) => void
    f.fetch.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await render()
    finish(catalog(image, [card('studio', 'openai', 'image', '4K')]))
    await flushPromises()
    expect(page.get<HTMLSelectElement>('select[aria-label="portal.aspect"]').element.value).toBe('16:9')
    await button('portal.save').trigger('click')
    await flushPromises()
    expect(saved.settings).toMatchObject({ size: '4K', ratio: '16:9' })
  })

  it('allows catalog selection when the browser cannot open an existing project', async () => {
    f.lastId.mockRejectedValueOnce(new Error('IDB unavailable'))
    f.fetch.mockResolvedValueOnce(catalog(image, [card('studio', 'openai')]))
    await render()
    expect(page.text()).toContain('portal.loadError')
    expect(names()).toEqual(['studio'])
    expect(modelSelect().element.value).toBe('')
  })

  it('restores a batch after keys load, using the scoped model endpoint instead of a saved value or fallback', async () => {
    saved = savedProject('batch', batch.id, 'group-only')
    keys(image, batch)
    f.fetch.mockImplementation(async (url: string) => {
      if (url.endsWith('/models?scope=canvas')) return Response.json({ key_id: batch.id, group_id: batch.group_id, data: [{ id: 'group-only' }, { id: 'group-only' }, { id: '*' }] })
      if (url.endsWith('/quote')) return Response.json({ price: .22, hold: .23 })
      return Response.json({ data: [], has_more: false })
    })
    await render()
    expect(f.fetch).toHaveBeenCalledWith(location.origin + '/v1/images/batches/models?scope=canvas', expect.objectContaining({ headers: { Authorization: authz(batch) } }))
    expect(names()).toEqual(['group-only'])
    expect(modelSelect().element.value).toBe('group-only')
    expect(action().element.disabled).toBe(false)
    expect(f.fetch.mock.calls.filter(([url]) => url.endsWith('/quote'))).toHaveLength(1)
  })

  it('does not guess a model for a restored project if the key moved to a different group', async () => {
    saved = savedProject('direct', image.id, 'studio')
    Object.assign(saved.settings!, { groupId: image.group_id })
    const moved = entry(1, 'openai', 109)
    keys(moved)
    f.fetch.mockResolvedValueOnce(catalog(moved, [card('studio', 'openai')]))
    await render()
    expect(action().element.disabled).toBe(true)
    expect(modelSelect().element.value).toBe('')
    expect(page.text()).toContain('portal.modelMissing')
  })

  it('pins a validated deep link to the original key if the group order changes', async () => {
    const twin = entry(4, 'openai', image.group_id)
    f.fetch.mockImplementation(async (_url, init) => catalog(init.headers.Authorization === authz(twin) ? twin : image, [card('studio', 'openai')]))
    await render({ initialModel: 'studio', initialGroup: image.group_id })
    expect(modelSelect().element.value).toBe('studio')
    keys(twin, image)
    await refresh()
    await flushPromises()
    expect(keySelect().element.value).toBe('1')
    keys(twin)
    await refresh()
    await flushPromises()
    expect(keySelect().element.value).toBe('0')
    expect(modelSelect().element.value).toBe('')
    expect(names()).toEqual([])
  })

  it('only shows eligible keys from every page and never puts their raw credentials in the DOM', async () => {
    f.auth.isSimpleMode = true
    const concealed = { ...image, name: 'key=' + image.key, group: { ...image.group, name: image.key } }
    const inactive = { ...entry(5, 'openai'), status: 'inactive' }
    const forbidden = entry(6, 'gemini')
    forbidden.group.allow_image_generation = false
    forbidden.group.allow_batch_image_generation = false
    const disabledGroup = entry(7, 'openai')
    disabledGroup.group.status = 'inactive'
    const mismatch = { ...entry(8, 'openai'), group_id: 109 }
    f.keys.list.mockResolvedValueOnce({ items: [movie, entry(4, 'composite'), inactive, forbidden, disabledGroup, mismatch], pages: 2 })
      .mockResolvedValueOnce({ items: [concealed], pages: 2 })
    f.fetch.mockResolvedValueOnce(catalog(concealed, [card('standalone', 'openai')]))
    await render()
    expect(f.keys.list).toHaveBeenCalledTimes(2)
    expect([...keySelect().element.options].map(o => o.value)).toEqual(['0', '1'])
    expect(page.text()).toContain('#1 · #101')
    expect(page.html()).not.toContain(image.key)
    expect(page.find('[data-kind="video"]').exists()).toBe(false)
    expect(page.find('[data-kind="batch"]').exists()).toBe(false)
    expect(names()).toEqual(['standalone'])
    expect(page.text()).not.toContain('batchImage.create.selectKeyPlaceholder')
    expect(page.find('[aria-label="portal.size"]').exists()).toBe(false)
    expect(page.find('[aria-label="portal.aspect"]').exists()).toBe(false)
  })

  it('clears the old project choice on explicit key change or new project even when the model name is shared', async () => {
    const twin = entry(4, 'openai', image.group_id)
    keys(image, twin)
    f.fetch.mockImplementation(async (_url, init) => catalog(init.headers.Authorization === authz(twin) ? twin : image, [card('studio', 'openai')]))
    saved = savedProject('direct', image.id, 'studio')
    await render()
    expect(modelSelect().element.value).toBe('studio')
    await keySelect().setValue('4')
    await flushPromises()
    expect(modelSelect().element.value).toBe('')
    await button('portal.save').trigger('click')
    await flushPromises()
    expect(saved?.settings).toMatchObject({ model: '', keyId: twin.id, groupId: twin.group_id })
    page.unmount()
    await render()
    expect(keySelect().element.value).toBe('4')
    expect(modelSelect().element.value).toBe('')
    await modelSelect().setValue('studio')
    await button('portal.newProject').trigger('click')
    await flushPromises()
    expect(modelSelect().element.value).toBe('')
    expect(action().element.disabled).toBe(true)
    expect(saved?.settings).toBeUndefined()
  })

  it('never sends a quote for a stale batch selection and clears the estimate when changing keys', async () => {
    const b2 = entry(8, 'gemini', batch.group_id)
    keys(batch, b2)
    let late!: (r: Response) => void
    f.fetch.mockImplementation(async (url, init) => {
      if (url.endsWith('/models?scope=canvas')) {
        const id = init.headers.Authorization === authz(batch) ? batch.id : b2.id
        return Response.json({ key_id: id, group_id: batch.group_id, data: [{ id: 'same' }, { id: 'bad*' }] })
      }
      if (url.endsWith('/quote')) return new Promise(resolve => { late = resolve })
      return Response.json({ data: [], has_more: false })
    })
    saved = savedProject('batch', batch.id, 'same')
    await render()
    expect(modelSelect().element.value).toBe('same')
    await keySelect().setValue('8')
    await flushPromises()
    late(Response.json({ price: .3, hold: .4 }))
    await flushPromises()
    expect(names()).toEqual(['same'])
    expect(modelSelect().element.value).toBe('')
    expect(action().element.disabled).toBe(true)
    expect(page.get('.inspector dl').text()).not.toContain('0.3000')
    const quotes = f.fetch.mock.calls.filter(([url]) => url.endsWith('/quote'))
    expect(quotes).toHaveLength(1)
    expect(quotes[0][1].signal.aborted).toBe(true)
  })

  it('keeps a pending job isolated, handles a denied sibling, and resumes using only GET after its model was removed', async () => {
    keys(movie)
    let finished = false
    let videoCreates = 0
    f.fetch.mockImplementation(async (url: string) => {
      if (url === directUrl) return catalog(movie, finished ? [] : [card('still', 'grok'), card('film-vNext', 'grok', 'video', '480p')])
      if (url.endsWith('/generations')) return ++videoCreates === 1 ? Response.json({ request_id: 'job-1' }) : new Response('sensitive', { status: 403 })
      if (url.endsWith('/content')) return new Response('video', { headers: { 'Content-Type': 'video/mp4' } })
      return Response.json(finished ? { status: 'done', video: { url: 'https://example.org/signed' } } : { status: 'pending' })
    })
    await render({ initialVideo: true })
    expect(names()).toEqual(['film-vNext'])
    expect(modelSelect().element.value).toBe('')
    await modelSelect().setValue('film-vNext')
    async function create(prompt: string) {
      await page.get('textarea').setValue(prompt)
      await action().trigger('click')
      await page.get('[data-dialog="portal.confirmVideo"] .btn-primary').trigger('click')
      await flushPromises()
    }
    await create('Ocean')
    expect(videoCreates).toBe(1)
    await button('portal.add').trigger('click')
    await create('Beach')
    expect(page.text()).toContain('mediaCanvas.rejected')
    expect(page.text()).not.toContain('sensitive')
    await page.get('.clip').trigger('click')
    await button('mediaCanvas.cancel').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('mediaCanvas.stopped')
    expect(f.fetch.mock.calls.find(([url]) => url.endsWith('job-1'))![1].signal.aborted).toBe(true)
    page.unmount()
    finished = true
    await render()
    expect(names()).toEqual([])
    await button('mediaCanvas.resume').trigger('click')
    await flushPromises()
    expect(page.get('video').attributes('src')).toBe('blob:local-video')
    expect(page.get('a[download]').attributes('download')).toMatch(/\.mp4$/)
    expect(f.fetch.mock.calls.filter(([url]) => url !== directUrl).map(([, init]) => init.method)).toEqual(['POST', 'GET', 'POST', 'GET', 'GET'])
    page.unmount()
    expect(f.revoke).toHaveBeenCalledWith('blob:local-video')
  })
})
