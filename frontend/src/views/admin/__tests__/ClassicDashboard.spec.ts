import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick, ref } from 'vue'
import { setClassic } from '@/composables/useInterface'
import DashboardView from '../DashboardView.vue'

const { getSnapshotV2, push, t } = vi.hoisted(() => ({
  getSnapshotV2: vi.fn(), push: vi.fn(), t: vi.fn((key: string) => key)
}))
const canUseBatchImage = ref(false)
vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage, refreshBatchImageAccess: vi.fn() })
}))
vi.mock('@/api/admin', () => ({
  adminAPI: { dashboard: {
    getSnapshotV2,
    getUserUsageTrend: async () => ({ trend: [] }),
    getUserSpendingRanking: async () => ({ ranking: [] })
  } }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t })
}))

const stats = {
  total_api_keys: 17, active_api_keys: 13, total_accounts: 11, normal_accounts: 9, error_accounts: 2,
  today_requests: 100, total_requests: 200, today_new_users: 3, total_users: 7, active_users: 4,
  today_tokens: 123, today_actual_cost: 1, today_account_cost: 2, today_cost: 3,
  total_tokens: 456, total_actual_cost: 4, total_account_cost: 5, total_cost: 6,
  rpm: 8, tpm: 99, average_duration_ms: 20
}
const stubs = {
  AppLayout: { template: '<div><slot /></div>' },
  DateRangePicker: true, Select: true, ModelDistributionChart: true, TokenUsageTrend: true
}

describe('classic admin dashboard', () => {
  afterEach(() => {
    setClassic(false)
    canUseBatchImage.value = false
    vi.clearAllMocks()
  })

  it('switches the existing snapshot to the classic card and chart layout with gated actions', async () => {
    getSnapshotV2.mockResolvedValue({ stats, trend: [], models: [] })
    const wrapper = mount(DashboardView, { global: { stubs } })
    await flushPromises()
    expect(wrapper.find('.gateway-dashboard').exists()).toBe(true)
    setClassic(true)
    await flushPromises()
    expect(wrapper.find('.gateway-dashboard').exists()).toBe(false)
    const rows = wrapper.findAll('.grid.grid-cols-2.gap-4')
    expect(rows).toHaveLength(2)
    for (const row of rows) {
      expect(row.classes()).toContain('lg:grid-cols-4')
      expect(row.findAll('.card svg')).toHaveLength(4)
    }
    expect(wrapper.get('.grid.gap-6').classes()).toContain('lg:grid-cols-2')
    expect(wrapper.get('.grid.gap-6').findAllComponents({ name: 'TokenUsageTrend' })).toHaveLength(1)
    expect(wrapper.get('.grid.gap-6').findAllComponents({ name: 'ModelDistributionChart' })).toHaveLength(1)
    expect(wrapper.findAll('[title="admin.dashboard.actual"]').map(el => el.text())).toEqual(['1.00 Credit', '4.00 Credit'])
    expect(wrapper.findAll('[title="admin.dashboard.accountCost"]').map(el => el.text())).toEqual(['$2.00', '$5.00'])
    expect(wrapper.findAll('[title="admin.dashboard.standard"]').map(el => el.text())).toEqual(['3.00 Credit', '6.00 Credit'])
    expect(wrapper.text()).not.toContain('admin.dashboard.batchImage')
    await wrapper.findAll('button').find(button => button.text().includes('admin.dashboard.groupPricing'))!.trigger('click')
    expect(push).toHaveBeenCalledWith('/admin/groups')
    canUseBatchImage.value = true
    await nextTick()
    await wrapper.findAll('button').find(button => button.text().includes('admin.dashboard.batchImage'))!.trigger('click')
    expect(push).toHaveBeenCalledWith('/batch-image')
    setClassic(false)
    await nextTick()
    expect(wrapper.find('.gateway-dashboard').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('admin.dashboard.quickActions')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it.each([true, false])('shows small Credit amounts and USD account costs in classic=%s', async classic => {
    setClassic(classic)
    getSnapshotV2.mockResolvedValue({
      stats: { ...stats, today_actual_cost: 0.0000123, today_account_cost: 0.0000234, today_cost: 0.0000345 },
      trend: [], models: [],
    })
    const wrapper = mount(DashboardView, { global: { stubs } })
    await flushPromises()
    expect(wrapper.get('[title="admin.dashboard.actual"]').text()).toBe('0.0000123 Credit')
    expect(wrapper.get('[title="admin.dashboard.accountCost"]').text()).toBe('$0.0000234')
    expect(wrapper.get('[title="admin.dashboard.standard"]').text()).toBe('0.0000345 Credit')
    wrapper.unmount()
  })

  it.each([
    { classic: true, recentVerified: true }, { classic: false, recentVerified: true },
    { classic: true, recentVerified: false }, { classic: false, recentVerified: false }
  ])('shows local totals independently of verification in classic=$classic, recentVerified=$recentVerified', async ({ classic, recentVerified }) => {
    setClassic(classic)
    const recent = { start_time: '2026-12-21T01:30:37.543+08:00', end_time: '2026-12-22T01:30:37.543+08:00' }
    getSnapshotV2.mockResolvedValueOnce({
      stats: { ...stats, hourly_active_users: 23, usage_basis: 'local',
        usage_availability: { today: recentVerified, total: false, performance: recentVerified, hourly: recentVerified },
        verified_totals: { start_date: '2026-12-21', end_date: '2026-12-21', timezone: 'Asia/Shanghai',
          total_requests: 25, total_tokens: 89, total_actual_cost: 1, total_cost: 2, total_account_cost: 3, average_duration_ms: 400 }
      }, trend: [], models: [],
      usage_coverage: recentVerified ? {
        basis: 'local', timezone: 'Asia/Shanghai', segments: [recent], covered: [recent], excluded: []
      } : undefined
    })
    const wrapper = mount(DashboardView, { global: { stubs } })
    await flushPromises()
    expect(wrapper.text()).toContain(classic ? 'common.total: 200' : 'common.total 200')
    expect(wrapper.get('[data-testid="total-tokens"]').text()).toBe('456')
    expect(wrapper.get('[data-testid="verified-totals"]').text()).toContain('2026-12-21 → 2026-12-21')
    expect(wrapper.text()).toContain('usageCoverage.localCards')
    expect(wrapper.text()).not.toContain('admin.dashboard.partialUsage')
    expect(wrapper.text()).not.toContain('admin.dashboard.unavailable')
    expect(wrapper.text()).toContain('20ms')
    expect(wrapper.text()).toContain('4 usageCoverage.activeToday')
    expect(wrapper.text()).toContain('23 usageCoverage.activeThisHour')
    expect(wrapper.findAll('[title="admin.dashboard.actual"]').map(el => el.text())).toEqual(['1.00 Credit', '4.00 Credit'])
    expect(wrapper.findAll('[title="admin.dashboard.accountCost"]').map(el => el.text())).toEqual(['$2.00', '$5.00'])
    expect(wrapper.findAll('[title="admin.dashboard.standard"]').map(el => el.text())).toEqual(['3.00 Credit', '6.00 Credit'])
    expect(wrapper.text()).toContain('99')
    wrapper.unmount()
  })

  it.each([{ classic: true, days: 1 }, { classic: false, days: 105 }])(
    'keeps archive attribution with all-time cards when chart dates change in classic=$classic', async ({ classic, days }) => {
      setClassic(classic)
      const local = { ...stats, usage_basis: 'local', hourly_active_users: 23 }
      const day = { start_time: '2026-12-20T00:00:00+08:00', end_time: '2026-12-21T00:00:00+08:00' }
      getSnapshotV2.mockReset().mockResolvedValueOnce({
        stats: { ...local, archived_daily_days: days,
          usage_availability: { total: false, today: true, hourly: true, performance: true },
          verified_totals: { start_date: '2026-12-21', end_date: '2026-12-22', timezone: 'Asia/Shanghai',
            total_requests: 25, total_tokens: 89, total_actual_cost: 1, total_cost: 2, total_account_cost: 3, average_duration_ms: 400 }
        }, trend: [], models: []
      }).mockResolvedValueOnce({
        usage_coverage: { basis: 'local', timezone: 'Asia/Shanghai', billing_review_until: day.end_time,
          segments: [day], covered: [day], excluded: [] }, trend: [], models: []
      }).mockResolvedValueOnce({ stats: local, trend: [], models: [] })
      const wrapper = mount(DashboardView, { global: { stubs } })
      await flushPromises()
      expect(t).toHaveBeenCalledWith('admin.dashboard.archivedUsageHint', { days })
      expect(wrapper.text()).not.toContain('usageCoverage.localCards')
      expect(wrapper.get('[data-testid="verified-totals"]').text()).toContain('2026-12-21 → 2026-12-22')
      expect(wrapper.text()).toContain(classic ? 'common.total: 200' : 'common.total 200')
      expect(wrapper.text()).toContain('20ms')
      expect(wrapper.findAll('[title="admin.dashboard.actual"]').map(el => el.text())).toEqual(['1.00 Credit', '4.00 Credit'])
      expect(wrapper.findAll('[title="admin.dashboard.accountCost"]').map(el => el.text())).toEqual(['$2.00', '$5.00'])
      expect(wrapper.findAll('[title="admin.dashboard.standard"]').map(el => el.text())).toEqual(['3.00 Credit', '6.00 Credit'])
      expect(wrapper.text()).toContain('23 usageCoverage.activeThisHour')
      expect(wrapper.text()).toContain('99')
      const picker = wrapper.getComponent({ name: 'DateRangePicker' })
      picker.vm.$emit('update:startDate', '2026-12-20')
      picker.vm.$emit('update:endDate', '2026-12-20')
      picker.vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-20', preset: null })
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({
        include_stats: false, start_date: '2026-12-20', end_date: '2026-12-20'
      }))
      expect(wrapper.get('[data-testid="total-tokens"]').text()).toBe('456')
      expect(wrapper.text()).toContain('admin.dashboard.archivedUsageHint')
      expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
      expect(wrapper.text()).not.toContain('usageCoverage.billingExportPending')
      await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('usageCoverage.localCards')
      expect(wrapper.text()).not.toContain('admin.dashboard.archivedUsageHint')
      wrapper.unmount()
    }
  )

  it.each([true, false])('separates verified calendar days from today and all-time values in classic=%s', async classic => {
    setClassic(classic)
    getSnapshotV2.mockResolvedValueOnce({
      stats: {
        ...stats,
        usage_availability: { today: true, total: false, performance: true, hourly: true },
        verified_totals: {
          start_date: '2026-11-02', end_date: '2026-12-14', timezone: 'Asia/Shanghai',
          total_requests: 432, total_tokens: 765, total_actual_cost: 8, total_account_cost: 3.25,
          total_cost: 12, average_duration_ms: 291
        }
      }
    }).mockResolvedValueOnce({ stats })
    const wrapper = mount(DashboardView, { global: { stubs } })
    await flushPromises()
    const verified = wrapper.get('[data-testid="verified-totals"]')
    expect(verified.text()).toContain('usageCoverage.verifiedTotalsHint')
    expect(verified.text()).toContain('2026-11-02 → 2026-12-14 (Asia/Shanghai)')
    expect(verified.findAll('dd').map(node => node.text())).toEqual([
      '432', '765', '291ms', '8.00 Credit', '$3.25', '12.00 Credit'
    ])
    expect(wrapper.get('[data-testid="total-tokens"]').text()).toBe('admin.dashboard.unavailable')
    expect(wrapper.get('[title="admin.dashboard.actual"]').text()).toBe('1.00 Credit')
    expect(wrapper.text()).not.toContain('4.00 Credit')
    expect(wrapper.text()).not.toContain('20ms')

    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="verified-totals"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="usage-partial-notice"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="total-tokens"]').text()).toBe('456')
    expect(wrapper.text()).toContain('20ms')
    wrapper.unmount()
  })

  it.each([true, false])('labels independent activity and response windows in classic=%s', async classic => {
    setClassic(classic)
    getSnapshotV2.mockResolvedValueOnce({
      stats: { ...stats, hourly_active_users: 23,
        usage_availability: { today: true, total: false, performance: true, hourly: false },
        verified_totals: { start_date: '2026-12-14', end_date: '2026-12-19', accepted_date: '2026-12-14',
          timezone: 'Asia/Shanghai', total_requests: 123, total_tokens: 234, total_actual_cost: 1,
          total_cost: 2, total_account_cost: 3, average_duration_ms: 400 }
      }
    }).mockResolvedValueOnce({ stats: { ...stats, hourly_active_users: 23 } })
    const wrapper = mount(DashboardView, { global: { stubs } })
    await flushPromises()
    const verified = wrapper.get('[data-testid="verified-totals"]')
    expect(verified.text()).toContain('usageCoverage.acceptedTotalsHint')
    expect(verified.text()).toContain('admin.dashboard.acceptedDay')
    expect(wrapper.text()).toContain('usageCoverage.averageAllTime')
    expect(wrapper.text()).toContain('4 usageCoverage.activeToday')
    expect(wrapper.text()).toContain('admin.dashboard.unavailable usageCoverage.activeThisHour')
    expect(wrapper.text()).not.toContain('23 usageCoverage.activeThisHour')
    await wrapper.findAll('button').find(button => button.text() === 'common.refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('23 usageCoverage.activeThisHour')
    wrapper.unmount()
  })

  it('suppresses unavailable totals and performance without losing usable today data', async () => {
    setClassic(true)
    getSnapshotV2.mockResolvedValue({
      stats: { ...stats, today_account_cost: null, usage_availability: { today: true, total: false, performance: false, hourly: true } },
      unavailable_sections: ['trend', 'models']
    })
    const wrapper = mount(DashboardView, { global: { stubs } })
    await flushPromises()
    expect(wrapper.get('[data-testid="usage-partial-notice"]').text()).toBe('admin.dashboard.partialUsage')
    expect(wrapper.get('[data-testid="total-tokens"]').text()).toBe('admin.dashboard.unavailable')
    expect(wrapper.get('[title="admin.dashboard.accountCost"]').text()).toBe('admin.dashboard.unavailable')
    expect(wrapper.text()).toContain('1.00 Credit')
    expect(wrapper.text()).not.toContain('4.00 Credit')
    expect(wrapper.text()).not.toContain('20ms')
    expect(wrapper.text()).not.toContain('99')
    expect(wrapper.get('[data-testid="charts-unavailable"]').exists()).toBe(true)
    expect(wrapper.get('.grid.grid-cols-2').text()).toContain('17')
    wrapper.unmount()
  })
})
