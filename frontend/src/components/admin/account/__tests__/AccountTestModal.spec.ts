import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AccountTestModal from '../AccountTestModal.vue'
import zh from '@/i18n/locales/zh/admin/accounts'
import en from '@/i18n/locales/en/admin/accounts'

const { getAvailableModels, copyToClipboard } = vi.hoisted(() => ({
  getAvailableModels: vi.fn(),
  copyToClipboard: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      getAvailableModels
    }
  }
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  const messages: Record<string, string> = {
    'admin.accounts.imagePromptDefault': 'Generate a cute orange cat astronaut sticker on a clean pastel background.'
  }
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string | number>) => {
        if (key === 'admin.accounts.imageReceived' && params?.count) {
          return `received-${params.count}`
        }
        if (key === 'admin.accounts.imagePreviewAlt' && params?.index) {
          return `test-image-${params.index}`
        }
        return messages[key] || key
      }
    })
  }
})

function createStreamResponse(lines: string[]) {
  const encoder = new TextEncoder()
  const chunks = lines.map((line) => encoder.encode(line))
  let index = 0

  return {
    ok: true,
    body: {
      getReader: () => ({
        read: vi.fn().mockImplementation(async () => {
          if (index < chunks.length) {
            return { done: false, value: chunks[index++] }
          }
          return { done: true, value: undefined }
        })
      })
    }
  } as Response
}

function mountModal(account: Record<string, unknown> = {
  id: 42,
  name: 'Gemini Image Test',
  platform: 'gemini',
  type: 'apikey',
  status: 'active'
}) {
  return mount(AccountTestModal, {
    props: {
      show: false,
      account
    } as any,
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: { template: '<div class="select-stub"></div>' },
        TextArea: {
          props: ['modelValue'],
          emits: ['update:modelValue'],
          template: '<textarea class="textarea-stub" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />'
        },
        Icon: true
      }
    }
  })
}

describe('AccountTestModal', () => {
  beforeEach(() => {
    getAvailableModels.mockResolvedValue([
      { id: 'gemini-2.0-flash', display_name: 'Gemini 2.0 Flash' },
      { id: 'gemini-2.5-flash-image', display_name: 'Gemini 2.5 Flash Image' },
      { id: 'gemini-3.1-flash-image', display_name: 'Gemini 3.1 Flash Image' }
    ])
    copyToClipboard.mockReset()
    Object.defineProperty(globalThis, 'localStorage', {
      value: {
        getItem: vi.fn((key: string) => (key === 'auth_token' ? 'test-token' : null)),
        setItem: vi.fn(),
        removeItem: vi.fn(),
        clear: vi.fn()
      },
      configurable: true
    })
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"gemini-2.5-flash-image"}\n',
        'data: {"type":"image","image_url":"data:image/png;base64,QUJD","mime_type":"image/png"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('gemini 图片模型测试会携带提示词并渲染图片预览', async () => {
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()

    const promptInput = wrapper.find('textarea.textarea-stub')
    expect(promptInput.exists()).toBe(true)
    await promptInput.setValue('draw a tiny orange cat astronaut')

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'gemini-3.1-flash-image',
      prompt: 'draw a tiny orange cat astronaut'
    })

    const preview = wrapper.find('img[alt="test-image-1"]')
    expect(preview.exists()).toBe(true)
    expect(preview.attributes('src')).toBe('data:image/png;base64,QUJD')
  })

  it('grok 账号测试默认选择 Grok 模型', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'grok-4.3', display_name: 'Grok 4.3' },
      { id: 'grok-build-0.1', display_name: 'Grok Build 0.1' }
    ])
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"grok-4.3"}\n',
        'data: {"type":"content","text":"ok"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any

    const wrapper = mountModal({
      id: 13,
      name: 'Grok Account',
      platform: 'grok',
      type: 'oauth',
      status: 'active'
    })
    await wrapper.setProps({ show: true })
    await flushPromises()

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'grok-4.3',
      prompt: '',
      mode: 'text'
    })
  })

  it('仅为 OpenAI API Key 提供独立媒体探测，并显示上次样例验证结果', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'public', display_name: 'Public' }])
    const account = {
      id: 42, name: 'Media', platform: 'openai', type: 'apikey', status: 'active',
      extra: { openai_media_probe_hosted_video: { success: false, model: 'gpt-6.3-astra', checked_at: '2026-12-19T13:00:00Z' } }
    }
    const wrapper = mountModal(account)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.openAITestModeOptions.map((option: { value: string }) => option.value)).toEqual([
      'default', 'compact', 'media_audio', 'media_audio_file', 'media_client_video', 'media_hosted_video', 'media_hosted_stream',
      'media_local_av', 'media_local_seek'
    ])
    vm.testMode = 'media_hosted_video'
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbeHint')
    expect(wrapper.text()).toContain('gpt-6.3-astra')
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbeFailed')
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse([
      'data: {"type":"test_start","model":"other-model"}\n',
      'data: {"type":"media_probe","code":"hosted_video","data":{"success":true,"model":"other-model","checked_at":"2026-12-20T14:00:00Z"}}\n',
      'data: {"type":"test_complete","success":true}\n'
    ]))
    await vm.startTest()
    await flushPromises()
    expect(JSON.parse(vi.mocked(global.fetch).mock.calls[0][1]!.body as string)).toEqual({
      model_id: 'public', prompt: '', mode: 'media_hosted_video'
    })
    expect(wrapper.text()).not.toContain('admin.accounts.sendingTestMessage')
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbeRunning')
    expect(wrapper.text()).toContain('other-model')
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbePassed')
    expect(wrapper.find('time').attributes('datetime')).toBe('2026-12-20T14:00:00Z')
    vm.testMode = 'media_client_video'
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbeClientHint')
    expect(wrapper.find('time').exists()).toBe(false)
    expect(vm.status).toBe('idle')
    expect(vm.outputLines).toHaveLength(0)
    vm.status = 'success'
    vm.selectedModelId = 'another'
    await flushPromises()
    expect(vm.status).toBe('idle')
    await wrapper.setProps({ account: { ...account, type: 'oauth' } as any })
    expect(vm.openAITestModeOptions).toHaveLength(2)
  })

  it.each([
    ['local_av', 'mediaProbeLocalAVHint'],
    ['local_seek', 'mediaProbeLocalSeekHint']
  ])('探测 %s 时显示独立提示，结果不启用账号能力', async (mode, hint) => {
    getAvailableModels.mockResolvedValue([{ id: 'public', display_name: 'Public' }])
    const account = {
      id: 42, name: 'Media', platform: 'openai', type: 'apikey', status: 'active',
      extra: { openai_media_capabilities: { 'gpt-6.3-astra': { audio: true } } }
    }
    const wrapper = mountModal(account)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.testMode = 'media_' + mode
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.openai.' + hint)
    expect(wrapper.text()).not.toContain('admin.accounts.openai.mediaProbeClientHint')
    expect(vm.testModeSummary).toBe('admin.accounts.openai.mediaFlags.' + mode)
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse([
      'data: {"type":"test_start","model":"gpt-6.3-astra"}\n',
      `data: {"type":"media_probe","code":"${mode}","data":{"success":true,"model":"gpt-6.3-astra","checked_at":"2026-12-20T14:00:00Z"}}\n`,
      'data: {"type":"test_complete","success":true}\n'
    ]))
    await vm.startTest()
    await flushPromises()
    expect(global.fetch).toHaveBeenCalledTimes(1)
    expect(JSON.parse(vi.mocked(global.fetch).mock.calls[0][1]!.body as string)).toEqual({
      model_id: 'public', prompt: '', mode: 'media_' + mode
    })
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbePassed')
    expect(account.extra.openai_media_capabilities).toEqual({ 'gpt-6.3-astra': { audio: true } })
    vm.testMode = 'media_client_video'
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaProbeClientHint')
    expect(wrapper.text()).not.toContain('admin.accounts.openai.' + hint)
    expect(wrapper.find('time').exists()).toBe(false)
  })

  it('explains both billed rounds of the function probe in each locale', () => {
    expect(zh.accounts.openai.mediaProbeLocalSeekHint).toMatch(/两轮.*用量/)
    expect(en.accounts.openai.mediaProbeLocalSeekHint).toMatch(/two .*requests.*usage/i)
    expect(zh.accounts.openai.mediaProbeHint).not.toContain('一次请求')
    expect(en.accounts.openai.mediaProbeHint).not.toContain('one request')
  })

  it('OpenAI Compact 探测会携带 compact 测试模式', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'gpt-5.4', display_name: 'GPT-5.4' }
    ])
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any

    const wrapper = mountModal({
      id: 42,
      name: 'OpenAI OAuth',
      platform: 'openai',
      type: 'oauth',
      status: 'active'
    })
    await wrapper.setProps({ show: true })
    await flushPromises()

    ;(wrapper.vm as any).selectedModelId = 'gpt-5.4'
    ;(wrapper.vm as any).testMode = 'compact'
    await (wrapper.vm as any).startTest()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toMatchObject({
      model_id: 'gpt-5.4',
      prompt: '',
      mode: 'compact'
    })
  })
})
