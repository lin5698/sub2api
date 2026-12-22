import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import ModelDistributionChart from '../ModelDistributionChart.vue'
import { chartPalette } from '@/styles/chartPalette'

const { getUserBreakdown } = vi.hoisted(() => ({ getUserBreakdown: vi.fn() }))
vi.mock('@/api/admin/dashboard', () => ({ getUserBreakdown }))

const messages: Record<string, string> = {
  'admin.dashboard.modelDistribution': 'Model Distribution',
  'admin.dashboard.spendingRankingTitle': 'User Spending Ranking',
  'admin.dashboard.viewModelDistribution': 'Model Distribution',
  'admin.dashboard.viewSpendingRanking': 'User Spending Ranking',
  'admin.dashboard.spendingRankingUser': 'User',
  'admin.dashboard.spendingRankingRequests': 'Requests',
  'admin.dashboard.spendingRankingTokens': 'Tokens',
  'admin.dashboard.spendingRankingSpend': 'Spend',
  'admin.dashboard.spendingRankingOther': 'Others',
  'admin.dashboard.model': 'Model',
  'admin.dashboard.requests': 'Requests',
  'admin.dashboard.tokens': 'Tokens',
  'admin.dashboard.actual': 'Actual',
  'admin.dashboard.accountCost': 'Account Cost',
  'admin.dashboard.standard': 'Standard',
  'admin.dashboard.metricTokens': 'By Tokens',
  'admin.dashboard.metricActualCost': 'By Actual Cost',
  'admin.dashboard.noDataAvailable': 'No data available',
  'admin.redeem.userPrefix': 'User #{id}',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => {
        const message = messages[key] ?? key
        return params
          ? message.replace(/\{(\w+)\}/g, (_, name: string) => String(params[name]))
          : message
      },
    }),
  }
})

vi.mock('vue-chartjs', () => ({
  Doughnut: {
    props: ['data'],
    template: '<div class="chart-data">{{ JSON.stringify(data) }}</div>',
  },
}))

describe('ModelDistributionChart', () => {
  const modelStats = [
    {
      model: 'model-a',
      requests: 8,
      input_tokens: 100,
      output_tokens: 50,
      cache_creation_tokens: 0,
      cache_read_tokens: 0,
      total_tokens: 1000,
      cost: 1.5,
      actual_cost: 0.2,
    },
    {
      model: 'model-b',
      requests: 3,
      input_tokens: 40,
      output_tokens: 20,
      cache_creation_tokens: 0,
      cache_read_tokens: 0,
      total_tokens: 500,
      cost: 0.5,
      actual_cost: 1.4,
    },
  ]

  beforeEach(() => { getUserBreakdown.mockReset() })

  const rolling = { start_time: '2026-12-18T12:00:00.123Z', end_time: '2026-12-19T12:00:00.123Z' }
  const user = { user_id: 11, email: 'latest@example.com', requests: 1, total_tokens: 15, actual_cost: 1, account_cost: 2, cost: 3 }

  it('ignores late model results after switching rows or reopening the same row', async () => {
    let finishA!: (response: unknown) => void
    let rejectB!: (error: Error) => void
    getUserBreakdown
      .mockImplementationOnce(() => new Promise(resolve => { finishA = resolve }))
      .mockImplementationOnce(() => new Promise((_, reject) => { rejectB = reject }))
      .mockResolvedValueOnce({ users: [user] })
    const wrapper = mount(ModelDistributionChart, { props: { modelStats, filters: rolling } })
    const [a, b] = wrapper.findAll('tbody button')
    await a.trigger('click')
    await b.trigger('click')
    finishA({ users: [{ ...user, email: 'old@example.com' }] })
    await flushPromises()
    expect(wrapper.text()).not.toContain('old@example.com')
    const detail = wrapper.getComponent({ name: 'UserBreakdownSubTable' })
    expect(detail.props('loading')).toBe(true)
    expect(detail.props('items')).toEqual([])
    await b.trigger('click')
    await b.trigger('click')
    await flushPromises()
    rejectB(new Error('stale'))
    await flushPromises()
    expect(wrapper.text()).toContain(user.email)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('collapses a pending breakdown when the time window changes', async () => {
    let finish!: (response: unknown) => void
    getUserBreakdown.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mount(ModelDistributionChart, { props: { modelStats, filters: rolling } })
    await wrapper.get('tbody button').trigger('click')
    await wrapper.setProps({ filters: { start_date: '2026-12-15', end_date: '2026-12-16' } })
    finish({ users: [user] })
    await flushPromises()
    expect(wrapper.get('tbody button').attributes('aria-expanded')).toBe('false')
    expect(wrapper.text()).not.toContain(user.email)
  })

  it.each([
    [new Error('request failed'), 'admin.dashboard.failedToLoad'],
    [{ reason: 'usage_stats_incomplete' }, 'admin.dashboard.chartsUnavailable']
  ] as const)('distinguishes %s from a successful empty breakdown', async (error, message) => {
    getUserBreakdown.mockRejectedValueOnce(error).mockResolvedValueOnce({ users: [] })
    const wrapper = mount(ModelDistributionChart, { props: { modelStats } })
    await wrapper.get('tbody button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(message)
    expect(wrapper.text()).not.toContain('No data available')
    await wrapper.findAll('tbody button')[1].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('No data available')
    expect(wrapper.text()).not.toContain(message)
  })

  it('uses total_tokens and token ordering by default', () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats,
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    expect(chartData.labels).toEqual(['model-a', 'model-b'])
    expect(chartData.datasets[0].data).toEqual([1000, 500])

    const rows = wrapper.findAll('tbody tr')
    expect(rows[0].text()).toContain('model-a')
    expect(rows[1].text()).toContain('model-b')

    const options = (wrapper.vm as any).$?.setupState.doughnutOptions
    const label = options.plugins.tooltip.callbacks.label({
      label: 'model-a',
      raw: 1000,
      dataset: { data: [1000, 500] },
    })
    expect(label).toBe('model-a: 1.00K (66.7%)')
  })

  it('uses actual_cost and reorders rows in actual cost mode', () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats,
        metric: 'actual_cost',
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    expect(chartData.labels).toEqual(['model-b', 'model-a'])
    expect(chartData.datasets[0].data).toEqual([1.4, 0.2])

    const rows = wrapper.findAll('tbody tr')
    expect(rows[0].text()).toContain('model-b')
    expect(rows[1].text()).toContain('model-a')

    const options = (wrapper.vm as any).$?.setupState.doughnutOptions
    const label = options.plugins.tooltip.callbacks.label({
      label: 'model-b',
      raw: 1.4,
      dataset: { data: [1.4, 0.2] },
    })
    expect(label).toBe('model-b: 1.40 Credit (87.5%)')
  })

  it('can hide account cost for user usage stats without account_cost', () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats,
        showAccountCost: false,
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    expect(wrapper.text()).not.toContain('Account Cost')
    expect(wrapper.findAll('thead th')).toHaveLength(5)
    expect(wrapper.findAll('tbody tr')[0].findAll('td')).toHaveLength(5)
  })

  it('uses the dashboard user label policy and renders Others with a dedicated chart color', async () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats: [],
        enableRankingView: true,
        rankingItems: [
          { user_id: 1, email: 'alpha@example.com', username: 'alpha', actual_cost: 12, requests: 10, tokens: 1000 },
          { user_id: 2, email: 'beta@example.com', username: '   ', actual_cost: 8, requests: 6, tokens: 600 },
          { user_id: 3, email: '   ', username: '', actual_cost: 0, requests: 0, tokens: 0 },
        ],
        rankingTotalActualCost: 30,
        rankingTotalRequests: 20,
        rankingTotalTokens: 2000,
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const rankingButton = wrapper.findAll('button').find((button) => button.text() === 'User Spending Ranking')
    expect(rankingButton).toBeTruthy()
    await rankingButton!.trigger('click')
    expect(wrapper.find('caption').exists()).toBe(false)
    await wrapper.setProps({ filters: rolling })
    // The ranking request uses the same precise [start_time, end_time) as the chart.
    const caption = wrapper.get('caption')
    expect(caption.findAll('time').map(time => time.attributes('datetime'))).toEqual([rolling.start_time, rolling.end_time])
    expect(caption.findAll('time').map(time => time.text())).toEqual([
      expect.stringContaining('.123'), expect.stringContaining('.123'),
    ])
    expect(caption.text()).not.toContain('admin.dashboard.rankingWholeDays')
    expect(caption.text()).toContain('admin.dashboard.rankingExactWindow')
    await wrapper.setProps({ filters: { start_date: '2026-12-15', end_date: '2026-12-16' } })
    expect(wrapper.find('caption').exists()).toBe(false)

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    expect(chartData.labels).toEqual([
      '#1 alpha',
      '#2 beta@example.com',
      '#3 User #3',
      'Others',
    ])
    expect(chartData.datasets[0].data).toEqual([12, 8, 0, 10])
    // 序列色唯一来源是 chartPalette()：断言与生产同源取值，不在测试里另算一遍色值。
    // （jsdom 下 CSS 变量未必注入，chartPalette 会回落到内置 fallback —— 这正是生产同源取值的好处。）
    const palette = chartPalette()
    const colors = chartData.datasets[0].backgroundColor
    expect(colors[0]).toBe(palette.series[0])
    // Others 用独立的中性轴色，而不是继续轮转序列色。
    expect(colors[3]).toBe(palette.axis)
    // 语义保留：Others 必须与前三条序列色互不相同，否则饼图分不出来。
    expect(colors[3]).not.toBe(colors[0])
    expect(colors[3]).not.toBe(colors[1])
    expect(colors[3]).not.toBe(colors[2])

    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(4)
    expect(rows[0].text()).toContain('alpha')
    expect(rows[0].text()).not.toContain('alpha@example.com')
    expect(rows[1].text()).toContain('beta@example.com')
    expect(rows[2].text()).toContain('User #3')
    expect(rows[3].text()).toContain('Others')
    expect(rows[3].text()).toContain('4')
    expect(rows[3].text()).toContain('400')
    expect(rows[3].text()).toContain('10.00 Credit')
  })
})
