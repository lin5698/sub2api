import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'

import UserTokenRanking from '../UserTokenRanking.vue'

const getUserBreakdown = vi.fn()

vi.mock('@/api/admin/dashboard', () => ({
  getUserBreakdown: (...args: unknown[]) => getUserBreakdown(...args),
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

const item = (id: number, tokens: number) => ({
  user_id: id,
  email: `u${id}@test.com`,
  requests: 1,
  input_tokens: tokens,
  output_tokens: 0,
  cache_tokens: 0,
  total_tokens: tokens,
  actual_cost: 0.5,
})

const mountRanking = (props: Record<string, unknown> = {}) =>
  mount(UserTokenRanking, {
    props: {
      startDate: '2026-07-01',
      endDate: '2026-07-08',
      filters: {},
      ...props,
    },
    global: { stubs: { Select: true, LoadingSpinner: true } },
  })

describe('UserTokenRanking', () => {
  beforeEach(() => {
    getUserBreakdown.mockReset()
    getUserBreakdown.mockResolvedValue({ users: [item(1, 100), item(2, 50)] })
  })

  it('loads on mount with shared filters and emits select-user with id + email on row click', async () => {
    const wrapper = mountRanking({ filters: { group_id: 3 }, model: 'claude-fable-5' })
    await flushPromises()

    expect(getUserBreakdown).toHaveBeenCalledWith(expect.objectContaining({
      group_id: 3,
      model: 'claude-fable-5',
      start_date: '2026-07-01',
      end_date: '2026-07-08',
      sort_by: 'total_tokens',
      limit: 50,
    }))

    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(2)

    await rows[0].trigger('click')
    expect(wrapper.emitted('select-user')![0]).toEqual([1, 'u1@test.com'])
  })

  it('shows small actual charges and zero in customer credits', async () => {
    getUserBreakdown.mockResolvedValueOnce({ users: [
      { ...item(1, 100), actual_cost: 0.0000123 }, { ...item(2, 50), actual_cost: 0 },
    ] })
    const wrapper = mountRanking({ local: true })
    await flushPromises()
    expect(wrapper.findAll('tbody tr').map(row => row.get('td:last-child').text()))
      .toEqual(['0.0000123 Credit', '0.0000 Credit'])
    wrapper.unmount()
  })

  it('preserves an exact window supplied by a dashboard ranking link', async () => {
    const filters = { start_time: '2026-12-19T12:56:54.334Z', end_time: '2026-12-20T12:56:54.334Z' }
    const wrapper = mountRanking({ filters, startDate: undefined, endDate: undefined })
    await flushPromises()
    const [params] = getUserBreakdown.mock.calls[0]
    expect(params).toMatchObject(filters)
    expect(params.start_date).toBeUndefined()
    expect(params.end_date).toBeUndefined()
    wrapper.unmount()
  })

  it('sorts local records and distinguishes an empty local ranking from a failed response', async () => {
    const filters = { start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-21T07:05:08.276Z' }
    const wrapper = mountRanking({ filters, local: true, startDate: undefined, endDate: undefined })
    await flushPromises()
    expect(wrapper.text()).toContain('u1@test.com')
    getUserBreakdown.mockResolvedValueOnce({ users: [] })
    await wrapper.findAll('thead th').at(-1)!.trigger('click')
    await flushPromises()
    expect(getUserBreakdown).toHaveBeenLastCalledWith(expect.objectContaining({ ...filters, sort_by: 'actual_cost' }))
    expect(wrapper.text()).toContain('usageCoverage.localEmpty')
    expect(wrapper.text()).not.toContain('usage.statsUnavailable')
    wrapper.unmount()
  })

  it('distinguishes unavailable rankings from an empty range and clears the previous rows', async () => {
    const wrapper = mountRanking()
    await flushPromises()
    expect(wrapper.text()).toContain('u1@test.com')

    getUserBreakdown.mockRejectedValueOnce({ status: 503, reason: 'usage_stats_incomplete' })
      .mockResolvedValueOnce({ users: null })
      .mockResolvedValueOnce({ users: [] })
    for (const endDate of ['2026-07-09', '2026-07-10']) {
      await wrapper.setProps({ endDate })
      await flushPromises()
      expect(wrapper.text()).toContain('usage.statsUnavailable')
      expect(wrapper.text()).not.toContain('admin.dashboard.noDataAvailable')
      expect(wrapper.text()).not.toContain('u1@test.com')
    }
    await wrapper.setProps({ endDate: '2026-07-11' })
    await flushPromises()
    expect(wrapper.text()).toContain('admin.dashboard.noDataAvailable')
    expect(wrapper.text()).not.toContain('usage.statsUnavailable')
    wrapper.unmount()
  })

  it('propagates a ranking-only gap so the usage page can explain it once', async () => {
    const error = { reason: 'usage_stats_incomplete', details: { timezone: 'UTC', covered: [], excluded: [], segments: [] } }
    getUserBreakdown.mockRejectedValueOnce(error)
    const wrapper = mountRanking()
    await flushPromises()
    expect(wrapper.emitted('incomplete')).toEqual([[error]])
    wrapper.unmount()
  })

  it('reloads when shared filters change', async () => {
    const wrapper = mountRanking()
    await flushPromises()
    expect(getUserBreakdown).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ filters: { user_id: 9 } })
    await flushPromises()

    expect(getUserBreakdown).toHaveBeenCalledTimes(2)
    expect(getUserBreakdown).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: 9 }))
  })
})
