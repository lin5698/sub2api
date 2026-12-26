import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import en from '@/i18n/locales/en'
import AdminGuardReviewsView from '../AdminGuardReviewsView.vue'
import AffiliateSourceEvents from '../AffiliateSourceEvents.vue'

const { get, post, put } = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get, post, put } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({}) }))

const global = {
  plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
  stubs: { Icon: true, Select: true },
}
const event = {
  id: 21, user_id: 14, source_kind: 'payment', source_id: 98, reason: 'historical_settings_changed',
  occurred_at: '2026-12-17T02:00:00Z', created_at: '2026-12-18T02:00:00Z',
}
const endpoint = '/admin/guard/affiliate-sources'
function response(items: unknown[], total = items.length, page = 1) {
  return { data: { items, total, page, page_size: 20, pages: Math.ceil(total / 20) } }
}

beforeEach(() => { vi.resetAllMocks() })

describe('Affiliate source reconciliation', () => {
  it('opens the read-only tab directly and never treats a funding event as a rebate or approval', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/affiliates/reviews', component: AdminGuardReviewsView }] })
    await router.push('/admin/affiliates/reviews?tab=sources')
    get.mockResolvedValueOnce(response([
      { ...event, amount: 888.99, status: 'pending' },
      { ...event, id: 22, source_kind: 'redeem', reason: 'historical_terms_changed' },
      { ...event, id: 23, source_kind: 'admin_credit', reason: 'queued' },
      { id: 24, source_kind: 'unknown', reason: 'invalid_source', created_at: event.created_at },
    ]))
    const wrapper = mount(AdminGuardReviewsView, { global: { ...global, plugins: [...global.plugins, router] } })
    await flushPromises()
    expect(wrapper.get('nav a[aria-current="page"]').text()).toBe(en.affiliateGuard.tabs.sources)
    expect(get.mock.calls).toEqual([[endpoint, { params: { page: 1, page_size: 20 } }]])
    expect(wrapper.get('header').text()).toContain(en.affiliateGuard.sources.description)
    const rows = wrapper.findAll('article')
    expect(rows).toHaveLength(4)
    expect(rows[0].text()).toContain('Event #21')
    expect(rows[0].text()).toContain('Payment #98')
    expect(rows[0].text()).toContain('User #14')
    expect(rows[0].text()).toContain('Occurred')
    expect(rows[0].text()).toContain('Recorded')
    expect(rows[3].text()).toContain(en.affiliateGuard.sources.unknown)
    expect(rows[3].text()).not.toContain('Occurred')
    expect(rows[3].text()).not.toContain('User #')
    for (const reason of Object.values(en.affiliateGuard.sources.reason)) expect(wrapper.text()).toContain(reason)
    expect(wrapper.text()).not.toContain('888.99')
    expect(wrapper.find('article button, textarea, form').exists()).toBe(false)
    expect(post).not.toHaveBeenCalled()
    expect(put).not.toHaveBeenCalled()
  })

  it('retains the page on refresh and returns to the last valid page after reconciliation', async () => {
    get.mockResolvedValueOnce(response([event], 21))
      .mockResolvedValueOnce(response([{ ...event, id: 1 }], 21, 2))
      .mockResolvedValueOnce(response([], 1, 2))
      .mockResolvedValueOnce(response([event]))
    const wrapper = mount(AffiliateSourceEvents, { global })
    await flushPromises()
    await wrapper.get('nav button:last-child').trigger('click')
    await flushPromises()
    expect(wrapper.get('article strong').text()).toBe('Event #1')
    await wrapper.get('header button').trigger('click')
    await flushPromises()
    expect(get.mock.calls).toEqual([1, 2, 2, 1].map(page => [endpoint, { params: { page, page_size: 20 } }]))
    expect(wrapper.get('article strong').text()).toBe('Event #21')
  })

  it('replaces stale rows on failure and shows an empty state only after a successful retry', async () => {
    get.mockResolvedValueOnce(response([event])).mockRejectedValueOnce(new Error('unavailable')).mockResolvedValueOnce(response([]))
    const wrapper = mount(AffiliateSourceEvents, { global })
    expect(wrapper.get('[role="status"]').text()).toBe(en.common.loading)
    await flushPromises()
    await wrapper.get('header button').trigger('click')
    await flushPromises()
    expect(wrapper.find('article').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toContain('unavailable')
    expect(wrapper.text()).not.toContain(en.affiliateGuard.sources.empty)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain(en.affiliateGuard.sources.empty)
  })
})
