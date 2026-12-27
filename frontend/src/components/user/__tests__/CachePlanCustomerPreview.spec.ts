import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { en, zh } from '@/i18n/locales/cachePlanCustomer'
import CachePlanCustomerPreview from '../CachePlanCustomerPreview.vue'

enableAutoUnmount(afterEach)

const plan = Object.freeze({ group_id: 7, target_pct: 95, include_writes: true, dynamic_enabled: false })
const cold = Object.freeze({
  id: 8, group_id: 7, created_at: '2026-12-26T01:00:00Z',
  input_tokens: 2, cache_read_tokens: 0, cache_creation_tokens: 272_249
})
const warm = Object.freeze({
  id: 9, group_id: 7, created_at: '2026-12-26T01:00:01Z',
  input_tokens: 366_837, cache_read_tokens: 190_714, cache_creation_tokens: 0
})

function render(props = {}, locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: {
    zh: { cachePlanCustomer: zh }, en: { cachePlanCustomer: en }
  } })
  return mount(CachePlanCustomerPreview, {
    props: { groups: [{ id: 7, name: 'Group Seven' }], previews: [plan], logs: [warm, cold], ...props },
    global: { plugins: [i18n] }
  })
}

describe('CachePlanCustomerPreview', () => {
  const period = {
    group_id: 7, window_hours: 24, start_time: '2026-12-25T01:00:00Z', end_time: '2026-12-26T01:00:00Z',
    requests: 37, eligible_tokens: 2_000_000, read_tokens: 400_000, additional_tokens: 1_500_000, include_writes: true
  }
  const dynamic = [{ ...plan, dynamic_enabled: true }]
  const expand = '[data-testid="cache-view-period"]'
  const summary = '[data-testid="cache-period-summary"]'

  it('loads a separate cross-page summary only on demand and only when dynamic is enabled', async () => {
    const loadPeriod = vi.fn().mockResolvedValue(period)
    const wrapper = render({ loadPeriod })
    expect(wrapper.find(expand).exists()).toBe(false)
    await wrapper.setProps({ previews: dynamic })
    expect(loadPeriod).not.toHaveBeenCalled()
    await wrapper.get(expand).trigger('click')
    await flushPromises()
    expect(loadPeriod).toHaveBeenCalledWith(7, expect.any(AbortSignal))
    expect(wrapper.get(summary).text()).toContain('24 小时')
    expect(wrapper.get(summary).text()).toContain('37 笔')
    expect(wrapper.get(summary).text()).toContain('95%')
    expect(wrapper.get(summary).text()).toContain('400,000')
    expect(wrapper.get('[data-testid="cache-period-additional"]').text()).toBe('1,500,000')
    expect(wrapper.get('[data-testid="additional-cache-input"]').text()).toBe('597,598')
    await wrapper.get(expand).trigger('click')
    expect(wrapper.find(summary).exists()).toBe(false)
    expect(loadPeriod).toHaveBeenCalledTimes(1)
  })

  it('distinguishes an hour across the repeated local clock during the daylight saving transition', async () => {
    const clock = Intl.DateTimeFormat
    const formatter = vi.spyOn(Intl, 'DateTimeFormat').mockImplementation((locale, options) =>
      new clock(locale, { ...options, timeZone: 'America/New_York' }))
    try {
      const loadPeriod = vi.fn().mockResolvedValue({ ...period, window_hours: 1,
        start_time: '2026-11-01T05:30:01.952Z', end_time: '2026-11-01T06:30:01.952Z' })
      const wrapper = render({ loadPeriod, previews: dynamic }, 'en')
      await wrapper.get(expand).trigger('click')
      await flushPromises()
      expect(wrapper.get(summary).text()).toContain('GMT-4')
      expect(wrapper.get(summary).text()).toContain('GMT-5')
    } finally { formatter.mockRestore() }
  })

  it('cancels a collapsed period and ignores a late result after reopening', async () => {
    let finish!: (value: unknown) => void
    const loadPeriod = vi.fn().mockReturnValueOnce(new Promise(done => { finish = done }))
      .mockResolvedValueOnce({ ...period, additional_tokens: 0 })
    const wrapper = render({ loadPeriod, previews: dynamic })
    await wrapper.get(expand).trigger('click')
    const signal = loadPeriod.mock.calls[0][1]
    await wrapper.get(expand).trigger('click')
    expect(signal.aborted).toBe(true)
    await wrapper.get(expand).trigger('click')
    finish(period)
    await flushPromises()
    expect(wrapper.get('[data-testid="cache-period-additional"]').text()).toBe('0')
    expect(wrapper.get(summary).text()).toContain('20%')
    await wrapper.setProps({ previews: [plan] })
    expect(wrapper.find(summary).exists()).toBe(false)
  })

  it('distinguishes a statistics gap, retryable failures and an empty verified window', async () => {
    const loadPeriod = vi.fn().mockRejectedValueOnce({ code: 'USAGE_STATS_INCOMPLETE' })
      .mockRejectedValueOnce(new Error('private database details'))
      .mockResolvedValueOnce({ ...period, requests: 0, eligible_tokens: 0, read_tokens: 0, additional_tokens: 0 })
    const wrapper = render({ loadPeriod, previews: dynamic }, 'en')
    await wrapper.get(expand).trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(en.periodIncomplete)
    expect(wrapper.find(summary).exists()).toBe(false)
    await wrapper.get('[data-testid="cache-period-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(en.periodError)
    expect(wrapper.text()).not.toContain('database details')
    await wrapper.get('[data-testid="cache-period-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(en.periodEmpty)
    expect(wrapper.find('[data-testid="cache-period-additional"]').exists()).toBe(false)
    expect(wrapper.text()).not.toMatch(/NaN|Infinity/)
  })

  it('uses the project warning palette for the extra coverage legend and every replay segment', () => {
    const wrapper = render({ previews: [{ ...plan, dynamic_enabled: true }] })
    expect(wrapper.get('dl div:last-child dt span').classes()).toContain('bg-warning-500')
    const segments = wrapper.findAll('[role="img"] > span:last-child')
    expect(segments).toHaveLength(2)
    for (const segment of segments) expect(segment.classes()).toContain('bg-warning-500')
  })

  it('keeps explicit token billing with images while excluding inferred image billing', () => {
    const wrapper = render({ logs: [
      { ...warm, billing_mode: 'token', image_count: 1 },
      { ...cold, billing_mode: null, image_count: 1 }, { ...cold, billing_mode: '', image_count: 1 }
    ] })
    expect(wrapper.findAll('dd').map(el => el.text())).toEqual(['95%', '557,551', '190,714', '338,960'])
  })

  it('explains the scope and weights the page by eligible tokens using the group baseline only', async () => {
    const wrapper = render()
    expect(wrapper.text()).toContain('缓存价覆盖试算 · 非真实命中，不改变账单')
    expect(wrapper.text()).toContain(zh.scope)
    expect(wrapper.text()).toContain('本页 2 笔')
    expect(wrapper.text()).toContain(zh.writesIncluded)
    expect(wrapper.findAll('dd').map(el => el.text())).toEqual(['95%', '829,802', '190,714', '597,598'])
    expect(wrapper.find('figure').exists()).toBe(false)
    await wrapper.setProps({ previews: [{ ...plan, include_writes: false }] })
    expect(wrapper.text()).toContain(zh.writesExcluded)
    expect(wrapper.findAll('dd').map(el => el.text())).toEqual(['95%', '557,553', '190,714', '338,962'])
    await wrapper.setProps({ previews: [{ ...plan, target_pct: 10 }] })
    expect(wrapper.get('[data-testid="additional-cache-input"]').text()).toBe('0')
  })

  it('shows a chronological, cumulative simulation only when enabled and leaves the original order untouched', async () => {
    const logs = Object.freeze([warm, cold])
    const wrapper = render({ logs, previews: [{ ...plan, dynamic_enabled: true }] }, 'en')
    expect(wrapper.text()).toContain(en.title)
    expect(wrapper.text()).toContain(en.scope)
    expect(wrapper.text()).toContain('2 requests on this page')
    expect(wrapper.get('figure').text()).toContain('First request')
    expect(wrapper.get('figure').text()).toContain('First 2 requests')
    const nodes = wrapper.findAll('[role="img"]')
    expect(nodes).toHaveLength(2)
    expect(nodes[0].attributes('aria-label')).toContain('0 recorded reads and 258639 extra')
    expect(nodes[1].attributes('aria-label')).toContain('190714 recorded reads and 597598 extra')
    expect(logs[0]).toBe(warm)
    await wrapper.setProps({ previews: [plan] })
    expect(wrapper.find('figure').exists()).toBe(false)
    await wrapper.setProps({ previews: [] })
    expect(wrapper.find('section').exists()).toBe(false)
  })

  it('keeps at most five points, including the final page result, without per-request rounding', () => {
    const logs = Array.from({ length: 10 }, (_, id) => ({ ...warm, id, input_tokens: 1, cache_read_tokens: 0 }))
    const wrapper = render({ logs, previews: [{ ...plan, target_pct: 25, dynamic_enabled: true }] })
    const nodes = wrapper.findAll('[role="img"]')
    expect(nodes).toHaveLength(5)
    expect(nodes[4].attributes('aria-label')).toContain('假设额外覆盖 3，共 10')
    expect(wrapper.get('[data-testid="additional-cache-input"]').text()).toBe('3')
  })

  it('matches the period query by billing group even when routing metadata differs, excluding non-token records and probes', async () => {
    const wrapper = render({
      previews: [plan, { ...plan, group_id: 8 }],
      logs: [
        { ...warm, group_id: 9, served_group_id: 7 }, { ...cold, served_group_id: 8 },
        { ...cold, group_id: null, failover: 'ha' }, { ...cold, is_probe: true }, { ...cold, billing_mode: 'per_request' },
        { ...cold, billing_mode: 'video' }, { ...cold, image_count: 1 }, { ...cold, cache_read_tokens: undefined }
      ]
    })
    expect(wrapper.findAll('article')).toHaveLength(1)
    expect(wrapper.text()).toContain('本页 1 笔')
    expect(wrapper.findAll('dd').map(el => el.text())).toEqual(['95%', '272,251', '0', '258,639'])
    await wrapper.setProps({ groups: [] })
    expect(wrapper.find('section').exists()).toBe(false)
  })

  it.each([
    { previews: [] }, { logs: [] }, { logs: [{ ...cold, input_tokens: -1 }] },
    { logs: [{ ...cold, input_tokens: Number.MAX_SAFE_INTEGER }] },
    { previews: [{ ...plan, target_pct: 101 }] },
    { previews: [{ ...plan, include_writes: false }], logs: [{ ...cold, input_tokens: 0 }] }
  ])('does not present unavailable or invalid inputs as zero coverage %j', props => {
    expect(render(props).find('section').exists()).toBe(false)
  })
})
