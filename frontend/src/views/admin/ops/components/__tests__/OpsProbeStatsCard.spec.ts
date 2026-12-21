import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import OpsProbeStatsCard from '../OpsProbeStatsCard.vue'
import { apiClient } from '@/api/client'

vi.mock('@/api/client', () => ({ apiClient: { get: vi.fn() } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const get = vi.mocked(apiClient.get)
const items = [
  { bucket: '2026-12-20T09:00:00Z', group_id: 42, protocol: 'chat', stream: false, rule: 'greeting', blocked: 11, marked: 2 },
  { bucket: '2026-12-20T08:00:00Z', group_id: 42, protocol: 'responses', stream: true, rule: 'compact', blocked: 3, marked: 5 }
]

describe('OpsProbeStatsCard', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-20T09:17:00Z'))
    get.mockReset().mockResolvedValue({ data: { items } })
  })
  afterEach(() => vi.useRealTimers())

  it('requests UTC hour buckets for the dashboard group and shows counts by protocol, stream and rule', async () => {
    const wrapper = mount(OpsProbeStatsCard, { props: { refreshToken: 0, groupIdFilter: 42 } })
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/admin/ops/probes', expect.objectContaining({
      params: { start_time: '2026-12-19T10:00:00.000Z', end_time: '2026-12-20T10:00:00.000Z', group_id: 42 }
    }))
    expect(wrapper.findAll('tbody tr').map(row => row.findAll('td').map(cell => cell.text()))).toEqual([
      ['2026-12-20 09:00', '#42', 'chat', 'admin.ops.probes.nonStreaming', 'greeting', '13', '11', '2'],
      ['2026-12-20 08:00', '#42', 'responses', 'admin.ops.probes.streaming', 'compact', '8', '3', '5']
    ])
    expect(wrapper.findAll('dd').map(cell => cell.text())).toEqual(['21', '14', '7'])
    await wrapper.get('select[name="protocol"]').setValue('responses')
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(wrapper.findAll('dd').map(cell => cell.text())).toEqual(['8', '3', '5'])
    await wrapper.get('select[name="hours"]').setValue('168')
    await flushPromises()
    expect(get).toHaveBeenLastCalledWith('/admin/ops/probes', expect.objectContaining({
      params: { start_time: '2026-12-13T10:00:00.000Z', end_time: '2026-12-20T10:00:00.000Z', group_id: 42 }
    }))
    await wrapper.setProps({ groupIdFilter: null, refreshToken: 1 })
    await flushPromises()
    expect(get.mock.lastCall![1]!.params.group_id).toBeUndefined()
    wrapper.unmount()
  })

  it('clears the previous group while a different group is loading', async () => {
    const wrapper = mount(OpsProbeStatsCard, { props: { refreshToken: 0, groupIdFilter: 42 } })
    await flushPromises()
    let finish!: (value: { data: { items: typeof items } }) => void
    get.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await wrapper.setProps({ groupIdFilter: 23 })
    expect(wrapper.text()).not.toContain('#42')
    expect(wrapper.find('dd').exists()).toBe(false)
    finish({ data: { items: [{ ...items[0], group_id: 23 }] } })
    await flushPromises()
    expect(wrapper.text()).toContain('#23')
    wrapper.unmount()
  })

  it('does not show stale totals on refresh failure and distinguishes missing data', async () => {
    const wrapper = mount(OpsProbeStatsCard, { props: { refreshToken: 0, groupIdFilter: 42 } })
    await flushPromises()
    get.mockRejectedValueOnce(new Error('statistics unavailable'))
    await wrapper.setProps({ refreshToken: 1 })
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('statistics unavailable')
    expect(wrapper.find('dd').exists()).toBe(false)
    get.mockResolvedValueOnce({ data: { items: [] } })
    await wrapper.setProps({ refreshToken: 2 })
    await flushPromises()
    expect(wrapper.text()).toContain('admin.ops.probes.empty')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
