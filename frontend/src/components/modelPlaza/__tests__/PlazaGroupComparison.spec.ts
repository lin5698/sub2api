import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, RouterLinkStub } from '@vue/test-utils'
import type { ModelPlazaGroup, PlazaComparison, PlazaEstimate, PlazaModel } from '@/api/modelPlaza'
import type { MonitorMatrixRow, MonitorCoverage } from '@/api/channelMonitorV2'
import PlazaGroupComparison from '../PlazaGroupComparison.vue'

const session = vi.hoisted(() => ({ isAuthenticated: true, payment_enabled: true, subscription_enabled: true }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => session }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: session }) }))
vi.mock('vue-i18n', async (original) => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))

const pricing = {
  billing_mode: 'token' as const, currency: 'CNY' as const,
  input_price: 2e-6, output_price: 8e-6, cache_write_price: 0, cache_read_price: 1e-7,
  image_input_price: null, image_output_price: null, per_request_price: null, intervals: []
}
const model: PlazaModel = { name: 'model-A', platform: 'openai', official_pricing: null, pricing }
function group(id: number, patch: Partial<ModelPlazaGroup> = {}): ModelPlazaGroup {
  return {
    id, name: 'Group ' + id, description: '', platform: 'composite', subscription_type: 'standard',
    rate_multiplier: 3, user_rate_multiplier: 0.5, peak_rate_enabled: false, peak_start: '',
    peak_end: '', peak_rate_multiplier: 1, is_exclusive: false, image_rate_independent: false,
    image_rate_multiplier: 1, video_rate_independent: false, video_rate_multiplier: 1,
    long_context_pricing_enabled: false, models: [model], ...patch
  }
}
function quote(id: number): PlazaEstimate {
  return {
    group_id: id, price_per_million: 0.08108, change_percent: -2.6, full_window: false,
    as_of: '2026-01-02T00:00:00Z',
    hours: [0.2, 0.2, null, 0.2].map((price_per_million, i) => ({ hour: '2026-01-01T0' + i + ':00:00Z', price_per_million }))
  }
}
const row = {
  metrics: { has_samples: true, request_count: 0, cache_rate: 0.924, cache_rate_available: true, success_rate: 0.97, ttft: { p50_ms: 5000 } },
  health: { overall: 'healthy' }
} as MonitorMatrixRow
function display(groups = [group(1)], patch: Partial<PlazaComparison> = {}) {
  const comparison: PlazaComparison = {
    access: 'ready', monitor: 'ready', estimates: 'ready', available: new Set([1, 2]),
    metrics: new Map([[1, row]]), quotes: new Map([[1, quote(1)], [2, quote(2)]]), ...patch
  }
  return mount(PlazaGroupComparison, {
    props: { groups, comparison },
    global: { stubs: { Icon: true, PlatformIcon: true, RouterLink: RouterLinkStub } }
  })
}

beforeEach(() => Object.assign(session, { isAuthenticated: true, payment_enabled: true, subscription_enabled: true }))

describe('PlazaGroupComparison', () => {
  it('uses the personal rate once, with the original currency, real zeroes and redacted monitor counts', () => {
    const view = display()
    expect(view.text()).toContain('¥0.08108')
    expect(view.text()).toContain('-2.6%')
    expect(view.text()).toContain('modelPlaza.compare.partialWindow')
    expect(view.text()).toContain('¥1.00')
    expect(view.text()).toContain('¥0.00')
    expect(view.text()).toContain('92.4%')
    expect(view.text()).toContain('97.0%')
    expect(view.text()).toContain('5.0s')
    expect(view.find('nav').exists()).toBe(false)
    expect(view.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual([
      { path: '/monitor', query: { range: '24h', platform: 'openai', model: 'model-A', group: '1', group_by: 'platform_group_model' } },
      { path: '/keys', query: { create: '1', group: '1' } }
    ])
  })

  it('synchronizes the inspected hour, leaves chart gaps for missing samples and supports a flat line', async () => {
    const other = quote(2)
    other.hours[2].price_per_million = 0.125
    const view = display([group(1), group(2)], { quotes: new Map([[1, quote(1)], [2, other]]) })
    const ranges = view.findAll('input[type="range"]')
    expect(ranges).toHaveLength(2)
    await ranges[0].setValue('2')
    expect(ranges[0].attributes('aria-valuetext')).toContain('—')
    expect(ranges[1].attributes('aria-valuetext')).toContain('¥0.125')
    expect(view.html()).not.toMatch(/NaN|Infinity/)
    await ranges[0].trigger('blur')
    expect(ranges[1].attributes('aria-valuetext')).toContain('¥0.20')
  })

  it('keeps prices and estimates available if monitoring fails, and retries on request', async () => {
    const view = display(undefined, { monitor: 'error' })
    expect(view.text()).toContain('¥0.08108')
    expect(view.text()).not.toContain('97.0%')
    await view.get('button').trigger('click')
    expect(view.emitted('retry')).toHaveLength(1)
  })

  it('labels incomplete coverage and keeps missing samples distinct from zero', () => {
    const noSamples = { ...row, metrics: { ...row.metrics, has_samples: false } }
    const view = display(undefined, {
      metrics: new Map([[1, noSamples]]), coverage: { coverage_complete: false } as MonitorCoverage,
      quotes: new Map()
    })
    expect(view.text()).toContain('channelMonitorV2.partialCoverage')
    expect(view.text()).toContain('channelMonitorV2.detail.unknown')
    expect(view.text()).not.toMatch(/97.0%|92.4%|5.0s|healthy/)
    expect(view.find('input[type="range"]').exists()).toBe(false)
  })

  it('does not imply a full day of healthy service for a partial monitoring window', () => {
    const coverage = { coverage_complete: false, data_through: '2026-01-02T00:00:00Z' } as MonitorCoverage
    const view = display(undefined, { coverage })
    expect(view.text()).toContain('channelMonitorV2.partialCoverage')
    expect(view.text()).not.toContain('channelMonitorV2.detail.healthy')
    expect(view.text()).toContain('97.0%')
    expect(view.get('time').attributes('datetime')).toBe(coverage.data_through)
  })

  it('hides old quotes and actions if access fails while leaving public prices readable', () => {
    const view = display(undefined, { access: 'error' })
    expect(view.text()).not.toMatch(/0.08108|97.0%|92.4%/)
    expect(view.text()).toContain('¥1.00')
    expect(view.text()).toContain('modelPlaza.compare.accessFailed')
    expect(view.findComponent(RouterLinkStub).exists()).toBe(false)
  })

  it.each(['image', 'video', 'per_request'] as const)('uses the appropriate rate and unit for %s without Token estimates', (billing_mode) => {
    const view = display([group(1, {
      image_rate_independent: true, image_rate_multiplier: 0.75,
      video_rate_independent: true, video_rate_multiplier: 0,
      models: [{ ...model, pricing: { ...pricing, billing_mode, per_request_price: 2 } }]
    })])
    expect(view.text()).toContain({ image: '¥1.50', video: '¥0.00', per_request: '¥1.00' }[billing_mode])
    expect(view.text()).toContain({ image: 'modelPlaza.table.perUnitImage', video: 'availableChannels.pricing.unitPerSecond', per_request: 'modelPlaza.table.perUnitRequest' }[billing_mode])
    expect(view.text()).not.toContain('¥0.08108')
    expect(view.find('input[type="range"]').exists()).toBe(false)
  })

  it('shows only login to guests, even when private data is still in memory', () => {
    session.isAuthenticated = false
    const view = display()
    expect(view.text()).not.toMatch(/0.08108|97.0%|92.4%/)
    expect(view.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual([
      { path: '/login', query: { redirect: '/model-plaza' } }
    ])
  })

  it('does not make unpriced or inaccessible models actionable; only links to enabled subscription purchases', () => {
    const subscription = group(3, { subscription_type: 'subscription' })
    const view = display([group(1, { models: [{ ...model, pricing: null }] }), subscription, group(4)], { monitor: 'idle' })
    expect(view.text()).toContain('modelPlaza.detail.noPricing')
    expect(view.text()).not.toContain('0.08108')
    expect(view.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual([
      { path: '/purchase', query: { tab: 'subscription', group: '3' } }
    ])
    session.payment_enabled = false
    expect(display([subscription]).findComponent(RouterLinkStub).exists()).toBe(false)
  })
})
