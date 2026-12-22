import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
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

enableAutoUnmount(afterEach)
beforeEach(() => { getUserBreakdown.mockReset() })

const dates = { start_date: '2026-12-18', end_date: '2026-12-19' }
const row = { requests: 1, total_tokens: 10, cost: 1, actual_cost: 1 }
const user = { ...row, user_id: 1, email: 'current@example.com' }
const charts = [
  ['model', () => mount(ModelDistributionChart, { props: { filters: dates, modelStats: [
    { ...row, model: 'alpha', input_tokens: 8, output_tokens: 2, cache_creation_tokens: 0, cache_read_tokens: 0 },
  ] } })],
  ['group', () => mount(GroupDistributionChart, { props: { filters: dates, groupStats: [
    { ...row, group_id: 1, group_name: 'first' },
  ] } })],
  ['endpoint', () => mount(EndpointDistributionChart, { props: { filters: dates, endpointStats: [
    { ...row, endpoint: '/v1/messages' },
  ] } })],
] as const

it.each(charts)('keeps the latest %s detail when the same row is reopened', async (_, render) => {
  let finish!: (response: unknown) => void
  getUserBreakdown
    .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ users: [user] })
  const wrapper = render()
  const row = wrapper.get('tbody tr')
  await row.trigger('click')
  await row.trigger('click')
  await row.trigger('click')
  await flushPromises()
  finish({ users: [{ ...user, email: 'stale@example.com' }] })
  await flushPromises()
  expect(wrapper.text()).toContain(user.email)
  expect(wrapper.text()).not.toContain('stale@example.com')
  expect(getUserBreakdown.mock.calls[0][0]).toMatchObject(dates)
})

it.each(charts)('clears %s detail when filters change and distinguishes errors from empty success', async (_, render) => {
  getUserBreakdown.mockResolvedValueOnce({ users: [user] }).mockRejectedValueOnce({ reason: 'usage_stats_incomplete' })
  const wrapper = render()
  await wrapper.get('tbody tr').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain(user.email)
  await wrapper.setProps({ filters: { ...dates, user_id: 9 } })
  expect(wrapper.text()).not.toContain(user.email)
  await wrapper.get('tbody tr').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('admin.dashboard.chartsUnavailable')
  expect(wrapper.text()).not.toContain('admin.dashboard.noDataAvailable')
  expect(getUserBreakdown.mock.calls[1][0]).toMatchObject({ ...dates, user_id: 9 })
})
