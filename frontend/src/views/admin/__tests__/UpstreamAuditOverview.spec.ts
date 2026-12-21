import { afterAll, afterEach, describe, expect, it, vi } from 'vitest'

vi.hoisted(() => { vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true) })
afterAll(() => vi.unstubAllGlobals())

import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import UpstreamAuditOverview from '../UpstreamAuditOverview.vue'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { get } }))

let wrapper: VueWrapper
async function show(locale = 'zh') {
  const i18n = createI18n({
    legacy: false,
    locale,
    messages: { zh, en }
  })
  wrapper = mount(UpstreamAuditOverview, { global: { plugins: [i18n] } })
  await flushPromises()
}

async function click(label: string) {
  const button = wrapper.findAll('button').find(b => b.text() === label)
  expect(button, label).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}

afterEach(() => {
  wrapper.unmount()
  get.mockReset()
})

const overview = {
  from: '2026-12-19T16:00:00Z', until: '2026-12-20T03:42:00Z',
  account_count: 31, requests: 1000, charged_credits: '1234567890.0123456789',
  cost_requests: 900, estimated_cost_usd: '12.50000000005',
  covered_charged_credits: '10', estimated_profit_credits: '-2.50000000005',
  estimated_margin_pct: '-25.0000000005',
  missing_rate_requests: 70, missing_base_requests: 50,
  unlinked_requests: 8, unmatched_billing_keys: 42, history_verified: false
}

const noEstimate = {
  ...overview, cost_requests: 0, estimated_cost_usd: null, covered_charged_credits: null,
  estimated_profit_credits: null, estimated_margin_pct: null, missing_rate_requests: 1000
}

describe('UpstreamAuditOverview', () => {
  it('shows sitewide charges separately from the same-request Credit difference', async () => {
    get.mockResolvedValue({ data: overview })
    await show()
    expect(get).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledWith('/admin/usage/upstream-audit/overview', {
      params: { period: 'today' }, timeout: 120000, signal: expect.any(AbortSignal)
    })
    expect(wrapper.get('h2').text()).toBe('全站钱包 Token 记账概览')
    const text = wrapper.text()
    for (const value of [
      '上海时间', '00:00:00', '11:42:00', '31 个账号', '1,000 笔请求',
      '本站记账总额 · Credit', '可估 900 / 1,000 笔', '90%', '缺成本 100 笔', '仅计入记账总额',
      '同批记账额 · Credit', '预估上游成本 · USD', '1 USD = 1 Credit', '预估差额 · Credit',
      '差额率 -25.0000000005%', '历史覆盖范围尚未确认', '8 笔', '42 个'
    ]) expect(text).toContain(value)
    expect(wrapper.findAll('dd').map(d => d.text())).toEqual([
      '1234567890.0123456789', '10', '$12.50000000005', '-2.50000000005'
    ])
    expect(wrapper.get('dd.text-danger-700').text()).toBe('-2.50000000005')
    expect(text).not.toMatch(/¥|人民币|采购价|售价|毛利/)
    const details = wrapper.get('details').text()
    for (const value of ['倍率为 0', '缺倍率快照 70', '缺基准成本 50', '可重叠']) {
      expect(details).toContain(value)
    }
  })

  it('keeps free upstream usage and a zero difference distinct from missing estimates', async () => {
    const covered = {
      ...overview, charged_credits: '10', cost_requests: 1000,
      missing_rate_requests: 0, missing_base_requests: 0, unlinked_requests: 0,
      unmatched_billing_keys: 0, history_verified: true
    }
    get.mockResolvedValueOnce({ data: {
      ...covered, estimated_cost_usd: '0', estimated_profit_credits: '10', estimated_margin_pct: '100'
    } }).mockResolvedValueOnce({ data: {
      ...covered, estimated_cost_usd: '10', estimated_profit_credits: '0', estimated_margin_pct: '0'
    } })
    await show()
    expect(wrapper.findAll('dd').map(d => d.text())).toEqual(['10', '10', '$0', '10'])
    expect(wrapper.text()).toContain('差额率 100%')
    expect(wrapper.text()).toContain('缺成本 0 笔')
    expect(wrapper.text()).not.toContain('仅计入记账总额')
    expect(wrapper.text()).not.toContain('历史覆盖范围尚未确认')
    await click('昨天')
    expect(wrapper.findAll('dd').map(d => d.text())).toEqual(['10', '10', '$10', '0'])
    expect(wrapper.text()).toContain('差额率 0%')
    expect(wrapper.find('.text-danger-700').exists()).toBe(false)
  })

  it('keeps near-complete coverage distinct from full coverage and shows unknown amounts as missing', async () => {
    get.mockResolvedValueOnce({ data: {
      ...overview, requests: 10000, cost_requests: 9999, missing_base_requests: 0, missing_rate_requests: 1
    } }).mockResolvedValueOnce({ data: noEstimate })
    await show()
    expect(wrapper.text()).toContain('>99.9%')
    expect(wrapper.text()).toContain('9,999 / 10,000')
    await click('刷新')
    expect(get.mock.lastCall![1].params).toEqual({ period: 'today' })
    expect(wrapper.text()).toContain('暂不可估')
    expect(wrapper.text()).toContain('缺成本 1,000 笔')
    expect(wrapper.text()).toContain('差额率 —')
    expect(wrapper.findAll('dd').map(d => d.text())).toEqual([overview.charged_credits, '—', '—', '—'])
  })

  it('sends only the selected preset or the inclusive custom dates', async () => {
    get.mockResolvedValue({ data: overview })
    await show()
    await click('昨天')
    await click('近 7 天')
    await click('本月')
    get.mockResolvedValueOnce({ data: { ...overview, from: null } })
    await click('全部留存历史')
    expect(wrapper.text()).not.toContain('1970')
    expect(get.mock.calls.map(([, config]) => config.params)).toEqual([
      { period: 'today' }, { period: 'yesterday' }, { period: '7d' }, { period: 'month' }, { period: 'all' }
    ])
    await click('自定义')
    const [start, end] = wrapper.findAll('input[type=date]')
    await start.setValue('2026-11-23')
    await end.setValue('2026-11-22')
    expect(wrapper.get('form button').attributes('disabled')).toBeDefined()
    expect(get).toHaveBeenCalledTimes(5)
    await end.setValue('2026-11-23')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(get.mock.lastCall![1].params).toEqual({
      period: 'custom', start_date: '2026-11-23', end_date: '2026-11-23'
    })
    await click('今天')
    expect(get.mock.lastCall![1].params).toEqual({ period: 'today' })
  })

  it('ignores a superseded request when it resolves after the selected range', async () => {
    let resolve!: (result: { data: typeof overview }) => void
    get.mockReturnValueOnce(new Promise(done => { resolve = done }))
      .mockResolvedValueOnce({ data: { ...overview, charged_credits: '33.333' } })
    await show()
    expect(wrapper.get('[role=status]').text()).toContain('加载')
    await click('昨天')
    expect(get.mock.calls[0][1].signal.aborted).toBe(true)
    resolve({ data: overview })
    await flushPromises()
    expect(wrapper.text()).toContain('33.333')
    expect(wrapper.text()).not.toContain(overview.charged_credits)
  })

  it('retries the selected period in English and keeps coverage warnings even with no eligible requests', async () => {
    get.mockResolvedValueOnce({ data: overview }).mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce({ data: {
        ...noEstimate, account_count: 0, requests: 0, charged_credits: '0',
        missing_rate_requests: 0, missing_base_requests: 0
      } })
    await show('en')
    expect(wrapper.text()).toContain('Estimated difference · Credit')
    expect(wrapper.text()).toContain('Requests without cost data (100)')
    expect(wrapper.text()).toContain('Included only in total charges')
    expect(wrapper.text()).toContain('1 USD = 1 Credit')
    expect(wrapper.text()).not.toMatch(/¥|CNY|purchase price|sale price/i)
    await click('Yesterday')
    expect(wrapper.get('[role=alert]').text()).toContain('offline')
    expect(wrapper.text()).not.toContain(overview.charged_credits)
    await click('Retry')
    expect(get.mock.lastCall![1].params).toEqual({ period: 'yesterday' })
    expect(wrapper.text()).toContain('No eligible wallet Token requests')
    expect(wrapper.text()).toContain('42 billing keys')
    expect(wrapper.text()).not.toContain('¥')
  })
})
