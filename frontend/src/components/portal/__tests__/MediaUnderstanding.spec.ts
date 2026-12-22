import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { reactive, ref } from 'vue'
import DocsView from '@/views/public/DocsView.vue'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'

const state = vi.hoisted(() => {
  vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true)
  return {
    auth: { isAuthenticated: true, user: { id: 5 } },
    enabled: true,
    query: { chapter: 'understand', model: 'media-alias' },
    catalog: vi.fn(), list: vi.fn(), get: vi.fn(), copy: vi.fn()
  }
})
const auth = reactive(state.auth)
vi.mock('@/stores', () => ({
  useAppStore: () => ({ siteName: 'Test', apiBaseUrl: 'https://gateway.example/prefix/v1/' }),
  useAuthStore: () => auth
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: state.query }), useRouter: () => ({}) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => {
  const copied = ref(false)
  return { copied, copyToClipboard: async (value: string) => {
    state.copy(value)
    copied.value = true
    return true
  } }
} }))
vi.mock('@/utils/featureFlags', () => ({ FeatureFlags: { modelPlaza: {} }, isFeatureFlagEnabled: () => state.enabled }))
vi.mock('@/api/modelPlaza', () => ({ getModelPlaza: state.catalog }))
vi.mock('@/api/keys', () => ({ keysAPI: { list: state.list, getById: state.get } }))

enableAutoUnmount(afterEach)
const active = (id: number) => ({ id, group_id: id, name: 'Key ' + id, key: 'dummy', status: 'active' })
const group = (id: number, flags?: object, name = 'media-alias', platform = 'openai') => ({
  id, name: 'Group ' + id, models: [{ name, platform, pricing: { billing_mode: 'token' }, media_capabilities: flags }]
})
const catalog = { groups: [group(1, { audio: true }), group(2, { hosted_video: true }), group(3, { client_video: true }),
  group(4, { audio_file: true }, 'another-model'), group(5, { audio_file: true })] }
const fileId = 'file-sub2-18181818-0000-4000-8000-111111111111'
const fetchMock = vi.fn()
const keySelect = 'select[aria-label="选择 API 密钥"]'
const modeSelect = 'select[aria-label="音视频理解"]'

function render(locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
  return mount(DocsView, { global: {
    plugins: [i18n], stubs: { RouterLink: RouterLinkStub, ScenePicker: true, LocaleSwitcher: true }
  } })
}

beforeEach(() => {
  auth.isAuthenticated = true
  auth.user.id = 5
  state.enabled = true
  state.catalog.mockResolvedValue(catalog)
  state.list.mockResolvedValue({ items: [1, 2, 3, 4, 5].map(active), pages: 1 })
  state.get.mockImplementation(async (id: number) => active(id))
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => {
  vi.clearAllMocks()
  fetchMock.mockReset()
  vi.unstubAllGlobals()
})

describe('Media understanding in the API guide', () => {
  it('only offers matching keys and the selected group’s browser modes, and clears stale files', async () => {
    const page = render()
    await flushPromises()
    const key = page.get(keySelect)
    expect(key.findAll('option:not(:disabled)').map(o => o.element.value)).toEqual(['1', '2', '5'])
    await key.setValue('2')
    expect(page.get(modeSelect).text()).toBe('托管视频')
    const upload = page.get('input[type="file"]')
    expect(upload.attributes('accept')).toContain('.mp4')
    Object.defineProperty(upload.element, 'files', { value: [new File(['mp4'], 'sample.mp4')] })
    await upload.trigger('change')
    await page.get('textarea').setValue('Describe this')
    expect(page.get('button[type="submit"]').element.disabled).toBe(false)
    await key.setValue('5')
    expect(page.get(modeSelect).text()).toBe('上传音频')
    expect(page.get('input[type="file"]').attributes('accept')).toContain('.wav')
    expect(page.get('button[type="submit"]').element.disabled).toBe(true)
    await key.setValue('1')
    expect(page.get(modeSelect).text()).toBe('内联音频')
    expect(page.get('#doc-mediaTry').text()).toContain('Credit')
    expect(page.text()).not.toContain('dummy')
    expect(state.get).not.toHaveBeenCalled()
  })

  it('cancels the in-flight response, deletes with a fresh signal and permits the next submission', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ id: fileId }))
      .mockImplementationOnce((_, { signal }) => new Promise((_, reject) => {
        signal.addEventListener('abort', () => reject(signal.reason), { once: true })
      }))
      .mockResolvedValueOnce(Response.json({ id: fileId, deleted: true }))
    const page = render()
    await flushPromises()
    await page.get(keySelect).setValue('2')
    const upload = page.get('input[type="file"]')
    Object.defineProperty(upload.element, 'files', { value: [new File(['mp4'], 'sample.mp4', { type: 'video/mp4' })] })
    await upload.trigger('change')
    await page.get('textarea').setValue('Describe this')
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    await page.get('form button[type="button"]').trigger('click')
    await flushPromises()
    expect(fetchMock.mock.calls[2][1].method).toBe('DELETE')
    expect(fetchMock.mock.calls[2][1].signal.aborted).toBe(false)
    expect(page.text()).toContain(zh.mediaCanvas.stopped)
    fetchMock.mockResolvedValueOnce(Response.json({ id: fileId }))
      .mockResolvedValueOnce(Response.json({ output: [{ type: 'message', content: [{ type: 'output_text', text: 'blue lake' }] }] }))
      .mockResolvedValueOnce(new Response('', { status: 502 }))
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(fetchMock.mock.calls[3][1].signal.aborted).toBe(false)
    expect(page.get('[aria-live="polite"]').text()).toContain('blue lake')
    expect(page.get('[role="alert"]').text()).toContain(zh.portal.mediaErrors.cleanup)
  })

  it('shows both the route error and the failed deletion when the provider cannot finish', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ id: fileId }))
      .mockResolvedValueOnce(Response.json({ error: { type: 'media_unavailable' } }, { status: 503 }))
      .mockResolvedValueOnce(new Response('', { status: 502 }))
    const page = render()
    await flushPromises()
    await page.get(keySelect).setValue('5')
    const upload = page.get('input[type="file"]')
    Object.defineProperty(upload.element, 'files', { value: [new File(['wav'], 'sample.wav')] })
    await upload.trigger('change')
    await page.get('textarea').setValue('Describe this')
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(page.text()).toContain(zh.portal.mediaErrors.unavailable)
    expect(page.text()).toContain(zh.portal.mediaErrors.cleanup)
    expect(page.get('form code').text()).toBe(fileId)
  })

  it('ends a pending trial when the signed-in user changes and keeps cleanup under the original key', async () => {
    state.get.mockImplementation(async (id: number) => ({ ...active(id), key: 'dummy-user-' + auth.user.id }))
    fetchMock.mockResolvedValueOnce(Response.json({ id: fileId }))
      .mockImplementationOnce((_, { signal }) => new Promise((_, reject) => {
        signal.addEventListener('abort', () => reject(signal.reason), { once: true })
      }))
      .mockResolvedValueOnce(Response.json({ id: fileId, deleted: true }))
    const page = render()
    await flushPromises()
    await page.get(keySelect).setValue('2')
    const upload = page.get('input[type="file"]')
    Object.defineProperty(upload.element, 'files', { value: [new File(['mp4'], 'sample.mp4')] })
    await upload.trigger('change')
    await page.get('textarea').setValue('Previous account question')
    await page.get('form').trigger('submit')
    await flushPromises()
    auth.user.id = 6
    await flushPromises()
    expect(fetchMock.mock.calls[1][1].signal.aborted).toBe(true)
    expect(fetchMock.mock.calls[2][1].method).toBe('DELETE')
    expect(fetchMock.mock.calls[2][1].headers.Authorization).toBe('Bearer dummy-user-5')
    expect(state.get).toHaveBeenCalledTimes(1)
    expect(page.find('textarea').exists()).toBe(false)
    expect(page.find('[role="alert"]').exists()).toBe(false)
    await page.get(keySelect).setValue('1')
    expect(page.get('textarea').element.value).toBe('')
  })

  it.each([
    { reason: 'primary group omits the model', groups: [4, 1] },
    { reason: 'intermediate group omits the model', groups: [3, 4, 1] },
    { reason: 'primary group uses a different platform', groups: [6, 1] }
  ])('does not offer later audio when the $reason', async ({ groups }) => {
    state.catalog.mockResolvedValueOnce({ groups: [...catalog.groups, group(6, undefined, 'media-alias', 'deepseek')] })
    state.list.mockResolvedValueOnce({ items: [{ ...active(groups[0]), groups:
      groups.map((group_id, position) => ({ group_id, role: 'normal', position }))
    }], pages: 1 })
    const page = render()
    await flushPromises()
    expect(page.find(keySelect).exists()).toBe(false)
    expect(page.get('#doc-mediaTry').text()).toContain(zh.portal.mediaNoMatch)
  })

  it('permits inline audio on a secondary normal group but keeps file uploads on the primary group', async () => {
    state.catalog.mockResolvedValueOnce({ groups: [group(3), ...catalog.groups.filter(g => g.id !== 3)] })
    state.list.mockResolvedValueOnce({ items: [{ ...active(3), groups: [
      { group_id: 3, role: 'normal', position: 0 }, { group_id: 2, role: 'normal', position: 1 },
      { group_id: 1, role: 'normal', position: 2 }, { group_id: 5, role: 'ha', position: 0 }
    ] }], pages: 1 })
    const page = render()
    await flushPromises()
    await page.get(keySelect).setValue('3')
    expect(page.get(modeSelect).text()).toBe('内联音频')
    await page.get('select[aria-label="模型标识"]').setValue('another-model')
    expect(page.find('button[type="submit"]').exists()).toBe(false)
    expect(page.get('#doc-hosted code').text()).toContain('model = "another-model"')
    expect(page.get('#doc-mediaTry').text()).toContain(zh.portal.mediaNoMatch)
  })

  it('keeps the public alias on sign-in and only marks the copied example', async () => {
    auth.isAuthenticated = false
    const page = render('en')
    await flushPromises()
    const login = page.get('#doc-mediaTry').getComponent(RouterLinkStub)
    expect(login.props('to')).toEqual({ path: '/login', query: { redirect: '/docs?chapter=understand&model=media-alias' } })
    expect(state.list).not.toHaveBeenCalled()
    const hosted = page.get('#doc-hosted button')
    const inline = page.get('#doc-listen button')
    await hosted.trigger('click')
    await flushPromises()
    expect(hosted.text()).toBe(en.portal.copied)
    expect(inline.text()).toBe(en.portal.copy)
    const code = state.copy.mock.calls[0][0]
    expect(code).toContain('base = "https://gateway.example/prefix/v1"')
    expect(code).toContain('model = "media-alias"')
    expect(code).toContain('"purpose": "user_data", "model": model')
    expect(code).toContain('finally:')
    expect(code).toContain('requests.delete')
    await inline.trigger('click')
    await flushPromises()
    expect(inline.text()).toBe(en.portal.copied)
    expect(hosted.text()).toBe(en.portal.copy)
    expect(state.copy.mock.calls[1][0]).toContain('"type": "input_audio"')
  })

  it('keeps examples readable without offering paid submission when the catalog is hidden', async () => {
    state.enabled = false
    const page = render('en')
    await flushPromises()
    expect(page.find('button[type="submit"]').exists()).toBe(false)
    expect(page.get('#doc-hosted code').text()).toContain('video_read')
    expect(state.list).not.toHaveBeenCalled()
  })
})

const reader = vi.hoisted(() => ({
  open: vi.fn(), frames: vi.fn(), audio: vi.fn(), close: vi.fn()
}))
vi.mock('@/utils/videoReader', () => ({ openLocalVideo: reader.open }))
const localGroup = group(1, { audio: true, local_av: true, local_seek: true })
const sample = new File(['mock-video'], 'sample.mp4', { type: 'video/mp4' })
const reply = { type: 'message', content: [{ type: 'output_text', text: 'Green triangle' }] }
const frameCall = { type: 'function_call', name: 'read_local_frames', call_id: 'fc1', arguments: '{"start_seconds":5.5,"end_seconds":7.2}' }
const done = (item: object) => Response.json({ status: 'completed', output: [item] })
const playback = (duration = 8) => ({ duration, audio: reader.audio, frames: reader.frames, close: reader.close })
async function localPage(mode: string, file = sample) {
  const page = render()
  await flushPromises()
  await page.get(keySelect).setValue('1')
  await page.get(modeSelect).setValue(mode)
  const upload = page.get('input[type="file"]')
  Object.defineProperty(upload.element, 'files', { configurable: true, value: [file] })
  await upload.trigger('change')
  await flushPromises()
  await page.get('textarea').setValue('What is in this clip?')
  return page
}

describe('local audio and frame trials', () => {
  beforeEach(() => {
    reader.open.mockResolvedValue(playback())
    reader.audio.mockResolvedValue('data:audio/wav;base64,UklGRg==')
    reader.frames.mockResolvedValue([{ timestamp: 5.52, url: 'data:image/jpeg;base64,/9j/2Q==' }])
    state.catalog.mockResolvedValue({ groups: [localGroup] })
  })

  it('only combines each advertised local capability with audio from the same eligible group', async () => {
    state.catalog.mockResolvedValue({ groups: [group(1, { audio: true, client_video: true }),
      group(2, { local_av: true }), group(3, { audio: true, local_seek: true }), group(4, undefined, 'other'),
      group(5, { audio: true, local_av: true })] })
    state.list.mockResolvedValue({ items: [{ ...active(1), groups: [1, 2, 3, 4, 5].map((group_id, position) => ({ group_id, role: 'normal', position })) },
      active(2), active(5)], pages: 1 })
    const page = render()
    await flushPromises()
    expect(page.get(keySelect).findAll('option:not(:disabled)').map(o => o.element.value)).toEqual(['1', '5'])
    await page.get(keySelect).setValue('1')
    expect(page.get(modeSelect).findAll('option').map(o => o.element.value)).toEqual(['audio', 'local_seek'])
    await page.get(keySelect).setValue('5')
    expect(page.get(modeSelect).findAll('option').map(o => o.element.value)).toEqual(['audio', 'local_av'])
  })

  it('analyzes a short clip in one turn, lists actual timestamps and clears stale results', async () => {
    const page = await localPage('local_av')
    expect(page.get('input[type="file"]').attributes('accept')).toContain('.mp4')
    expect(page.get('form').text()).toContain('1 次请求')
    expect(page.get('form').text()).toContain('原视频留在本机')
    const inputs = page.findAll('input[type="number"]')
    expect(inputs.map(i => i.element.value)).toEqual(['0', '8'])
    expect(state.get).not.toHaveBeenCalled()
    fetchMock.mockResolvedValueOnce(done(reply))
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(reader.audio).toHaveBeenCalledWith(0, 8)
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(page.get('form').text()).toContain('5.52')
    expect(page.get('form').text()).toContain('Green triangle')
    await inputs[0].setValue('4')
    expect(page.get('form').text()).not.toContain('Green triangle')
    expect(page.get('form').text()).not.toContain('5.52')
    await page.get(modeSelect).setValue('local_seek')
    expect(page.get('button[type="submit"]').element.disabled).toBe(true)
  })

  it('requires an explicit valid interval on long videos and explains both charged turns', async () => {
    reader.open.mockResolvedValue(playback(1800))
    const page = await localPage('local_seek')
    const submit = page.get('button[type="submit"]')
    expect(page.get('form').text()).toContain('2 次请求')
    expect(page.get('form').text()).toContain('600')
    expect(submit.element.disabled).toBe(true)
    const [start, end] = page.findAll('input[type="number"]')
    await end.setValue('1200')
    await page.get('form').trigger('submit')
    expect(state.get).not.toHaveBeenCalled()
    await start.setValue('5')
    await end.setValue('8')
    expect(submit.element.disabled).toBe(false)
    fetchMock.mockResolvedValueOnce(done(frameCall)).mockResolvedValueOnce(done(reply))
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(reader.audio).toHaveBeenCalledWith(5, 8)
    expect(reader.frames).toHaveBeenCalledWith(5.5, 7.2, 4)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(page.get('form').text()).toContain('Green triangle')
    const upload = page.get('input[type="file"]')
    Object.defineProperty(upload.element, 'files', { value: [new File(['other'], 'other.mp4')] })
    await upload.trigger('change')
    await flushPromises()
    expect(page.get('form').text()).not.toContain('Green triangle')
    expect(submit.element.disabled).toBe(true)
  })

  it('cancels the locating turn without fetching any frames or retrying', async () => {
    const page = await localPage('local_seek')
    fetchMock.mockImplementationOnce((_, { signal }) => new Promise((_, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason), { once: true })
    }))
    await page.get('form').trigger('submit')
    await flushPromises()
    expect(page.get('form [role="status"]').text()).toContain('定位')
    await page.get('form button[type="button"]').trigger('click')
    await flushPromises()
    expect(page.get('form').text()).toContain(zh.mediaCanvas.stopped)
    expect(reader.frames).not.toHaveBeenCalled()
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(page.get('button[type="submit"]').element.disabled).toBe(false)
  })

  it('rejects invalid files and silent video before resolving a key', async () => {
    const page = await localPage('local_av', new File(['bad'], 'video.txt'))
    expect(page.get('form [role="alert"]').text()).toContain(zh.portal.mediaErrors.invalid)
    expect(reader.open).not.toHaveBeenCalled()
    const { LocalVideoError } = await import('@/utils/localVideo')
    reader.open.mockRejectedValueOnce(new LocalVideoError('noAudio'))
    const upload = page.get('input[type="file"]')
    Object.defineProperty(upload.element, 'files', { value: [sample] })
    await upload.trigger('change')
    await flushPromises()
    expect(page.get('form [role="alert"]').text()).toContain('音轨')
    expect(page.get('button[type="submit"]').element.disabled).toBe(true)
    expect(state.get).not.toHaveBeenCalled()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('provides a downloadable example and differentiates the native client protocol', async () => {
    auth.isAuthenticated = false
    const page = render('en')
    await flushPromises()
    const local = page.get('#doc-localAnalysis')
    expect(local.get('a[download]').attributes('href')).toBe('/examples/local_video.py')
    expect(local.text()).toContain('local_av')
    expect(local.text()).toContain('local_seek')
    expect(local.text()).toContain('SUB2API_API_KEY')
    expect(local.get('code').text()).toContain('media-alias')
    expect(local.get('code').text()).toContain('https://gateway.example/prefix/v1')
    expect(page.get('#doc-localVideo').text()).toContain('execution')
    expect(state.get).not.toHaveBeenCalled()
  })
})
