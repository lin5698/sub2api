import { nextTick, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import EndpointDistributionChart from '../EndpointDistributionChart.vue'
import GroupDistributionChart from '../GroupDistributionChart.vue'
import ModelDistributionChart from '../ModelDistributionChart.vue'

const { getUserBreakdown } = vi.hoisted(() => ({ getUserBreakdown: vi.fn() }))
vi.mock('@/api/admin/dashboard', () => ({ getUserBreakdown }))
vi.mock('vue-i18n', async original => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))
vi.mock('vue-chartjs', () => ({ Doughnut: { template: '<canvas />' } }))

const filters = { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' }
const gap = { ...filters, end_time: '2026-12-20T16:00:00Z', reason_code: 'billing_usage_gap' }
const span = { start_time: gap.end_time, end_time: filters.end_time }
const details = { timezone: 'Asia/Shanghai', segments: [gap, span], excluded: [gap], covered: [span] }
const error = { code: 'USAGE_STATS_INCOMPLETE', status: 503, details }
const totals = { requests: 3, total_tokens: 24, actual_cost: 2, cost: 6 }

it('shows a successful empty local query as zero records without inventing a distribution', async () => {
  for (const wrapper of [
    mount(ModelDistributionChart, { props: { modelStats: [], local: true } }),
    mount(GroupDistributionChart, { props: { groupStats: [], local: true } }),
    mount(EndpointDistributionChart, { props: { endpointStats: [], local: true } }),
  ]) {
    expect(wrapper.text()).toContain('usageCoverage.localEmpty')
    expect(wrapper.find('tbody').exists()).toBe(false)
    await wrapper.setProps({ local: false })
    expect(wrapper.text()).toContain('admin.dashboard.noDataAvailable')
    wrapper.unmount()
  }
})

describe.each([
  ['model', () => mount(ModelDistributionChart, { props: { filters, modelStats: [
    { ...totals, model: 'm', input_tokens: 20, output_tokens: 4, cache_creation_tokens: 0, cache_read_tokens: 0 },
  ] } }), { model: 'm', model_source: 'requested' }],
  ['group', () => mount(GroupDistributionChart, { props: { filters, groupStats: [
    { ...totals, group_id: 4, group_name: 'test' },
  ] } }), { group_id: 4 }],
  ['endpoint', () => mount(EndpointDistributionChart, { props: { filters, endpointStats: [
    { ...totals, endpoint: '/v1/messages' },
  ] } }), { endpoint: '/v1/messages', endpoint_type: 'inbound' }],
] as const)('%s breakdown', (_, render, dimension) => {
  beforeEach(() => getUserBreakdown.mockReset())

  it('sends precise filters and promotes a new gap to the shared notice once', async () => {
    getUserBreakdown.mockRejectedValueOnce(error)
    const wrapper = render()
    await wrapper.get('tbody tr').trigger('click')
    await flushPromises()
    expect(getUserBreakdown.mock.calls[0][0]).toStrictEqual({ ...filters, ...dimension })
    expect(wrapper.emitted('coverage-change')).toEqual([[details]])
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    wrapper.unmount()
  })

  it('uses the exact window even when calendar dates are also supplied', async () => {
    getUserBreakdown.mockResolvedValueOnce({ users: [] })
    const wrapper = render()
    await wrapper.setProps({
      startDate: '2026-12-18', endDate: '2026-12-19',
      filters: { ...filters, start_date: '2026-12-18', end_date: '2026-12-19' },
    })
    await wrapper.get('tbody tr').trigger('click')
    await flushPromises()
    expect(getUserBreakdown.mock.calls[0][0]).toStrictEqual({ ...filters, ...dimension })
    wrapper.unmount()
  })

  it('invalidates pending details when filters change in place or details are disabled', async () => {
    const current = reactive({ ...filters, user_id: 1 })
    const wrapper = render()
    await wrapper.setProps({ filters: current })
    for (const change of [
      async () => { current.user_id++; await nextTick() },
      () => wrapper.setProps({ loading: true }),
      () => wrapper.setProps({ enableBreakdown: false }),
    ]) {
      let rejectOld!: (reason: unknown) => void
      getUserBreakdown.mockImplementationOnce(() => new Promise((_, reject) => { rejectOld = reject }))
      await wrapper.get('tbody tr').trigger('click')
      expect(wrapper.findAll('tbody tr')).toHaveLength(2)
      await change()
      await wrapper.setProps({ loading: false })
      expect(wrapper.findAll('tbody tr')).toHaveLength(1)
      rejectOld(error)
      await flushPromises()
      expect(wrapper.emitted('coverage-change')).toBeUndefined()
    }
    wrapper.unmount()
  })

  it('distinguishes incomplete and failed results without details from a successful empty result', async () => {
    getUserBreakdown.mockRejectedValueOnce({ reason: 'usage_stats_incomplete' })
      .mockRejectedValueOnce(new Error('request failed')).mockResolvedValueOnce({ users: [] })
    const wrapper = render()
    const row = wrapper.get('tbody tr')
    for (const message of ['admin.dashboard.chartsUnavailable', 'admin.dashboard.failedToLoad']) {
      await row.trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain(message)
      expect(wrapper.text()).not.toContain('admin.dashboard.noDataAvailable')
      await row.trigger('click')
    }
    await row.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('admin.dashboard.noDataAvailable')
    expect(wrapper.emitted('coverage-change')).toBeUndefined()
    wrapper.unmount()
  })

  it('discards a delayed 503 after switching to a verified range', async () => {
    let rejectOld!: (reason: unknown) => void
    getUserBreakdown.mockImplementationOnce(() => new Promise((_, reject) => { rejectOld = reject }))
      .mockResolvedValueOnce({ users: [{ ...totals, user_id: 9, email: 'new@example.com' }] })
    const wrapper = render()
    await wrapper.get('tbody tr').trigger('click')
    await wrapper.setProps({ filters: span })
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    await wrapper.get('tbody tr').trigger('click')
    await flushPromises()
    rejectOld(error)
    await flushPromises()
    expect(wrapper.emitted('coverage-change')).toBeUndefined()
    expect(wrapper.text()).toContain('new@example.com')
    wrapper.unmount()
  })
})
