import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import type { DashboardStats } from '@/types'
import DashboardView from '../DashboardView.vue'
import en from '@/i18n/locales/en/admin/overview'
import zh from '@/i18n/locales/zh/admin/overview'

const { getSnapshotV2, getUserUsageTrend, getUserSpendingRanking, getUserBreakdown, push } = vi.hoisted(() => ({
  push: vi.fn(),
  getUserBreakdown: vi.fn(),
  getSnapshotV2: vi.fn(),
  getUserUsageTrend: vi.fn(),
  getUserSpendingRanking: vi.fn()
}))

vi.mock('@/api/admin/dashboard', () => ({ getUserBreakdown }))

vi.mock('vue-chartjs', () => ({
  Doughnut: { template: '<div />' },
  Line: { name: 'Line', props: ['data', 'options'], template: '<div class="line-chart" />' }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    dashboard: {
      getSnapshotV2,
      getUserUsageTrend,
      getUserSpendingRanking
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn()
  })
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      locale: { value: 'en' },
      t: (key: string) => key
    })
  }
})

const createDashboardStats = (): DashboardStats => ({
  total_users: 0,
  today_new_users: 0,
  active_users: 0,
  hourly_active_users: 0,
  stats_updated_at: '',
  stats_stale: false,
  total_api_keys: 0,
  active_api_keys: 0,
  total_accounts: 0,
  normal_accounts: 0,
  error_accounts: 0,
  ratelimit_accounts: 0,
  overload_accounts: 0,
  total_requests: 0,
  total_input_tokens: 0,
  total_output_tokens: 0,
  total_cache_creation_tokens: 0,
  total_cache_read_tokens: 0,
  total_tokens: 0,
  total_cost: 0,
  total_actual_cost: 0,
  total_account_cost: 0,
  today_requests: 0,
  today_input_tokens: 0,
  today_output_tokens: 0,
  today_cache_creation_tokens: 0,
  today_cache_read_tokens: 0,
  today_tokens: 0,
  today_cost: 0,
  today_actual_cost: 0,
  today_account_cost: 0,
  average_duration_ms: 0,
  uptime: 0,
  rpm: 0,
  tpm: 0
})

const gap = {
  start_time: '2026-12-20T15:05:08.276+08:00', end_time: '2026-12-21T00:00:00+08:00',
  date: '2026-12-20', reason_code: 'billing_usage_gap'
}
const verifiedSegment = { start_time: gap.end_time, end_time: '2026-12-21T15:05:08.276+08:00' }
const coverage = {
  timezone: 'Asia/Shanghai', safe_from: gap.end_time,
  segments: [gap, verifiedSegment], excluded: [gap], covered: [verifiedSegment]
}
const partialSnapshot = {
  stats: { ...createDashboardStats(), usage_availability: { total: false, today: true, hourly: true, performance: true } },
  trend: [{ date: '2026-12-21 12:00', requests: 1, input_tokens: 123, output_tokens: 0,
    cache_creation_tokens: 0, cache_read_tokens: 0, total_tokens: 123, coverage_index: 1 }],
  usage_coverage: coverage, unavailable_sections: ['models']
}
const chartStubs = {
  AppLayout: { template: '<div><slot /></div>' }, Icon: true, Select: true, ModelDistributionChart: true
}

describe('admin DashboardView', () => {
  afterEach(() => vi.useRealTimers())

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
    vi.setSystemTime(new Date(verifiedSegment.end_time))
    setActivePinia(createPinia())

    getUserBreakdown.mockReset().mockResolvedValue({ users: [] })
    getSnapshotV2.mockReset()
    getUserUsageTrend.mockReset()
    getUserSpendingRanking.mockReset()

    getSnapshotV2.mockResolvedValue({
      stats: createDashboardStats(),
      trend: [],
      models: []
    })
    getUserUsageTrend.mockResolvedValue({
      trend: [],
      start_date: '',
      end_date: '',
      granularity: 'hour'
    })
    getUserSpendingRanking.mockResolvedValue({
      ranking: [],
      total_actual_cost: 0,
      total_requests: 0,
      total_tokens: 0,
      start_date: '',
      end_date: ''
    })
  })

  it.each([false, true])('shows local charts and rankings with fully unverified=%s', async fullyUnverified => {
    const pending = fullyUnverified ? { ...gap, end_time: verifiedSegment.end_time, reason_code: 'control_missing' } : gap
    const covered = fullyUnverified ? [] : [verifiedSegment]
    const localCoverage = { basis: 'local', timezone: coverage.timezone, segments: [pending, ...covered], excluded: [pending], covered }
    const trend = [{ date: '2026-12-20 23:00', requests: 2, input_tokens: 103, output_tokens: 20,
      cache_creation_tokens: 0, cache_read_tokens: 0, total_tokens: 123, cost: 12, actual_cost: 9 }]
    const models = [{ model: 'local-model', requests: 2, total_tokens: 123 }]
    const ranking = [{ user_id: 42, username: 'local-user', email: '', requests: 2, tokens: 123, actual_cost: 9 }]
    getSnapshotV2.mockResolvedValueOnce({
      stats: { ...partialSnapshot.stats, usage_basis: 'local', total_tokens: 123 },
      usage_coverage: localCoverage, trend, models
    })
    getUserSpendingRanking.mockResolvedValueOnce({ ranking, total_actual_cost: 9, total_requests: 2, total_tokens: 123 })
    getUserUsageTrend.mockResolvedValue({ trend: [{ date: '2026-12-20 23:00', user_id: 42, tokens: 123, actual_cost: 9 }] })
    const wrapper = mount(DashboardView, { global: { stubs: { ...chartStubs, TokenUsageTrend: true } } })
    await flushPromises()
    expect(getUserUsageTrend).toHaveBeenCalledTimes(1)
    expect(getUserSpendingRanking).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="usage-coverage-notice"]').text()).toContain('usageCoverage.localHint')
    expect(wrapper.text()).not.toContain('admin.dashboard.unavailable')
    expect(wrapper.text()).not.toContain('usageStatsIncomplete.title')
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props()).toMatchObject({ coverage: localCoverage, trendData: trend })
    expect(wrapper.getComponent({ name: 'ModelDistributionChart' }).props()).toMatchObject({
      modelStats: models, enableRankingView: true, rankingItems: ranking, rankingTotalTokens: 123, rankingTotalActualCost: 9
    })
    const top = wrapper.getComponent({ name: 'Line' })
    expect(getUserUsageTrend.mock.calls[0][0].timezone).toBe(localCoverage.timezone)
    expect(getUserSpendingRanking.mock.calls[0][0].timezone).toBe(localCoverage.timezone)
    expect(top.props('data').labels).toHaveLength(25)
    expect(top.props('data').labels[8]).toBe('2026-12-20 23:00')
    expect(top.props('data').datasets[0].data).toEqual([...Array(8).fill(0), 123, ...Array(16).fill(0)])
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    await flushPromises()
    expect(wrapper.getComponent({ name: 'Line' }).props('data').datasets[0].data)
      .toEqual([...Array(8).fill(0), 9, ...Array(16).fill(0)])
    getUserUsageTrend.mockResolvedValueOnce({ trend: [] })
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.tokens')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('usageCoverage.localEmpty')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    const select = wrapper.find('[data-testid="usage-coverage-select"]')
    expect(select.exists()).toBe(!fullyUnverified)
    if (select.exists()) {
      await select.trigger('click')
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining(verifiedSegment))
    }
    wrapper.unmount()
  })

  it('zero-fills Top 12 empty hours between real records across midnight, including zero charges', async () => {
    getSnapshotV2.mockResolvedValue({
      stats: createDashboardStats(), trend: [], models: [], usage_coverage: { ...coverage, basis: 'local' }
    })
    getUserUsageTrend.mockResolvedValue({ trend: [
      { date: '2026-12-20 21:00', user_id: 1, username: 'a', tokens: 80, actual_cost: 0 },
      { date: '2026-12-20 21:00', user_id: 2, username: 'b', tokens: 2, actual_cost: 1 },
      { date: '2026-12-21 11:00', user_id: 1, username: 'a', tokens: 12, actual_cost: 0.1 }
    ] })
    const wrapper = mount(DashboardView, { global: { stubs: { ...chartStubs, TokenUsageTrend: true } } })
    await flushPromises()
    const chart = () => wrapper.getComponent({ name: 'Line' }).props('data')
    expect(chart().labels).toHaveLength(25)
    expect(chart().datasets[0].data).toEqual([...Array(6).fill(0), 80, ...Array(13).fill(0), 12, ...Array(4).fill(0)])
    expect(chart().datasets[1].data).toEqual([...Array(6).fill(0), 2, ...Array(18).fill(0)])
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    await flushPromises()
    expect(chart().datasets[0].data.slice(6, 21)).toEqual([0, ...Array(13).fill(0), 0.1])
    wrapper.unmount()
  })

  it('shows the verified trend and suppresses all whole-window rankings across a gap', async () => {
    getSnapshotV2.mockResolvedValue(partialSnapshot)
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_time: new Date(gap.start_time).toISOString(), end_time: new Date(verifiedSegment.end_time).toISOString()
    }))
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1)
    const notice = wrapper.get('[data-testid="usage-coverage-notice"]')
    expect(notice.text()).toContain('usageCoverage.reasons.billing_usage_gap')
    expect(notice.text()).toContain('2026-12-20 15:05:08.276')
    expect(notice.text()).toContain('2026-12-21 00:00')
    expect(notice.text()).toContain('usageCoverage.impact.admin')
    expect(wrapper.getComponent({ name: 'UsageCoverageNotice' }).props('rollingHours')).toBe(24)
    expect(wrapper.get('.date-picker-trigger').text()).toBe('dates.last24Hours')
    expect(getUserUsageTrend).not.toHaveBeenCalled()
    expect(getUserSpendingRanking).not.toHaveBeenCalled()
    expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).exists()).toBe(false)
    expect(wrapper.text()).not.toContain('admin.dashboard.recentUsage')
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props()).toMatchObject({
      coverage, trendData: partialSnapshot.trend, granularity: 'hour'
    })
    const { labels, datasets } = wrapper.getComponent({ name: 'Line' }).props('data')
    expect(labels).toHaveLength(25)
    expect(datasets[0].data[labels.indexOf('2026-12-20 23:00')]).toBeNull()
    expect(datasets[0].data[labels.indexOf('2026-12-21 12:00')]).toBe(123)
    wrapper.unmount()
  })

  it('keeps the exact verified interval across refresh, sorting and drill-down until a new preset is applied', async () => {
    const segment = { start_time: '2026-12-21T00:00:00.000001+08:00', end_time: verifiedSegment.end_time }
    const clipped = { ...gap, end_time: segment.start_time, reason_code: 'raw_history_incomplete' }
    getSnapshotV2.mockResolvedValueOnce({ ...partialSnapshot, usage_coverage: {
      ...coverage, segments: [clipped, segment], excluded: [clipped], covered: [segment], safe_from: segment.start_time
    } })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    await wrapper.get('[data-testid="usage-coverage-select"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.get('.date-picker-trigger').text()).toContain('.000001')
    expect(wrapper.get('.date-picker-trigger').attributes('title')).toBe('[' + segment.start_time + ', ' + segment.end_time + ')')
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ ...segment, granularity: 'hour' }))
    vi.setSystemTime(new Date('2026-12-22T00:00:00+08:00'))
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    await flushPromises()
    expect(getUserUsageTrend).toHaveBeenLastCalledWith(expect.objectContaining({ metric: 'actual_cost' }))
    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking]) {
      expect(request).toHaveBeenLastCalledWith(expect.objectContaining(segment))
    }
    const model = wrapper.getComponent({ name: 'ModelDistributionChart' })
    expect(model.props('filters')).toEqual(segment)
    model.vm.$emit('ranking-click', { user_id: 12 })
    expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { ...segment, user_id: '12' } })
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.last24Hours')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(wrapper.get('.date-picker-trigger').text()).toBe('dates.last24Hours')
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({
      start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-21T16:00:00.000Z'
    }))
    wrapper.unmount()
  })

  it('renders only the coverage notice and independent cards when the entire interval is excluded', async () => {
    getSnapshotV2.mockResolvedValueOnce({
      stats: { ...partialSnapshot.stats, today_requests: 38694 }, unavailable_sections: ['trend', 'models'],
      usage_coverage: { ...coverage, covered: [], segments: [gap] }
    })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="usage-coverage-notice"]').text()).toContain('2026-12-20 15:05:08.276')
    expect(wrapper.find('[data-testid="usage-coverage-select"]').exists()).toBe(false)
    expect(wrapper.text()).toContain((38694).toLocaleString())
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).exists()).toBe(false)
    expect(wrapper.text()).not.toContain('admin.dashboard.recentUsage')
    expect(getUserUsageTrend).not.toHaveBeenCalled()
    expect(getUserSpendingRanking).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('renders verified usage without a gap or export advisory when only billing still needs review', async () => {
    const range = { start_time: gap.start_time, end_time: verifiedSegment.end_time }
    getSnapshotV2.mockResolvedValueOnce({
      stats: createDashboardStats(), models: [], trend: [], usage_coverage: {
        basis: 'local', timezone: coverage.timezone, billing_review_until: gap.end_time,
        segments: [range], excluded: [], covered: [range]
      }
    })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('usageCoverage.billingExportPending')
    expect(wrapper.getComponent({ name: 'Line' }).props('data').labels).toHaveLength(25)
    expect(getUserUsageTrend).toHaveBeenCalledTimes(1)
    expect(getUserSpendingRanking).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('refreshes once when a suspended tab returns after its rolling window has moved on', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    getSnapshotV2.mockResolvedValueOnce(partialSnapshot)
    const page = mount(DashboardView, { global: { stubs: chartStubs } })
    try {
      await flushPromises()
      hidden.mockReturnValue(true)
      document.dispatchEvent(new Event('visibilitychange'))
      vi.setSystemTime(new Date('2026-12-21T16:37:02Z'))
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      hidden.mockReturnValue(false)
      document.dispatchEvent(new Event('visibilitychange'))
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({
        start_time: '2026-12-20T16:37:02.000Z', end_time: '2026-12-21T16:37:02.000Z'
      }))
      expect(page.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(24 * 3_600_000)
      expect(getSnapshotV2).toHaveBeenCalledTimes(2)
    } finally {
      hidden.mockRestore()
      page.unmount()
    }
  })

  it.each(['fixed', 'unmounted'])('cancels a pending rollover when the dashboard is %s', async action => {
    getSnapshotV2.mockResolvedValueOnce(partialSnapshot)
    const page = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    if (action === 'fixed') {
      await page.get('[data-testid="usage-coverage-select"]').trigger('click')
      await flushPromises()
    } else page.unmount()
    await vi.advanceTimersByTimeAsync(24 * 3_600_000)
    document.dispatchEvent(new Event('visibilitychange'))
    expect(getSnapshotV2).toHaveBeenCalledTimes(action === 'fixed' ? 2 : 1)
    if (action === 'fixed') page.unmount()
  })

  it('refreshes each expired gap in a rolling week using the full end of the last clipped gap', async () => {
    vi.setSystemTime(new Date('2026-12-27T15:59:59.999Z'))
    const first = { ...gap, start_time: '2026-12-20T15:59:59.999Z' }
    const middle = { start_time: gap.end_time, end_time: '2026-12-26T16:00:00Z' }
    const last = { start_time: middle.end_time, end_time: new Date().toISOString(), reason_code: 'billing_usage_gap' }
    const week = { ...coverage, safe_from: '2026-12-27T16:00:00.000001Z',
      segments: [first, middle, last], covered: [middle], excluded: [first, last] }
    const page = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    getSnapshotV2.mockResolvedValueOnce({ usage_coverage: week }).mockResolvedValueOnce({
      stats: createDashboardStats(), usage_coverage: { ...week, segments: [middle, last], excluded: [last] }
    })
    page.getComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-27', preset: '7days' })
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    expect(getSnapshotV2).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(168 * 3_600_000)
    expect(getSnapshotV2).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(1)
    expect(getSnapshotV2).toHaveBeenCalledTimes(4)
    page.unmount()
  })

  it('refreshes the entire rolling dashboard once when the last unverified hour leaves the window', async () => {
    getSnapshotV2.mockResolvedValueOnce({ stats: createDashboardStats(), trend: [], models: [], usage_coverage: { ...coverage, basis: 'local' } })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    const midnight = new Date('2026-12-22T00:00:00+08:00')
    await vi.advanceTimersByTimeAsync(midnight.getTime() - Date.now() - 1)
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking]) {
      expect(request).toHaveBeenCalledTimes(2)
      expect(request).toHaveBeenLastCalledWith(expect.objectContaining({
        start_time: new Date(gap.end_time).toISOString(), end_time: midnight.toISOString()
      }))
    }
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows a failed automatic refresh instead of claiming a verified empty period', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    getSnapshotV2.mockResolvedValueOnce(partialSnapshot).mockRejectedValueOnce(new Error('snapshot failed'))
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    try {
      await flushPromises()
      await vi.advanceTimersByTimeAsync(Date.parse('2026-12-22T00:00:00+08:00') - Date.now())
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toContain('admin.dashboard.failedToLoad')
      expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
      expect(wrapper.text()).not.toContain('usageCoverage.localEmpty')
      expect(getUserUsageTrend).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      error.mockRestore()
    }
  })

  it('retains a 1 ms overlap through today and back to last 24h, then restores the charts at midnight', async () => {
    const end = new Date('2026-12-21T23:59:59.999+08:00')
    vi.setSystemTime(end)
    const lastMs = { ...gap, start_time: '2026-12-20T23:59:59.999+08:00' }
    const available = { start_time: gap.end_time, end_time: end.toISOString() }
    const partial = { ...partialSnapshot, usage_coverage: {
      ...coverage, excluded: [lastMs], covered: [available], segments: [lastMs, available]
    } }
    getSnapshotV2.mockResolvedValueOnce(partial).mockResolvedValueOnce({ trend: [], models: [] }).mockResolvedValueOnce(partial)
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    expect(wrapper.get('[data-testid="usage-coverage-notice"]').text()).toContain('2026-12-20 23:59:59.999')
    for (const key of ['dates.today', 'dates.last24Hours']) {
      await wrapper.get('.date-picker-trigger').trigger('click')
      await wrapper.findAll('.date-picker-preset').find(button => button.text() === key)!.trigger('click')
      await wrapper.get('.date-picker-apply').trigger('click')
      await flushPromises()
      expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(key === 'dates.last24Hours')
    }
    expect(getSnapshotV2.mock.calls[1][0].start_date).toBe(getSnapshotV2.mock.calls[1][0].end_date)
    expect(getSnapshotV2.mock.calls[1][0].start_time).toBeUndefined()
    expect(getSnapshotV2.mock.calls[2][0].start_time).toBe(new Date(lastMs.start_time).toISOString())
    expect(getUserUsageTrend).toHaveBeenCalledTimes(1)
    vi.setSystemTime(new Date(end.getTime() + 1))
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking]) {
      expect(request).toHaveBeenLastCalledWith(expect.objectContaining({ start_time: new Date(gap.end_time).toISOString() }))
    }
    wrapper.unmount()
  })

  it('shows both exclusions and allows selecting the earlier complete segment of a rolling week', async () => {
    const early = { start_time: '2026-12-14T15:05:08.276+08:00', end_time: '2026-12-15T00:00:00+08:00',
      reason_code: 'raw_history_incomplete' }
    const quarantine = { ...gap, start_time: '2026-12-20T00:00:00+08:00' }
    const complete = { start_time: early.end_time, end_time: quarantine.start_time }
    getSnapshotV2.mockResolvedValueOnce(partialSnapshot).mockResolvedValueOnce({
      trend: [], unavailable_sections: ['models'], usage_coverage: {
        ...coverage, excluded: [early, quarantine], covered: [complete, verifiedSegment],
        segments: [early, complete, quarantine, verifiedSegment]
      }
    })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.last7Days')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1)
    const notice = wrapper.getComponent({ name: 'UsageCoverageNotice' })
    expect(notice.props('rollingHours')).toBe(168)
    expect(notice.text()).toContain('usageCoverage.reasons.raw_history_incomplete')
    expect(notice.text()).toContain('usageCoverage.reasons.billing_usage_gap')
    const buttons = notice.findAll('[data-testid="usage-coverage-select"]')
    expect(buttons).toHaveLength(2)
    await buttons[0].trigger('click')
    await flushPromises()
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ ...complete, granularity: 'day' }))
    expect(getUserUsageTrend).toHaveBeenCalledTimes(1)
    expect(getUserSpendingRanking).toHaveBeenCalledWith(expect.objectContaining(complete))
    wrapper.unmount()
  })

  it.each([0, 1])('switches long verified intervals only when calendar dates preserve both boundaries (offset %i ms)', async offset => {
    vi.setSystemTime(new Date(2026, 11, 21, 12))
    const available = {
      start_time: new Date(2026, 11, 10, 0, 0, 0, offset).toISOString(), end_time: new Date(2026, 11, 22).toISOString()
    }
    const excluded = { start_time: new Date(2026, 11, 8).toISOString(), end_time: available.start_time, reason_code: 'raw_history_incomplete' }
    getSnapshotV2.mockResolvedValueOnce({ stats: createDashboardStats() }).mockResolvedValueOnce({
      trend: [], unavailable_sections: ['models'], usage_coverage: {
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone, segments: [excluded, available], covered: [available], excluded: [excluded]
      }
    })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.last14Days')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(wrapper.getComponent({ name: 'UsageCoverageNotice' }).props('rollingHours')).toBeUndefined()
    const select = wrapper.find('[data-testid="usage-coverage-select"]')
    expect(select.exists()).toBe(offset === 0)
    if (select.exists()) {
      await select.trigger('click')
      await flushPromises()
      expect(wrapper.getComponent({ name: 'ModelDistributionChart' }).props('filters')).toEqual({
        start_date: '2026-12-10', end_date: '2026-12-21'
      })
    }
    wrapper.unmount()
  })

  it.each(['users-trend', 'users-ranking'])('uses a single detailed warning when %s detects a new gap after the snapshot', async endpoint => {
    const strictRequest = endpoint === 'users-trend' ? getUserUsageTrend : getUserSpendingRanking
    strictRequest.mockRejectedValueOnce({ status: 503, reason: 'usage_stats_incomplete', details: coverage })
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="usage-coverage-notice"]').text()).toContain('usageCoverage.reasons.billing_usage_gap')
    expect(wrapper.text()).not.toContain('admin.dashboard.recentUsage')
    expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
    await wrapper.get('[data-testid="usage-coverage-select"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'ModelDistributionChart' }).props('filters')).toEqual(verifiedSegment)
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(true)
    wrapper.unmount()
  })

  it('does not let old strict requests hide a new complete range', async () => {
    let rejectTrend!: (error: unknown) => void
    let rejectRanking!: (error: unknown) => void
    getUserUsageTrend.mockReturnValueOnce(new Promise((_, reject) => { rejectTrend = reject }))
    getUserSpendingRanking.mockReturnValueOnce(new Promise((_, reject) => { rejectRanking = reject }))
    const wrapper = mount(DashboardView, { global: { stubs: chartStubs } })
    await flushPromises()
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.today')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    const incomplete = { status: 503, reason: 'usage_stats_incomplete', details: coverage }
    rejectTrend(incomplete)
    rejectRanking(incomplete)
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).exists()).toBe(true)
    expect(wrapper.text()).toContain('admin.dashboard.recentUsage')
    wrapper.unmount()
  })

  it('keeps safe cards and labels unavailable totals and charts instead of displaying zero', async () => {
    getSnapshotV2.mockResolvedValue({
      stats: {
        ...createDashboardStats(),
        total_api_keys: 17,
        today_tokens: 321,
        total_tokens: null,
        total_actual_cost: null,
        average_duration_ms: null,
        usage_availability: { total: false, today: true, hourly: true, performance: true }
      },
      unavailable_sections: ['trend', 'models']
    })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true,
      TokenUsageTrend: true
    } } })
    await flushPromises()
    expect(wrapper.text()).toContain('17')
    expect(wrapper.text()).toContain('321')
    expect(wrapper.find('[data-testid="usage-partial-notice"]').text()).toContain('admin.dashboard.partialUsage')
    expect(wrapper.find('[data-testid="total-tokens"]').text()).toBe('admin.dashboard.unavailable')
    expect(wrapper.find('[data-testid="charts-unavailable"]').exists()).toBe(true)
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).exists()).toBe(false)
    expect(getUserUsageTrend).not.toHaveBeenCalled()
    expect(getUserSpendingRanking).not.toHaveBeenCalled()

    getSnapshotV2.mockResolvedValue({ trend: [], models: [] })
    const picker = wrapper.findComponent({ name: 'DateRangePicker' })
    picker.vm.$emit('update:startDate', '2026-10-28')
    picker.vm.$emit('update:endDate', '2026-10-29')
    picker.vm.$emit('change', { startDate: '2026-10-28', endDate: '2026-10-29', preset: null })
    await flushPromises()
    expect(wrapper.find('[data-testid="charts-unavailable"]').exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(true)
    expect(getUserUsageTrend).toHaveBeenCalledTimes(1)
    expect(getUserSpendingRanking).toHaveBeenCalledTimes(1)
  })

  it('distinguishes missing verified values from measured zeros', async () => {
    getSnapshotV2.mockResolvedValue({
      stats: {
        ...createDashboardStats(),
        usage_availability: { today: false, total: false, hourly: true, performance: true },
        verified_totals: {
          start_date: '2026-12-14', end_date: '2026-12-14', timezone: 'UTC',
          total_requests: 0, total_tokens: 0, total_actual_cost: 0, total_account_cost: null,
          total_cost: 0, average_duration_ms: null
        }
      }
    })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    const verified = wrapper.get('[data-testid="verified-totals"]')
    expect(verified.findAll('dd').map(node => node.text())).toEqual([
      '0', '0', 'admin.dashboard.unavailable', '0.0000 Credit', 'admin.dashboard.unavailable', '0.0000 Credit'
    ])
    wrapper.unmount()
  })

  it('keeps verified models and user trends when the overall trend is unavailable', async () => {
    getSnapshotV2.mockResolvedValue({
      stats: { ...createDashboardStats(), today_account_cost: undefined, rpm: undefined },
      unavailable_sections: ['trend'],
      models: [{ model: 'verified-model', requests: 2, total_tokens: 5 }]
    })
    getUserUsageTrend.mockResolvedValue({
      trend: [{ date: '2026-01-01', user_id: 2, username: 'test-user', requests: 2, tokens: 5, cost: 1, actual_cost: 1 }]
    })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    expect(wrapper.getComponent({ name: 'ModelDistributionChart' }).props('modelStats')).toEqual([
      { model: 'verified-model', requests: 2, total_tokens: 5 }
    ])
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([5])
    expect(wrapper.get('[title="admin.dashboard.accountCost"]').text()).toBe('admin.dashboard.unavailable')
    expect(wrapper.text()).toContain('admin.dashboard.unavailableRPM')
    expect(wrapper.text()).toContain('0 TPM')
    expect(getUserSpendingRanking).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it.each(['pending', 'failed'])('keeps a %s card refresh when changing the chart range', async state => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const fresh = { ...createDashboardStats(), usage_basis: 'local', total_tokens: 456 }
    let finish!: (value: unknown) => void
    getSnapshotV2.mockResolvedValueOnce(partialSnapshot)
      .mockImplementationOnce(() => state === 'pending'
        ? new Promise(resolve => { finish = resolve }) : Promise.reject(new Error('refresh failed')))
      .mockImplementationOnce(({ include_stats }) => ({
        stats: include_stats ? fresh : undefined, trend: [{ date: '2026-12-21', requests: 9 }], models: []
      }))
    const wrapper = mount(DashboardView, { global: { stubs: { ...chartStubs, TokenUsageTrend: true } } })
    try {
      await flushPromises()
      await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
      await flushPromises()
      if (state === 'failed') expect(wrapper.get('[role="alert"]').text()).toContain('admin.dashboard.failedToLoad')
      const picker = wrapper.getComponent({ name: 'DateRangePicker' })
      picker.vm.$emit('change', { startDate: '2026-12-21', endDate: '2026-12-21', preset: 'today' })
      await flushPromises()
      if (state === 'pending') finish(partialSnapshot)
      await flushPromises()
      expect(wrapper.get('[data-testid="total-tokens"]').text()).toBe('456')
      expect(wrapper.find('[role="alert"]').exists()).toBe(false)
      expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props('trendData')).toEqual([{ date: '2026-12-21', requests: 9 }])
      picker.vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-20', preset: 'yesterday' })
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ include_stats: false }))
    } finally {
      wrapper.unmount()
      error.mockRestore()
    }
  })

  it('ignores an older snapshot that reports a gap after the current range loads', async () => {
    let finishOlder!: (value: { unavailable_sections: string[] }) => void
    getSnapshotV2
      .mockResolvedValueOnce({ stats: createDashboardStats(), trend: [], models: [] })
      .mockReturnValueOnce(new Promise(resolve => { finishOlder = resolve }))
      .mockResolvedValueOnce({ trend: [{ date: '2026-12-16', requests: 7 }], models: [] })

    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    const picker = wrapper.getComponent({ name: 'DateRangePicker' })
    for (const date of ['2026-12-15', '2026-12-16']) {
      picker.vm.$emit('update:startDate', date)
      picker.vm.$emit('update:endDate', date)
      picker.vm.$emit('change', { startDate: date, endDate: date, preset: null })
      await flushPromises()
    }

    finishOlder({ unavailable_sections: ['trend', 'models'] })
    await flushPromises()
    expect(wrapper.find('[data-testid="charts-unavailable"]').exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props('trendData')).toEqual([{ date: '2026-12-16', requests: 7 }])
    expect(getUserSpendingRanking).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('switches metrics and ignores a stale tokens response', async () => {
    let resolveTokens!: (value: any) => void
    getUserUsageTrend.mockImplementationOnce(() => new Promise(resolve => { resolveTokens = resolve }))
    getUserUsageTrend.mockResolvedValueOnce({ trend: [{ date: '2026-01-01', user_id: 2, username: 'spender', email: '', requests: 1, tokens: 10, cost: 5, actual_cost: 5 }] })
    const wrapper = mount(DashboardView, {
      global: { stubs: {
        AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
        Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true,
        TokenUsageTrend: true
      } }
    })
    await flushPromises()
    expect(getUserUsageTrend).toHaveBeenCalledWith(expect.objectContaining({ metric: 'tokens', limit: 12 }))
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    expect(getUserUsageTrend).toHaveBeenCalledWith(expect.objectContaining({ metric: 'actual_cost', limit: 12 }))
    await flushPromises()
    const chart = wrapper.findComponent({ name: 'Line' })
    expect(chart.props('data').datasets[0].data).toEqual([5])
    const options = chart.props('options')
    expect(options.scales.y.ticks.callback(5)).toBe('5.00 Credit')
    expect(options.plugins.tooltip.callbacks.label({ dataset: { label: 'spender' }, raw: 1234.56 }))
      .toBe('spender: 1234.56 Credit')
    expect(options.plugins.tooltip.callbacks.label({ dataset: { label: 'spender' }, raw: null }))
      .not.toContain('0.00 Credit')
    expect(wrapper.get('[title="admin.dashboard.accountCost"]').text()).toBe('$0.0000')
    resolveTokens({ trend: [{ date: '2026-01-01', user_id: 1, username: 'tokens', email: '', requests: 1, tokens: 100, cost: 1, actual_cost: 1 }] })
    await flushPromises()
    expect(chart.props('data').datasets[0].data).toEqual([5])
  })

  it('distinguishes archived usage from billing verification and the separate interval in both languages', () => {
    expect(zh.dashboard.archivedUsageHint).toContain('{days} 天的归档日报')
    expect(zh.dashboard.archivedUsageHint).toContain('仅供参考，计费单独核验')
    expect(en.dashboard.archivedUsageHint).toContain('archived daily reports ({days} in total)')
    expect(en.dashboard.archivedUsageHint).toContain('for reference only. Billing is verified separately.')
    expect(zh.dashboard.intervalCoverage).toContain('本区间汇总')
    expect(en.dashboard.intervalCoverage).toContain('This summary')
  })

  it('labels actual spending in Credit in both languages', () => {
    expect(en.dashboard.actualSpending).toBe('Actual spending (Credit)')
    expect(zh.dashboard.actualSpending).toBe('实际消费 (Credit)')
  })

  it('keeps the server bucket order across a two-hour clock rollback', async () => {
    const dates = ['01:00', '02:00', '01:00 (2)', '02:00 (2)', '03:00'].map(hour => '2026-10-25 ' + hour)
    getUserUsageTrend.mockResolvedValue({ trend: dates.map((date, index) => ({
      date, user_id: 1, username: 'one', tokens: index + 1, actual_cost: index
    })) })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    const chart = wrapper.getComponent({ name: 'Line' }).props('data')
    expect(chart.labels).toEqual(dates)
    expect(chart.datasets[0].data).toEqual([1, 2, 3, 4, 5])
    wrapper.unmount()
  })

  it('keeps gaps distinct from zero spending', async () => {
    getUserUsageTrend.mockResolvedValue({ trend: [
      { date: '2026-12-19', user_id: 1, username: 'one', tokens: 1, actual_cost: 0 },
      { date: '2026-12-20', user_id: 1, username: 'one', tokens: 2, actual_cost: null }
    ] })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, DateRangePicker: true, Select: true, ModelDistributionChart: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    await flushPromises()
    expect(wrapper.getComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([0, null])
    wrapper.unmount()
  })

  it('shares one exact rolling interval across requests and renews it on refresh', async () => {
    vi.setSystemTime(new Date('2026-12-20T12:56:54.334Z'))
    getSnapshotV2.mockImplementation(() => {
      vi.setSystemTime(new Date(Date.now() + 3000))
      return { stats: createDashboardStats(), trend: [], models: [{ model: 'model-a', requests: 1, total_tokens: 5 }] }
    })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, Select: true, TokenUsageTrend: true
    } } })
    await flushPromises()

    const range = { start_time: '2026-12-19T12:56:54.334Z', end_time: '2026-12-20T12:56:54.334Z' }
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ ...range, granularity: 'hour' }))
    wrapper.getComponent({ name: 'ModelDistributionChart' }).vm.$emit('ranking-click', { user_id: 42 })
    expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { user_id: '42', ...range } })
    await wrapper.get('.model-table tbody button').trigger('click')
    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking, getUserBreakdown]) {
      expect(request.mock.calls[0][0]).toMatchObject(range)
      expect(request.mock.calls[0][0].start_date).toBeUndefined()
      expect(request.mock.calls[0][0].end_date).toBeUndefined()
    }
    await wrapper.findAll('button').find(button => button.text() === 'admin.dashboard.actualSpending')!.trigger('click')
    expect(getUserUsageTrend).toHaveBeenLastCalledWith(expect.objectContaining({ ...range, metric: 'actual_cost' }))

    vi.setSystemTime(new Date('2026-12-21T12:00:01.500Z'))
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    const renewed = { start_time: '2026-12-20T12:00:01.500Z', end_time: '2026-12-21T12:00:01.500Z' }
    expect(wrapper.get('.model-table tbody button').attributes('aria-expanded')).toBe('false')
    await wrapper.get('.model-table tbody button').trigger('click')
    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking, getUserBreakdown]) {
      expect(request).toHaveBeenLastCalledWith(expect.objectContaining(renewed))
    }
    wrapper.unmount()
  })

  it('drops in-flight model details on refresh even when the exact interval stays fixed', async () => {
    getSnapshotV2.mockResolvedValueOnce(partialSnapshot).mockResolvedValue({
      stats: createDashboardStats(), trend: [], models: [{ model: 'model-a', requests: 1, total_tokens: 5 }]
    })
    let rejectBreakdown!: (error: unknown) => void
    getUserBreakdown.mockReturnValueOnce(new Promise((_, reject) => { rejectBreakdown = reject }))
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, Icon: true, Select: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    await wrapper.get('[data-testid="usage-coverage-select"]').trigger('click')
    await flushPromises()
    await wrapper.get('.model-table tbody button').trigger('click')
    expect(getUserBreakdown).toHaveBeenCalledWith(expect.objectContaining(verifiedSegment))
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    rejectBreakdown({ status: 503, reason: 'usage_stats_incomplete', details: coverage })
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.get('.model-table tbody button').attributes('aria-expanded')).toBe('false')
    wrapper.unmount()
  })

  it('invalidates stale whole-window results when a model drill-down observes a new gap', async () => {
    getSnapshotV2.mockResolvedValue({
      stats: createDashboardStats(), trend: [], models: [{ model: 'model-a', requests: 1, total_tokens: 5 }]
    })
    getUserBreakdown.mockRejectedValueOnce({ status: 503, reason: 'usage_stats_incomplete', details: coverage })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, Icon: true, Select: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    await wrapper.get('.model-table tbody button').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="usage-coverage-notice"]').text()).toContain('usageCoverage.reasons.billing_usage_gap')
    expect(wrapper.find('.model-table').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('admin.dashboard.recentUsage')
    wrapper.unmount()
  })

  it('reports incomplete model details separately from a verified empty result', async () => {
    getSnapshotV2.mockResolvedValue({
      stats: createDashboardStats(), trend: [], models: [{ model: 'model-a', requests: 1, total_tokens: 5 }]
    })
    getUserBreakdown.mockRejectedValueOnce({ status: 503, reason: 'usage_stats_incomplete' })
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, Select: true, TokenUsageTrend: true
    } } })
    await flushPromises()
    await wrapper.get('.model-table tbody button').trigger('click')
    await flushPromises()
    const table = wrapper.get('.model-table')
    expect(table.text()).toContain('admin.dashboard.chartsUnavailable')
    expect(table.text()).not.toContain('admin.dashboard.noDataAvailable')
    expect(table.text()).not.toContain('$0.0000')
    await table.get('button').trigger('click')
    await table.get('button').trigger('click')
    await flushPromises()
    expect(table.text()).toContain('admin.dashboard.noDataAvailable')

    getUserBreakdown.mockResolvedValueOnce({ users: [{
      user_id: 1, requests: 10, total_tokens: 2000, actual_cost: 1500.25, cost: 2000.5, account_cost: null
    }] })
    await table.get('button').trigger('click')
    await table.get('button').trigger('click')
    await flushPromises()
    const details = table.get('table')
    expect(details.text()).toContain('1500.25 Credit')
    expect(details.text()).toContain('2000.50 Credit')
    expect(details.text()).toContain('admin.dashboard.unavailable')
    expect(details.text()).not.toContain('$0.0000')
    wrapper.unmount()
  })

  it('uses the same rolling 168 hours for charts and drill-downs and renews on refresh', async () => {
    vi.setSystemTime(new Date('2026-03-10T15:30:00.123Z'))
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, Select: true, TokenUsageTrend: true, ModelDistributionChart: true
    } } })
    await flushPromises()
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.last7Days')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    const range = { start_time: '2026-03-03T15:30:00.123Z', end_time: '2026-03-10T15:30:00.123Z' }
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ ...range, granularity: 'day' }))
    const chart = wrapper.getComponent({ name: 'ModelDistributionChart' })
    expect(chart.props('filters')).toEqual(range)
    chart.vm.$emit('ranking-click', { user_id: 42 })
    expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { user_id: '42', ...range } })

    vi.setSystemTime(new Date('2026-03-10T16:00:00.234Z'))
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking]) {
      expect(request).toHaveBeenLastCalledWith(expect.objectContaining({
        start_time: '2026-03-03T16:00:00.234Z', end_time: '2026-03-10T16:00:00.234Z'
      }))
    }
    wrapper.unmount()
  })

  it('uses calendar days for manual dates even when they match the rolling preset', async () => {
    vi.setSystemTime(new Date(2026, 11, 20, 17, 30))
    const wrapper = mount(DashboardView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LoadingSpinner: true,
      Icon: true, Select: true, TokenUsageTrend: true, ModelDistributionChart: true
    } } })
    await flushPromises()
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.get('input[type=date]').setValue('2026-12-18')
    await wrapper.get('input[type=date]').setValue('2026-12-19')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(wrapper.get('.date-picker-trigger').text()).not.toContain('dates.last24Hours')
    wrapper.getComponent({ name: 'ModelDistributionChart' }).vm.$emit('ranking-click', { user_id: 42 })
    expect(push).toHaveBeenLastCalledWith({
      path: '/admin/usage', query: { user_id: '42', start_date: '2026-12-19', end_date: '2026-12-20' }
    })
    vi.setSystemTime(new Date(2026, 11, 21, 0, 1))
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()

    for (const request of [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking]) {
      for (const [params] of request.mock.calls.slice(1)) {
        expect(params).toMatchObject({ start_date: '2026-12-19', end_date: '2026-12-20' })
        expect(params.start_time).toBeUndefined()
        expect(params.end_time).toBeUndefined()
      }
    }

    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'dates.last24Hours')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({
      start_time: new Date(2026, 11, 20, 0, 1).toISOString(), end_time: new Date(2026, 11, 21, 0, 1).toISOString()
    }))
    wrapper.unmount()
  })
})
