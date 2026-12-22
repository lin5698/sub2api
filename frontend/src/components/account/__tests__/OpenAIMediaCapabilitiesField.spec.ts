import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import OpenAIMediaCapabilitiesField from '../OpenAIMediaCapabilitiesField.vue'
import type { MediaCapabilities } from '@/api/modelPlaza'

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

describe('media capability rules', () => {
  it('isolates upstream models and never leaves orphaned streaming permission', async () => {
    const existing = { second: { audio: true } }
    const wrapper = mount(OpenAIMediaCapabilitiesField, { props: {
      modelValue: existing,
      'onUpdate:modelValue': (next: Record<string, MediaCapabilities>) => wrapper.setProps({ modelValue: next })
    } })
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    const hosted = wrapper.get('[name="hosted_video"]')
    const streaming = wrapper.get('[name="hosted_stream"]')
    expect(streaming.attributes('disabled')).toBeDefined()
    await hosted.setValue(true)
    await streaming.setValue(true)
    expect(wrapper.props('modelValue')['gpt-6.3-astra'].hosted_stream).toBe(true)
    await hosted.setValue(false)
    expect(wrapper.props('modelValue')['gpt-6.3-astra'].hosted_stream).toBe(false)
    await wrapper.findAll('button').at(-1)!.trigger('click')
    expect(wrapper.props('modelValue')).toEqual(existing)
    expect(existing).toEqual({ second: { audio: true } })
  })
})
