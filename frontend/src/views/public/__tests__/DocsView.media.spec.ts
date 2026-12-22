import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { ref } from 'vue'
import { createI18n } from 'vue-i18n'
import DocsView from '../DocsView.vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'

const copy = vi.hoisted(() => {
  vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true)
  return vi.fn().mockResolvedValue(true)
})
vi.mock('@/stores', () => ({
  useAppStore: () => ({ siteName: 'Test', apiBaseUrl: 'https://gateway.example/prefix/v1/' }),
  useAuthStore: () => ({ isAuthenticated: false })
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { chapter: 'understand' } }), useRouter: () => ({}) }))
vi.mock('@/components/portal/usePortalModels', () => ({
  usePortalModels: () => ({ enabled: ref(false), loading: ref(false), failed: ref(false), models: ref([]) })
}))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: ref(false), copyToClipboard: copy }) }))

enableAutoUnmount(afterEach)
afterEach(() => copy.mockClear())

function render(locale: 'en' | 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: { en, zh } })
  return mount(DocsView, { global: {
    plugins: [i18n],
    stubs: { RouterLink: RouterLinkStub, ScenePicker: true, LocaleSwitcher: true, MediaUnderstanding: true }
  } })
}

describe('Media examples in the public guide', () => {
  it.each([
    ['mp4Audio', 'mp4_audio --stream'],
    ['localAnalysis', 'local_av --stream'],
    ['localSeek', 'local_seek']
  ])('copies just the displayed %s invocation with the correct streaming policy', async (section, flags) => {
    const page = render('en')
    const row = page.get('#doc-' + section)
    expect(row.get('a[download]').attributes('href')).toBe('/examples/local_video.py')
    const code = row.get('code').text()
    expect(code).toContain("python3 local_video.py sample.mp4 --base-url 'https://gateway.example/prefix/v1'")
    expect(code).toContain("--model 'gpt-6.3-astra' --mode " + flags + ' --question ')
    expect(code.match(/python3/g)).toHaveLength(1)
    expect(code).not.toMatch(/[\r\n]|&&|[;|]/)
    if (section === 'localSeek') expect(code).not.toContain('--stream')
    if (section === 'mp4Audio') expect(code).not.toMatch(/--start|--end|on screen/)
    await row.get('button').trigger('click')
    await flushPromises()
    expect(copy).toHaveBeenCalledOnce()
    expect(copy).toHaveBeenCalledWith(code)
  })

  it.each(['zh', 'en'] as const)('explains what each mode sends and reads in %s', (locale) => {
    const page = render(locale)
    const mp4 = page.get('#doc-mp4Audio p').text()
    expect(mp4).toContain('user.content[]')
    expect(mp4).toContain('input_audio.audio_url')
    expect(mp4).toContain('data:audio/mp4;base64,')
    expect(mp4).toContain('50 MiB')
    expect(mp4).toMatch(/整(个|份|段) MP4|entire MP4/)
    expect(mp4).toMatch(/只分析音轨|only the audio/)
    expect(mp4).toContain('video_read')
    const av = page.get('#doc-localAnalysis').text()
    expect(av).toContain('SSE')
    expect(av).toContain('24')
    expect(av).toContain('--start 600 --end 690')
    const seek = page.get('#doc-localSeek').text()
    expect(seek).toContain('read_local_frames')
    expect(seek).toContain('function_call_output')
    expect(seek).toMatch(/分别计费|billed separately/)
    expect(seek).toMatch(/非流式|non-streaming/)
    const hosted = page.get('#doc-hosted').text()
    expect(hosted).toContain('has_audio')
    expect(hosted).toContain('modalities')
    expect(hosted).toContain('frames')
    expect(hosted).toContain('"stream": False')
    expect(hosted).toContain('requests.delete')
    expect(page.get('#doc-listen code').text()).toContain('data:audio/wav;base64,')
  })
})
