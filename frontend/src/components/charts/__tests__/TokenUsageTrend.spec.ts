import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

import { Line } from 'vue-chartjs'
import type { UsageCoverageSegment } from '@/types'
import TokenUsageTrend from '../TokenUsageTrend.vue'

const messages: Record<string, string> = {
  'admin.dashboard.tokenUsageTrend': 'Token Usage Trend',
  'admin.dashboard.noDataAvailable': 'No data available',
  'usageCoverage.partialTrend': 'Verified intervals only',
  'usageCoverage.gapLabel': 'Under review',
  'usageCoverage.localTrend': 'All local records, shaded periods unverified',
  'usageCoverage.unverified': 'Unverified',
  'usageCoverage.localEmpty': 'No local usage records',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

vi.mock('vue-chartjs', () => ({
  Line: {
    props: ['data', 'options', 'plugins'],
    template: '<div class="chart-data">{{ JSON.stringify(data) }}</div>',
  },
}))

const coverage = (segments: UsageCoverageSegment[], timezone = 'Asia/Shanghai') => ({
  timezone, segments,
  excluded: segments.filter(segment => segment.reason_code),
  covered: segments.filter(segment => !segment.reason_code),
})
const localPoint = (date: string, value: number) => ({
  date, requests: 1, input_tokens: value, output_tokens: 1, cache_creation_tokens: 0,
  cache_read_tokens: 0, total_tokens: value + 1, actual_cost: value, cost: value * 2,
})
const point = (date: string, value: number, coverage_index = 1) => ({
  ...localPoint(date, value), coverage_index,
})

describe('TokenUsageTrend', () => {
  it('counts empty hours as zero even after the selected window has been verified', () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [localPoint('2026-12-20 21:00', 80), localPoint('2026-12-21 11:00', 12)],
      granularity: 'hour',
      coverage: { ...coverage([
        { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' },
      ]), basis: 'local' },
    } })
    const line = wrapper.getComponent(Line)
    expect(line.props('data').labels).toHaveLength(25)
    expect(line.props('data').datasets[0].data).toEqual([
      ...Array(6).fill(0), 80, ...Array(13).fill(0), 12, ...Array(4).fill(0),
    ])
    const hover = line.props('plugins')[0].beforeEvent
    expect(hover({ scales: { x: { getValueForPixel: () => 7 } }, getActiveElements: () => [] },
      { inChartArea: true, event: { x: 10, y: 15 } })).not.toBe(false)
    wrapper.unmount()
  })

  it('shows local records on both sides of the Shanghai rolling 24h boundary and counts empty buckets as zero', () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [localPoint('2026-12-20 15:00', 5), localPoint('2026-12-20 23:00', 8),
        localPoint('2026-12-21 00:00', 14), localPoint('2026-12-21 15:00', 7)],
      granularity: 'hour',
      coverage: { ...coverage([
        { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' },
        { start_time: '2026-12-20T16:00:00Z', end_time: '2026-12-21T07:05:08.276Z' },
      ]), basis: 'local' },
    } })
    const line = wrapper.getComponent(Line)
    const { labels, datasets } = line.props('data')
    expect(labels).toHaveLength(25)
    expect(datasets[0].data).toEqual([5, ...Array(7).fill(0), 8, 14, ...Array(14).fill(0), 7])
    const tooltip = line.props('options').plugins.tooltip
    expect(tooltip.filter({ dataIndex: 0 })).toBe(true)
    for (const series of datasets) expect(series.data[1]).toBe(0)
    expect(tooltip.filter({ dataIndex: 1 })).toBe(true)
    expect(tooltip.callbacks.footer([{ dataIndex: 1 }])).toBe('Actual: 0.0000 Credit | Standard: 0.0000 Credit')
    expect(tooltip.callbacks.footer([{ dataIndex: 8 }])).toBe('Actual: 8.0000 Credit | Standard: 16.0000 Credit')
    expect(wrapper.text()).toContain('All local records, shaded periods unverified')
    expect(wrapper.text()).not.toContain('Verified intervals only')
    wrapper.unmount()
  })

  it.each(['billing_usage_gap', 'raw_history_incomplete'])('keeps local records throughout %s and distinguishes no records', async (reason_code) => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [localPoint('2026-12-20', 17)], granularity: 'day',
      coverage: { ...coverage([
        { start_time: '2026-12-19T16:00:00Z', end_time: '2026-12-20T16:00:00Z', reason_code },
      ]), basis: 'local' },
    } })
    expect(wrapper.getComponent(Line).props('data').datasets[0].data).toEqual([17])
    await wrapper.setProps({ trendData: [], excludeProbes: true })
    const line = wrapper.getComponent(Line)
    expect(line.props('data').labels).toEqual(['2026-12-20'])
    for (const series of line.props('data').datasets) expect(series.data).toEqual([0])
    expect(line.props('options').plugins.tooltip.filter({ dataIndex: 0 })).toBe(true)
    wrapper.unmount()
  })

  it('shades a mixed local bucket once, allows hover and restores strict segment isolation on mode change', async () => {
    const range = coverage([
      { start_time: '2026-12-20T00:00:00Z', end_time: '2026-12-20T00:15:00Z' },
      { start_time: '2026-12-20T00:15:00Z', end_time: '2026-12-20T00:45:00Z', reason_code: 'billing_usage_gap' },
      { start_time: '2026-12-20T00:45:00Z', end_time: '2026-12-20T02:00:00Z' },
    ])
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [localPoint('2026-12-20 08:00', 19), localPoint('2026-12-20 09:00', 4)],
      granularity: 'hour', coverage: { ...range, basis: 'local' },
    } })
    const line = wrapper.getComponent(Line)
    expect(line.props('data').labels).toEqual(['2026-12-20 08:00', '2026-12-20 09:00'])
    expect(line.props('data').datasets[0].data).toEqual([19, 4])
    const ctx = { save: vi.fn(), restore: vi.fn(), fillRect: vi.fn(), fillText: vi.fn(), measureText: () => ({ width: 60 }) }
    const chart = {
      ctx, chartArea: { top: 10, height: 100 },
      scales: { x: { getPixelForValue: (v: number) => 80 + v * 100, getValueForPixel: () => 0 } },
      getActiveElements: () => [],
    }
    const plugin = line.props('plugins')[0]
    plugin.beforeDatasetsDraw(chart)
    expect(ctx.fillRect).toHaveBeenCalledTimes(1)
    expect(ctx.fillRect).toHaveBeenCalledWith(30, 10, 100, 100)
    expect(ctx.fillText).toHaveBeenCalledWith('Unverified', 80, 60)
    expect(plugin.beforeEvent(chart, { inChartArea: true, event: { type: 'mousemove', x: 80, y: 40 } })).not.toBe(false)
    await wrapper.setProps({ coverage: range, trendData: [point('2026-12-20 08:00', 3), point('2026-12-20 08:00', 6, 2)] })
    expect(line.props('data').datasets[0].data).toEqual([3, null, 6, null])
    expect(wrapper.text()).toContain('Verified intervals only')
    wrapper.unmount()
  })

  it('leaves the quarantined day blank in every series and keeps tooltip costs aligned', () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [point('2026-12-19', 8), point('2026-12-21', 13, 2)], granularity: 'day',
      coverage: coverage([
        { start_time: '2026-12-18T16:00:00Z', end_time: '2026-12-19T16:00:00Z' },
        { start_time: '2026-12-19T16:00:00Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' },
        { start_time: '2026-12-20T16:00:00Z', end_time: '2026-12-21T16:00:00Z' },
      ]),
    } })
    const chart = wrapper.getComponent(Line)
    const { labels, datasets } = chart.props('data')
    expect(labels).toEqual(['2026-12-19', '2026-12-20', '2026-12-21'])
    expect(datasets[0].data).toEqual([8, null, 13])
    for (const series of datasets) expect(series.data[1]).toBeNull()
    const options = chart.props('options')
    expect(options.spanGaps).toBe(false)
    expect(options.plugins.tooltip.filter({ dataIndex: 1 })).toBe(false)
    expect(options.plugins.tooltip.callbacks.footer([{ dataIndex: 1 }])).toBe('')
    expect(options.plugins.tooltip.callbacks.footer([{ dataIndex: 2 }])).toBe('Actual: 13.0000 Credit | Standard: 26.0000 Credit')
    expect(wrapper.text()).toContain('Verified intervals only')
    wrapper.unmount()
  })

  it('retains the leading quarantine and the last partial hour of the Shanghai rolling window', () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [point('2026-12-21 00:00', 14), point('2026-12-21 15:00', 7)], granularity: 'hour',
      coverage: coverage([
        { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' },
        { start_time: '2026-12-20T16:00:00Z', end_time: '2026-12-21T07:05:08.276Z' },
      ]),
    } })
    const chart = wrapper.getComponent(Line)
    const { labels, datasets } = chart.props('data')
    expect(labels).toHaveLength(25)
    expect(labels[0]).toBe('2026-12-20 15:00')
    expect(labels[24]).toBe('2026-12-21 15:00')
    expect(datasets[0].data.slice(0, 10)).toEqual([...Array(9).fill(null), 14])
    expect(datasets[0].data[24]).toBe(7)
    wrapper.unmount()
  })

  it('shades only the excluded buckets and suppresses nearest-point tooltips inside them', async () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [point('2026-12-19 23:00', 5)], granularity: 'hour',
      coverage: coverage([
        { start_time: '2026-12-19T14:00:00Z', end_time: '2026-12-19T16:00:00Z' },
        { start_time: '2026-12-19T16:00:00Z', end_time: '2026-12-19T18:00:00Z', reason_code: 'billing_usage_gap' },
      ]),
    } })
    const line = wrapper.getComponent(Line)
    const ctx = {
      save: vi.fn(), restore: vi.fn(), fillRect: vi.fn(), fillText: vi.fn(),
      measureText: () => ({ width: 60 }),
    }
    const chart = {
      ctx, chartArea: { left: 30, top: 10, width: 400, height: 100 },
      scales: { x: { getPixelForValue: (v: number) => 80 + v * 100, getValueForPixel: (x: number) => Math.round((x - 80) / 100) } },
      getActiveElements: () => [{ index: 1 }], setActiveElements: vi.fn(),
      tooltip: { setActiveElements: vi.fn() }, render: vi.fn(),
    }
    expect(line.props('options').scales.x.offset).toBe(true)
    const plugin = line.props('plugins')[0]
    plugin.beforeDatasetsDraw(chart)
    expect(ctx.fillRect).toHaveBeenCalledWith(230, 10, 200, 100)
    expect(ctx.fillText).toHaveBeenCalledWith('Under review', 330, 60)
    const hover = (x: number) => plugin.beforeEvent(chart, { inChartArea: true, event: { type: 'mousemove', x, y: 40 } })
    expect(hover(280)).toBe(false)
    expect(chart.tooltip.setActiveElements).toHaveBeenCalledWith([], { x: 280, y: 40 })
    expect(hover(180)).not.toBe(false)
    await wrapper.setProps({ coverage: undefined })
    plugin.beforeDatasetsDraw(chart)
    expect(ctx.fillRect).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain('Verified intervals only')
    wrapper.unmount()
  })

  it.each([
    ['America/New_York', '2026-11-01T04:30:00.334Z', '2026-11-01T07:30:00.334Z',
      ['2026-11-01 00:00', '2026-11-01 01:00', '2026-11-01 01:00 (2)', '2026-11-01 02:00']],
    ['America/New_York', '2026-11-01T06:00:00Z', '2026-11-01T07:00:00Z', ['2026-11-01 01:00 (2)']],
    ['Antarctica/Troll', '2026-10-24T23:00:00Z', '2026-10-25T04:00:00Z',
      ['2026-10-25 01:00', '2026-10-25 02:00', '2026-10-25 01:00 (2)', '2026-10-25 02:00 (2)', '2026-10-25 03:00']],
    ['Pacific/Chatham', '2026-04-04T12:00:00Z', '2026-04-04T16:00:00Z',
      ['2026-04-05 01:00', '2026-04-05 02:00', '2026-04-05 03:00', '2026-04-05 02:00 (2)', '2026-04-05 03:00 (2)', '2026-04-05 04:00']],
    ['Pacific/Chatham', '2026-04-04T14:00:00Z', '2026-04-04T16:00:00Z',
      ['2026-04-05 02:00 (2)', '2026-04-05 03:00 (2)', '2026-04-05 03:00', '2026-04-05 04:00']],
    ['Pacific/Chatham', '2026-09-26T13:15:00Z', '2026-09-26T14:30:00Z',
      ['2026-09-27 02:00', '2026-09-27 03:00', '2026-09-27 04:00']],
    ['America/New_York', '2026-03-08T06:00:00Z', '2026-03-08T08:00:00Z', ['2026-03-08 01:00', '2026-03-08 03:00']],
    ['Asia/Kathmandu', '2026-12-21T00:14:59.999Z', '2026-12-21T00:15:00.001Z', ['2026-12-21 05:00', '2026-12-21 06:00']],
  ] as const)('matches the server clock for %s starting at %s', (timezone, start, end, labels) => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: labels.map((label, i) => point(label, i + 1)), granularity: 'hour',
      coverage: coverage([
        { start_time: start, end_time: end },
        { start_time: end, end_time: new Date(Date.parse(end) + 1).toISOString(), reason_code: 'billing_usage_gap' },
      ], timezone),
    } })
    const data = wrapper.getComponent(Line).props('data')
    expect(data.labels.slice(0, -1)).toEqual(labels)
    expect(data.datasets[0].data).toEqual([...labels.map((_, i) => i + 1), null])
    wrapper.unmount()
  })

  it('keeps the same local date in separate segments independent of missing or duplicate labels', () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [point('2026-12-20', 3), point('2026-12-20', 17, 2)], granularity: 'day',
      coverage: coverage([
        { start_time: '2026-12-20T00:00:00Z', end_time: '2026-12-20T01:00:00Z' },
        { start_time: '2026-12-20T01:00:00Z', end_time: '2026-12-20T02:00:00Z', reason_code: 'billing_usage_gap' },
        { start_time: '2026-12-20T02:00:00Z', end_time: '2026-12-20T03:00:00Z' },
      ]),
    } })
    expect(wrapper.getComponent(Line).props('data').datasets[0].data).toEqual([3, null, 17])
    wrapper.unmount()
  })

  it('includes the last bucket when a half-open segment crosses midnight by one microsecond', () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [point('2026-12-21', 3)], granularity: 'day',
      coverage: coverage([
        { start_time: '2026-12-19T16:00:00Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' },
        { start_time: '2026-12-20T16:00:00Z', end_time: '2026-12-20T16:00:00.000001Z' },
      ]),
    } })
    expect(wrapper.getComponent(Line).props('data').datasets[0].data).toEqual([null, 3])
    wrapper.unmount()
  })

  it('shows a gap even if the covered part has no requests, but preserves the normal empty state', async () => {
    const wrapper = mount(TokenUsageTrend, { props: {
      trendData: [], granularity: 'day',
      coverage: coverage([
        { start_time: '2026-12-19T16:00:00Z', end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' },
        { start_time: '2026-12-20T16:00:00Z', end_time: '2026-12-21T16:00:00Z' },
      ]),
    } })
    expect(wrapper.getComponent(Line).props('data').datasets[0].data).toEqual([null, null])
    await wrapper.setProps({ coverage: undefined })
    expect(wrapper.findComponent(Line).exists()).toBe(false)
    expect(wrapper.text()).toContain('No data available')
    wrapper.unmount()
  })

  it.each([
    [1200.1234, 2000, 'Actual: 1200.1234 Credit | Standard: 2000.0000 Credit'],
    [0.0000123, 0.0000345, 'Actual: 0.0000123 Credit | Standard: 0.0000345 Credit'],
    [null, 0, 'Actual: — | Standard: 0.0000 Credit'],
  ] as const)('formats %s actual and %s standard in the chart tooltip', (actual_cost, cost, expected) => {
    const point = { date: '2026-12-01', requests: 1, input_tokens: 4, output_tokens: 1, cache_creation_tokens: 0, cache_read_tokens: 0, total_tokens: 5, actual_cost, cost }
    const wrapper = mount(TokenUsageTrend, { props: { trendData: [point] } })
    const options = wrapper.getComponent(Line).props('options')
    expect(options.plugins.tooltip.callbacks.footer([{ dataIndex: 0 }])).toBe(expected)
    wrapper.unmount()
  })

  it('removes probe reads and prompt tokens only from the usage-page hit rate', () => {
    const point = { date: '2026-12-14', requests: 2, input_tokens: 800, output_tokens: 100, cache_creation_tokens: 100, cache_read_tokens: 600, probe_prompt_tokens: 500, probe_read_tokens: 100, cost: 2, actual_cost: 1 }
    const wrapper = mount(TokenUsageTrend, { props: { excludeProbes: true, trendData: [point, { ...point, probe_prompt_tokens: 1500, probe_read_tokens: 600 }] } })
    const datasets = JSON.parse(wrapper.get('.chart-data').text()).datasets
    expect(datasets.find((ds: any) => ds.label === 'Cache Hit Rate').data).toEqual([50, null])
    expect(datasets.find((ds: any) => ds.label === 'Cache Read').data).toEqual([600, 600])
    expect(datasets.find((ds: any) => ds.label === 'Input').data).toEqual([800, 800])
  })
  it('calculates cache hit rate against all prompt tokens', () => {
    const wrapper = mount(TokenUsageTrend, {
      props: {
        trendData: [
          {
            date: '2026-05-08',
            requests: 1,
            input_tokens: 500,
            output_tokens: 100,
            cache_creation_tokens: 0,
            cache_read_tokens: 1500,
            cost: 0.01,
            actual_cost: 0.005,
          },
        ],
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    const hitRateDataset = chartData.datasets.find(
      (ds: any) => ds.label === 'Cache Hit Rate'
    )
    // Hit rate = 1500 / (500 + 1500 + 0) * 100 = 75%
    expect(hitRateDataset.data[0]).toBe(75)
  })

  it('returns 0 hit rate when all prompt tokens are zero', () => {
    const wrapper = mount(TokenUsageTrend, {
      props: {
        trendData: [
          {
            date: '2026-05-08',
            requests: 0,
            input_tokens: 0,
            output_tokens: 0,
            cache_creation_tokens: 0,
            cache_read_tokens: 0,
            cost: 0,
            actual_cost: 0,
          },
        ],
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    const hitRateDataset = chartData.datasets.find(
      (ds: any) => ds.label === 'Cache Hit Rate'
    )
    expect(hitRateDataset.data[0]).toBe(0)
  })

  it('includes cache_creation_tokens in denominator for Anthropic models', () => {
    const wrapper = mount(TokenUsageTrend, {
      props: {
        trendData: [
          {
            date: '2026-05-08',
            requests: 1,
            input_tokens: 200,
            output_tokens: 50,
            cache_creation_tokens: 300,
            cache_read_tokens: 500,
            cost: 0.02,
            actual_cost: 0.01,
          },
        ],
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    const hitRateDataset = chartData.datasets.find(
      (ds: any) => ds.label === 'Cache Hit Rate'
    )
    // Hit rate = 500 / (200 + 500 + 300) * 100 = 50%
    expect(hitRateDataset.data[0]).toBe(50)
  })
})
