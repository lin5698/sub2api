import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'

import UsageView from '../UsageView.vue'

const { list, exportList, getStats, getSnapshotV2, getById, getModelStats, listErrorLogs, routeQuery, aoaToSheet, sheetAddAoa, saveAs, xlsxWrite } = vi.hoisted(() => {
  vi.stubGlobal('localStorage', {
    getItem: vi.fn(() => null),
    setItem: vi.fn(),
    removeItem: vi.fn(),
  })

  return {
    list: vi.fn(),
		exportList: vi.fn(),
    getStats: vi.fn(),
    getSnapshotV2: vi.fn(),
    getById: vi.fn(),
    getModelStats: vi.fn(),
    listErrorLogs: vi.fn(),
    routeQuery: {} as Record<string, string>,
		aoaToSheet: vi.fn(() => ({})),
		sheetAddAoa: vi.fn(),
		saveAs: vi.fn(),
		xlsxWrite: vi.fn(() => new Uint8Array([1, 2, 3])),
  }
})

const messages: Record<string, string> = {
  'admin.dashboard.timeRange': 'Time Range',
  'admin.dashboard.day': 'Day',
  'admin.dashboard.hour': 'Hour',
  'admin.usage.failedToLoadUser': 'Failed to load user',
  'admin.usage.user': 'User',
  'admin.usage.username': 'Username',
	'admin.usage.requestId': 'Request ID',
	'admin.usage.upstreamRequestId': 'Upstream ID',
	'usage.requestedModel': 'Requested model',
	'usage.sentUpstreamModel': 'Sent upstream model',
	'usage.upstreamResponseModel': 'Upstream response model',
	'usage.upstreamModelMismatch': 'Upstream model mismatch',
	'common.yes': 'Yes',
	'common.no': 'No',
}

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: {
      list,
      getStats,
    },
    dashboard: {
      getSnapshotV2,
      getModelStats,
    },
    users: {
      getById,
    },
  },
}))

vi.mock('@/api/admin/usage', () => ({
  adminUsageAPI: {
		list: exportList,
  },
}))

vi.mock('file-saver', () => ({ saveAs }))

vi.mock('xlsx', () => ({
	utils: {
		aoa_to_sheet: aoaToSheet,
		sheet_add_aoa: sheetAddAoa,
		book_new: vi.fn(() => ({})),
		book_append_sheet: vi.fn(),
	},
	write: xlsxWrite,
}))

vi.mock('@/api/admin/ops', () => ({
  listErrorLogs,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showWarning: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn(),
  }),
}))

vi.mock('@/utils/format', () => ({
  formatDateLocalInput: (value: Date) => formatLocalDate(value),
  formatReasoningEffort: (value: string | null | undefined) => value ?? '-',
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

vi.mock('vue-router', () => ({
  useRoute: () => ({
    query: routeQuery
  })
}))

const AppLayoutStub = { template: '<div><slot /></div>' }
const UsageFiltersStub = defineComponent({
  props: ['exporting', 'modelOptions', 'modelValue'],
  setup(_, { expose }) {
    const userKeyword = ref('')
    let userSearchRevision = 0
    const setUserKeyword = (email: string) => {
      userSearchRevision += 1
      userKeyword.value = email
    }
    expose({
      getUserSearchRevision: () => userSearchRevision,
      setUserKeyword,
      simulateUserInput: setUserKeyword,
    })
    return { userKeyword }
  },
  template: '<div><span data-test="user-filter-label">{{ userKeyword }}</span><slot name="after-reset" /></div>',
})
const UsageTableStub = {
  props: ['columns'],
  emits: ['userClick'],
  template: '<div data-test="usage-table"><button class="user-click" @click="$emit(\'userClick\', 2)">user</button></div>',
}
const UserTokenRankingStub = {
  emits: ['select-user'],
  template: '<div data-test="ranking"><button class="pick-user" @click="$emit(\'select-user\', 5, \'rank@test.com\')">pick</button></div>',
}
const ModelDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="model-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}
const GroupDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="group-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}

const mountRouteFilteredUsageView = () => mount(UsageView, {
  global: { stubs: {
    AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
    UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
    UserBalanceHistoryModal: true, Pagination: true, Select: true,
    DateRangePicker: true, Icon: true, TokenUsageTrend: true,
    ModelDistributionChart: true, GroupDistributionChart: true,
    EndpointDistributionChart: true, UserTokenRanking: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
  } },
})

describe('admin UsageView route filters', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    getById.mockReset()
  })

  afterEach(() => {
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    vi.useRealTimers()
  })

  it('shows all local records and ranking for a wholly unverified 24h window while keeping export strict', async () => {
    const range = { start_time: '2026-12-20T15:05:08.276+08:00', end_time: '2026-12-21T15:05:08.276+08:00' }
    const gap = { ...range, reason_code: 'billing_usage_gap' }
    const coverage = { basis: 'local', timezone: 'Asia/Shanghai', segments: [gap], excluded: [gap], covered: [] }
    const metadata = { usage_basis: 'local', usage_coverage: coverage }
    const trend = [{ date: '2026-12-20 16:00', total_tokens: 117 }]
    Object.assign(routeQuery, range)
    getStats.mockResolvedValueOnce({ ...metadata, total_requests: 9, endpoints: [{ endpoint: '/v1/messages', requests: 9 }] })
    getModelStats.mockResolvedValueOnce({ ...metadata, models: [{ model: 'demo', requests: 9 }] })
    getSnapshotV2.mockResolvedValueOnce({ ...metadata, trend, groups: [{ group_id: 1, requests: 9 }] })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect(wrapper.getComponent({ name: 'UsageStatsCards' }).props('stats')).toMatchObject({ total_requests: 9 })
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props()).toMatchObject({ coverage, trendData: trend })
    for (const name of ['ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart']) {
      expect(wrapper.findComponent({ name }).exists()).toBe(true)
    }
    expect(wrapper.text().match(/usageCoverage.localLabel/g)).toHaveLength(1)
    expect(wrapper.text()).not.toContain('usage.statsUnavailable')
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[2].trigger('click')
    const ranking = wrapper.getComponent({ name: 'UserTokenRanking' })
    expect(ranking.props('filters')).toMatchObject(range)
    expect(ranking.props('local')).toBe(true)
    wrapper.unmount()
  })

  it.each(['upstream', 'mapping'])('keeps requested-model options usable when filtering the %s chart', async source => {
    getModelStats.mockResolvedValueOnce({ models: [{ model: 'old-alias' }] })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const chart = () => wrapper.getComponent({ name: 'ModelDistributionChart' })
    const filters = wrapper.getComponent(UsageFiltersStub)
    expect(filters.props('modelOptions')).toEqual(['old-alias'])
    expect(getSnapshotV2.mock.calls[0][0].include_model_stats).toBe(false)
    getModelStats.mockResolvedValue({ models: [{ model: 'provider-model' }] })
    chart().vm.$emit('update:source', source)
    await flushPromises()
    getModelStats.mockClear()
    getSnapshotV2.mockResolvedValueOnce({ models: [{ model: 'current-alias' }] })
    filters.props('modelValue').group_id = 17
    filters.vm.$emit('change')
    await flushPromises()
    expect(filters.props('modelOptions')).toEqual(['current-alias'])
    expect(getModelStats).toHaveBeenCalledTimes(1)
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ group_id: 17, model_source: source }))
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ group_id: 17, include_model_stats: true }))
    chart().vm.$emit('update:source', 'requested')
    await flushPromises()
    expect(chart().props('modelStats')).toEqual([{ model: 'current-alias' }])
    expect(getModelStats).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('keeps a pending requested-model result for the filter after a chart source switch', async () => {
    let finish!: (result: unknown) => void
    getModelStats.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()
    const chart = wrapper.getComponent({ name: 'ModelDistributionChart' })
    getModelStats.mockResolvedValueOnce({ models: [{ model: 'provider-model' }] })
    chart.vm.$emit('update:source', 'upstream')
    await flushPromises()
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect(getSnapshotV2.mock.calls[0][0].include_model_stats).toBe(false)
    finish({ models: [{ model: 'public-alias' }] })
    await flushPromises()
    expect(wrapper.getComponent(UsageFiltersStub).props('modelOptions')).toEqual(['public-alias'])
    expect(chart.props('upstreamModelStats')).toEqual([{ model: 'provider-model' }])
    wrapper.unmount()
  })

  it('ignores a late requested-model response from another group', async () => {
    let finish!: (result: unknown) => void
    getModelStats.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    wrapper.getComponent({ name: 'ModelDistributionChart' }).vm.$emit('update:source', 'mapping')
    await flushPromises()
    const filters = wrapper.getComponent(UsageFiltersStub)
    filters.props('modelValue').group_id = 18
    filters.vm.$emit('change')
    finish({ models: [{ model: 'stale-alias' }] })
    await flushPromises()
    expect(filters.props('modelOptions')).toEqual([])
    wrapper.unmount()
  })

  it('keeps the active model label when other filters return no matching requests', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const filters = wrapper.getComponent(UsageFiltersStub)
    filters.props('modelValue').model = 'active-alias'
    filters.vm.$emit('change')
    await flushPromises()
    expect(list.mock.calls.at(-1)?.[0]).toMatchObject({ model: 'active-alias' })
    expect(filters.props('modelOptions')).toEqual(['active-alias'])
    wrapper.unmount()
  })

  it('shares requested model and billing mode across summaries, charts, and drilldowns', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const vm = wrapper.vm as any
    const selected = { model: 'alias', billing_mode: 'image', upstream_model_mismatch: true }
    Object.assign(vm.filters, selected)
    vm.applyFilters()
    await flushPromises()
    for (const api of [getStats, getModelStats, getSnapshotV2]) {
      expect(api.mock.calls.at(-1)?.[0]).toMatchObject(selected)
    }
    for (const name of ['ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart']) {
      expect(wrapper.getComponent({ name }).props('filters')).toMatchObject({
        requested_model: 'alias', billing_mode: 'image', upstream_model_mismatch: true,
      })
    }
    wrapper.unmount()
  })

  it('labels local records even when there is no unverified time', async () => {
    getStats.mockResolvedValueOnce({ usage_basis: 'local', total_requests: 0 })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect(wrapper.text()).toContain('usageCoverage.localLabel')
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(false)
    wrapper.unmount()
  })

  it('shows one gap notice and only the verified trend, then applies the exact segment to every tab', async () => {
    const segment = { start_time: '2026-12-21T00:00:00+08:00', end_time: '2026-12-21T15:05:08.276+08:00' }
    const gap = { start_time: '2026-12-20T15:05:08.276+08:00', end_time: segment.start_time, reason_code: 'billing_usage_gap' }
    const coverage = { timezone: 'Asia/Shanghai', segments: [gap, segment], excluded: [gap], covered: [segment] }
    const error = { code: 'USAGE_STATS_INCOMPLETE', details: coverage }
    getStats.mockRejectedValueOnce(error)
    getModelStats.mockRejectedValueOnce(error)
    const trend = [{ date: '2026-12-21 03:00', total_tokens: 117, coverage_index: 1 }]
    getSnapshotV2.mockResolvedValueOnce({ trend, unavailable_sections: ['groups'], usage_coverage: coverage })
    Object.assign(routeQuery, { start_time: gap.start_time, end_time: segment.end_time })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const notice = wrapper.getComponent({ name: 'UsageCoverageNotice' })
    expect(notice.props()).toMatchObject({ scope: 'usage', coverage })
    expect(notice.props('rollingHours')).toBeUndefined()
    expect(wrapper.findAll('[data-testid="usage-coverage-notice"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'TokenUsageTrend' }).props()).toMatchObject({ coverage, trendData: trend, granularity: 'hour' })
    expect(wrapper.findComponent({ name: 'UsageTable' }).exists()).toBe(true)
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    expect(list.mock.calls[0][0].require_complete).toBeUndefined()
    for (const name of ['UsageStatsCards', 'ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart']) {
      expect(wrapper.findComponent({ name }).exists()).toBe(false)
    }
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[2].trigger('click')
    expect(wrapper.findComponent({ name: 'UserTokenRanking' }).exists()).toBe(false)
    notice.vm.$emit('select', segment)
    await flushPromises()
    expect(wrapper.getComponent({ name: 'DateRangePicker' }).props('exactRange')).toEqual(segment)
    expect(wrapper.getComponent({ name: 'UserTokenRanking' }).props('filters')).toMatchObject(segment)
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(false)
    for (const request of [list, getStats, getModelStats, getSnapshotV2]) {
      const [params] = request.mock.calls.at(-1)!
      expect(params).toMatchObject(segment)
      expect(params.start_date).toBeUndefined()
      expect(params.end_date).toBeUndefined()
    }
    wrapper.unmount()
  })

  it('offers a long verified interval only if calendar dates preserve both boundaries', async () => {
    const gap = { start_time: new Date(2026, 11, 10).toISOString(), end_time: new Date(2026, 11, 11).toISOString(), reason_code: 'billing_usage_gap' }
    const segment = { start_time: gap.end_time, end_time: new Date(2026, 11, 20).toISOString() }
    const partialDay = { start_time: new Date(2026, 10, 26, 13).toISOString(), end_time: gap.start_time }
    const coverage = { timezone: 'UTC', segments: [partialDay, gap, segment], excluded: [gap], covered: [partialDay, segment] }
    getSnapshotV2.mockResolvedValueOnce({ trend: [], usage_coverage: coverage, unavailable_sections: ['groups'] })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const buttons = wrapper.findAll('[data-testid="usage-coverage-select"]')
    expect(buttons).toHaveLength(1)
    await buttons[0].trigger('click')
    await flushPromises()
    const params = getSnapshotV2.mock.calls.at(-1)![0]
    expect(params).toMatchObject({ start_date: '2026-12-11', end_date: '2026-12-19', granularity: 'day' })
    expect(params.start_time).toBeUndefined()
    expect(params.end_time).toBeUndefined()
    listErrorLogs.mockReset().mockResolvedValue({ items: [], total: 0 })
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()
    expect(listErrorLogs.mock.calls.at(-1)![0]).toMatchObject(segment)
    wrapper.unmount()
  })

  it('keeps RFC3339 precision when checking the 168-hour boundary', async () => {
    const exact = { start_time: '2026-12-01T05:00:00.123456Z', end_time: '2026-12-08T05:00:00.123456Z' }
    const gap = { start_time: exact.end_time, end_time: '2026-12-12T05:00:00.123456Z', reason_code: 'billing_usage_gap' }
    const tooLong = { start_time: gap.end_time, end_time: '2026-12-19T05:00:00.123457Z' }
    const coverage = { timezone: 'UTC', segments: [exact, gap, tooLong], excluded: [gap], covered: [exact, tooLong] }
    getSnapshotV2.mockResolvedValueOnce({ trend: [], usage_coverage: coverage, unavailable_sections: ['groups'] })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const buttons = wrapper.findAll('[data-testid="usage-coverage-select"]')
    expect(buttons).toHaveLength(1)
    await buttons[0].trigger('click')
    await flushPromises()
    expect(getSnapshotV2.mock.calls.at(-1)![0]).toMatchObject(exact)
    wrapper.unmount()
  })

  it.each(['stats', 'trend'])('keeps usage visible and blocks Excel until the %s billing period rolls out', async source => {
    vi.setSystemTime(new Date('2026-12-21T07:05:08.276Z'))
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const range = { start_time: '2026-12-20T07:05:08.396Z', end_time: '2026-12-21T07:05:08.396Z' }
    const usage_coverage = { basis: 'local', timezone: 'Asia/Shanghai', billing_review_until: '2026-12-20T16:00:00Z',
      segments: [range], covered: [range], excluded: [] }
    if (source === 'stats') getStats.mockResolvedValueOnce({ usage_basis: 'local', usage_coverage, total_requests: 72 })
    else getSnapshotV2.mockResolvedValueOnce({ usage_coverage, trend: [] })
    wrapper.getComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-21', preset: 'last24Hours' })
    await flushPromises()
    expect(wrapper.findComponent({ name: 'UsageStatsCards' }).exists()).toBe(true)
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(true)
    expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('usageCoverage.billingExportPending')
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    exportList.mockClear()
    await (wrapper.vm as any).exportToExcel()
    expect(exportList).not.toHaveBeenCalled()
    let resolveCoverage!: (result: unknown) => void
    const deferred = source === 'stats' ? getStats : getSnapshotV2
    deferred.mockReturnValueOnce(new Promise(resolve => { resolveCoverage = resolve }))
    await vi.advanceTimersByTimeAsync(Date.parse('2026-12-21T16:00:00Z') - Date.now())
    await flushPromises()
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    await (wrapper.vm as any).exportToExcel()
    expect(exportList).not.toHaveBeenCalled()
    resolveCoverage(source === 'stats' ? { total_requests: 0 } : { trend: [] })
    await flushPromises()
    expect(getStats.mock.calls.at(-1)![0].start_time).toBe('2026-12-20T16:00:00.000Z')
    expect(wrapper.text()).not.toContain('usageCoverage.billingExportPending')
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(false)
    wrapper.unmount()
  })

  it('preserves a fixed linked range while billing verification still blocks its export', async () => {
    vi.setSystemTime(new Date('2026-12-22T00:37:02+08:00'))
    const range = { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' }
    Object.assign(routeQuery, range)
    getSnapshotV2.mockResolvedValueOnce({ trend: [], usage_coverage: {
      basis: 'local', timezone: 'Asia/Shanghai', billing_review_until: '2026-12-20T16:00:00Z',
      segments: [range], covered: [range], excluded: []
    } })
    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    await vi.advanceTimersByTimeAsync(120)
    await flushPromises()
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(24 * 3_600_000)
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    expect(getSnapshotV2.mock.calls[0][0]).toMatchObject(range)
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    expect(wrapper.text()).toContain('usageCoverage.billingExportPending')
    wrapper.unmount()
  })

  it('refreshes rolling usage and export status together when a gap leaves the week', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    vi.setSystemTime(new Date('2026-12-27T15:59:59.999Z'))
    const gap = { start_time: '2026-12-20T15:59:59.999Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' }
    const verified = { start_time: gap.end_time, end_time: new Date().toISOString() }
    getSnapshotV2.mockResolvedValueOnce({ trend: [], usage_coverage: {
      timezone: 'Asia/Shanghai', basis: 'local', safe_from: gap.end_time, excluded: [gap], covered: [verified], segments: [gap, verified]
    } })
    wrapper.getComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-27', preset: '7days' })
    await flushPromises()
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    for (const api of [list, getStats, getSnapshotV2, getModelStats]) {
      expect(api.mock.calls.at(-1)![0]).toMatchObject({ start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-27T16:00:00.000Z' })
    }
    expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(false)
    wrapper.unmount()
  })

  it('refreshes rolling intervals but freezes them during pagination and sorting', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    vi.setSystemTime(new Date('2026-12-21T07:05:08.276Z'))
    wrapper.getComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-21', preset: 'last24Hours' })
    await flushPromises()
    vi.setSystemTime(new Date('2026-12-21T16:00:00Z'))
    ;(wrapper.vm as any).handlePageChange(2)
    ;(wrapper.vm as any).handleSort('created_at', 'asc')
    await flushPromises()
    expect(list.mock.calls.at(-1)![0]).toMatchObject({ start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' })
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    for (const api of [list, getStats, getSnapshotV2, getModelStats]) {
      expect(api.mock.calls.at(-1)![0]).toMatchObject({ start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-21T16:00:00.000Z' })
    }
    wrapper.unmount()
  })

  it.each(['ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart'])(
    'invalidates previously complete statistics when a later %s breakdown reports a gap', async (name) => {
      const gap = { start_time: '2026-12-20T00:00:00Z', end_time: '2026-12-21T00:00:00Z', reason_code: 'billing_usage_gap' }
      const coverage = { timezone: 'UTC', segments: [gap], covered: [], excluded: [gap] }
      const wrapper = mountRouteFilteredUsageView()
      vi.advanceTimersByTime(120)
      await flushPromises()
      const prior = wrapper.getComponent({ name })
      ;(wrapper.vm as any).refreshData()
      await flushPromises()
      prior.vm.$emit('coverage-change', coverage)
      await flushPromises()
      expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
      wrapper.getComponent({ name }).vm.$emit('coverage-change', coverage)
      await flushPromises()
      expect(wrapper.getComponent({ name: 'UsageCoverageNotice' }).props('coverage')).toEqual(coverage)
      expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
      expect(wrapper.findComponent({ name: 'UsageStatsCards' }).exists()).toBe(false)
      expect(wrapper.getComponent(UsageFiltersStub).props('exporting')).toBe(true)
      ;(wrapper.vm as any).refreshData()
      await flushPromises()
      expect(wrapper.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
      expect(wrapper.findComponent({ name }).exists()).toBe(true)
      wrapper.unmount()
    },
  )

  it('drops the hidden error table when the rolling interval moves', async () => {
    vi.setSystemTime(new Date('2026-12-21T07:05:08.276Z'))
    listErrorLogs.mockReset().mockResolvedValue({ items: [{ id: 1 }], total: 1 })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    wrapper.getComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: '2026-12-20', endDate: '2026-12-21', preset: 'last24Hours' })
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()
    await tabs[0].trigger('click')
    vi.setSystemTime(new Date('2026-12-21T16:00:00Z'))
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    await tabs[1].trigger('click')
    expect(listErrorLogs).toHaveBeenCalledTimes(2)
    expect(listErrorLogs.mock.calls.at(-1)![0]).toMatchObject({ start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-21T16:00:00.000Z' })
    wrapper.unmount()
  })

  it('never shows an empty trend for a wholly excluded range and ignores an older snapshot', async () => {
    let finishOld!: (v: unknown) => void
    const gap = { start_time: '2026-12-20T00:00:00Z', end_time: '2026-12-21T00:00:00Z', reason_code: 'billing_usage_gap' }
    const coverage = { timezone: 'UTC', segments: [gap], excluded: [gap], covered: [] }
    getSnapshotV2.mockReturnValueOnce(new Promise(resolve => { finishOld = resolve }))
      .mockRejectedValueOnce({ reason: 'usage_stats_incomplete', details: coverage })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    finishOld({ trend: [], groups: [] })
    await flushPromises()
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'UsageCoverageNotice' }).props('coverage')).toEqual(coverage)
    wrapper.unmount()
  })

  it('pins Excel filters and requires completeness on every page before saving', async () => {
    let resolvePage!: (value: unknown) => void
    saveAs.mockClear()
    exportList.mockReset().mockReturnValueOnce(new Promise(resolve => { resolvePage = resolve }))
      .mockRejectedValueOnce({ reason: 'usage_stats_incomplete' })
    const window = { start_time: '2026-12-21T00:00:00+08:00', end_time: '2026-12-21T15:05:08.276+08:00' }
    Object.assign(routeQuery, window)
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const exporting = (wrapper.vm as any).exportToExcel()
    await flushPromises()
    wrapper.getComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: '2026-12-17', endDate: '2026-12-18', preset: null })
    resolvePage({ items: Array(100).fill({ model: 'sample' }), total: 101 })
    await exporting
    expect(exportList).toHaveBeenCalledTimes(2)
    for (const [params] of exportList.mock.calls) expect(params).toMatchObject({ ...window, require_complete: true })
    expect(saveAs).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('clears unverified totals and hides only the unavailable chart after a refresh', async () => {
    getStats.mockResolvedValueOnce({ total_requests: 37 })
      .mockRejectedValueOnce({ code: 'USAGE_STATS_INCOMPLETE' })
    getSnapshotV2.mockResolvedValueOnce({ trend: [], groups: [] })
      .mockResolvedValueOnce({ unavailable_sections: ['trend'], groups: [{ group_id: 3, requests: 2 }] })

    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect(wrapper.getComponent({ name: 'UsageStatsCards' }).props('stats')).toEqual({ total_requests: 37 })

    ;(wrapper.vm as any).refreshData()
    await flushPromises()

    expect(wrapper.findComponent({ name: 'UsageStatsCards' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'EndpointDistributionChart' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'TokenUsageTrend' }).exists()).toBe(false)
    expect(wrapper.getComponent({ name: 'GroupDistributionChart' }).props('groupStats')).toEqual([{ group_id: 3, requests: 2 }])
    expect(wrapper.findComponent({ name: 'UsageTable' }).exists()).toBe(true)
    wrapper.unmount()
  })

  it('exports the same numeric account statistic with unknown currency, never a guessed USD from Customer snapshots', async () => {
    const rows = [
      { total_cost: 2, account_rate_multiplier: 1.5, pricing_snapshot: null },
      { total_cost: 2, account_stats_cost: 0.5, account_rate_multiplier: 1.5, pricing_snapshot: { v: 2, quota_unit: 'credits', currency: 'CNY' } },
      { total_cost: 100, account_stats_cost: 0, account_rate_multiplier: 1.5, pricing_snapshot: { currency: 'USD' } },
      { total_cost: undefined, account_stats_cost: null, account_rate_multiplier: 1.5 },
    ].map((row, index) => ({ id: index + 1, created_at: '2026-10-11', model: 'model', input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0, actual_cost: 0, ...row }))
    exportList.mockResolvedValue({ items: rows, total: rows.length })
    aoaToSheet.mockClear(); sheetAddAoa.mockClear()
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    await (wrapper.vm as any).exportToExcel()
    const headers = aoaToSheet.mock.calls[0][0][0]
    const accountColumn = headers.indexOf('usage.accountBilled (usage.currencyUnknown)')
    expect(accountColumn).toBeGreaterThan(-1)
    expect(headers).not.toContain('usage.accountBilled (USD)')
    expect(sheetAddAoa.mock.calls[0][1].map((row: string[]) => row[accountColumn])).toEqual(['3.000000', '0.750000', '0.000000', ''])
    wrapper.unmount()
  })

  it('applies a 168-hour preset to usage requests and the user ranking', async () => {
    const window = { start_time: '2026-12-13T12:56:54.334Z', end_time: '2026-12-20T12:56:54.334Z' }
    vi.setSystemTime(Date.parse(window.end_time) - 120)
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()
    const picker = wrapper.getComponent({ name: 'DateRangePicker' })
    picker.vm.$emit('change', {
      startDate: formatLocalDate(new Date(window.start_time)),
      endDate: formatLocalDate(new Date(window.end_time)),
      preset: '7days'
    })
    await flushPromises()
    expect(picker.props('appliedPreset')).toBe('7days')
    for (const request of [list, getStats, getModelStats, getSnapshotV2]) {
      const [params] = request.mock.calls.at(-1)!
      expect(params).toMatchObject(window)
      expect(params.start_date).toBeUndefined()
      expect(params.end_date).toBeUndefined()
    }
    expect(getSnapshotV2.mock.calls.at(-1)![0].granularity).toBe('day')
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[2].trigger('click')
    expect(wrapper.getComponent({ name: 'UserTokenRanking' }).props('filters')).toMatchObject(window)
    wrapper.unmount()
  })

  it.each([
    { start_time: '2026-12-19T12:56:54.334Z', preset: 'last24Hours', granularity: 'hour' },
    { start_time: '2026-12-13T12:56:54.334Z', preset: '7days', granularity: 'day' },
    { start_time: '2026-12-18T12:56:54.334Z', preset: null, granularity: 'day' }
  ])('keeps the exact ranking interval from $start_time until a calendar range is applied', async ({ start_time, preset, granularity }) => {
    exportList.mockClear()
    const window = { start_time, end_time: '2026-12-20T12:56:54.334Z' }
    Object.assign(routeQuery, window, { user_id: '42' })
    getById.mockResolvedValue({ id: 42, email: 'route-user@test.com' })
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    const picker = wrapper.getComponent({ name: 'DateRangePicker' })
    expect(picker.props('appliedPreset')).toBe(preset)
    expect(getSnapshotV2.mock.calls[0][0].granularity).toBe(granularity)
    expect(picker.props('startDate')).toBe(formatLocalDate(new Date(window.start_time)))
    expect(picker.props('endDate')).toBe(formatLocalDate(new Date(window.end_time)))
    ;(wrapper.vm as any).handlePageChange(2)
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    exportList.mockResolvedValueOnce({ items: [], total: 0 })
    await (wrapper.vm as any).exportToExcel()
    await flushPromises()
    for (const request of [list, getStats, getModelStats, getSnapshotV2, exportList]) {
      expect(request).toHaveBeenCalled()
      for (const [params] of request.mock.calls) {
        expect(params).toMatchObject({ ...window, user_id: 42 })
        expect(params.start_date).toBeUndefined()
        expect(params.end_date).toBeUndefined()
      }
    }
    for (const name of ['ModelDistributionChart', 'GroupDistributionChart', 'EndpointDistributionChart']) {
      const chart = wrapper.getComponent({ name })
      expect(chart.props('filters')).toMatchObject(window)
      expect(chart.props('startDate')).toBeUndefined()
      expect(chart.props('endDate')).toBeUndefined()
    }

    const originalModelChart = wrapper.getComponent({ name: 'ModelDistributionChart' }).element
    const startDate = picker.props('startDate')
    const endDate = picker.props('endDate')
    picker.vm.$emit('change', { startDate, endDate, preset: null })
    await flushPromises()
    expect(picker.props('appliedPreset')).toBeNull()
    expect(wrapper.getComponent({ name: 'ModelDistributionChart' }).element).not.toBe(originalModelChart)
    for (const request of [list, getStats, getModelStats, getSnapshotV2]) {
      const [params] = request.mock.calls.at(-1)!
      expect(params).toMatchObject({ start_date: startDate, end_date: endDate, user_id: 42 })
      expect(params.start_time).toBeUndefined()
      expect(params.end_time).toBeUndefined()
    }
    wrapper.unmount()
  })

  it('shows the routed user while applying user_id to usage requests', async () => {
    routeQuery.user_id = '42'
    getById.mockResolvedValue({ id: 42, email: 'route-user@test.com' })

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(42, true)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('route-user@test.com')
  })

  it('does not apply a stale routed user label after user_id changes', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.vm as any).filters.user_id = 84
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).setUserKeyword('current-user@test.com')

    resolveLookup({ id: 42, email: 'stale-user@test.com' })
    await flushPromises()

    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('current-user@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup succeeds', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    resolveLookup({ id: 42, email: 'route-user@test.com' })
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup fails', async () => {
    routeQuery.user_id = '42'
    let rejectLookup!: (error: Error) => void
    getById.mockReturnValue(new Promise((_, reject) => { rejectLookup = reject }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    rejectLookup(new Error('lookup failed'))
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('shows the routed user ID when its label lookup fails', async () => {
    routeQuery.user_id = '42'
    getById.mockRejectedValue(new Error('lookup failed'))

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('42')
  })
})

describe('admin UsageView native compaction filter', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('propagates the filter to list/stats/model/snapshot requests and clears it on reset', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    list.mockClear()
    getStats.mockClear()
    getModelStats.mockClear()
    getSnapshotV2.mockClear()

    ;(wrapper.vm as any).filters.native_compaction_v2 = true
    ;(wrapper.vm as any).applyFilters()
    await flushPromises()

    expect((wrapper.vm as any).breakdownFilters.native_compaction_v2).toBe(true)
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: true }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))

    list.mockClear()
    getStats.mockClear()
    getModelStats.mockClear()
    getSnapshotV2.mockClear()

    ;(wrapper.vm as any).resetFilters()
    await flushPromises()

    expect((wrapper.vm as any).filters.native_compaction_v2).toBeNull()
    expect((wrapper.vm as any).breakdownFilters).not.toHaveProperty('native_compaction_v2')
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: null }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
  })
})

describe('admin UsageView distribution metric toggles', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({
      items: [],
      total: 0,
      pages: 0,
    })
    getStats.mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({
      trend: [],
      models: [],
      groups: [],
    })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps previous model stats visible during refresh until new data arrives', async () => {
    // 首次加载返回 A
    getModelStats.mockResolvedValueOnce({ models: [{ model: 'A', total_tokens: 10 }] })

    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: ModelDistributionChartStub, GroupDistributionChart: GroupDistributionChartStub,
        EndpointDistributionChart: true, UserTokenRanking: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 刷新:让第二次 getModelStats 处于 pending,断言旧数据 A 仍在(不被清空成 [])
    let resolveSecond: (v: any) => void = () => {}
    getModelStats.mockReturnValueOnce(new Promise((res) => { resolveSecond = res }))
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 新数据到达后替换为 B
    resolveSecond({ models: [{ model: 'B', total_tokens: 20 }] })
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'B', total_tokens: 20 }])
  })

  it('keeps model and group metric toggles independent without refetching chart data', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: true,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: ModelDistributionChartStub,
          GroupDistributionChart: GroupDistributionChartStub,
          UserTokenRanking: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_date: formatLocalDate(yesterday),
      end_date: formatLocalDate(now),
      granularity: 'hour'
    }))

    const modelChart = wrapper.find('[data-test="model-chart"]')
    const groupChart = wrapper.find('[data-test="group-chart"]')

    expect(modelChart.find('.metric').text()).toBe('tokens')
    expect(groupChart.find('.metric').text()).toBe('tokens')

    await modelChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('tokens')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)

    await groupChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('actual_cost')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
  })
})

describe('admin UsageView request ID column visibility', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(localStorage.getItem).mockReset().mockReturnValue(null)
    vi.mocked(localStorage.setItem).mockReset()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps request ID hidden by default and allows enabling it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const requestIdToggle = wrapper.findAll('button').find((button) => button.text() === 'Request ID')
    expect(requestIdToggle).toBeDefined()
    await requestIdToggle!.trigger('click')

    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id', label: 'Request ID' })]),
    )
    expect(localStorage.setItem).toHaveBeenCalledWith(
      'usage-hidden-columns-version',
      'upstream-request-id-hidden-by-default',
    )
  })

  it('keeps upstream ID hidden by default and allows enabling it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'upstream_request_id' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const upstreamToggle = wrapper.findAll('button').find((button) => button.text() === 'Upstream ID')
    expect(upstreamToggle).toBeDefined()
    await upstreamToggle!.trigger('click')

    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'upstream_request_id', label: 'Upstream ID' })]),
    )
  })

  it('shows username column by default and allows hiding it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'username', label: 'Username' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const usernameToggle = wrapper.get('[data-testid="usage-column-toggle-username"]')
    await usernameToggle.trigger('click')

    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'username' })]),
    )
  })
})

describe('admin UsageView handleUserClick', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('opens user via include_deleted when clicking a usage row user', async () => {
    getById.mockResolvedValue({ id: 2, email: 'd@test.com', deleted_at: '2026-05-28T00:00:00Z' })

    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.find('[data-test="usage-table"] .user-click').trigger('click')
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(2, true)
  })
})

describe('admin UsageView errors tab filter forwarding', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()
    listErrorLogs.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
    listErrorLogs.mockResolvedValue({ items: [], total: 0, pages: 0 })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('forwards model/account_id/group_id to listErrorLogs on the errors tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 模拟用户在过滤器里选择了模型/账户/分组
    const vm = wrapper.vm as any
    vm.filters.model = 'gpt-5.3-codex'
    vm.filters.account_id = 7
    vm.filters.group_id = 3
    await flushPromises()

    // 切换到「错误请求」标签（第二个 tab 按钮）触发 loadAdminErrors
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()

    expect(listErrorLogs).toHaveBeenCalledWith(expect.objectContaining({
      view: 'all',
      model: 'gpt-5.3-codex',
      account_id: 7,
      group_id: 3,
    }))
  })
})

describe('admin UsageView ranking tab', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('mounts ranking lazily and drill-down sets user filter then jumps back to usage tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: UserTokenRankingStub, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 懒挂载:切到排行 tab 前不渲染
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(false)

    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    expect(tabs).toHaveLength(3)
    await tabs[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(true)

    // 下钻:设置 user_id、切回用量明细 tab 并按新筛选重新拉取列表
    list.mockClear()
    await wrapper.find('[data-test="ranking"] .pick-user').trigger('click')
    await flushPromises()

    expect((wrapper.vm as any).activeTab).toBe('usage')
    expect((wrapper.vm as any).filters.user_id).toBe(5)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 5 }), expect.anything())
  })
})

describe('admin UsageView Excel export', () => {
	beforeEach(() => {
		vi.useFakeTimers()
		list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
		exportList.mockReset().mockResolvedValue({
			items: [{
				id: 1,
				created_at: '2026-08-04T00:00:00Z',
				user: { id: 7, email: 'alice@test.com', username: 'Alice' },
				model: 'gpt-5.6-sol',
				upstream_model: 'gpt-5.5',
				upstream_response_model: 'gpt-5.4',
				upstream_model_mismatch: true,
				request_type: 'sync',
				input_tokens: 1,
				output_tokens: 1,
				cache_read_tokens: 0,
				cache_creation_tokens: 0,
				duration_ms: 10,
			}],
			total: 1,
			pages: 1,
		})
		getStats.mockReset().mockResolvedValue({
			total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
			total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
		})
		getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
		getModelStats.mockReset().mockResolvedValue({ models: [] })
		aoaToSheet.mockClear()
		sheetAddAoa.mockClear()
		saveAs.mockClear()
		xlsxWrite.mockClear()
	})

	afterEach(() => {
		vi.useRealTimers()
	})

	it('exports requested, sent, response, and mismatch as separate admin columns', async () => {
		const wrapper = mountRouteFilteredUsageView()
		vi.advanceTimersByTime(120)
		await flushPromises()
		;(wrapper.vm as any).filters.native_compaction_v2 = true

		await (wrapper.vm as any).exportToExcel()
		await flushPromises()

		expect(exportList).toHaveBeenCalledWith(
			expect.objectContaining({ native_compaction_v2: true }),
			expect.anything()
		)

		const headers = aoaToSheet.mock.calls[0][0][0]
		expect(headers.slice(1, 3)).toEqual(['User', 'Username'])
		expect(headers.slice(5, 9)).toEqual([
			'Requested model',
			'Sent upstream model',
			'Upstream response model',
			'Upstream model mismatch',
		])
		expect(headers).toContain('usage.userBilled (Credit)')
		expect(headers).toContain('usage.original (Credit)')
		expect(headers).toContain('usage.accountBilled (usage.currencyUnknown)')
		expect(headers).not.toContain('usage.accountBilled (USD)')
		const row = sheetAddAoa.mock.calls[0][1][0]
		expect(row.slice(1, 3)).toEqual(['alice@test.com', 'Alice'])
		expect(row.slice(5, 9)).toEqual(['gpt-5.6-sol', 'gpt-5.5', 'gpt-5.4', 'Yes'])
		expect(saveAs).toHaveBeenCalledTimes(1)
	})

	it('exports numeric cost components for image and text-only requests', async () => {
		exportList.mockResolvedValueOnce({
			items: [
				{ input_cost: 0.001, image_input_cost: 0.020, image_output_cost: 0.120, total_cost: 0.141 },
				{ output_cost: 0.003, cache_read_cost: 0.002, cache_creation_cost: 0.004, total_cost: 0.009 },
			],
			total: 2,
		})
		const wrapper = mountRouteFilteredUsageView()
		vi.advanceTimersByTime(120)
		await flushPromises()
		await (wrapper.vm as any).exportToExcel()

		const headers = aoaToSheet.mock.calls[0][0][0]
		const rows = sheetAddAoa.mock.calls[0][1]
		const costColumns = [
			'admin.usage.inputCost (Credit)', 'admin.usage.outputCost (Credit)', 'usage.imageInputCost (Credit)',
			'usage.imageOutputCost (Credit)', 'admin.usage.cacheReadCost (Credit)', 'admin.usage.cacheCreationCost (Credit)',
		].map(header => headers.indexOf(header))
		expect(rows.map(row => costColumns.map(column => row[column]))).toEqual([
			[0.001, 0, 0.020, 0.120, 0, 0],
			[0, 0.003, 0, 0, 0.002, 0.004],
		])
	})
})
