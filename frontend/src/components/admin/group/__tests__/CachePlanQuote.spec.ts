import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { en, zh } from '@/i18n/locales/cachePlanQuote'
import type { CachePlanParams } from '@/utils/cachePlanPricing'
import CachePlanQuote from '../CachePlanQuote.vue'

enableAutoUnmount(afterEach)

const sample: CachePlanParams = {
  usage: { input: 700_000, read: 300_000, write: 0, output: 0 },
  prices: { input: 100, read: 10, write: 125, output: 500 },
  upstreamMultiplier: 0.2, currentMultiplier: 0.3, peakFactor: 1,
  targetPct: 95, marginPct: 20, feePct: 0, extraCost: 0, includeWrites: true,
}

function render(overrides: Partial<CachePlanParams> = {}, locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: {
    zh: { cachePlanQuote: zh }, en: { cachePlanQuote: en },
  } })
  return mount(CachePlanQuote, {
    props: { params: { ...sample, ...overrides } },
    global: { plugins: [i18n] },
  })
}

describe('CachePlanQuote', () => {
  it('keeps the original group price and current profit visible alongside an optional discount', async () => {
    const wrapper = render()
    const original = () => wrapper.get('[data-testid="cache-quote-original"]').text()
    expect(original()).toContain('沿用原计价')
    expect(original()).toContain('0.200×')
    expect(original()).toContain('0.250×')
    expect(original()).toContain('7.3000')
    const before = original()
    await wrapper.setProps({ params: { ...sample, targetPct: 100 } })
    expect(original()).toBe(before)
    expect(wrapper.get('[data-testid="cache-quote-recommended"]').text()).toBe('1.825×')
    await wrapper.setProps({ params: { ...sample, currentMultiplier: 0, peakFactor: 1.25 } })
    expect(original()).toContain('−14.6000')
    expect(original()).toContain('0.160×')
    expect(wrapper.get('[data-testid="cache-quote-group-floor"]').text()).toBe('0.806×')
  })

  it('distinguishes projected profit and customer savings from the loss at the current multiplier', () => {
    const wrapper = render()
    expect(wrapper.get('[data-testid="cache-quote-recommended"]').text()).toBe('1.259×')
    expect(wrapper.get('[data-testid="cache-quote-break-even"]').text()).toBe('1.007×')
    for (const value of ['20.02%', '−16.64%', '−3.6445', '14.6000', '21.9000', '18.2555', '3.6555', '同一币种']) {
      expect(wrapper.text()).toContain(value)
    }
    const warning = wrapper.get('[data-testid="cache-quote-loss"]').text()
    expect(warning).toContain('0.300×')
    expect(warning).toContain('亏损 10.2500')
    expect(wrapper.find('[data-testid="cache-quote-group"]').exists()).toBe(false)
    expect(wrapper.get('figure').text()).toContain('95%')
    expect(wrapper.get('figure').text()).toContain('650,000')
    expect(wrapper.get('figure').text()).toContain('样本读取')
    expect(wrapper.findAll('figure li').map(item => item.text().match(/[0-9]+%/)?.[0])).toEqual(['30%', '65%', '5%'])
    expect(wrapper.findAll('[data-testid="cache-quote-bar"] span').map(item => (item.element as HTMLElement).style.width))
      .toEqual(['30%', '65%', '5%'])
  })

  it('shows a separate peak-adjusted group rate and preserves higher actual coverage', async () => {
    const wrapper = render({ peakFactor: 1.25 }, 'en')
    expect(wrapper.get('[data-testid="cache-quote-recommended"]').text()).toBe('1.259×')
    expect(wrapper.get('[data-testid="cache-quote-group"]').text()).toBe('1.007×')
    expect(wrapper.text()).toContain('1.250×')
    expect(wrapper.text()).toContain('18.2555')
    expect(wrapper.text()).toContain('Sample reads')
    expect(wrapper.text()).not.toContain('cachePlanQuote.')
    await wrapper.setProps({ params: { ...sample, targetPct: 20 } })
    expect(wrapper.get('figure').text()).toContain('30%')
    expect(wrapper.findAll('figure li')[1].text()).toContain('0%')
    expect(wrapper.find('[data-testid="cache-quote-loss"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cache-quote-group"]').exists()).toBe(false)
  })

  it('recomputes the eligible denominator when writes are billed separately', async () => {
    const usage = { input: 366_839, read: 190_714, write: 272_249, output: 720 }
    const wrapper = render({ usage })
    expect(wrapper.get('[data-testid="cache-quote-recommended"]').text()).toBe('1.473×')
    expect(wrapper.get('figure').text()).toContain('22.98%')
    await wrapper.setProps({ params: { ...sample, usage, includeWrites: false } })
    expect(wrapper.get('[data-testid="cache-quote-recommended"]').text()).toBe('0.430×')
    expect(wrapper.get('figure').text()).toContain('34.21%')
    expect(wrapper.get('figure').text()).toContain('338,962')
    expect(wrapper.get('figure').text()).toContain('写入另计')
  })

  it('accounts for fees without warning at exact break-even or when the rounded threshold is higher', async () => {
    const wrapper = render({ currentMultiplier: 1.00695 })
    expect(wrapper.find('[data-testid="cache-quote-loss"]').exists()).toBe(false)
    const params = { ...sample, targetPct: 0, upstreamMultiplier: 0.27, feePct: 10 }
    await wrapper.setProps({ params })
    expect(wrapper.find('[data-testid="cache-quote-loss"]').exists()).toBe(false)
    await wrapper.setProps({ params: { ...params, extraCost: 1 } })
    expect(wrapper.get('[data-testid="cache-quote-loss"]').text()).toContain('亏损 1.0000')
  })

  it('reports the amount without inventing a percentage when the current rate is free', () => {
    const wrapper = render({ currentMultiplier: 0 }, 'en')
    expect(wrapper.get('[data-testid="cache-quote-change"]').text()).toBe('—')
    expect(wrapper.text()).toContain('+18.2555')
    expect(wrapper.text()).toContain(en.zeroCurrent)
    expect(wrapper.text()).not.toMatch(/Infinity|NaN|undefined/)
  })

  it('clears the previous quote as soon as the price or margin becomes invalid and recovers after editing', async () => {
    const wrapper = render()
    for (const overrides of [{ prices: { ...sample.prices, read: 0 } }, { feePct: 80 }]) {
      await wrapper.setProps({ params: { ...sample, ...overrides } })
      expect(wrapper.get('[role="alert"]').text()).toContain('无法试算')
      expect(wrapper.find('[data-testid="cache-quote-recommended"]').exists()).toBe(false)
      expect(wrapper.find('figure').exists()).toBe(false)
      expect(wrapper.text()).not.toContain('18.2555')
    }
    await wrapper.setProps({ params: sample })
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('18.2555')
  })
})
