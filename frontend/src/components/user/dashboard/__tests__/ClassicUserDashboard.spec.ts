import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { nextTick } from 'vue'
import { i18n, initI18n } from '@/i18n'
import { setClassic } from '@/composables/useInterface'
import DashboardView from '@/views/user/DashboardView.vue'
import { formatDateTime } from '@/utils/format'

const api = vi.hoisted(() => ({
  getDashboardStats: vi.fn(), getDashboardSnapshotV2: vi.fn(), query: vi.fn(),
}))
const auth = vi.hoisted(() => ({
  user: { balance: 12.25, frozen_balance: 2.5 }, isSimpleMode: false, refreshUser: vi.fn(),
}))
vi.mock('@/api/usage', () => ({ usageAPI: api }))
vi.mock('@/api/user', () => ({ getMyPlatformQuotas: async () => ({ platform_quotas: [] }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage: { value: true } }),
}))
vi.mock('vue-chartjs', () => ({
  Doughnut: { name: 'Doughnut', props: ['data'], template: '<canvas />' },
  Line: { name: 'Line', props: ['data', 'options', 'plugins'], template: '<canvas />' },
}))

const summary = {
  active_api_keys: 1, total_api_keys: 2, today_requests: 3, total_requests: 4,
  today_actual_cost: 1.5, today_cost: 2, total_actual_cost: 4, total_cost: 5,
  today_tokens: 19, today_input_tokens: 12, today_output_tokens: 2, today_cache_read_tokens: 4, today_cache_creation_tokens: 1,
  total_tokens: 20, total_input_tokens: 13, total_output_tokens: 2, total_cache_read_tokens: 4, total_cache_creation_tokens: 1,
  rpm: 0, tpm: 0, average_duration_ms: 1200,
  by_platform: [{ platform: 'openai', total_actual_cost: 4, today_actual_cost: 1.5, total_requests: 4, total_tokens: 20 }],
}
const point = {
  requests: 4, input_tokens: 13, output_tokens: 2, cache_read_tokens: 4, cache_creation_tokens: 1,
  total_tokens: 20, actual_cost: 4, cost: 5,
}
const trend = [{ ...point, date: '2026-11-01' }]
const models = [{ ...point, model: 'model-one' }]
const first = { start_time: '2026-12-19T12:01:02.456789+08:00', end_time: '2026-12-20T00:00:00+08:00' }
const gap = { start_time: first.end_time, end_time: '2026-12-21T00:00:00+08:00', reason_code: 'billing_usage_gap', date: '2026-12-20' }
const last = { start_time: gap.end_time, end_time: '2026-12-21T15:05:08+08:00' }
const coverage = { timezone: 'Asia/Shanghai', covered: [first, last], excluded: [gap], segments: [first, gap, last] }
const partialSnapshot = {
  usage_coverage: coverage,
  section_errors: { models: 'usage_stats_incomplete', groups: 'usage_stats_incomplete' },
  trend: [
    { ...point, date: '2026-12-19', coverage_index: 1 },
    { ...point, date: '2026-12-21', coverage_index: 2, requests: 5, actual_cost: 6 },
  ],
}
const localSummary = {
  ...summary, usage_basis: 'local', wallet_cost_24h: 2, wallet_cost_7d: 3, wallet_cost_30d: 4,
  usage_availability: { total: false, today: false, performance: false, wallet_cost_24h: false, wallet_cost_7d: false, wallet_cost_30d: false },
}
const localSnapshot = {
  usage_basis: 'local',
  usage_coverage: { ...coverage, basis: 'local', covered: [], segments: [gap] },
  trend: [{ ...point, date: gap.date }], models,
  groups: [{ ...point, group_id: 7, group_name: 'local-team' }],
}
const t = i18n.global.t

async function mountPage() {
  const page = mount(DashboardView, {
    global: {
      plugins: [i18n],
      stubs: {
        AppLayout: { template: '<main><slot /></main>' }, RouterLink: RouterLinkStub,
        Select: true, Icon: true,
      },
    },
  })
  await flushPromises()
  return page
}

describe('Classic personal dashboard', () => {
  beforeAll(initI18n)
  beforeEach(() => {
    setClassic(true)
    auth.isSimpleMode = false
    auth.user = { balance: 12.25, frozen_balance: 2.5 }
    api.getDashboardStats.mockResolvedValue(summary)
    api.getDashboardSnapshotV2.mockResolvedValue({ trend, models })
    api.query.mockResolvedValue({ items: [{ ...point, id: 1, model: 'recent-one', created_at: '2026-11-01T09:00:00Z', actual_cost: 0.1, total_cost: 0.2 }] })
  })
  afterEach(() => {
    setClassic(false)
    vi.useRealTimers()
    vi.clearAllMocks()
  })

  it.each([true, false])('local usage shows a fully unverified window, models and groups (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardSnapshotV2.mockResolvedValueOnce(localSnapshot)
    const page = await mountPage()
    expect(page.findAll('[data-testid="usage-coverage-notice"]')).toHaveLength(1)
    expect(page.text()).toContain(t('usageCoverage.localHint'))
    expect(page.text()).not.toContain(t('usageStatsIncomplete.title'))
    expect(page.text()).not.toContain(t('usageCoverage.partialTrend'))
    expect(page.text()).toContain('model-one')
    expect(page.getComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([classic ? 13 : 4])
    if (!classic) {
      const board = page.getComponent({ name: 'UserDashboardCharts' })
      expect(board.get('[aria-label="' + t('dashboard.trendTitle') + '"]').findAll('strong').map(n => n.text())).toEqual(['4', '20', '4.0000 Credit'])
      await board.findAll('button').find(button => button.text() === t('dashboard.group'))!.trigger('click')
      expect(board.get('tbody').text()).toContain('local-team')
    }
    page.unmount()
  })

  it.each([true, false])('local usage keeps the unverified middle day in the selected range (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      ...localSnapshot, usage_coverage: { ...coverage, basis: 'local' },
      trend: [
        { ...point, date: '2026-12-19' },
        { ...point, date: gap.date, requests: 8, input_tokens: 18, total_tokens: 25, actual_cost: 7 },
        { ...point, date: '2026-12-21' },
      ],
    })
    const page = await mountPage()
    expect(page.text()).toContain('model-one')
    expect(page.text()).not.toContain(t('usageCoverage.partialTrend'))
    expect(page.text()).toContain(t('usageCoverage.localTrend'))
    const line = page.getComponent({ name: 'Line' })
    expect(line.props('data').datasets[0].data).toEqual(classic ? [13, 18, 13] : [4, 8, 4])
    expect(line.props('options').plugins.tooltip.filter({ dataIndex: 1 })).toBe(true)
    if (!classic) {
      const metrics = page.get('[aria-label="' + t('dashboard.trendTitle') + '"]')
      expect(metrics.findAll('strong').map(n => n.text())).toEqual(['16', '65', '15.0000 Credit'])
      await metrics.findAll('button')[2].trigger('click')
      expect(line.props('data').datasets[0].data).toEqual([4, 7, 4])
    }
    page.unmount()
  })

  it.each([true, false])('local usage labels all card windows, platform totals and wallet independently of verification (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardStats.mockResolvedValueOnce(localSummary)
    const page = await mountPage()
    expect(page.text().split(t('usageCoverage.localCards'))).toHaveLength(2)
    expect(page.find('[data-testid="user-safe-since"]').exists()).toBe(false)
    const stats = page.get(classic ? '.classic-stats' : '.portal-metrics').text()
    expect(stats).toContain(t('usageCoverage.allTime'))
    expect(stats).toContain(t('usageCoverage.lastFiveMinutes'))
    expect(stats).not.toContain(t('usageStatsIncomplete.short'))
    expect(page.get('[data-platform="openai"]').text()).toContain('4.0000 Credit')
    if (!classic) expect(page.get('.wallet-history').findAll('button strong').map(n => n.text())).toEqual(['2.00 Credit', '3.00 Credit', '4.00 Credit'])
    page.unmount()
  })

  it.each([true, false])('local usage distinguishes empty records from missing statistics or a failed query (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardStats.mockResolvedValueOnce({ ...localSummary, total_requests: 0 })
    api.getDashboardSnapshotV2.mockResolvedValueOnce({ ...localSnapshot, trend: [], models: [], groups: [] })
      .mockRejectedValueOnce(new Error('query failed'))
    api.query.mockResolvedValue({ items: [] })
    const page = await mountPage()
    expect(page.text()).toContain(t('usageCoverage.localEmpty'))
    expect(page.getComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([0])
    expect(page.text()).not.toContain(t('dashboard.startUsingApi'))
    expect(page.text()).not.toContain(t('usageStatsIncomplete.title'))
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(page.get('[role="alert"]').text()).toContain(t('dashboard.rangeFailed'))
    expect(page.findComponent({ name: 'Line' }).exists()).toBe(false)
    expect(page.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    page.unmount()
  })

  it('shows a zero charge for local requests instead of reporting no data', async () => {
    setClassic(false)
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      ...localSnapshot, trend: [{ ...point, date: gap.date, actual_cost: 0 }], models: [{ ...models[0], actual_cost: 0 }],
    })
    const page = await mountPage()
    const board = page.getComponent({ name: 'UserDashboardCharts' })
    await board.get('[aria-label="' + t('dashboard.trendTitle') + '"]').findAll('button')[2].trigger('click')
    expect(board.text()).not.toContain(t('dashboard.noDataAvailable'))
    expect(board.text()).not.toContain(t('usageCoverage.localEmpty'))
    expect(board.get('tbody').text()).toContain('model-one')
    expect(board.getComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([0])
    page.unmount()
  })

  it.each([true, false])('counts days without local records as zero without changing totals (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      ...localSnapshot, usage_coverage: { ...coverage, basis: 'local' },
      trend: [{ ...point, date: '2026-12-19' }, { ...point, date: '2026-12-21' }],
    })
    const page = await mountPage()
    const line = () => page.getComponent({ name: 'Line' }).props('data').datasets[0].data
    expect(line()).toEqual(classic ? [13, 0, 13] : [4, 0, 4])
    if (!classic) {
      const metrics = page.get('[aria-label="' + t('dashboard.trendTitle') + '"]')
      expect(metrics.findAll('strong').map(n => n.text())).toEqual(['8', '40', '8.0000 Credit'])
      await metrics.findAll('button')[2].trigger('click')
      expect(line()).toEqual([4, 0, 4])
    }
    page.unmount()
  })

  it.each([true, false])('renders verified trend segments with a single notice and no whole-window shares (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardSnapshotV2.mockResolvedValueOnce(partialSnapshot)
    const page = await mountPage()
    expect(page.findAll('[data-testid="usage-coverage-notice"]')).toHaveLength(1)
    expect(page.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(false)
    expect(page.findComponent({ name: 'Doughnut' }).exists()).toBe(false)
    expect(page.text()).not.toContain(t('dashboard.modelDistribution') + ' ·')
    expect(page.text()).toContain('recent-one')
    const line = () => page.getComponent({ name: 'Line' }).props('data').datasets[0]
    if (!classic) {
      const board = page.getComponent({ name: 'UserDashboardCharts' })
      const metrics = board.get('[aria-label="' + t('dashboard.trendTitle') + '"]')
      expect(metrics.findAll('strong').map(n => n.text())).toEqual(['9', '40', '10.0000 Credit'])
      expect(board.text()).toContain(t('usageCoverage.partialTrend'))
      expect(line().data).toEqual([4, null, 5])
      expect(line().spanGaps).toBe(false)
      await metrics.findAll('button')[2].trigger('click')
      expect(line().data).toEqual([4, null, 6])
      await metrics.findAll('button')[1].trigger('click')
    }
    expect(line().data).toEqual([13, null, 13])
    page.unmount()
  })

  it.each([true, false])('hides excluded totals and charts and preserves evidence on a strict 503 (classic=%s)', async classic => {
    setClassic(classic)
    const excluded = { ...coverage, covered: [], segments: [gap] }
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      usage_coverage: excluded,
      section_errors: { ...partialSnapshot.section_errors, trend: 'usage_stats_incomplete' },
    }).mockRejectedValueOnce({ code: 'USAGE_STATS_INCOMPLETE', details: excluded })
    const page = await mountPage()
    for (let i = 0; i < 2; i++) {
      if (i === 1) {
        await page.get('button.btn-secondary').trigger('click')
        await flushPromises()
      }
      expect(page.findAll('[data-testid="usage-coverage-notice"]')).toHaveLength(1)
      expect(page.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(false)
      expect(page.find('canvas').exists()).toBe(false)
      expect(page.find('[aria-label="' + t('dashboard.trendTitle') + '"]').exists()).toBe(false)
      expect(page.text()).toContain('recent-one')
    }
    page.unmount()
  })

  it.each([true, false])('uses the exact covered segment for charts, recent records and refresh (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardSnapshotV2.mockResolvedValueOnce(partialSnapshot)
    const page = await mountPage()
    await page.findAll('[data-testid="usage-coverage-select"]')[0].trigger('click')
    await flushPromises()
    expect(page.getComponent({ name: 'DateRangePicker' }).props('exactRange')).toEqual(first)
    expect(page.get('.date-picker-trigger').attributes('title')).toBe('[' + first.start_time + ', ' + first.end_time + ')')
    expect(page.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    expect(page.findComponent({ name: 'Doughnut' }).exists()).toBe(true)
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(api.getDashboardSnapshotV2).toHaveBeenCalledTimes(3)
    expect(api.query).toHaveBeenCalledTimes(3)
    for (const index of [2, 3]) {
      expect(api.getDashboardSnapshotV2).toHaveBeenNthCalledWith(index, { ...first, granularity: 'day', include_group_stats: true, allow_partial: true })
      expect(api.query).toHaveBeenNthCalledWith(index, { ...first, page: 1, page_size: 5 })
    }
    page.unmount()
  })

  it.each([true, false])('does not invite a user to start using the API based on an empty list with gaps (classic=%s)', async classic => {
    setClassic(classic)
    api.getDashboardSnapshotV2.mockResolvedValueOnce(partialSnapshot)
    api.getDashboardStats.mockResolvedValueOnce({ ...summary, total_requests: 0, safe_since: last.start_time })
      .mockResolvedValueOnce({ ...summary, total_requests: 0 })
    api.query.mockResolvedValue({ items: [] })
    const page = await mountPage()
    expect(page.text()).toContain(t('dashboard.noUsageRecords'))
    expect(page.text()).not.toContain(t('dashboard.startUsingApi'))
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(page.text()).toContain(t('dashboard.startUsingApi'))
    page.unmount()
  })

  it.each([true, false])('uses one rolling 24h window and restores calendar dates even with matching labels (classic=%s)', async classic => {
    setClassic(classic)
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 11, 21, 15, 5, 8, 276))
    const page = await mountPage()
    expect(api.query).toHaveBeenLastCalledWith({ start_date: '2026-12-15', end_date: '2026-12-21', page: 1, page_size: 5 })
    await page.get('.date-picker-trigger').trigger('click')
    await page.findAll('.date-picker-preset').find(button => button.text() === t('dates.last24Hours'))!.trigger('click')
    await page.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(page.get('.date-picker-trigger').text()).toBe(t('dates.last24Hours'))
    vi.setSystemTime(new Date(2026, 11, 21, 15, 10, 8, 276))
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    for (const [index, minute] of [5, 10].entries()) {
      const range = { start_time: new Date(2026, 11, 20, 15, minute, 8, 276).toISOString(), end_time: new Date(2026, 11, 21, 15, minute, 8, 276).toISOString() }
      expect(api.getDashboardSnapshotV2).toHaveBeenNthCalledWith(index + 2, { ...range, granularity: 'hour', include_group_stats: true, allow_partial: true })
      expect(api.query).toHaveBeenNthCalledWith(index + 2, { ...range, page: 1, page_size: 5 })
    }
    await page.get('.date-picker-trigger').trigger('click')
    const input = page.get('input[type="date"]')
    await input.setValue('2026-12-19')
    await input.setValue('2026-12-20')
    await page.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(page.get('.date-picker-trigger').text()).not.toBe(t('dates.last24Hours'))
    expect(api.getDashboardSnapshotV2).toHaveBeenCalledTimes(4)
    expect(api.query).toHaveBeenCalledTimes(4)
    expect(api.query).toHaveBeenLastCalledWith({ start_date: '2026-12-20', end_date: '2026-12-21', page: 1, page_size: 5 })
    await page.get('.date-picker-trigger').trigger('click')
    await page.findAll('.date-picker-preset').find(button => button.text() === t('dates.last7Days'))!.trigger('click')
    await page.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(api.query).toHaveBeenLastCalledWith({ start_date: '2026-12-15', end_date: '2026-12-21', page: 1, page_size: 5 })
    page.unmount()
  })

  it.each([true, false])('labels verified totals and separates the performance window (classic=%s)', async classic => {
    setClassic(classic)
    const safeSince = '2026-12-21T00:00:00+08:00'
    api.getDashboardStats.mockResolvedValueOnce({ ...summary, safe_since: safeSince })
    const page = await mountPage()
    const stats = page.get(classic ? '.classic-stats' : '.portal-metrics')
    expect(page.get('[data-testid="user-safe-since"]').text()).toContain(formatDateTime(safeSince))
    expect(stats.text()).toContain(t('usageCoverage.lastFiveMinutes'))
    expect(stats.text()).toContain(t('usageCoverage.since', { date: formatDateTime(safeSince) }))
    expect(stats.text()).not.toContain(t('usageCoverage.allTime'))
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="user-safe-since"]').exists()).toBe(false)
    expect(page.get(classic ? '.classic-stats' : '.portal-metrics').text()).toContain(t('usageCoverage.allTime'))
    page.unmount()
  })

  it.each([true, false])('renews rolling charts and recent usage when a gap expires (classic=%s)', async classic => {
    setClassic(classic)
    vi.useFakeTimers()
    vi.setSystemTime(new Date(last.end_time))
    const page = await mountPage()
    const leading = { ...gap, start_time: '2026-12-20T15:05:08+08:00' }
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      usage_coverage: { ...coverage, basis: 'local', covered: [last], excluded: [leading], segments: [leading, last], safe_from: leading.end_time },
      trend: [], models: []
    })
    await page.get('.date-picker-trigger').trigger('click')
    await page.findAll('.date-picker-preset').find(button => button.text() === t('dates.last24Hours'))!.trigger('click')
    await page.get('.date-picker-apply').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="usage-coverage-notice"]').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(Date.parse('2026-12-22T00:00:00+08:00') - Date.now())
    await flushPromises()
    for (const request of [api.getDashboardSnapshotV2, api.query]) {
      expect(request).toHaveBeenLastCalledWith(expect.objectContaining({
        start_time: '2026-12-20T16:00:00.000Z', end_time: '2026-12-21T16:00:00.000Z'
      }))
    }
    expect(page.find('[data-testid="usage-coverage-notice"]').exists()).toBe(false)
    page.unmount()
  })

  it.each([true, false])('keeps the leading Shanghai gap visible in the 24h preset and selects only verified hours (classic=%s)', async classic => {
    setClassic(classic)
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-21T07:05:08.276Z'))
    const page = await mountPage()
    const missing = { ...gap, start_time: '2026-12-20T15:05:08.276+08:00' }
    const verified = { ...last, end_time: '2026-12-21T15:05:08.276+08:00' }
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      usage_coverage: { ...coverage, covered: [verified], excluded: [missing], segments: [missing, verified], safe_from: verified.start_time },
      section_errors: partialSnapshot.section_errors,
      trend: [{ ...point, date: '2026-12-21 00:00', coverage_index: 1 }],
    })
    await page.get('.date-picker-trigger').trigger('click')
    await page.findAll('.date-picker-preset').find(button => button.text() === t('dates.last24Hours'))!.trigger('click')
    await page.get('.date-picker-apply').trigger('click')
    await flushPromises()
    const notice = page.get('[data-testid="usage-coverage-notice"]')
    expect(notice.text()).toContain('2026-12-20 15:05:08.276')
    expect(notice.text()).toContain('2026-12-22 00:00')
    expect(notice.text()).toContain(t('usageCoverage.reasons.billing_usage_gap'))
    const chart = page.getComponent({ name: 'Line' })
    expect(chart.props('data').datasets[0].data.slice(0, 10)).toEqual([...Array(9).fill(null), classic ? 13 : 4])
    expect(chart.props('options').plugins.tooltip.filter({ dataIndex: 0 })).toBe(false)
    expect(chart.props('plugins')).toHaveLength(1)
    await notice.get('[data-testid="usage-coverage-select"]').trigger('click')
    await flushPromises()
    expect(api.query).toHaveBeenLastCalledWith({ ...verified, page: 1, page_size: 5 })
    expect(api.getDashboardSnapshotV2).toHaveBeenLastCalledWith({ ...verified, granularity: 'hour', include_group_stats: true, allow_partial: true })
    expect(page.get('.date-picker-trigger').text()).not.toBe(t('dates.last24Hours'))
    page.unmount()
  })

  it('prevents a slower summary refresh from replacing the verified period on a subsequent refresh', async () => {
    setClassic(false)
    const page = await mountPage()
    let finish!: (result: unknown) => void
    api.getDashboardStats.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(page.get('button.btn-secondary').attributes('disabled')).toBeDefined()
    finish({ ...summary, safe_since: last.start_time })
    await flushPromises()
    expect(page.get('[data-testid="user-safe-since"]').text()).toContain(formatDateTime(last.start_time))
    expect(page.get('button.btn-secondary').attributes('disabled')).toBeUndefined()
    page.unmount()
  })

  it('shows the original cards, model token distribution, token trend, and quick actions using shared data', async () => {
    const page = await mountPage()
    expect(page.find('.gateway-dashboard').exists()).toBe(false)
    expect(page.findAll('.classic-stats > .card')).toHaveLength(8)
    expect(page.find('.portal-metrics').exists()).toBe(false)
    expect(page.find('.wallet-history').exists()).toBe(false)
    expect(page.get('.classic-stats').text()).toContain('12.25 Credit')
    expect(page.get('.classic-stats').text()).toContain('2.5000 Credit')
    expect(page.get('.classic-stats').text()).toContain('1.5000 Credit / 2.0000 Credit')
    expect(page.get('.classic-stats').text()).toContain('1.20s')
    expect(page.findAll('[data-platform="openai"]')).toHaveLength(1)
    expect(page.getComponent({ name: 'Doughnut' }).props('data').datasets[0].data).toEqual([20])
    expect(page.getComponent({ name: 'Line' }).props('data').datasets[0].data).toEqual([13])
    expect(page.get('tbody').findAll('td').map(cell => cell.text())).toEqual(['model-one', '4', '20', '4.0000 Credit', '5.0000 Credit'])
    expect(page.get('.classic-recent').text()).toContain('0.1000 Credit / 0.2000 Credit')
    expect(page.get('.classic-recent').text()).toContain('20 tokens')
    expect(page.text()).not.toContain('$')
    expect(page.get('nav').findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual(['/keys', '/usage', '/batch-image', '/redeem'])
    setClassic(false)
    await nextTick()
    expect(page.find('.gateway-dashboard').exists()).toBe(true)
    expect(page.find('.classic-stats').exists()).toBe(false)
    expect(api.getDashboardSnapshotV2).toHaveBeenCalledTimes(1)
    page.unmount()
  })

  it('preserves the recorded charge and standard cost in both recent usage lists', async () => {
    api.query.mockResolvedValueOnce({ items: [{
      ...point, id: 1, model: 'small-cost', created_at: '2026-11-01T09:00:00Z',
      actual_cost: 0.00001234, total_cost: 0.00001987,
    }] })
    const page = await mountPage()
    expect(page.get('.classic-recent').text()).toContain('0.00001234 Credit / 0.00001987 Credit')
    setClassic(false)
    await nextTick()
    const recent = page.getComponent({ name: 'UserDashboardRecentUsage' })
    expect(recent.text()).toContain('0.00001234 Credit / 0.00001987 Credit')
    page.unmount()
  })

  it.each(['.classic-stats', '.portal-metrics'])('keeps small nonzero balances and usage visible in %s', async selector => {
    setClassic(selector === '.classic-stats')
    auth.user = { balance: 0.004, frozen_balance: 0.0000123 }
    api.getDashboardStats.mockResolvedValueOnce({ ...summary, today_actual_cost: 0.0000234, today_cost: 0.0000345 })
    const page = await mountPage()
    const cards = page.get(selector).text()
    expect(cards).toContain('0.004000 Credit')
    expect(cards).toContain('0.0000123 Credit')
    expect(cards).toContain('0.0000234 Credit / 0.0000345 Credit')
    page.unmount()
  })

  it('shows small charges in the portal range totals and model distribution', async () => {
    setClassic(false)
    const costs = { actual_cost: 0.0000123, cost: 0.0000345 }
    api.getDashboardSnapshotV2.mockResolvedValueOnce({
      trend: [{ ...trend[0], ...costs }], models: [{ ...models[0], ...costs }],
    })
    const page = await mountPage()
    const board = page.getComponent({ name: 'UserDashboardCharts' })
    expect(board.get('[aria-label="' + t('dashboard.trendTitle') + '"]').text()).toContain('0.0000123 Credit')
    expect(board.get('tbody').text()).toContain('0.0000123 Credit')
    expect(board.get('tbody').text()).toContain('0.0000345 Credit')
    page.unmount()
  })

  it('preserves verified zeroes, hides missing summaries, and isolates unavailable chart sections', async () => {
    api.getDashboardStats.mockResolvedValueOnce({ ...summary, total_actual_cost: null, total_cost: null, total_tokens: null, average_duration_ms: null, by_platform: [] })
    api.getDashboardSnapshotV2.mockResolvedValueOnce({ models, section_errors: { trend: 'usage_stats_incomplete' } })
      .mockResolvedValueOnce({ trend, section_errors: { models: 'failed' } })
    const page = await mountPage()
    const cards = page.get('.classic-stats').text()
    expect(cards).toContain(t('usageStatsIncomplete.short'))
    expect(cards).not.toContain('0.0000 Credit')
    expect(cards).not.toContain('0ms')
    expect(cards).toContain('0 RPM')
    expect(page.findComponent({ name: 'Line' }).exists()).toBe(false)
    expect(page.findComponent({ name: 'Doughnut' }).exists()).toBe(true)
    expect(page.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(true)
    page.getComponent({ name: 'Select' }).vm.$emit('update:modelValue', 'hour')
    await flushPromises()
    expect(api.getDashboardSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ granularity: 'hour' }))
    expect(page.findComponent({ name: 'Line' }).exists()).toBe(true)
    expect(page.findComponent({ name: 'Doughnut' }).exists()).toBe(false)
    expect(page.get('[role="alert"]').text()).toContain(t('dashboard.chartFailed'))
    expect(api.query).toHaveBeenCalledTimes(1)
    page.unmount()
  })

  it('keeps the verified balance and recent usage when summaries and charts are unavailable', async () => {
    const report = vi.spyOn(console, 'error').mockImplementation(() => {})
    api.getDashboardStats.mockRejectedValueOnce(new Error('stats failed'))
    api.getDashboardSnapshotV2.mockRejectedValueOnce({ code: 'USAGE_STATS_INCOMPLETE' })
    const page = await mountPage()
    expect(page.get('[role="alert"]').text()).toContain(t('usage.statsUnavailable'))
    expect(page.get('.classic-stats').text()).toContain('12.25 Credit')
    expect(page.find('[data-testid="usage-stats-incomplete"]').exists()).toBe(true)
    expect(page.find('canvas').exists()).toBe(false)
    expect(page.get('.classic-recent').text()).toContain('recent-one')
    page.unmount()
    report.mockRestore()
  })

  it('binds the chosen range to recent records and hides restricted simple-mode links', async () => {
    auth.isSimpleMode = true
    const page = await mountPage()
    const picker = page.getComponent({ name: 'DateRangePicker' })
    picker.vm.$emit('update:startDate', '2026-11-01')
    picker.vm.$emit('update:endDate', '2026-11-02')
    await flushPromises()
    expect(api.query).toHaveBeenLastCalledWith({ start_date: '2026-11-01', end_date: '2026-11-02', page: 1, page_size: 5 })
    expect(page.get('.classic-recent').text()).toContain('2026-11-01')
    expect(page.findAllComponents(RouterLinkStub).map(link => link.props('to'))).toEqual(['/keys'])
    expect(page.text()).not.toContain('12.25 Credit')
    await page.get('button.btn-secondary').trigger('click')
    await flushPromises()
    expect(api.getDashboardStats).toHaveBeenCalledTimes(2)
    page.unmount()
  })
})
