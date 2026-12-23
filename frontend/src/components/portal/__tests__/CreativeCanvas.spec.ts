import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import CreativeCanvas from '../CreativeCanvas.vue'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'

const { generate, refreshUser } = vi.hoisted(() => ({
  generate: vi.fn(),
  refreshUser: vi.fn()
}))
vi.mock('@/stores', () => ({
  useAuthStore: () => ({ user: { id: 1, balance: 0 }, refreshUser }),
  useAppStore: () => ({})
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('../projects', () => ({
  openProjects: async () => ({ list: async () => [], lastId: async () => undefined, save: async () => {}, close: () => {} })
}))
vi.mock('../generate', async (importOriginal) => ({
  ...await importOriginal<typeof import('../generate')>(),
  generateImage: generate
}))

const pricing = {
  group: { rate_multiplier: 1 } as ModelPlazaGroup,
  model: { name: 'image', pricing: { per_request_price: 1 } } as PlazaModel
}

describe('canvas direct image billing', () => {
  it.each([200, 429])('submits with a subscription and shows the gateway result (%s)', async (status) => {
    generate.mockReset()
    if (status === 200) generate.mockResolvedValue('data:image/png;base64,YWJj')
    else generate.mockRejectedValue(new Error('HTTP 429'))
    const wrapper = mount(CreativeCanvas, {
      props: { refreshDirect: async () => true, keyId: 1, apiKey: 'fixture', model: 'image', limit: 0, busy: false,
        platform: 'openai', batch: false, pricing, subscription: true },
      global: { stubs: ['RouterLink'] }
    })
    await flushPromises()
    await wrapper.get('textarea').setValue('Draw a lake')
    const submit = wrapper.get<HTMLButtonElement>('.action-bar button')
    expect(submit.element.disabled).toBe(false)
    await submit.trigger('click')
    await flushPromises()
    expect(generate).toHaveBeenCalledTimes(1)
    if (status === 429) expect(wrapper.text()).toContain('HTTP 429')
    else expect(wrapper.find('img[src="data:image/png;base64,YWJj"]').exists()).toBe(true)
    await wrapper.setProps({ subscription: false })
    await wrapper.get('textarea').setValue('Draw a mountain')
    expect(submit.element.disabled).toBe(true)
    expect(wrapper.text()).toContain('portal.insufficient')
    wrapper.unmount()
  })
})
