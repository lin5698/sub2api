import { afterAll, afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { isClassic, setClassic } from '@/composables/useInterface'
import { choose, manual, theme } from '@/composables/useScene'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import ScenePicker from '../ScenePicker.vue'

vi.hoisted(() => vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true))
afterAll(() => vi.unstubAllGlobals())
enableAutoUnmount(afterEach)
afterEach(() => {
  setClassic(false)
  choose('blue')
  localStorage.removeItem('sub2.home.scene')
})

function render(locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
  const wrapper = mount(ScenePicker, { global: { plugins: [i18n] } })
  Object.defineProperty(wrapper.get('dialog').element, 'close', { value: vi.fn() })
  return wrapper
}

describe('ScenePicker', () => {
  it.each([['zh', '事件视界'], ['en', 'Event horizon']])('renders the CSS scenes and Lake Tahoe photos in %s', (locale, title) => {
    const wrapper = render(locale)
    expect(wrapper.findAll('.scene-card')).toHaveLength(5)
    for (const key of ['blue', 'sunset', 'horizon', 'tide']) {
      const option = wrapper.get('button[data-scene="' + key + '"]')
      expect(option.find('img').exists()).toBe(false)
      expect(option.find('.art-' + key).exists()).toBe(true)
    }
    expect(wrapper.get('[data-scene="horizon"]').text()).toBe(title)
    const photos = wrapper.findAll('[data-scene="lake"] .sc-strip img')
    expect(photos.map(img => img.attributes('src'))).toEqual([
      '/gateway/lake0.webp', '/gateway/lake1.webp', '/gateway/lake2.webp', '/gateway/lake3.webp', '/gateway/lake4.webp'
    ])
  })

  it('updates the tide preview, selected swatch and Lake Tahoe photo from the same clock', async () => {
    const wrapper = render()
    const tide = wrapper.get('[data-scene="tide"]')
    await tide.trigger('click')
    const swatches = tide.findAll('.sc-strip > *')
    expect(swatches).toHaveLength(5)
    const slider = wrapper.get('.clock-range')
    for (const [index, minute] of [0, 390, 720, 1080, 1200].entries()) {
      await slider.setValue(String(minute))
      expect(tide.get('.sc-cover .art-tide').classes()).toContain('tide-f' + index)
      expect(tide.findAll('.sc-strip .on')).toHaveLength(1)
      expect(swatches[index].classes()).toEqual(expect.arrayContaining(['tide-f' + index, 'on']))
      expect(wrapper.get('[data-scene="lake"] .sc-cover img').attributes('src')).toBe('/gateway/lake' + index + '.webp')
    }
    await wrapper.get('.follow-btn').trigger('click')
    expect(manual.value).toBeNull()
  })

  it('keeps the clock when returning from classic and lets Escape dismiss only this dialog', async () => {
    choose('tide')
    manual.value = 1080
    const wrapper = render()
    const dialog = wrapper.get('dialog')
    expect(dialog.attributes('aria-label')).toBe(zh.portal.theme)
    const onEscape = vi.fn()
    const host = dialog.element.parentElement!
    host.addEventListener('keydown', onEscape)
    const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
    dialog.element.dispatchEvent(escape)
    expect(onEscape).not.toHaveBeenCalled()
    expect(escape.defaultPrevented).toBe(false)
    host.removeEventListener('keydown', onEscape)
    const classic = wrapper.get('[data-interface="classic"]')
    await classic.trigger('click')
    expect(classic.attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('.clock-range').exists()).toBe(false)
    expect(wrapper.find('.scene-card[aria-pressed="true"]').exists()).toBe(false)
    await wrapper.get('[data-scene="tide"]').trigger('click')
    expect(isClassic.value).toBe(false)
    expect(wrapper.get('.clock-range').attributes('aria-valuetext')).toBe('18:00')
    await wrapper.get('[data-scene="horizon"]').trigger('click')
    expect(theme.value).toBe('horizon')
    expect(wrapper.get('[data-scene="horizon"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('.clock-range').exists()).toBe(false)
  })
})
