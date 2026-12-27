import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import UsageView from '../UsageView.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import UsageTable from '@/components/admin/usage/UsageTable.vue'

const {
  query,
  getStats,
  getDashboardModels,
  getDashboardSnapshotV2,
  listMyErrorRequests,
  list,
  getAvailable,
  getCachePlanPreviews,
  getCachePlanPeriod,
  showError,
  showWarning,
  showSuccess,
  showInfo,
} = vi.hoisted(() => ({
  query: vi.fn(),
  getStats: vi.fn(),
  getDashboardModels: vi.fn(),
  getDashboardSnapshotV2: vi.fn(),
  listMyErrorRequests: vi.fn(),
  list: vi.fn(),
  getAvailable: vi.fn(),
  getCachePlanPreviews: vi.fn(),
  getCachePlanPeriod: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn(),
  showSuccess: vi.fn(),
  showInfo: vi.fn(),
}))

const messages: Record<string, string> = {
  'admin.dashboard.timeRange': 'Time range',
  'admin.dashboard.granularity': 'Granularity',
  'admin.dashboard.day': 'Day',
  'admin.dashboard.hour': 'Hour',
  'admin.users.columnSettings': 'Columns',
  'admin.usage.group': 'Group',
  'admin.usage.billingType': 'Billing type',
  'admin.usage.billingMode': 'Billing mode',
  'admin.usage.allTypes': 'All types',
  'admin.usage.allBillingTypes': 'All billing types',
  'admin.usage.billingTypeBalance': 'Balance',
  'admin.usage.billingTypeSubscription': 'Subscription',
  'admin.usage.allBillingModes': 'All billing modes',
  'admin.usage.billingModeToken': 'Token',
  'admin.usage.billingModePerRequest': 'Per request',
  'admin.usage.billingModeImage': 'Image',
  'admin.usage.allGroups': 'All groups',
  'admin.usage.allModels': 'All models',
  'usage.allApiKeys': 'All API Keys',
  'usage.errors.allKeys': 'All API Keys',
  'usage.tabs.usage': 'Usage records',
  'usage.tabs.errors': 'Error records',
  'usage.apiKeyFilter': 'API Key',
  'usage.model': 'Model',
  'usage.type': 'Type',
  'usage.ws': 'WS',
  'usage.stream': 'Stream',
  'usage.sync': 'Sync',
  'usage.compactionFilter': 'Request Kind',
  'usage.allCompactionTypes': 'All Requests',
  'usage.compactionOnly': 'Compaction Only',
  'usage.exporting': 'Exporting',
  'usage.exportCsv': 'Export CSV',
  'usage.failedToLoad': 'Failed to load',
  'usage.noDataToExport': 'No data',
  'usage.preparingExport': 'Preparing export',
  'usage.exportSuccess': 'Export success',
  'usage.exportFailed': 'Export failed',
  'usage.exportRateLimited': 'Rate limited',
  'common.refresh': 'Refresh',
  'common.reset': 'Reset',
}

vi.mock('@/api', () => ({
  usageAPI: {
    query,
    getStats,
    getDashboardModels,
    getDashboardSnapshotV2,
    listMyErrorRequests,
  },
  keysAPI: {
    list,
  },
  userGroupsAPI: {
    getAvailable,
    getCachePlanPreviews,
    getCachePlanPeriod,
  },
}))

const appStoreState = vi.hoisted(() => ({
  cachedPublicSettings: { allow_user_view_error_requests: true } as Record<string, unknown>,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError, showWarning, showSuccess, showInfo,
    get cachedPublicSettings() {
      return appStoreState.cachedPublicSettings
    },
  }),
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

const simpleStub = { template: '<div><slot /></div>' }
const chartStub = { template: '<div />' }

const usageLog = {
  id: 1,
  request_id: 'req-user-export',
  actual_cost: 0.092883,
  total_cost: 0.092883,
  rate_multiplier: 1,
  service_tier: 'priority',
  input_cost: 0.020285,
  output_cost: 0.00303,
  cache_creation_cost: 0.000001,
  cache_read_cost: 0.069568,
  input_tokens: 4057,
  output_tokens: 101,
  cache_creation_tokens: 4,
  cache_read_tokens: 278272,
  cache_creation_5m_tokens: 0,
  cache_creation_1h_tokens: 0,
  image_count: 0,
  image_size: null,
  first_token_ms: 12,
  duration_ms: 345,
  created_at: '2026-03-08T00:00:00Z',
  model: 'gpt-5.4',
  reasoning_effort: null,
  ip_address: '203.0.113.10',
  api_key: { name: 'demo-key' },
  billing_mode: 'token',
  request_type: 'sync',
  stream: false,
  native_compaction_v2: false,
}

function mountUsageView() {
  return mount(UsageView, {
    global: {
      stubs: {
        AppLayout: simpleStub,
        Pagination: true,
        Select: true,
        DateRangePicker: true,
        Icon: true,
        UsageStatsCards: { name: 'UsageStatsCards', props: ['stats'], template: '<div />' },
        UsageTable: { ...chartStub, props: ['columns', 'data'] },
        UserErrorRequestsTable: { name: 'UserErrorRequestsTable', props: ['rows', 'total', 'loading'], template: '<div />' },
        ModelDistributionChart: { ...chartStub, name: 'ModelDistributionChart' },
        GroupDistributionChart: { ...chartStub, name: 'GroupDistributionChart' },
        EndpointDistributionChart: { ...chartStub, name: 'EndpointDistributionChart' },
        TokenUsageTrend: { name: 'TokenUsageTrend', props: ['trendData', 'granularity', 'coverage'], template: '<div class="trend" />' },
      },
    },
  })
}

describe('user UsageView', () => {
  beforeEach(() => {
    query.mockReset()
    getStats.mockReset()
    getDashboardModels.mockReset()
    getDashboardSnapshotV2.mockReset()
    listMyErrorRequests.mockReset()
    list.mockReset()
    getAvailable.mockReset()
    getCachePlanPreviews.mockReset().mockResolvedValue([])
    getCachePlanPeriod.mockReset()
    showError.mockReset()
    showWarning.mockReset()
    showSuccess.mockReset()
    showInfo.mockReset()

    query.mockResolvedValue({ items: [usageLog], total: 1, pages: 1 })
    getStats.mockResolvedValue({
      total_requests: 1,
      total_input_tokens: 10,
      total_output_tokens: 20,
      total_cache_tokens: 0,
      total_tokens: 30,
      total_cost: 0.1,
      total_actual_cost: 0.08,
      average_duration_ms: 12,
      endpoints: [],
      upstream_endpoints: [],
      endpoint_paths: [],
    })
    getDashboardModels.mockResolvedValue({
      models: [{ model: 'gpt-5.4', requests: 1, input_tokens: 10, output_tokens: 20, cache_creation_tokens: 0, cache_read_tokens: 0, total_tokens: 30, cost: 0.1, actual_cost: 0.08 }],
      start_date: '2026-03-08',
      end_date: '2026-03-08',
    })
    getDashboardSnapshotV2.mockResolvedValue({
      generated_at: '2026-03-08T00:00:00Z',
      start_date: '2026-03-08',
      end_date: '2026-03-08',
      granularity: 'hour',
      trend: [],
      groups: [],
    })
    listMyErrorRequests.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })
    list.mockResolvedValue({ items: [{ id: 1, name: 'demo-key' }], total: 1, page: 1, page_size: 100, pages: 1 })
    getAvailable.mockResolvedValue([{ id: 1, name: 'default' }])
  })

  it('keeps the optional preview isolated from usage records and clears it when visibility changes', async () => {
    const row = Object.freeze({ ...usageLog, group_id: 1, cache_read_tokens: 30, cache_creation_tokens: 5, input_tokens: 70 })
    query.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    getCachePlanPreviews.mockResolvedValueOnce([{ group_id: 1, target_pct: 95, include_writes: false }])
    const wrapper = mountUsageView()
    await flushPromises()
    expect(wrapper.get('[data-testid="customer-cache-plan"]').text()).toContain('95%')
    expect(wrapper.get('[data-testid="additional-cache-input"]').text()).toBe('65')
    expect(wrapper.getComponent(UsageTable).props('data')).toEqual([row])
    await wrapper.findAll('button').find(button => button.text() === 'Refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="customer-cache-plan"]').exists()).toBe(false)
    expect(wrapper.getComponent(UsageTable).props('data')).toEqual([row])
    wrapper.unmount()
  })

  it('refreshes group names on a new grant without reloading keys or querying known groups twice', async () => {
    query.mockResolvedValue({ items: [{ ...usageLog, group_id: 2 }], total: 1, pages: 1 })
    const wrapper = mountUsageView()
    await flushPromises()
    expect(wrapper.find('[data-testid="customer-cache-plan"]').exists()).toBe(false)
    getAvailable.mockResolvedValue([{ id: 2, name: 'New access' }])
    getCachePlanPreviews.mockResolvedValue([{ group_id: 2, target_pct: 95, include_writes: true, dynamic_enabled: true }])
    for (let i = 0; i < 2; i++) {
      await wrapper.findAll('button').find(button => button.text() === 'Refresh')!.trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="customer-cache-plan"]').text()).toContain('New access')
      expect(getAvailable).toHaveBeenCalledTimes(2)
    }
    expect(list).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('keeps group previews available even when the API key filter fails to load', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    try {
      list.mockRejectedValueOnce(new Error('keys unavailable'))
      query.mockResolvedValue({ items: [{ ...usageLog, group_id: 1 }], total: 1, pages: 1 })
      getCachePlanPreviews.mockResolvedValue([{ group_id: 1, target_pct: 95, include_writes: true, dynamic_enabled: true }])
      const wrapper = mountUsageView()
      await flushPromises()
      expect(wrapper.get('[data-testid="customer-cache-plan"]').text()).toContain('default')
      expect(getAvailable).toHaveBeenCalledOnce()
      wrapper.unmount()
    } finally { log.mockRestore() }
  })

  it('removes a revoked group on period denial without changing the table or its filters', async () => {
    const row = { ...usageLog, group_id: 1 }
    query.mockResolvedValue({ items: [row], total: 1, pages: 1 })
    getCachePlanPreviews.mockResolvedValueOnce([{ group_id: 1, target_pct: 95, include_writes: false, dynamic_enabled: true }])
    getCachePlanPeriod.mockRejectedValueOnce({ status: 404 })
    const wrapper = mountUsageView()
    await flushPromises()
    expect(getCachePlanPeriod).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="cache-view-period"]').trigger('click')
    await flushPromises()
    expect(getCachePlanPeriod).toHaveBeenCalledWith(1, expect.any(AbortSignal))
    expect(wrapper.find('[data-testid="customer-cache-plan"]').exists()).toBe(false)
    expect(wrapper.getComponent(UsageTable).props('data')).toEqual([row])
    expect(query).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('keeps the usage table available if the optional plan endpoint fails', async () => {
    getCachePlanPreviews.mockRejectedValueOnce(new Error('preview unavailable'))
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const wrapper = mountUsageView()
    await flushPromises()
    expect(getCachePlanPreviews).toHaveBeenCalledOnce()
    expect(wrapper.find('[data-testid="customer-cache-plan"]').exists()).toBe(false)
    expect(wrapper.getComponent(UsageTable).props('data')).toEqual([usageLog])
    expect(showError).not.toHaveBeenCalled()
    warn.mockRestore()
    wrapper.unmount()
  })

  it('discards a late preview after a refresh revokes access', async () => {
    let resolve!: (value: unknown) => void
    getCachePlanPreviews.mockReturnValueOnce(new Promise(done => { resolve = done }))
    query.mockResolvedValue({ items: [{ ...usageLog, group_id: 1 }], total: 1, pages: 1 })
    const wrapper = mountUsageView()
    await flushPromises()
    const signal = getCachePlanPreviews.mock.calls[0][0]
    await wrapper.findAll('button').find(button => button.text() === 'Refresh')!.trigger('click')
    await flushPromises()
    expect(signal.aborted).toBe(true)
    resolve([{ group_id: 1, target_pct: 95, include_writes: true, dynamic_enabled: true }])
    await flushPromises()
    expect(wrapper.find('[data-testid="customer-cache-plan"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('checks preview permissions exactly once per list load, including pagination and filtering', async () => {
    const plans = [{ group_id: 1, target_pct: 95, include_writes: false, dynamic_enabled: false }]
    getCachePlanPreviews.mockResolvedValueOnce(plans).mockResolvedValueOnce([]).mockResolvedValueOnce(plans)
    query.mockResolvedValue({ items: [{ ...usageLog, group_id: 1 }], total: 40, pages: 2 })
    const wrapper = mountUsageView()
    await flushPromises()
    const preview = () => wrapper.find('[data-testid="customer-cache-plan"]').exists()
    expect(preview()).toBe(true)
    expect(getCachePlanPreviews).toHaveBeenCalledTimes(1)
    wrapper.getComponent({ name: 'Pagination' }).vm.$emit('update:page', 2)
    await flushPromises()
    expect(query).toHaveBeenCalledTimes(2)
    expect(getCachePlanPreviews).toHaveBeenCalledTimes(2)
    expect(preview()).toBe(false)
    const filter = wrapper.findAllComponents(Select).find(select =>
      select.props('options').some((option: SelectOption) => option.label === 'All groups'))!
    filter.vm.$emit('update:modelValue', 1)
    filter.vm.$emit('change', 1)
    await flushPromises()
    expect(getCachePlanPreviews).toHaveBeenCalledTimes(3)
    expect(preview()).toBe(true)
    wrapper.unmount()
  })

  it.each([true, false])('counts all local records for a 24h window with a gap (fully unverified %s)', async (wholeWindow) => {
    const segment = { start_time: '2026-12-21T00:00:00+08:00', end_time: '2026-12-21T15:05:08.276+08:00' }
    const gap = { start_time: '2026-12-20T15:05:08.276+08:00', end_time: wholeWindow ? segment.end_time : segment.start_time, reason_code: 'billing_usage_gap' }
    const covered = wholeWindow ? [] : [segment]
    const coverage = { basis: 'local', timezone: 'Asia/Shanghai', segments: [gap, ...covered], excluded: [gap], covered }
    const metadata = { usage_basis: 'local', usage_coverage: coverage }
    const trend = [{ date: '2026-12-20 16:00', total_tokens: 123 }]
    getStats.mockResolvedValueOnce({ ...metadata, total_requests: 7, endpoints: [{ endpoint: '/v1/messages', requests: 7 }] })
    getDashboardModels.mockResolvedValueOnce({ ...metadata, models: [{ model: 'demo', requests: 7 }] })
    getDashboardSnapshotV2.mockResolvedValueOnce({ ...metadata, trend, groups: [{ group_id: 1, requests: 7 }] })
    const wrapper = mountUsageView()
    await flushPromises()
    expect(wrapper.getComponent({ name: 'UsageStatsCards' }).props('stats')).toMatchObject({ total_requests: 7 })
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props()).toMatchObject({ coverage, trendData: trend })
    for (const name of ['ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart']) {
      expect(wrapper.findComponent({ name }).exists()).toBe(true)
    }
    expect(wrapper.text().match(/usageCoverage.localLabel/g)).toHaveLength(1)
    expect(wrapper.text()).not.toContain('usage.statsUnavailable')
    expect(wrapper.findAll('button').find(b => b.text() === 'Export CSV')!.attributes('disabled')).toBeDefined()
    expect(wrapper.findAll('[data-testid="usage-coverage-select"]')).toHaveLength(covered.length)
    if (!wholeWindow) {
      await wrapper.get('[data-testid="usage-coverage-select"]').trigger('click')
      await flushPromises()
      expect(getStats).toHaveBeenLastCalledWith(expect.objectContaining(segment))
      expect(wrapper.text()).not.toContain('usageCoverage.localLabel')
    }
    wrapper.unmount()
  })

  it('labels local records for a verified range without showing an incomplete warning', async () => {
    getStats.mockResolvedValueOnce({ usage_basis: 'local', total_requests: 0 })
    const wrapper = mountUsageView()
    await flushPromises()
    expect(wrapper.text()).toContain('usageCoverage.localLabel')
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'UsageStatsCards' }).props('stats').total_requests).toBe(0)
    wrapper.unmount()
  })

  it('retains evidence and a partial hourly trend, then switches every request to the exact covered segment', async () => {
    const segment = { start_time: '2026-12-21T00:00:00+08:00', end_time: '2026-12-21T15:05:08.276+08:00' }
    const gap = { start_time: '2026-12-20T15:05:08.276+08:00', end_time: segment.start_time, reason_code: 'billing_usage_gap' }
    const coverage = { timezone: 'Asia/Shanghai', segments: [gap, segment], excluded: [gap], covered: [segment] }
    const error = { reason: 'usage_stats_incomplete', details: coverage }
    getStats.mockRejectedValueOnce(error)
    getDashboardModels.mockRejectedValueOnce(error)
    const trend = [{ date: '2026-12-21 01:00', total_tokens: 123, coverage_index: 1 }]
    getDashboardSnapshotV2.mockResolvedValueOnce({ trend, usage_coverage: coverage, section_errors: { groups: 'usage_stats_incomplete' } })
    const wrapper = mountUsageView()
    await flushPromises()
    const notice = wrapper.getComponent({ name: 'UsageCoverageNotice' })
    expect(notice.props()).toMatchObject({ coverage, scope: 'usage', rollingHours: 24, selectable: true })
    expect(wrapper.findAll('[data-testid="usage-coverage-notice"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props()).toMatchObject({ trendData: trend, coverage, granularity: 'hour' })
    for (const name of ['UsageStatsCards', 'ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart']) {
      expect(wrapper.findComponent({ name }).exists()).toBe(false)
    }
    expect(wrapper.findComponent(UsageTable).props('data')).toEqual([usageLog])
    const button = (label: string) => wrapper.findAll('button').find(b => b.text() === label)!
    expect(button('Export CSV').attributes('disabled')).toBeDefined()
    expect(query.mock.calls[0][0].require_complete).toBeUndefined()
    await button('Error records').trigger('click')
    notice.vm.$emit('select', segment)
    await flushPromises()
    const picker = wrapper.getComponent(DateRangePicker)
    expect(picker.props('exactRange')).toEqual(segment)
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    const calls = [query, getStats, getDashboardModels, getDashboardSnapshotV2, listMyErrorRequests]
    for (const api of calls) api.mockClear()
    await button('Refresh').trigger('click')
    await flushPromises()
    for (const api of calls) {
      const [params] = api.mock.calls[0]
      expect(params).toMatchObject(segment)
      expect(params.start_date).toBeUndefined()
      expect(params.end_date).toBeUndefined()
    }
    await button('Usage records').trigger('click')
    expect(button('Export CSV').attributes('disabled')).toBeUndefined()
    picker.vm.$emit('change', { startDate: '2026-12-18', endDate: '2026-12-19', preset: null })
    await flushPromises()
    expect(picker.props('exactRange')).toBeUndefined()
    expect(query.mock.calls.at(-1)![0]).toMatchObject({ start_date: '2026-12-18', end_date: '2026-12-19' })
    expect(query.mock.calls.at(-1)![0].start_time).toBeUndefined()
    wrapper.unmount()
  })

  it.each(['stats', 'trend'])('shows usage but blocks CSV until the %s billing period rolls out', async source => {
    vi.useFakeTimers()
    try {
      const range = { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' }
      vi.setSystemTime(new Date(range.end_time))
      const usage_coverage = { basis: 'local', timezone: 'Asia/Shanghai', billing_review_until: '2026-12-20T16:00:00Z',
        segments: [range], covered: [range], excluded: [] }
      if (source === 'stats') getStats.mockResolvedValueOnce({ usage_basis: 'local', usage_coverage, total_requests: 72 })
      else getDashboardSnapshotV2.mockResolvedValueOnce({ usage_coverage, trend: [] })
      const wrapper = mountUsageView()
      await flushPromises()
      const exportCSV = wrapper.findAll('button').find(b => b.text() === 'Export CSV')!
      expect(wrapper.findComponent({ name: 'UsageStatsCards' }).exists()).toBe(true)
      expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(true)
      expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
      expect(wrapper.text()).toContain('usageCoverage.billingExportPending')
      expect(exportCSV.attributes('disabled')).toBeDefined()
      await (wrapper.vm as any).exportToCSV()
      expect(query).toHaveBeenCalledTimes(1)
      let resolveCoverage!: (result: unknown) => void
      const deferred = source === 'stats' ? getStats : getDashboardSnapshotV2
      deferred.mockReturnValueOnce(new Promise(resolve => { resolveCoverage = resolve }))
      await vi.advanceTimersByTimeAsync(Date.parse('2026-12-21T16:00:00Z') - Date.now())
      await flushPromises()
      expect(exportCSV.attributes('disabled')).toBeDefined()
      await (wrapper.vm as any).exportToCSV()
      expect(query).toHaveBeenCalledTimes(2)
      resolveCoverage(source === 'stats' ? { total_requests: 0 } : { trend: [] })
      await flushPromises()
      expect(query.mock.calls.at(-1)![0].start_time).toBe('2026-12-20T16:00:00.000Z')
      expect(wrapper.text()).not.toContain('usageCoverage.billingExportPending')
      expect(exportCSV.attributes('disabled')).toBeUndefined()
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('refreshes rolling usage and export status when the unverified day leaves the window', async () => {
    vi.useFakeTimers()
    try {
      vi.setSystemTime(new Date('2026-12-21T15:59:59.999Z'))
      const gap = { start_time: '2026-12-20T15:59:59.999Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' }
      const verified = { start_time: gap.end_time, end_time: new Date().toISOString() }
      getDashboardSnapshotV2.mockResolvedValueOnce({ trend: [], usage_coverage: {
        timezone: 'Asia/Shanghai', basis: 'local', safe_from: gap.end_time, excluded: [gap], covered: [verified], segments: [gap, verified]
      } })
      const wrapper = mountUsageView()
      await flushPromises()
      const exportCSV = wrapper.findAll('button').find(b => b.text() === 'Export CSV')!
      expect(exportCSV.attributes('disabled')).toBeDefined()
      await vi.advanceTimersByTimeAsync(1)
      await flushPromises()
      for (const api of [query, getStats, getDashboardModels, getDashboardSnapshotV2]) {
        expect(api.mock.calls.at(-1)![0]).toMatchObject({ start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-21T16:00:00.000Z' })
      }
      expect(exportCSV.attributes('disabled')).toBeUndefined()
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('refreshes one rolling 24h window without expanding it to two dates', async () => {
    vi.useFakeTimers()
    try {
      vi.setSystemTime(new Date('2026-12-21T07:05:08.276Z'))
      const wrapper = mountUsageView()
      await flushPromises()
      expect(query.mock.calls[0][0]).toMatchObject({ start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' })
      vi.setSystemTime(new Date('2026-12-21T16:00:00Z'))
      await wrapper.findAll('button').find(b => b.text() === 'Refresh')!.trigger('click')
      await flushPromises()
      for (const api of [query, getStats, getDashboardModels, getDashboardSnapshotV2]) {
        expect(api.mock.calls.at(-1)![0]).toMatchObject({ start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-21T16:00:00.000Z' })
        expect(api.mock.calls.at(-1)![0].start_date).toBeUndefined()
      }
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('reloads cached error records after advancing a rolling window on the usage tab', async () => {
    listMyErrorRequests.mockResolvedValue({ items: [{ id: 1 }], total: 1 })
    const wrapper = mountUsageView()
    await flushPromises()
    const button = (label: string) => wrapper.findAll('button').find(b => b.text() === label)!
    await button('Error records').trigger('click')
    await flushPromises()
    await button('Usage records').trigger('click')
    await button('Refresh').trigger('click')
    await flushPromises()
    await button('Error records').trigger('click')
    expect(listMyErrorRequests).toHaveBeenCalledTimes(2)
    const { start_time, end_time } = getStats.mock.calls.at(-1)![0]
    expect(listMyErrorRequests.mock.calls.at(-1)![0]).toMatchObject({ start_time, end_time })
    wrapper.unmount()
  })

  it('requires completeness on each CSV page and never saves a partial export', async () => {
    // An earlier list total can predate reconciliation. The first strict page owns the export count.
    query.mockResolvedValueOnce({ items: [usageLog], total: 1, pages: 1 })
    const wrapper = mountUsageView()
    await flushPromises()
    query.mockResolvedValueOnce({ items: [usageLog], total: 1001 }).mockRejectedValueOnce({ reason: 'usage_stats_incomplete' })
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click')
    try {
      await (wrapper.vm as any).exportToCSV()
      expect(query.mock.calls.slice(1).map(([params]) => [params.page, params.require_complete])).toEqual([[1, true], [2, true]])
      expect(click).not.toHaveBeenCalled()
      expect(showError).toHaveBeenCalledWith('usageCoverage.exportIncomplete')
    } finally {
      click.mockRestore()
      wrapper.unmount()
    }
  })

  it('keeps a successful empty trend when groups are incomplete and models fail', async () => {
    getDashboardSnapshotV2.mockResolvedValueOnce({ trend: [], section_errors: { groups: 'usage_stats_incomplete' } })
    getDashboardModels.mockRejectedValueOnce(new Error('model query failed'))
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountUsageView()
    await flushPromises()
    expect(getDashboardSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ allow_partial: true }))
    expect(wrapper.find('.trend').exists()).toBe(true)
    expect(wrapper.findAll('[data-testid="usage-stats-incomplete"]')).toHaveLength(1)
    expect(wrapper.get('[role="alert"]').text()).toContain('dashboard.chartFailed')
    wrapper.unmount()
    log.mockRestore()
  })

  it('explains incomplete summary and endpoints while keeping the detail table and independent trend', async () => {
    getStats.mockRejectedValueOnce({ reason: 'usage_stats_incomplete' })
    const wrapper = mountUsageView()
    await flushPromises()
    expect(wrapper.findAll('[data-testid="usage-stats-incomplete"]')).toHaveLength(1)
    expect(wrapper.findComponent({ name: 'UsageStatsCards' }).exists()).toBe(false)
    expect(wrapper.findComponent(UsageTable).exists()).toBe(true)
    expect(wrapper.find('.trend').exists()).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === 'Refresh')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('invalidates the summary when the key changes and recovers on refresh', async () => {
    const wrapper = mountUsageView()
    await flushPromises()
    const cards = () => wrapper.findComponent({ name: 'UsageStatsCards' })
    expect(cards().props('stats').total_actual_cost).toBe(0.08)

    let rejectStats!: (error: Error) => void
    getStats.mockReturnValueOnce(new Promise((_, reject) => { rejectStats = reject }))
    const select = wrapper.findAllComponents(Select).find((item) =>
      item.props('options').some((option: SelectOption) => option.label === 'All API Keys')
    )!
    select.vm.$emit('update:modelValue', 1)
    select.vm.$emit('change', 1)
    await flushPromises()
    expect(cards().exists()).toBe(false)

    rejectStats(new Error('timeout'))
    await flushPromises()
    expect(wrapper.text()).toContain('usage.statsUnavailable')
    expect(wrapper.findComponent({ name: 'EndpointDistributionChart' }).exists()).toBe(false)
    expect(wrapper.findComponent(UsageTable).exists()).toBe(true)
    getStats.mockResolvedValueOnce({ total_actual_cost: 0 })
    await wrapper.findAll('button').find((button) => button.text() === 'Refresh')!.trigger('click')
    await flushPromises()
    expect(cards().props('stats').total_actual_cost).toBe(0)
    expect(wrapper.findComponent({ name: 'EndpointDistributionChart' }).exists()).toBe(true)
    wrapper.unmount()
  })

  it('only accepts the current error page response and loading state', async () => {
    const wrapper = mountUsageView()
    await flushPromises()
    let resolveFirst!: (result: unknown) => void
    let rejectSecond!: (error: Error) => void
    let resolveLatest!: (result: unknown) => void
    listMyErrorRequests
      .mockReturnValueOnce(new Promise((resolve) => { resolveFirst = resolve }))
      .mockReturnValueOnce(new Promise((_, reject) => { rejectSecond = reject }))
      .mockReturnValueOnce(new Promise((resolve) => { resolveLatest = resolve }))
    await wrapper.findAll('button').find((button) => button.text() === 'Error records')!.trigger('click')
    const table = wrapper.getComponent({ name: 'UserErrorRequestsTable' })
    table.vm.$emit('update:page', 2)
    table.vm.$emit('update:page', 3)
    rejectSecond(new Error('obsolete request'))
    await flushPromises()
    expect(table.props('loading')).toBe(true)
    expect(showError).not.toHaveBeenCalled()

    resolveLatest({ items: [{ id: 3 }], total: 55 })
    await flushPromises()
    resolveFirst({ items: [{ id: 1 }], total: 10 })
    await flushPromises()
    expect(table.props()).toMatchObject({ rows: [{ id: 3 }], total: 55, loading: false })
    wrapper.unmount()
  })

  it('loads logs, stats, model stats, and snapshot on first render', async () => {
    const wrapper = mountUsageView()
    await flushPromises()

    expect(wrapper.findComponent(UsageTable).props('columns').map((column: { key: string }) => column.key)).toContain('latency')
    expect(query).toHaveBeenCalled()
    expect(getStats).toHaveBeenCalled()
    expect(getDashboardModels).toHaveBeenCalled()
    expect(getDashboardSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      include_trend: true,
      include_model_stats: false,
      include_group_stats: true,
    }))
    expect(list).toHaveBeenCalledTimes(1)
    expect(list).toHaveBeenCalledWith(1, 100)
    expect(getAvailable).toHaveBeenCalled()
  })

  it('includes API keys after the first page in both record filters and queries by the selected key', async () => {
    const firstPageKeys = Array.from({ length: 100 }, (_, index) => ({
      id: index + 1,
      name: `key-${index + 1}`,
    }))
    const laterKey = { id: 101, name: 'key-from-second-page' }
    list
      .mockResolvedValueOnce({ items: firstPageKeys, total: 101, page: 1, page_size: 100, pages: 2 })
      .mockResolvedValueOnce({ items: [laterKey], total: 101, page: 2, page_size: 100, pages: 2 })

    const wrapper = mountUsageView()
    await flushPromises()

    expect(list.mock.calls).toEqual([[1, 100], [2, 100]])
    const usageKeySelect = wrapper.findAllComponents(Select).find((select) =>
      select.props('options').some((option: SelectOption) => option.label === 'All API Keys')
    )!
    expect(usageKeySelect.props('options')).toHaveLength(102)
    expect(usageKeySelect.props('options')).toContainEqual({ value: laterKey.id, label: laterKey.name })

    query.mockClear()
    usageKeySelect.vm.$emit('update:modelValue', laterKey.id)
    usageKeySelect.vm.$emit('change', laterKey.id)
    await flushPromises()

    expect(query).toHaveBeenCalledWith(
      expect.objectContaining({ api_key_id: laterKey.id, page: 1 }),
      expect.anything()
    )

    await wrapper.findAll('button').find((button) => button.text() === 'Error records')!.trigger('click')
    await flushPromises()

    const errorKeySelect = wrapper.findAllComponents(Select).find((select) =>
      select.props('options').some((option: SelectOption) => option.label === 'All API Keys')
    )!
    expect(errorKeySelect.props('options')).toHaveLength(102)
    expect(errorKeySelect.props('options')).toContainEqual({ value: laterKey.id, label: laterKey.name })

    listMyErrorRequests.mockClear()
    errorKeySelect.vm.$emit('update:modelValue', laterKey.id)
    errorKeySelect.vm.$emit('change', laterKey.id)
    await flushPromises()

    expect(listMyErrorRequests).toHaveBeenCalledWith(
      expect.objectContaining({ api_key_id: laterKey.id, page: 1 })
    )
    expect(list).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('does not request another API key page when the user has no keys', async () => {
    list.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 100, pages: 0 })

    const wrapper = mountUsageView()
    await flushPromises()

    expect(list.mock.calls).toEqual([[1, 100]])
    const keySelect = wrapper.findAllComponents(Select).find((select) =>
      select.props('options').some((option: SelectOption) => option.label === 'All API Keys')
    )!
    expect(keySelect.props('options')).toEqual([{ value: null, label: 'All API Keys' }])
    expect(getAvailable).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('stops loading API keys when a later page is empty despite an outdated page count', async () => {
    const firstPageKeys = Array.from({ length: 100 }, (_, index) => ({
      id: index + 1,
      name: `key-${index + 1}`,
    }))
    list
      .mockResolvedValueOnce({ items: firstPageKeys, total: 201, page: 1, page_size: 100, pages: 3 })
      .mockResolvedValueOnce({ items: [], total: 201, page: 2, page_size: 100, pages: 3 })

    const wrapper = mountUsageView()
    await flushPromises()

    expect(list.mock.calls).toEqual([[1, 100], [2, 100]])
    const keySelect = wrapper.findAllComponents(Select).find((select) =>
      select.props('options').some((option: SelectOption) => option.label === 'All API Keys')
    )!
    expect(keySelect.props('options')).toHaveLength(101)
    expect(keySelect.props('options')).toContainEqual({ value: 100, label: 'key-100' })
    wrapper.unmount()
  })

  it('propagates and resets the native compaction filter across page requests', async () => {
    const wrapper = mountUsageView()
    await flushPromises()

    expect((wrapper.vm as any).compactionOptions).toEqual([
      { value: null, label: 'All Requests' },
      { value: true, label: 'Compaction Only' },
    ])

    query.mockClear()
    getStats.mockClear()
    getDashboardModels.mockClear()
    getDashboardSnapshotV2.mockClear()

    ;(wrapper.vm as any).filters.native_compaction_v2 = true
    ;(wrapper.vm as any).applyFilters()
    await flushPromises()

    expect(query).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: true }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getDashboardModels).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getDashboardSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))

    query.mockClear()
    getStats.mockClear()
    getDashboardModels.mockClear()
    getDashboardSnapshotV2.mockClear()

    ;(wrapper.vm as any).resetFilters()
    await flushPromises()

    expect((wrapper.vm as any).filters.native_compaction_v2).toBeNull()
    expect(query).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: null }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getDashboardModels).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getDashboardSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
  })

  it('exports csv with current filters and without admin-only fields', async () => {
    getCachePlanPreviews.mockResolvedValueOnce([{ group_id: 1, target_pct: 100, include_writes: true, dynamic_enabled: true }])
    query.mockResolvedValue({ items: [{ ...usageLog, group_id: 1 }], total: 1, pages: 1 })
    const wrapper = mountUsageView()
    await flushPromises()
    expect(wrapper.get('[data-testid="additional-cache-input"]').text()).toBe('4,061')
    ;(wrapper.vm as any).filters.native_compaction_v2 = true

    let exportedBlob: Blob | null = null
    let csvContent = ''
    const OriginalBlob = globalThis.Blob
    vi.stubGlobal('Blob', vi.fn((parts: BlobPart[], options?: BlobPropertyBag) => {
      csvContent = parts.map((part) => String(part)).join('')
      return new OriginalBlob(parts, options)
    }))
    const originalCreateObjectURL = window.URL.createObjectURL
    const originalRevokeObjectURL = window.URL.revokeObjectURL
    window.URL.createObjectURL = vi.fn((blob: Blob | MediaSource) => {
      exportedBlob = blob as Blob
      return 'blob:usage-export'
    }) as typeof window.URL.createObjectURL
    window.URL.revokeObjectURL = vi.fn(() => {}) as typeof window.URL.revokeObjectURL
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    await (wrapper.vm as any).exportToCSV()

    expect(exportedBlob).not.toBeNull()
    expect(query).toHaveBeenCalledWith(expect.objectContaining({
      page_size: 1000,
      sort_by: 'created_at',
      sort_order: 'desc',
      native_compaction_v2: true,
    }))
    expect(clickSpy).toHaveBeenCalled()
    expect(showSuccess).toHaveBeenCalled()
    expect(csvContent.startsWith('\uFEFF')).toBe(true)
    expect(csvContent.slice(1)).toBe([
      'Time,API Key Name,Model,Reasoning Effort,Inbound Endpoint,IP Address,Type,Billing Mode,Input Tokens,Output Tokens,Cache Read Tokens,Cache Creation Tokens,Cache Hit Rate,Probe,Rate Multiplier,Billed Cost (Credit),Original Cost (Credit),Requested Group ID,Served Group ID,Failover,Attempt Count,Locked Price Version,Locked Group Multiplier,Locked Total (Credit),First Token (ms),Duration (ms),End-to-end Delivery Rate (tok/s),Output TPS',
      '2026-03-08T00:00:00Z,demo-key,gpt-5.4,-,,203.0.113.10,Sync,Token,4057,101,278272,4,98.6%,No,1,0.09288300,0.09288300,,,,,,,,12,345,303.3 tok/s,292.8 tok/s',
    ].join('\n'))
    expect(csvContent).toContain('IP Address')
    expect(csvContent).toContain('203.0.113.10')
    expect(csvContent).toContain('Billed Cost')
    expect(csvContent).toContain('Original Cost (Credit)')
    expect(csvContent).toContain('Billed Cost (Credit)')
    expect(csvContent).toContain('Locked Total (Credit)')
    expect(csvContent).not.toContain('Upstream Endpoint')
    expect(csvContent).not.toContain('account_cost')
    expect(csvContent).not.toContain('account_rate_multiplier')

    window.URL.createObjectURL = originalCreateObjectURL
    window.URL.revokeObjectURL = originalRevokeObjectURL
    vi.unstubAllGlobals()
    clickSpy.mockRestore()
  })

  it('keeps formula-injection protection for dangerous exported values', async () => {
    query.mockResolvedValue({
      items: [{ ...usageLog, api_key: { name: '-1+1' } }],
      total: 1,
      pages: 1,
    })
    const wrapper = mountUsageView()
    await flushPromises()

    let csvContent = ''
    const OriginalBlob = globalThis.Blob
    vi.stubGlobal('Blob', vi.fn((parts: BlobPart[], options?: BlobPropertyBag) => {
      csvContent = parts.map((part) => String(part)).join('')
      return new OriginalBlob(parts, options)
    }))
    const originalCreateObjectURL = window.URL.createObjectURL
    const originalRevokeObjectURL = window.URL.revokeObjectURL
    window.URL.createObjectURL = vi.fn(() => 'blob:usage-export') as typeof window.URL.createObjectURL
    window.URL.revokeObjectURL = vi.fn(() => {}) as typeof window.URL.revokeObjectURL
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    await (wrapper.vm as any).exportToCSV()

    expect(csvContent).toContain(',"\'-1+1",gpt-5.4,-,')
    expect(showSuccess).toHaveBeenCalled()

    window.URL.createObjectURL = originalCreateObjectURL
    window.URL.revokeObjectURL = originalRevokeObjectURL
    vi.unstubAllGlobals()
    clickSpy.mockRestore()
    wrapper.unmount()
  })

  it('keeps the initial filters, sort, and filename while exporting multiple pages', async () => {
    const pageResponse = { items: [usageLog], total: 1001, pages: 2 }
    query.mockResolvedValue(pageResponse)
    const wrapper = mountUsageView()
    await flushPromises()

    const datePicker = wrapper.findComponent(DateRangePicker)
    datePicker.vm.$emit('change', { startDate: '2026-03-01', endDate: '2026-03-08', preset: null })
    await flushPromises()

    let resolveFirstPage!: (value: typeof pageResponse) => void
    const firstPage = new Promise<typeof pageResponse>((resolve) => { resolveFirstPage = resolve })
    query.mockClear()
    query.mockImplementation((params, options) =>
      !options && params.page === 1 ? firstPage : Promise.resolve(pageResponse)
    )
    const originalCreateObjectURL = window.URL.createObjectURL
    const originalRevokeObjectURL = window.URL.revokeObjectURL
    window.URL.createObjectURL = vi.fn(() => 'blob:usage-export')
    window.URL.revokeObjectURL = vi.fn()
    let filename = ''
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function () {
      filename = this.download
    })

    try {
      await wrapper.findAll('button').find((button) => button.text() === 'Export CSV')!.trigger('click')
      const initialParams = { ...query.mock.calls[0][0] }
      expect(initialParams).toMatchObject({
        page: 1, page_size: 1000, start_date: '2026-03-01', end_date: '2026-03-08',
        sort_by: 'created_at', sort_order: 'desc',
      })

      const keySelect = wrapper.findAllComponents(Select).find((select) =>
        select.props('options').some((option: SelectOption) => option.label === 'All API Keys')
      )!
      keySelect.vm.$emit('update:modelValue', 1)
      keySelect.vm.$emit('change', 1)
      datePicker.vm.$emit('change', { startDate: '2026-04-01', endDate: '2026-04-08', preset: null })
      wrapper.findComponent(UsageTable).vm.$emit('sort', 'actual_cost', 'asc')
      await flushPromises()
      expect(query).toHaveBeenCalledWith(expect.objectContaining({
        api_key_id: 1, start_date: '2026-04-01', end_date: '2026-04-08',
        sort_by: 'actual_cost', sort_order: 'asc',
      }), expect.anything())

      resolveFirstPage(pageResponse)
      await flushPromises()

      const exportCalls = query.mock.calls.filter((call) => call.length === 1)
      expect.soft(exportCalls).toEqual([[initialParams], [{ ...initialParams, page: 2 }]])
      expect.soft(filename).toBe('usage_2026-03-01_to_2026-03-08.csv')
      expect(showSuccess).toHaveBeenCalledWith('Export success')
      expect(showError).not.toHaveBeenCalled()
    } finally {
      window.URL.createObjectURL = originalCreateObjectURL
      window.URL.revokeObjectURL = originalRevokeObjectURL
      clickSpy.mockRestore()
      wrapper.unmount()
    }
  })

  it('waits for Retry-After and retries the same page when export is rate limited', async () => {
    const wrapper = mountUsageView()
    await flushPromises()
    query.mockClear()
    query.mockRejectedValueOnce({ status: 429, code: 'RATE_LIMITED', retry_after_seconds: 2 })
    const originalCreateObjectURL = window.URL.createObjectURL
    const originalRevokeObjectURL = window.URL.revokeObjectURL
    window.URL.createObjectURL = vi.fn(() => 'blob:usage-export') as typeof window.URL.createObjectURL
    window.URL.revokeObjectURL = vi.fn(() => {}) as typeof window.URL.revokeObjectURL
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    vi.useFakeTimers()

    try {
      const exporting = (wrapper.vm as any).exportToCSV()
      await vi.advanceTimersByTimeAsync(1999)
      expect(query).toHaveBeenCalledTimes(1)
      expect(showInfo).toHaveBeenCalledWith('Rate limited')

      await vi.advanceTimersByTimeAsync(1)
      await exporting
      expect(query).toHaveBeenCalledTimes(2)
      expect(query.mock.calls[1]).toEqual(query.mock.calls[0])
      expect(clickSpy).toHaveBeenCalled()
      expect(showSuccess).toHaveBeenCalledWith('Export success')
      expect(showError).not.toHaveBeenCalled()
    } finally {
      vi.useRealTimers()
      window.URL.createObjectURL = originalCreateObjectURL
      window.URL.revokeObjectURL = originalRevokeObjectURL
      clickSpy.mockRestore()
      wrapper.unmount()
    }
  })

  it('fails the export after repeated rate limiting', async () => {
    const wrapper = mountUsageView()
    await flushPromises()
    query.mockClear()
    query.mockRejectedValue({ status: 429, code: 'RATE_LIMITED', retry_after_seconds: 1 })
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.useFakeTimers()

    try {
      const exporting = (wrapper.vm as any).exportToCSV()
      await vi.advanceTimersByTimeAsync(3000)
      await exporting
      expect(query).toHaveBeenCalledTimes(4)
      expect(clickSpy).not.toHaveBeenCalled()
      expect(showError).toHaveBeenCalledWith('Export failed')
      expect((wrapper.vm as any).exporting).toBe(false)
    } finally {
      vi.useRealTimers()
      vi.mocked(console.error).mockRestore()
      clickSpy.mockRestore()
      wrapper.unmount()
    }
  })

  it('exports historical image rows with image billing mode derived from image_count', async () => {
    query.mockResolvedValue({
      items: [
        {
          ...usageLog,
          request_id: 'req-user-export-legacy-image',
          actual_cost: 0.2,
          total_cost: 0.2,
          input_cost: 0,
          output_cost: 0,
          cache_creation_cost: 0,
          cache_read_cost: 0,
          input_tokens: 0,
          output_tokens: 0,
          cache_creation_tokens: 0,
          cache_read_tokens: 0,
          image_count: 1,
          model: 'gpt-image-2',
          billing_mode: null,
          ip_address: null,
        },
      ],
      total: 1,
      pages: 1,
    })

    const wrapper = mountUsageView()
    await flushPromises()

    let csvContent = ''
    const OriginalBlob = globalThis.Blob
    vi.stubGlobal('Blob', vi.fn((parts: BlobPart[], options?: BlobPropertyBag) => {
      csvContent = parts.map((part) => String(part)).join('')
      return new OriginalBlob(parts, options)
    }))
    const originalCreateObjectURL = window.URL.createObjectURL
    const originalRevokeObjectURL = window.URL.revokeObjectURL
    window.URL.createObjectURL = vi.fn(() => 'blob:usage-export') as typeof window.URL.createObjectURL
    window.URL.revokeObjectURL = vi.fn(() => {}) as typeof window.URL.revokeObjectURL
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    await (wrapper.vm as any).exportToCSV()

    expect(csvContent).toContain('Billing Mode')
    expect(csvContent).toContain('Image')
    expect(csvContent).not.toContain(',Token,0,0,0,0,')

    window.URL.createObjectURL = originalCreateObjectURL
    window.URL.revokeObjectURL = originalRevokeObjectURL
    vi.unstubAllGlobals()
    clickSpy.mockRestore()
  })
})

describe('UsageView subscription feature flag', () => {
  afterEach(() => {
    appStoreState.cachedPublicSettings = { allow_user_view_error_requests: true }
  })

  function billingTypeSelect(wrapper: ReturnType<typeof mountUsageView>) {
    return wrapper.findAllComponents(Select).find((select) =>
      select.props('options').some((option: SelectOption) => option.label === 'Subscription')
    )
  }

  it('offers the balance / subscription billing-type filter by default', async () => {
    const wrapper = mountUsageView()
    await flushPromises()

    expect(billingTypeSelect(wrapper)).toBeDefined()
    expect(wrapper.text()).toContain('Billing type')
    wrapper.unmount()
  })

  it('hides the billing-type filter entirely when subscriptions are disabled', async () => {
    appStoreState.cachedPublicSettings = { allow_user_view_error_requests: true, subscription_enabled: false }

    const wrapper = mountUsageView()
    await flushPromises()

    expect(billingTypeSelect(wrapper)).toBeUndefined()
    expect(wrapper.text()).not.toContain('Billing type')
    wrapper.unmount()
  })
})
