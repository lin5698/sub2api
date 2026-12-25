import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { computed, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import type { ModelPlazaResponse, PlazaComparison, PlazaModel } from '@/api/modelPlaza'
import * as comparisonApi from '../usePlazaComparison'
import PlazaModelCard from '../PlazaModelCard.vue'
import ModelPlazaContent from '../ModelPlazaContent.vue'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ isAuthenticated: true }),
}))

const copy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copied: false, copyToClipboard: copy }),
}))
beforeEach(() => setActivePinia(createPinia()))

const response: ModelPlazaResponse = {
  description: '',
  groups: [
    {
      id: 1,
      name: 'Standard',
      description: '',
      platform: 'openai',
      subscription_type: 'standard',
      rate_multiplier: 1,
      peak_rate_enabled: false,
      peak_start: '',
      peak_end: '',
      peak_rate_multiplier: 1,
      is_exclusive: false,
      image_rate_independent: false,
      image_rate_multiplier: 1,
      video_rate_independent: false,
      video_rate_multiplier: 1,
      long_context_pricing_enabled: false,
      models: [],
    },
  ],
}

function mountContent(data = response, embedded = false) {
  return mount(ModelPlazaContent, {
    props: { response: data, loading: false, error: false, embedded },
    global: {
      stubs: {
        teleport: true,
        RouterLink: true,
        Icon: true,
      },
    },
  })
}

describe('ModelPlazaContent source price note', () => {
  it('explains that the table shows source-currency prices, not the Credit balance', () => {
    const wrapper = mountContent()

    expect(wrapper.get('[data-testid="model-plaza-source-price-note"]').text()).toBe(
      'modelPlaza.sourcePriceNote',
    )
  })
})

describe('ModelPlazaContent model cards', () => {
  const group = response.groups[0]
  const model: PlazaModel = {
    name: 'shared-model', platform: 'openai', official_pricing: null,
    pricing: {
      billing_mode: 'token', input_price: 0.000003, output_price: 0.000015,
      cache_write_price: null, cache_read_price: null, image_input_price: null,
      image_output_price: null, per_request_price: null, intervals: [],
    },
  }

  const standard = { ...group, models: [{ ...model, pricing: { ...model.pricing!, input_price: 1e-6 } }] }
  const personal = {
    ...group, id: 2, name: 'Personal', rate_multiplier: 2, user_rate_multiplier: 0.4, is_exclusive: true,
    models: [model]
  }
  const composite = {
    ...group, id: 3, name: 'Mixed', platform: 'composite',
    models: [model, { ...model, platform: 'gemini' }, { ...model, name: 'unrelated' }]
  }
  const catalogue = { description: '', groups: [standard, composite, personal] }

  it.each([
    ['currency', 'CNY', 0.4, false, 'modelPlaza.pricesChanged'],
    ['rate', 'USD', 0, false, 'modelPlaza.pricesChanged'],
    ['failed personal rates', 'CNY', 0, true, 'modelPlaza.userRatesUnavailable'],
    ['same currency and personal rate', 'USD', 0.4, false, null],
  ] as const)('checks catalogue against the estimate response: %s', async (_, currency, rate, fallback, warning) => {
    const retryComparison = vi.fn()
    const comparison = computed<PlazaComparison>(() => ({
      access: 'ready', monitor: 'idle', estimates: 'ready', available: new Set([1, 2]), metrics: new Map(),
      quotes: new Map([1, 2].map(id => [id, {
        group_id: id, price_per_million: 0.12345, currency: id === 2 ? currency : 'USD',
        rate_multiplier: id === 2 ? rate : 1, change_percent: null, full_window: true, as_of: '', hours: []
      }]))
    }))
    const spy = vi.spyOn(comparisonApi, 'usePlazaComparison').mockReturnValueOnce({ comparison, retry: retryComparison })
    const wrapper = mountContent({ ...response, groups: [standard, personal], user_rates_unavailable: fallback })
    spy.mockRestore()
    await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
    const dialog = wrapper.get('[role="dialog"]')
    if (warning) {
      expect(dialog.findAll('[role="alert"]')).toHaveLength(1)
      const notice = dialog.get('[role="alert"]')
      expect(notice.text()).toContain(warning)
      expect(dialog.text()).not.toContain('0.12345')
      expect(dialog.text()).not.toContain('modelPlaza.compare.estimate')
      await notice.get('button').trigger('click')
      expect(wrapper.emitted('retry')).toHaveLength(1)
      expect(retryComparison).not.toHaveBeenCalled()
    } else {
      expect(dialog.find('[role="alert"]').exists()).toBe(false)
      expect(dialog.text()).toContain('$0.12345')
    }
    wrapper.unmount()
  })

  it('labels fallback group rates in the catalogue and dialog until a catalogue retry succeeds', async () => {
    const wrapper = mountContent({ ...response, groups: [standard], user_rates_unavailable: true })
    const notice = wrapper.get('[role="alert"]')
    expect(notice.text()).toContain('modelPlaza.userRatesUnavailable')
    await notice.get('button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    await wrapper.get('button[aria-haspopup="dialog"]').trigger('click')
    const dialogNotice = wrapper.get('[role="dialog"] [role="alert"]')
    expect(dialogNotice.text()).toContain('modelPlaza.userRatesUnavailable')
    await dialogNotice.get('button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(2)
    await wrapper.setProps({ response: catalogue })
    expect(wrapper.text()).not.toContain('modelPlaza.userRatesUnavailable')
    expect(wrapper.get('[role="dialog"]').text()).toContain('$1.20')
    wrapper.unmount()
  })

  it.each([true, false])('opens the same scoped comparison from the list without recursive links (embedded=%s)', async embedded => {
    const wrapper = mountContent(catalogue, embedded)
    expect(wrapper.findAll('article').find(c => c.text().includes('Personal'))?.text()).toContain('modelPlaza.compareGroups')
    await wrapper.get('button[aria-label="modelPlaza.list"]').trigger('click')
    const trigger = wrapper.get('tbody button[aria-haspopup="dialog"][aria-label$=" · OpenAI"]')
    await trigger.trigger('click')
    const dialog = wrapper.get('[role="dialog"]')
    expect(dialog.findAll('article').map(el => el.attributes('aria-label'))).toEqual(['Personal', 'Mixed', 'Standard'])
    expect(dialog.get('details summary').text()).toBe('modelPlaza.fullPrices')
    expect(dialog.get('details summary').attributes('tabindex')).toBe('0')
    expect(dialog.find('button[aria-haspopup="dialog"]').exists()).toBe(false)
    expect(dialog.text()).not.toContain('unrelated')
    wrapper.unmount()
  })

  it.each(['local_av', 'local_seek'] as const)('counts %s as video without requiring native client video', (mode) => {
    const local = { ...standard, models: [{ ...model, media_capabilities: { audio: true, [mode]: true } }] }
    const wrapper = mountContent({ ...catalogue, groups: [personal, local] })
    expect(wrapper.get('article').text()).toContain('portal.understand')
    expect(wrapper.get('article').text()).not.toContain('modelPlaza.audioUnderstanding')
    wrapper.unmount()
  })

  it('distinguishes audio and video capabilities across visible groups', async () => {
    const audio = { ...standard, models: [{ ...model, media_capabilities: { audio_file: true } }] }
    const video = { ...personal, models: [{ ...model, media_capabilities: { client_video: true } }] }
    const wrapper = mountContent({ ...catalogue, groups: [personal, audio] })
    expect(wrapper.get('article').text()).toContain('modelPlaza.audioUnderstanding')
    await wrapper.setProps({ response: { ...catalogue, groups: [video, audio] } })
    expect(wrapper.get('article').text()).toContain('portal.understand')
    await wrapper.setProps({ response: { ...catalogue, groups: [video] } })
    expect(wrapper.get('article').text()).toContain('modelPlaza.videoUnderstanding')
    await wrapper.setProps({ response: { ...catalogue, groups: [personal] } })
    expect(wrapper.get('article').text()).not.toContain('Understanding')
    expect(wrapper.get('article').text()).not.toContain('portal.understand')
    wrapper.unmount()
  })

  it('merges platform/name pairs, keeps a single quote and scopes live details to the current response', async () => {
    const wrapper = mountContent(catalogue)
    const cards = wrapper.findAll('article')
    expect(cards).toHaveLength(3)
    const card = cards.find(item => item.text().includes('Personal'))!
    // Standard 的输入单价更低，但预览的所有字段必须来自同一首选分组。
    expect(card.text()).toContain('$1.20')
    expect(card.text()).toContain('$6.00')
    expect(card.text()).not.toContain('$1.00')
    await card.get('button[aria-haspopup="dialog"]').trigger('click')
    const dialog = wrapper.get('[role="dialog"]')
    expect(dialog.findAll('section')).toHaveLength(3)
    expect(dialog.findAll('section')[0].text()).toContain('Personal')
    expect(dialog.findAll('section').map(section => section.attributes('aria-label'))).toEqual(['Personal', 'Mixed', 'Standard'])
    expect(dialog.text()).toContain('$1.00')
    expect(dialog.text()).not.toContain('unrelated')
    expect(dialog.text()).not.toContain('Gemini')
    await wrapper.setProps({ response: { ...catalogue, groups: [standard] } })
    expect(wrapper.text()).not.toContain('Personal')
    await wrapper.setProps({ response: { ...catalogue, groups: [] } })
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('modelPlaza.empty')
  })

  it.each([true, false])('filters concrete platforms inside composite groups and keeps state across views (embedded=%s)', async (embedded) => {
    const wrapper = mountContent(catalogue, embedded)
    expect(wrapper.get('h1').text()).toBe('modelPlaza.title')
    expect(wrapper.get('h1').classes().includes('sr-only')).toBe(embedded)
    const search = wrapper.get('input[type="search"]')
    const chips = (index: number) => wrapper.findAll('fieldset')[index].findAll('button')
    await search.setValue('  ShArEd ')
    await chips(0).find(b => b.text() === 'Gemini')!.trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect(wrapper.get('article').text()).toContain('Mixed')
    expect(chips(1).find(b => b.text().includes('Personal'))!.attributes('disabled')).toBeDefined()
    await chips(1).find(b => b.text().includes('Mixed'))!.trigger('click')
    await chips(2).find(b => b.text() === '1×')!.trigger('click')
    await wrapper.get('button[aria-label="modelPlaza.list"]').trigger('click')
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(wrapper.get('tbody tr').text()).toContain('Gemini')
    await wrapper.get('button[aria-label="modelPlaza.cards"]').trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect((search.element as HTMLInputElement).value).toBe('  ShArEd ')
    await search.setValue('does-not-exist')
    expect(wrapper.text()).toContain('modelPlaza.noSearchResult')
    await wrapper.get('aside button').trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(3)
    await chips(2).find(b => b.text() === '0.4×')!.trigger('click')
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect(wrapper.get('article').text()).toContain('Personal')
  })

  it('exposes filter visibility and sorts merged entries by number of matching groups', async () => {
    const first = { ...standard, models: [...standard.models, { ...model, name: 'alpha' }] }
    const wrapper = mountContent({ ...catalogue, groups: [first, personal] })
    const toggle = wrapper.get('button[aria-controls]')
    expect(toggle.attributes('aria-controls')).toBe(wrapper.get('aside').attributes('id'))
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('article h3').text()).toBe('alpha')
    await wrapper.get('select[aria-label="modelPlaza.sort"]').setValue('groups')
    expect(wrapper.get('article h3').text()).toBe('shared-model')
  })

  it('keeps keyboard focus inside the teleported details dialog and restores the trigger on Escape', async () => {
    const wrapper = mount(ModelPlazaContent, {
      attachTo: document.body,
      props: { response: catalogue, loading: false }
    })
    const opener = wrapper.get<HTMLButtonElement>('button[aria-haspopup="dialog"]')
    opener.element.focus()
    await opener.trigger('click')
    await nextTick()
    const buttons = document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')
    expect(buttons.length).toBeGreaterThan(1)
    const close = buttons[0]
    const lastCopy = buttons[buttons.length - 1]
    expect(document.activeElement).toBe(close)
    for (const shiftKey of [true, false]) {
      const tab = new KeyboardEvent('keydown', { key: 'Tab', shiftKey, cancelable: true })
      document.dispatchEvent(tab)
      expect(tab.defaultPrevented).toBe(true)
      expect(document.activeElement).toBe(shiftKey ? lastCopy : close)
    }
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(document.activeElement).toBe(opener.element)
  })

  it('keeps explicit zero-priced image tiers distinct from missing prices and the group rate', async () => {
    const image: PlazaModel = {
      ...model,
      pricing: {
        ...model.pricing!, billing_mode: 'image', per_request_price: null, image_output_price: 9e-6,
        intervals: [0, 0.04].map((per_request_price, index) => ({
          min_tokens: 0, max_tokens: null, tier_label: `${index + 1}K`, per_request_price,
          input_price: null, output_price: null, cache_read_price: null, cache_write_price: null
        }))
      }
    }
    const wrapper = mountContent({ ...catalogue, groups: [{
      ...personal, models: [image], image_rate_independent: true, image_rate_multiplier: 0.5
    }] })
    const card = wrapper.get('article')
    expect(card.text()).toContain('$0.00')
    expect(card.text()).toContain('modelPlaza.table.perUnitImage')
    expect(card.text()).not.toContain('modelPlaza.detail.noPricing')
    await card.get('button[aria-haspopup="dialog"]').trigger('click')
    expect(wrapper.get('[role="dialog"]').text()).toContain('$0.02')
  })

  it('searches by group and platform, and copies the name without opening details', async () => {
    const wrapper = mountContent(catalogue)
    const search = wrapper.get('input[type="search"]')
    await search.setValue(' StAndArd ')
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect(wrapper.get('article').text()).toContain('$1.00')
    await search.setValue('GEMINI')
    expect(wrapper.findAll('article')).toHaveLength(1)
    await wrapper.get('button[aria-label="modelPlaza.copy"]').trigger('click')
    expect(copy).toHaveBeenCalledWith('shared-model')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  })

  it('uses the first resolved tier at the standard time, with separate official and timed prices in details', async () => {
    const tier = { input_price: null, output_price: null, cache_write_price: null, cache_read_price: null, per_request_price: null }
    const priced: PlazaModel = {
      ...model,
      time_pricing: { timezone: 'Asia/Shanghai', periods: [{ start_time: '01:00', end_time: '08:00', multiplier: 0.5 }] },
      official_pricing: { ...tier, input_price: 9e-6 },
      pricing: {
        ...model.pricing!, currency: 'CNY', intervals: [
          { ...tier, min_tokens: 200000, max_tokens: null, input_multiplier: 3 },
          { ...tier, min_tokens: 0, max_tokens: 200000, input_multiplier: 2 }
        ]
      }
    }
    const wrapper = mountContent({ ...catalogue, groups: [{ ...personal, models: [priced] }] })
    const card = wrapper.get('article')
    expect(card.text()).toContain('≤200K')
    expect(card.text()).toContain('¥2.40')
    expect(card.text()).toContain('modelPlaza.standard')
    await card.get('button[aria-haspopup="dialog"]').trigger('click')
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('¥3.60')
    expect(rows[1].text()).toContain('01:00–08:00')
    expect(rows[1].text()).toContain('¥1.20')
    expect(rows[1].text()).toContain('¥1.80')
    expect(rows[1].text()).toContain('$9.00')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  })

  it('does not display a missing price as free', () => {
    const wrapper = mountContent({ description: '', groups: [{ ...group, models: [{ ...model, pricing: null }] }] })
    const card = wrapper.get('article')
    expect(card.text()).toContain('modelPlaza.detail.noPricing')
    expect(card.text()).not.toContain('$0')
  })

  it('shows a cache-write-only quote as a configured price', () => {
    const pricing = { ...model.pricing!, input_price: null, output_price: null, cache_write_price: 0.000002 }
    const wrapper = mountContent({ description: '', groups: [{ ...group, models: [{ ...model, pricing }] }] })
    const card = wrapper.get('article')
    expect(card.text()).toContain('modelPlaza.cacheWrite')
    expect(card.text()).toContain('$2.00')
  })

  it.each([false, true])('shows a 12h-only quote on the card and in the dialog (tiers=%s)', async (tiers) => {
    const pricing = {
      ...model.pricing!, input_price: null, output_price: null,
      cache_write_12h_price: tiers ? null : 8e-6,
      intervals: tiers ? [{
        min_tokens: 0, max_tokens: null, input_price: null, output_price: null, cache_write_price: null,
        cache_read_price: null, cache_write_12h_price: 8e-6, per_request_price: null
      }] : []
    }
    const wrapper = mountContent({ description: '', groups: [{ ...personal, models: [{ ...model, pricing }] }] })
    const card = wrapper.get('article')
    expect(card.text()).toContain('availableChannels.pricing.cacheWrite12hPrice')
    expect(card.text()).toContain('$3.20')
    expect(card.text()).not.toContain('modelPlaza.detail.noPricing')
    await card.get('button[aria-haspopup="dialog"]').trigger('click')
    expect(wrapper.get('[role="dialog"]').text()).toContain('(12h $3.20)')
  })

  it('identifies the 30m short price on an OpenAI card with a separate 12h quote', () => {
    const pricing = { ...model.pricing!, cache_write_price: 2e-6, cache_write_12h_price: 6e-6 }
    const wrapper = mountContent({ description: '', groups: [{ ...group, models: [{ ...model, pricing }] }] })
    expect(wrapper.get('article').text()).toContain('modelPlaza.cacheWrite30m')
    expect(wrapper.get('article').text()).toContain('$2.00')
  })

  it('uses the independent video rate instead of the user rate and quotes seconds', () => {
    const wrapper = mountContent({ description: '', groups: [{
      ...group, user_rate_multiplier: 0.4, video_rate_independent: true, video_rate_multiplier: 0.25,
      models: [{ ...model, pricing: { ...model.pricing!, billing_mode: 'video', per_request_price: 0.24 } }],
    }] })
    const card = wrapper.get('article')
    expect(card.text()).toContain('$0.06')
    expect(card.text()).toContain('availableChannels.pricing.unitPerSecond')
    expect(card.text()).toContain('0.25×')
  })
})

describe('ModelPlazaContent model cards', () => {
  const group = response.groups[0]
  const model: PlazaModel = {
    name: 'shared-model', platform: 'openai', official_pricing: null,
    pricing: {
      billing_mode: 'token', input_price: 0.000003, output_price: 0.000015,
      cache_write_price: null, cache_read_price: null, image_input_price: null,
      image_output_price: null, per_request_price: null, intervals: [],
    },
  }

  it('merges only identical platform/name pairs and previews the first matching group by user rate', async () => {
    const wrapper = mountContent({ description: '', groups: [
      { ...group, models: [model, { ...model, platform: 'gemini' }] },
      { ...group, id: 2, name: 'Personal', rate_multiplier: 2, user_rate_multiplier: 0.4, models: [model] },
    ] })
    const cards = wrapper.findAllComponents(PlazaModelCard)
    expect(cards).toHaveLength(2)
    expect(cards[0].props('groups').map(g => g.id)).toEqual([2, 1])
    expect(cards[0].props('groups')[1].models).toEqual([model])
    expect(cards[0].text()).toContain('$1.20')
    expect(cards[0].text()).toContain('$6.00')
    const search = wrapper.get('input[type="search"]')
    await search.setValue('  StAndard ')
    expect(wrapper.getComponent(PlazaModelCard).props('groups')).toHaveLength(1)
    expect(wrapper.getComponent(PlazaModelCard).text()).toContain('$3.00')
    await search.setValue('unknown')
    expect(wrapper.text()).toContain('modelPlaza.noSearchResult')
    await wrapper.get('button.text-signal').trigger('click')
    expect(wrapper.findAllComponents(PlazaModelCard)).toHaveLength(2)
    wrapper.unmount()
  })

  it('does not display a missing price as free', () => {
    const wrapper = mountContent({ description: '', groups: [{ ...group, models: [{ ...model, pricing: null }] }] })
    const card = wrapper.getComponent(PlazaModelCard)
    expect(card.text()).toContain('modelPlaza.detail.noPricing')
    expect(card.text()).not.toContain('$0')
    wrapper.unmount()
  })

  it('shows a cache-write-only quote as a configured price', () => {
    const pricing = { ...model.pricing!, input_price: null, output_price: null, cache_write_price: 0.000002 }
    const wrapper = mountContent({ description: '', groups: [{ ...group, models: [{ ...model, pricing }] }] })
    const card = wrapper.getComponent(PlazaModelCard)
    expect(card.text()).toContain('modelPlaza.cacheWrite')
    expect(card.text()).toContain('$2.00')
    wrapper.unmount()
  })

  it('uses the independent video rate instead of the user rate and quotes seconds', () => {
    const wrapper = mountContent({ description: '', groups: [{
      ...group, user_rate_multiplier: 0.4, video_rate_independent: true, video_rate_multiplier: 0.25,
      models: [{ ...model, pricing: { ...model.pricing!, billing_mode: 'video', per_request_price: 0.24 } }],
    }] })
    const card = wrapper.getComponent(PlazaModelCard)
    expect(card.text()).toContain('$0.06')
    expect(card.text()).toContain('availableChannels.pricing.unitPerSecond')
    expect(card.text()).toContain('0.25×')
    wrapper.unmount()
  })
  it('shows reference prices without a fake group or a charge multiplier when no groups are available', async () => {
    const wrapper = mountContent({ description: '', groups: [], reference_models: [
      { ...model, pricing: { ...model.pricing!, currency: 'CNY' } }
    ] })
    expect(wrapper.text()).toContain('¥3.00')
    expect(wrapper.text()).not.toContain('modelPlaza.details')
    await wrapper.get('input[type="search"]').setValue('unknown')
    expect(wrapper.text()).toContain('modelPlaza.noSearchResult')
    await wrapper.setProps({ error: true })
    await wrapper.get('[role="alert"] button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    wrapper.unmount()
  })

  it('quotes image tokens per million without labeling them as a per-image price', () => {
    const wrapper = mountContent({ description: '', groups: [], reference_models: [
      { ...model, pricing: { ...model.pricing!, input_price: null, output_price: null, image_output_price: 0.00003 } }
    ] })
    const card = wrapper.getComponent(PlazaModelCard).text()
    expect(card).toContain('$30.00')
    expect(card).toContain('modelPlaza.tokenUnit')
    expect(card).not.toContain('modelPlaza.detail.noPricing')
    expect(card).not.toContain('modelPlaza.table.perImage')
    wrapper.unmount()
  })

  it('filters a mixed group by its actual model platform and independent image rate', async () => {
    const image = { ...model, name: 'nano-banana-pro', platform: 'gemini', pricing: {
      ...model.pricing!, billing_mode: 'image' as const, per_request_price: 0.085,
    } }
    const wrapper = mountContent({ description: '', groups: [{ ...group, platform: 'composite',
      user_rate_multiplier: 0.4, image_rate_independent: true, image_rate_multiplier: 2, models: [model, image] }] })
    const bar = wrapper.getComponent({ name: 'PlazaFilterBar' })
    bar.vm.$emit('update:platform', 'gemini')
    bar.vm.$emit('update:rate', 2)
    await wrapper.vm.$nextTick()
    expect(wrapper.findAllComponents(PlazaModelCard)).toHaveLength(1)
    expect(wrapper.text()).toContain('nano-banana-pro')
    expect(wrapper.text()).toContain('$0.17')
    wrapper.unmount()
  })
})
