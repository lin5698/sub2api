import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import OpenAIMediaCapabilitiesField from '../OpenAIMediaCapabilitiesField.vue'
import type { MediaCapabilities } from '@/api/modelPlaza'

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

describe('media capability rules', () => {
  it('does not silently activate orphaned local flags when enabling audio on an imported account', async () => {
    const wrapper = mount(OpenAIMediaCapabilitiesField, { props: {
      modelValue: { 'gpt-6.3-astra': { local_av: true, local_seek: true } }
    } })
    expect(wrapper.get<HTMLInputElement>('[name="local_av"]').element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('[name="local_seek"]').element.checked).toBe(false)
    await wrapper.get('[name="audio"]').setValue(true)
    expect(wrapper.emitted('update:modelValue')?.[0][0]).toMatchObject({
      'gpt-6.3-astra': { audio: true, local_av: false, local_seek: false }
    })
  })

  it('requires inline audio on the same model for either independent local mode', async () => {
    const existing = { second: { audio: true, local_seek: true } }
    const wrapper = mount(OpenAIMediaCapabilitiesField, { props: {
      modelValue: existing,
      'onUpdate:modelValue': (next: Record<string, MediaCapabilities>) => wrapper.setProps({ modelValue: next })
    } })
    const audio = wrapper.get('[name="audio"]')
    const av = wrapper.get<HTMLInputElement>('[name="local_av"]')
    const seek = wrapper.get<HTMLInputElement>('[name="local_seek"]')
    expect(wrapper.text()).toContain('admin.accounts.openai.mediaLocalHint')
    await wrapper.get('[name="audio_file"]').setValue(true)
    await wrapper.get('[name="client_video"]').setValue(true)
    expect(av.element.disabled).toBe(true)
    expect(seek.element.disabled).toBe(true)
    await audio.setValue(true)
    expect(av.element.disabled).toBe(false)
    expect(seek.element.disabled).toBe(false)
    await seek.setValue(true)
    expect(av.element.checked).toBe(false)
    await av.setValue(true)
    await seek.setValue(false)
    expect(av.element.checked).toBe(true)
    await seek.setValue(true)
    const astra = () => wrapper.props('modelValue')['gpt-6.3-astra']
    expect(astra()).toMatchObject({ audio: true, local_av: true, local_seek: true })
    await audio.setValue(false)
    expect(astra()).toMatchObject({ audio: false, local_av: false, local_seek: false, audio_file: true, client_video: true })
    expect(wrapper.props('modelValue').second).toEqual({ audio: true, local_seek: true })
    await audio.setValue(true)
    expect(av.element.checked).toBe(false)
    expect(seek.element.checked).toBe(false)
  })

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
