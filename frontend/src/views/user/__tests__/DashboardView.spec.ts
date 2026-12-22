import { beforeAll, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import DashboardView from '../DashboardView.vue'
import { i18n, initI18n } from '@/i18n'

const api = vi.hoisted(() => ({
  getDashboardStats: vi.fn().mockResolvedValue({ total_actual_cost: 20 }),
  getDashboardSnapshotV2: vi.fn(),
  query: vi.fn().mockResolvedValue({ items: [] }),
}))
vi.mock('@/api/usage', () => ({ usageAPI: api }))
vi.mock('@/api/user', () => ({ getMyPlatformQuotas: async () => ({ platform_quotas: [] }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { balance: 3 }, refreshUser: async () => {} }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/user/dashboard/UserDashboardStats.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/user/dashboard/UserDashboardRecentUsage.vue', () => ({ default: { template: '<div class="recent" />' } }))
vi.mock('@/components/user/dashboard/UserDashboardCharts.vue', () => ({ default: {
  name: 'UserDashboardCharts', props: ['trend', 'failed', 'incomplete', 'groups', 'sectionErrors', 'coverage'], template: '<div />',
} }))

describe('Personal dashboard range', () => {
  beforeAll(initI18n)

  it('does not infer that an older account never made a request from a scoped zero', async () => {
    api.getDashboardStats.mockResolvedValueOnce({ active_api_keys: 1, total_requests: 0, safe_since: '2026-12-21T00:00:00+08:00' })
    api.getDashboardSnapshotV2.mockResolvedValueOnce({ trend: [], models: [], groups: [] })
    const view = mount(DashboardView, { global: { plugins: [i18n], stubs: { RouterLink: { template: '<a><slot /></a>' } } } })
    await flushPromises()
    expect(view.get('nav').findAll('a span').map(item => item.text())).toEqual(['✓', '—', '—'])
    view.unmount()
  })

  it('keeps key navigation available without treating unknown history as an unfinished first request', async () => {
    api.getDashboardStats.mockResolvedValueOnce({ active_api_keys: 1, total_requests: null, today_requests: 0 })
    api.getDashboardSnapshotV2.mockResolvedValueOnce({ trend: [], models: [], groups: [] })
    const view = mount(DashboardView, { global: { plugins: [i18n], stubs: { RouterLink: { template: '<a><slot /></a>' } } } })
    await flushPromises()
    expect(view.get('nav').findAll('a span').map(item => item.text())).toEqual(['✓', '—', '—'])
    view.unmount()
  })

  it('updates both requests and ignores the earlier response after a range change', async () => {
    let finish!: (data: unknown) => void
    api.getDashboardSnapshotV2.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ trend: [{ requests: 9 }], models: [], groups: [{ group_name: 'Team', requests: 9 }] })
    const view = mount(DashboardView, { global: { plugins: [i18n], stubs: { RouterLink: true } } })
    await flushPromises()
    const charts = view.getComponent({ name: 'UserDashboardCharts' })
    charts.vm.$emit('update:startDate', '2026-10-01')
    charts.vm.$emit('update:endDate', '2026-10-07')
    charts.vm.$emit('update:granularity', 'hour')
    await flushPromises()
    const dates = { start_date: '2026-10-01', end_date: '2026-10-07' }
    expect(api.getDashboardSnapshotV2).toHaveBeenLastCalledWith({ ...dates, granularity: 'hour', include_group_stats: true, allow_partial: true })
    expect(api.query).toHaveBeenLastCalledWith({ ...dates, page: 1, page_size: 5 })
    finish({ trend: [{ requests: 99 }], models: [], usage_coverage: { covered: [], excluded: [{ reason_code: 'billing_usage_gap' }] } })
    await flushPromises()
    expect(charts.props('coverage')).toBeUndefined()
    expect(charts.props('trend')).toEqual([{ requests: 9 }])
    expect(charts.props('groups')).toEqual([{ group_name: 'Team', requests: 9 }])
    view.unmount()
  })

  it('keeps the requested range and recent records visible when the summary fails', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    api.getDashboardStats.mockRejectedValueOnce(new Error('summary failed'))
    api.getDashboardSnapshotV2.mockResolvedValueOnce({ trend: [{ requests: 9 }], models: [], groups: [] })
    const view = mount(DashboardView, { global: { plugins: [i18n], stubs: { RouterLink: true } } })
    await flushPromises()

    expect(view.getComponent({ name: 'UserDashboardCharts' }).props('trend')).toEqual([{ requests: 9 }])
    expect(view.find('.recent').exists()).toBe(true)
    expect(view.get('[role="alert"]').text()).toContain(i18n.global.t('usage.statsUnavailable'))
    view.unmount()
    log.mockRestore()
  })

  it('replaces the previous trend with section errors while retaining groups', async () => {
    api.getDashboardSnapshotV2.mockResolvedValueOnce({ trend: [{ requests: 9 }], models: [], groups: [] })
      .mockResolvedValueOnce({ groups: [{ group_name: 'Team' }], section_errors: { trend: 'usage_stats_incomplete', models: 'failed' } })
    const view = mount(DashboardView, { global: { plugins: [i18n], stubs: { RouterLink: true } } })
    await flushPromises()
    const charts = view.getComponent({ name: 'UserDashboardCharts' })
    charts.vm.$emit('update:startDate', '2026-10-01')
    await flushPromises()
    expect(charts.props('sectionErrors')).toEqual({ trend: 'usage_stats_incomplete', models: 'failed' })
    expect(charts.props('trend')).toEqual([])
    expect(charts.props('groups')).toEqual([{ group_name: 'Team' }])
    view.unmount()
  })

  it('reports an unavailable snapshot separately from a successful empty range', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    api.getDashboardSnapshotV2.mockRejectedValueOnce({ code: 'USAGE_STATS_INCOMPLETE' })
      .mockResolvedValueOnce({ trend: [], models: [] })
    const view = mount(DashboardView, { global: { plugins: [i18n], stubs: { RouterLink: true } } })
    await flushPromises()
    const charts = view.getComponent({ name: 'UserDashboardCharts' })
    expect(charts.props('incomplete')).toBe(true)
    expect(charts.props('failed')).toBe(false)
    expect(view.find('.recent').exists()).toBe(true)
    charts.vm.$emit('refresh')
    await flushPromises()
    expect(charts.props('incomplete')).toBe(false)
    expect(charts.props('failed')).toBe(false)
    expect(view.find('.recent').exists()).toBe(true)
    view.unmount()
    log.mockRestore()
  })
})
