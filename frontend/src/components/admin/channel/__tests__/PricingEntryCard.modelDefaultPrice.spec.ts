import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PricingEntryCard from '../PricingEntryCard.vue'
import type { PricingFormEntry } from '../types'
import channelsAPI from '@/api/admin/channels'

vi.mock('@/api/admin/channels', () => ({
  default: { getModelDefaultPricing: vi.fn() },
}))

vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))

const getModelDefaultPricing = vi.mocked(channelsAPI.getModelDefaultPricing)

function createEntry(models: string[] = []): PricingFormEntry {
  return {
    models,
    billing_mode: 'token',
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_read_price: null,
    fast_multiplier: null,
    flex_multiplier: null,
    ultrafast_multiplier: null,
    reasoning_effort_multipliers: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: {
      timezone: 'Asia/Shanghai',
      weekdays_only: false,
      periods: [],
    },
  }
}

function addModels(entry: PricingFormEntry, models: string[]) {
  const wrapper = shallowMount(PricingEntryCard, { props: { entry } })
  wrapper.findComponent({ name: 'ModelTagInput' }).vm.$emit('update:models', models)
  // Mirror the parent's synchronous write-back of the model selection.
  void wrapper.setProps({ entry: wrapper.emitted('update')![0][0] as PricingFormEntry })
  return wrapper
}

const emittedEntries = (wrapper: ReturnType<typeof shallowMount>) =>
  (wrapper.emitted('update') ?? []).map(e => e[0] as PricingFormEntry)

describe('PricingEntryCard default price auto-fill', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getModelDefaultPricing.mockResolvedValue({ found: true, input_price: 3e-6, output_price: 15e-6 })
  })

  it('shows native CNY without freezing a manual price', async () => {
    getModelDefaultPricing.mockResolvedValue({ found: true, native_cny: true, currency: 'CNY', snapshot_ready: false,
      input_price: 1e-6, output_price: 4e-6, cache_read_price: 2e-8, cache_write_price: null })
    const wrapper = addModels({ ...createEntry(), fast_multiplier: 1.5 }, ['deepseek-flash-latest'])
    await flushPromises()
    const entry = emittedEntries(wrapper).at(-1)!
    expect(entry).toMatchObject({ input_price: null, cache_write_price: null, fast_multiplier: 1.5, nativePreview: { currency: 'CNY' } })
    await wrapper.setProps({ entry })
    expect(wrapper.text()).toContain('¥1')
    expect(wrapper.text()).toContain('¥4')
    expect(wrapper.text()).toContain('¥0.02')
  })

  it.each(['openai', 'anthropic'] as const)('shows writes billed once as input on %s', async platform => {
    getModelDefaultPricing.mockResolvedValue({ found: true, native_cny: true, native_source_kind: 'verified',
      currency: 'CNY', input_price: 2e-6, output_price: 8e-6, cache_read_price: 2e-7,
      cache_write_price: 2e-6, cache_write_as_input: true })
    const wrapper = addModels(createEntry(), ['MiniMax-M2'])
    await flushPromises()
    const entry = emittedEntries(wrapper).at(-1)!
    expect(entry).toMatchObject({ input_price: null, cache_write_price: null })
    await wrapper.setProps({ entry, platform })
    const text = wrapper.get('[role=status]').text()
    expect(text).toContain('cacheWriteAsInput')
    expect(text).toContain('inputPrice ¥2')
    expect(text).toContain('cacheReadPrice ¥0.2')
    expect(text).not.toMatch(/cacheWrite(5m|30m)Price|missingCacheWrite/)
  })

  it('shows native 5m and 1h writes on OpenAI without inventing image rates', async () => {
    getModelDefaultPricing.mockResolvedValue({ found: true, native_cny: true, native_source_kind: 'verified',
      currency: 'CNY', input_price: 5e-6, output_price: 20e-6, cache_write_price: 6e-6,
      cache_write_1h_price: 12e-6, image_input_price: 0, image_output_price: 0 })
    const wrapper = addModels(createEntry(), ['kimi-k3.1'])
    await flushPromises()
    await wrapper.setProps({ entry: emittedEntries(wrapper).at(-1)!, platform: 'openai' })
    const text = wrapper.get('[role=status]').text()
    expect(text).toContain('nativeSource.verified')
    expect(text).toContain('cacheWrite5mPrice ¥6')
    expect(text).toContain('cacheWrite1hPrice ¥12')
    expect(text).not.toContain('cacheWrite30mPrice')
    expect(text).not.toContain('imageInputPrice')
    expect(text).not.toContain('imageTokenPrice')
    expect(wrapper.find('[data-copy-rates]').exists()).toBe(false)
  })

  it('does not reuse an old model quote after replacing a tag in the same card', async () => {
    let finish!: (price: { found: true, input_price: number, output_price: number }) => void
    getModelDefaultPricing.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = addModels(createEntry(), ['first'])
    await flushPromises()
    wrapper.findComponent({ name: 'ModelTagInput' }).vm.$emit('update:models', ['second'])
    await wrapper.setProps({ entry: emittedEntries(wrapper).at(-1)! })
    await flushPromises()
    finish({ found: true, input_price: 99e-6, output_price: 100e-6 })
    await flushPromises()
    await wrapper.setProps({ entry: emittedEntries(wrapper).at(-1)! })
    expect(wrapper.get('[role=status]').text()).toContain('$3')
    expect(wrapper.text()).not.toContain('$99')
    expect(getModelDefaultPricing).toHaveBeenCalledTimes(2)
    expect(emittedEntries(wrapper).at(-1)?.models).toEqual(['second'])
  })

  it('discards a pending follow confirmation when a different model takes the same row', async () => {
    const entry = { ...createEntry(['first']), input_price: 4 }
    const wrapper = shallowMount(PricingEntryCard, { props: { entry } })
    await wrapper.get('[data-mode=auto]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-confirm-auto]').exists()).toBe(true)
    await wrapper.setProps({ entry: { ...entry, models: ['second'], image_output_price: 0 } })
    expect(wrapper.find('[data-confirm-auto]').exists()).toBe(false)
    expect(wrapper.find('[role=status]').exists()).toBe(false)
    expect(wrapper.get('[data-mode=auto]').attributes('disabled')).toBeDefined()
    expect(emittedEntries(wrapper)).toEqual([])
  })

  it('keeps a pending preview and applies it to the latest multiplier-only edit', async () => {
    let finish!: (price: { found: true, input_price: number, output_price: number }) => void
    getModelDefaultPricing.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = addModels(createEntry(), ['m4'])
    await flushPromises()
    await wrapper.setProps({ entry: { ...emittedEntries(wrapper)[0], fast_multiplier: 2 } })
    finish({ found: true, input_price: 5e-6, output_price: 20e-6 })
    await flushPromises()
    expect(emittedEntries(wrapper).at(-1)).toMatchObject({ fast_multiplier: 2, nativePreview: { input_price: 5e-6 } })
    expect(getModelDefaultPricing).toHaveBeenCalledOnce()
  })

  it.each(['missing', 'error'])('keeps the %s warning after refresh and a multiplier edit', async kind => {
    const wrapper = addModels(createEntry(), ['m4'])
    await flushPromises()
    await wrapper.setProps({ entry: emittedEntries(wrapper).at(-1)! })
    if (kind === 'missing') getModelDefaultPricing.mockResolvedValueOnce({ found: false })
    else getModelDefaultPricing.mockRejectedValueOnce(new Error('offline'))
    await wrapper.findAll('button').find(button => button.text().includes('refreshDefault'))!.trigger('click')
    await flushPromises()
    await wrapper.setProps({ entry: { ...emittedEntries(wrapper).at(-1)!, fast_multiplier: 2 } })
    expect(wrapper.find('[role=status]').exists()).toBe(false)
    expect(wrapper.get('[role=alert]').text()).toContain(kind === 'missing' ? 'autoPricingMissing' : 'autoPricingError')
    expect(emittedEntries(wrapper).at(-1)?.nativePreview).toBeUndefined()
    expect(getModelDefaultPricing).toHaveBeenCalledTimes(2)
  })

  it('does not fill timed entries or incomplete static prices', async () => {
    const entry = createEntry()
    entry.time_pricing.periods.push({ start_time: '08:00:00', end_time: '10:00:00', multiplier: 2 })
    addModels(entry, ['timed'])
    expect(getModelDefaultPricing).not.toHaveBeenCalled()
    getModelDefaultPricing.mockResolvedValue({ found: true, input_price: 1e-6 })
    const wrapper = addModels(createEntry(), ['partial'])
    await flushPromises()
    expect(emittedEntries(wrapper).at(-1)?.input_price).toBeNull()
    expect(wrapper.get('[role=alert]').text()).toContain('autoPricingMissing')
  })

  it.each(['manual', 'removed'] as const)('discards a late quote after a %s edit', async change => {
    let resolvePrice!: (price: { found: boolean, input_price: number, output_price: number }) => void
    getModelDefaultPricing.mockReturnValue(new Promise(resolve => { resolvePrice = resolve }))
    const wrapper = addModels(createEntry(), ['example-model'])
    await flushPromises()
    expect(getModelDefaultPricing).toHaveBeenCalledWith('example-model')
    const selected = emittedEntries(wrapper)[0]
    const entry = change === 'manual' ? { ...selected, input_price: '0' } : createEntry()
    // Queue the response and the parent edit in the same tick.
    resolvePrice({ found: true, input_price: 3e-6, output_price: 15e-6 })
    await wrapper.setProps({ entry })
    await flushPromises()
    expect(emittedEntries(wrapper)).toHaveLength(1)
  })

  it('previews USD without saving a manual override', async () => {
    const wrapper = addModels(createEntry(), ['claude-opus-4-8'])
    await flushPromises()

    expect(getModelDefaultPricing).toHaveBeenCalledTimes(1)
    expect(getModelDefaultPricing).toHaveBeenCalledWith('claude-opus-4-8')
    expect(emittedEntries(wrapper).at(-1)).toMatchObject({
      models: ['claude-opus-4-8'],
      input_price: null,
      output_price: null,
      nativePreview: { input_price: 3e-6, output_price: 15e-6 },
    })
  })

  it('only fixes a USD quote when explicitly copied and keeps service multipliers', async () => {
    const wrapper = addModels({ ...createEntry(), ultrafast_multiplier: 2 }, ['example'])
    await flushPromises()
    await wrapper.setProps({ entry: emittedEntries(wrapper).at(-1)! })
    await wrapper.get('[data-copy-rates]').trigger('click')
    expect(emittedEntries(wrapper).at(-1)).toMatchObject({
      pricingMode: 'manual', currency: 'USD', input_price: 3, output_price: 15, ultrafast_multiplier: 2,
    })
    expect(getModelDefaultPricing).toHaveBeenCalledTimes(1)
  })

  it('does not overwrite prices when appending a model to an entry that already has one', async () => {
    const entry = createEntry(['claude-opus-4-7'])
    const wrapper = addModels(entry, ['claude-opus-4-7', 'claude-opus-4-8'])
    await flushPromises()

    expect(getModelDefaultPricing).not.toHaveBeenCalled()
    expect(emittedEntries(wrapper).at(-1)).toMatchObject({
      models: ['claude-opus-4-7', 'claude-opus-4-8'],
    })
    for (const emitted of emittedEntries(wrapper)) {
      expect(emitted.input_price).toBeNull()
      expect(emitted.output_price).toBeNull()
      expect(emitted.cache_write_price).toBeNull()
      expect(emitted.cache_read_price).toBeNull()
    }
  })

  it('does not auto-fill a shared price when several models are added to an empty entry at once', async () => {
    const wrapper = addModels(createEntry(), ['claude-opus-4-7', 'claude-opus-4-8'])
    await flushPromises()

    expect(getModelDefaultPricing).not.toHaveBeenCalled()
    expect(emittedEntries(wrapper).at(-1)).toMatchObject({
      models: ['claude-opus-4-7', 'claude-opus-4-8'],
      input_price: null,
      output_price: null,
    })
  })

  it('keeps manual prices untouched when a model is appended', async () => {
    const entry = { ...createEntry(['claude-opus-4-7']), input_price: '1.5' }
    const wrapper = addModels(entry, ['claude-opus-4-7', 'claude-opus-4-8'])
    await flushPromises()

    expect(getModelDefaultPricing).not.toHaveBeenCalled()
    for (const emitted of emittedEntries(wrapper)) {
      expect(emitted.input_price).toBe('1.5')
    }
  })

  it('reviews a quote before clearing manual prices and preserves multipliers', async () => {
    const entry = { ...createEntry(['m4']), input_price: 0, output_price: 4, cache_read_price: 0.1,
      cache_write_12h_price: 5, ultrafast_multiplier: 2, reasoning_effort_multipliers: { high: 1.5 } }
    getModelDefaultPricing.mockResolvedValue({ found: true, native_cny: true, currency: 'CNY',
      pricing_source: 'catalog', input_price: 5e-6, output_price: 20e-6, cache_write_price: null })
    const wrapper = shallowMount(PricingEntryCard, { props: { entry } })
    expect(wrapper.get('[data-mode=manual]').attributes('aria-pressed')).toBe('true')
    expect(getModelDefaultPricing).not.toHaveBeenCalled()
    await wrapper.get('[data-mode=auto]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('¥5')
    expect(wrapper.text()).toContain('CNY')
    expect(wrapper.text()).toContain('missingCacheWrite')
    expect(emittedEntries(wrapper)).toEqual([])
    await wrapper.get('[data-confirm-auto]').trigger('click')
    const restored = emittedEntries(wrapper).at(-1)!
    expect(restored).toMatchObject({ models: ['m4'], currency: 'USD', input_price: null, output_price: null,
      cache_read_price: null, cache_write_12h_price: null, ultrafast_multiplier: 2, reasoning_effort_multipliers: { high: 1.5 } })
    await wrapper.setProps({ entry: restored })
    expect(wrapper.get('[data-mode=auto]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('.pricing-default-grid').exists()).toBe(false)
    await wrapper.get('[data-mode=manual]').trigger('click')
    await wrapper.setProps({ entry: emittedEntries(wrapper).at(-1)! })
    expect(wrapper.get<HTMLInputElement>('.pricing-default-grid input').element.value).toBe('')
    expect(getModelDefaultPricing).toHaveBeenCalledTimes(1)
  })

  it('keeps the original manual price when the default is missing', async () => {
    getModelDefaultPricing.mockResolvedValue({ found: false })
    const wrapper = shallowMount(PricingEntryCard, { props: { entry: { ...createEntry(['m4']), input_price: 0 } } })
    await wrapper.get('[data-mode=auto]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('autoPricingMissing')
    expect(wrapper.find('[data-confirm-auto]').exists()).toBe(false)
    expect(emittedEntries(wrapper)).toEqual([])
  })

  it.each([{ image_input_price: 0 }, { per_request_price: 1 }, { intervals: [{}] },
    { time_pricing: { periods: [{}] } }, { models: ['m*'] }, { models: ['m', 'm2'] }])('protects custom or ambiguous rows %j', extra => {
    const entry = { ...createEntry(['m']), input_price: 0, ...extra } as PricingFormEntry
    const wrapper = shallowMount(PricingEntryCard, { props: { entry } })
    expect(wrapper.get('[data-mode=auto]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('autoBlocked')
    expect(getModelDefaultPricing).not.toHaveBeenCalled()
  })
})
