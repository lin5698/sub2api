import { afterAll, afterEach, describe, expect, it, vi } from 'vitest'

// Match the runtime-only vue-i18n bundle and the JIT flag in vite.config.ts.
vi.hoisted(() => { vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true) })
afterAll(() => vi.unstubAllGlobals())

import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import type { AuditAccount, AuditSample } from '@/utils/upstreamAudit'
import UpstreamAuditView from '../UpstreamAuditView.vue'

const { get, overview, put } = vi.hoisted(() => ({ get: vi.fn(), overview: vi.fn(), put: vi.fn().mockResolvedValue({}) }))
vi.mock('@/api/client', () => ({ apiClient: {
  get: (url: string, config: object) => url === '/admin/usage/upstream-audit/overview' ? overview(config) : get(url, config),
  put
} }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))

const sample: AuditSample = { request_id: 'R', id_status: 'unique', model: 'M', group: 'G', base: '1', rate: '1', sale_rate: '1', charged: '1', at: '2026-12-13T00:00:00Z' }
const account: AuditAccount = { id: 1, name: 'Alpha', platform: 'openai', groups: ['G'], rate: '2', declared: null, usd_to_credits: '1', samples: [sample] }
const page = (items = [account], current = 1, pages = 1) => ({ data: { items: structuredClone(items), page: current, pages, page_size: 12, total: items.length } })
const totals = {
  from: sample.at, until: '2026-12-14T00:00:00Z', account_count: 29, requests: 101, charged_credits: '351.75',
  estimated_cost_usd: '50', cost_requests: 101, estimated_revenue_cny: '105', estimated_cost_cny: '37',
  estimated_profit_cny: '68', estimated_margin_pct: '64.76…', priced_requests: 101,
  missing_rate_requests: 0, missing_base_requests: 0, missing_purchase_requests: 0, missing_conversion_requests: 0,
  has_sale_price: true, unlinked_requests: 0, unmatched_billing_keys: 0, history_verified: true
}
let wrapper: VueWrapper
const pageStats = () => wrapper.get('.audit > dl')
const billStats = () => wrapper.get('[aria-labelledby="audit-bills-title"]')
const billValues = () => billStats().findAll('dd').map(dd => dd.text())
async function show(locale = 'zh') {
  overview.mockResolvedValue({ data: totals })
  const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
  wrapper = mount(UpstreamAuditView, { attachTo: document.body, global: { plugins: [i18n], stubs: { teleport: true } } })
  await flushPromises()
}
async function click(label: string) {
  const button = wrapper.findAll('button').find(b => b.text() === label)
  expect(button, label).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}
const value = (id: string) => (wrapper.get(id).element as HTMLInputElement).value
async function apply(text: string, buy = '', sell = '') {
  await wrapper.get('#bill').setValue(text)
  await wrapper.get('#buy').setValue(buy)
  await wrapper.get('#sell').setValue(sell)
  await click('应用并核验')
}
afterEach(() => {
  wrapper.unmount()
  get.mockReset()
  overview.mockReset()
  put.mockClear()
})

describe('UpstreamAuditView', () => {
  it('shows exact bill amounts, threshold decisions and local-only rechecks', async () => {
    get.mockResolvedValue(page())
    await show()
    expect(wrapper.text()).toContain('不能作为到账凭证')
    expect(wrapper.text()).toContain('情景估算')
    expect(wrapper.findAll('option').map(o => o.text())).toEqual(['1%', '5%', '10%', '20%'])
    await click('核验明细')
    await apply('R\t1.0500000001', '10000', '10000')
    expect(wrapper.get('article').text()).toContain('实扣异常')
    expect(wrapper.get('article').text()).toContain('1.0500000001 / 1')
    expect(wrapper.get('article').text()).toContain('5.00000001%')
    await click('核验明细')
    expect(wrapper.get('tbody').text()).toContain('超出阈值')
    expect(wrapper.get('tbody').text()).toContain('0.0500000001')
    expect(wrapper.get('tbody').text()).toContain('1.0500000001')
    await click('取消')
    await wrapper.get('select').setValue('10')
    expect(wrapper.get('article').text()).toContain('已匹配项正常')
    await wrapper.get('input[type=checkbox]').setValue(true)
    expect(wrapper.find('article').exists()).toBe(false)
    expect(pageStats().text()).toContain('1.0500000001')
    await wrapper.get('input[type=checkbox]').setValue(false)
    expect(get).toHaveBeenCalledTimes(1)
    get.mockResolvedValue(page([{ ...account, samples: [{ ...sample, rate: '3' }] }]))
    await click('重新核验')
    expect(get).toHaveBeenCalledTimes(2)
    expect(get).toHaveBeenLastCalledWith('/admin/usage/upstream-audit', { params: { page: 1, search: '' } })
    expect(wrapper.get('article').text()).toContain('1.0500000001 / 3')
    await click('核验明细')
    expect(value('#bill')).toBe('R\t1.0500000001')
    await apply('R\t3')
    expect(wrapper.get('article').text()).toContain('已匹配项正常')
  })
  it('excludes unavailable snapshots and ambiguous IDs from chart and verified debits', async () => {
    get.mockResolvedValue(page([{ ...account, samples: [sample, { ...sample, request_id: 'S', rate: null },
      { ...sample, request_id: 'D', id_status: 'duplicate', rate: '3' }, { ...sample, request_id: null, id_status: 'missing', rate: null }] }]))
    await show()
    expect(wrapper.get('polyline').attributes('points').split(' ')).toHaveLength(2)
    expect(wrapper.get('article').text()).toContain('不可核验 3 笔 · 缺 ID 1 · 重号 1 · 缺倍率 2')
    await click('核验明细')
    await apply('R\t1\nD\t20\nS\t20', '10000', '10000')
    expect(wrapper.get('article').text()).toContain('账单中有 2 笔未匹配')
    expect(pageStats().text()).toContain('1 / 4')
    expect(billStats().text()).toContain('¥0')
    await click('核验明细')
    expect(wrapper.get('tbody').text()).toContain('缺倍率快照')
    expect(wrapper.get('tbody').text()).toContain('重复 ID')
    expect(wrapper.get('tbody').text()).toContain('缺少 ID')
  })
  it('shows neutral zero profit, validates edits and scopes clearing to account or page', async () => {
    const flat = { ...account, samples: [{ ...sample, base: '0.4', charged: '0.1' }, { ...sample, request_id: 'S', base: '0.4', charged: '0.7' }] }
    get.mockResolvedValue(page([flat, { ...account, id: 2, name: 'Beta', purchase_price: '10000' }]))
    await show()
    await click('核验明细')
    await apply('R\t1\n\nR\t2')
    expect(wrapper.get('[role=alert]').text()).toContain('第 3 行')
    await apply('R\t1', '1e6')
    expect(wrapper.get('[role=alert]').text()).toContain('采购价与售价')
    await apply('R\t0.4\nS\t0.4', '10000', '10000')
    const profit = billStats().findAll('dd')[2]
    expect(profit.text()).toBe('¥0')
    expect(profit.classes()).not.toContain('text-danger-700')
    await wrapper.findAll('article button')[1].trigger('click')
    expect([value('#buy'), value('#bill'), value('#sell')]).toEqual(['10000', '', '10000'])
    await apply('R\t1', '2000', '10000')
    await click('核验明细')
    await click('清空账单')
    expect([value('#bill'), value('#buy'), value('#sell')]).toEqual(['', '10000', '10000'])
    await click('取消')
    expect(billStats().text()).toContain('¥0.8')
    await click('清空全部账单')
    expect(pageStats().text()).toContain('0 / 3')
    await wrapper.findAll('article button')[1].trigger('click')
    expect([value('#bill'), value('#buy'), value('#sell')]).toEqual(['', '2000', '10000'])
    await apply('R\t1', '10000', '10000')
    wrapper.unmount()
    await show()
    expect(pageStats().text()).toContain('0 / 3')
  })
  it('keeps sitewide earnings and bill snapshots independent of pagination, search and detail filters', async () => {
    const alpha = { ...account, purchase_price: '5000', sale_price: '10000', samples: [
      sample, { ...sample, request_id: 'early', at: '2026-12-12T23:59:59Z' },
      { ...sample, request_id: 'late', at: totals.until }
    ] }
    const beta = { ...account, id: 2, name: 'Beta', purchase_price: '10000', sale_price: '10000',
      samples: [{ ...sample, charged: '3' }] }
    get.mockResolvedValueOnce(page([alpha], 1, 2)).mockResolvedValueOnce(page([beta], 2, 2))
      .mockResolvedValueOnce(page([{ ...alpha, samples: [{ ...sample, request_id: 'new' }] }]))
      .mockResolvedValueOnce(page([alpha]))
    await show()
    const site = () => wrapper.get('#upstream-overview-title').element.closest('section')!
    expect(site().textContent).toContain('¥68')
    expect(billStats().text()).toContain('非全站实收')
    expect(billValues()).toEqual(['0', '—', '—', '—'])
    expect(pageStats().findAll('dd')).toHaveLength(3)
    expect(pageStats().text()).not.toContain('¥')
    await click('核验明细')
    await apply('R\t1\nearly\t3\nlate\t5', '5000', '10000')
    expect(billValues()).toEqual(['1', '¥0.5', '¥0.5', '50%'])
    await click('下一页')
    await click('核验明细')
    expect(value('#bill')).toBe('')
    await apply('R\t2', '10000', '10000')
    expect(billValues()).toEqual(['2', '¥2.5', '¥1.5', '37.5%'])
    await wrapper.get('select').setValue('20')
    await wrapper.get('input[type=checkbox]').setValue(true)
    await wrapper.get('input[type=search]').setValue('Alpha')
    await wrapper.get('.audit > form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('article').exists()).toBe(false)
    expect(billValues()).toEqual(['2', '¥2.5', '¥1.5', '37.5%'])
    expect(site().textContent).toContain('¥68')
    expect(overview).toHaveBeenCalledTimes(1)
    expect(put).not.toHaveBeenCalled()
    overview.mockResolvedValueOnce({ data: { ...totals, from: '2026-12-12T00:00:00Z', until: sample.at } })
      .mockResolvedValueOnce({ data: { ...totals, from: null } })
    await click('昨天')
    expect(billValues()).toEqual(['1', '¥1.5', '¥-0.5', '-50%'])
    await click('全部留存历史')
    expect(billValues()).toEqual(['3', '¥4', '¥1', '20%'])
    expect(get).toHaveBeenCalledTimes(3)
    await click('今天')
    await wrapper.get('input[type=checkbox]').setValue(false)
    await click('重新核验')
    await click('核验明细')
    expect(value('#bill')).toBe('R\t1\nearly\t3\nlate\t5')
    await apply('R\t2', '5000', '10000')
    expect(billValues()).toEqual(['2', '¥3', '¥1', '25%'])
    expect(overview).toHaveBeenCalledTimes(4)
    await click('核验明细')
    await wrapper.get('#sell').setValue('20000')
    await click('应用并核验')
    expect(put).toHaveBeenCalledWith('/admin/usage/upstream-audit/1/prices', { sale_price: '20000' })
    expect(billValues()).toEqual(['2', '¥3', '¥5', '62.5%'])
    expect(overview).toHaveBeenCalledTimes(5)
    await click('清空全部账单')
    expect(billValues()).toEqual(['0', '—', '—', '—'])
  })

  it('shows the Shanghai date and 24-hour time in bill details across midnight', async () => {
    get.mockResolvedValue(page([{ ...account, samples: [
      { ...sample, at: '2026-12-13T15:59:59Z' },
      { ...sample, request_id: 'S', at: '2026-12-13T16:00:00Z' }
    ] }]))
    await show('en')
    await click('Review bill')
    const times = wrapper.findAll('tbody td:first-child small').map(cell => cell.text())
    expect(times[0]).toMatch(/Dec 13, 2026.*23:59:59/)
    expect(times[1]).toMatch(/Dec 14, 2026.*00:00:00/)
  })

  it('locks the dialog for a single price save and allows retry with the same draft on failure', async () => {
    get.mockResolvedValue(page())
    let reject!: (err: Error) => void
    put.mockReturnValueOnce(new Promise((_, fail) => { reject = fail }))
    await show()
    await click('核验明细')
    await apply('R\t1')
    await click('核验明细')
    await apply('R\t2', '5000')
    await wrapper.get('#audit-bill').trigger('submit')
    expect(put).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[aria-label="Close dialog"]').exists()).toBe(false)
    for (const field of ['#bill', '#buy', '#conversion', '#sell', '[form="audit-bill"]']) {
      expect(wrapper.get(field).element.matches(':disabled')).toBe(true)
    }
    for (const label of ['清空账单', '清空全部账单', '取消']) {
      const button = wrapper.findAll('button').find(b => b.text() === label)!
      expect(button.attributes('disabled')).toBeDefined()
      await button.trigger('click')
    }
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(value('#bill')).toBe('R\t2')
    expect(wrapper.get('article').text()).toContain('1 / 1')
    reject(new Error('save failed'))
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('save failed')
    expect([value('#bill'), value('#buy')]).toEqual(['R\t2', '5000'])
    expect(overview).toHaveBeenCalledTimes(1)
    await click('应用并核验')
    expect(put).toHaveBeenCalledTimes(2)
    expect(overview).toHaveBeenCalledTimes(2)
    expect(wrapper.find('#audit-bill').exists()).toBe(false)
    expect(wrapper.get('article').text()).toContain('2 / 1')
  })

  it('does not reload a disposed overview when a price save completes after navigation', async () => {
    get.mockResolvedValue(page())
    let resolve!: () => void
    put.mockReturnValueOnce(new Promise<void>(done => { resolve = done }))
    await show()
    const onError = vi.fn()
    wrapper.vm.$.appContext.config.errorHandler = onError
    await click('核验明细')
    await apply('R\t2', '5000')
    expect(put).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    resolve()
    await flushPromises()
    expect(onError).not.toHaveBeenCalled()
    expect(overview).toHaveBeenCalledTimes(1)
  })

  it('saves only changed decimal strings or null, without leaking any pasted bill data', async () => {
    get.mockResolvedValue(page([{ ...account, usd_to_credits: null, sale_price: '10000' }]))
    await show()
    await click('昨天')
    await click('核验明细')
    await wrapper.get('#bill').setValue('R\t2\nprivate-request\t234.567')
    for (const invalid of ['0.000', '-1', '1e3', '0.00000000001']) {
      await wrapper.get('#conversion').setValue(invalid)
      await click('应用并核验')
      expect(wrapper.get('[role=alert]').text()).toContain('换算')
    }
    expect(put).not.toHaveBeenCalled()
    await wrapper.get('#conversion').setValue('0.0000000001')
    await wrapper.get('#buy').setValue('9999999999.1234567890')
    put.mockRejectedValueOnce(new Error('save failed'))
    await click('应用并核验')
    expect(wrapper.get('[role=alert]').text()).toContain('save failed')
    expect(overview).toHaveBeenCalledTimes(2)
    expect(billValues()).toEqual(['0', '—', '—', '—'])
    await click('应用并核验')
    expect(put).toHaveBeenLastCalledWith('/admin/usage/upstream-audit/1/prices', {
      purchase_price: '9999999999.1234567890', usd_to_credits: '0.0000000001'
    })
    expect(overview).toHaveBeenCalledTimes(3)
    expect(overview.mock.lastCall![0].params).toEqual({ period: 'yesterday' })
    await click('核验明细')
    expect(value('#conversion')).toBe('0.0000000001')
    await wrapper.get('#conversion').setValue('')
    await wrapper.get('#buy').setValue('')
    await click('应用并核验')
    expect(put).toHaveBeenLastCalledWith('/admin/usage/upstream-audit/1/prices', { purchase_price: null, usd_to_credits: null })
    expect(billValues()).toEqual(['1', '—', '—', '—'])
    expect(JSON.stringify([put.mock.calls, get.mock.calls, overview.mock.calls])).not.toMatch(/private-request|234\.567/)
    expect(wrapper.get('article').text()).not.toContain('已匹配项正常')
    expect(wrapper.get('article').findAll('strong')[1].text()).toContain('—')
    expect(pageStats().text()).toContain('对应应扣 —')
    await click('核验明细')
    const cells = wrapper.findAll('tbody td').map(cell => cell.text())
    expect(cells.slice(4, 8)).toEqual(['—', '2', '—', '—'])
    expect(cells[8]).toContain('无法比较')
    expect(cells[8]).not.toContain('阈值内')
    expect(cells.at(-1)).toBe('— · —')
  })

  it('estimates each sample in CNY independently of any bill and can update settings alone', async () => {
    get.mockResolvedValue(page([{ ...account, purchase_price: '2500', sale_price: '10000', usd_to_credits: '2' }]))
    await show()
    await click('核验明细')
    expect(wrapper.findAll('tbody td').at(-1)!.text()).toBe('¥0.5 · 50%')
    await wrapper.get('#sell').setValue('')
    await click('应用并核验')
    expect(put).toHaveBeenCalledWith('/admin/usage/upstream-audit/1/prices', { sale_price: null })
    expect(wrapper.text()).not.toContain('清空全部账单')
    expect(overview).toHaveBeenCalledTimes(2)
    await click('核验明细')
    expect(value('#sell')).toBe('')
    expect(wrapper.findAll('tbody td').at(-1)!.text()).toBe('— · —')
  })

  it('searches, recovers from empty pages and retries failures in English', async () => {
    get.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(page([], 1))
      .mockResolvedValueOnce(page([account], 1, 2)).mockResolvedValueOnce(page([], 2, 1)).mockResolvedValueOnce(page())
    await show('en')
    expect(wrapper.get('[role=alert]').text()).toContain('offline')
    await click('Retry')
    expect(wrapper.text()).toContain('No matching accounts')
    await wrapper.get('input[type=search]').setValue(' G ')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await click('Next')
    expect(get.mock.calls.slice(2).map(call => call[1].params)).toEqual([{ page: 1, search: 'G' }, { page: 2, search: 'G' }, { page: 1, search: 'G' }])
    expect(wrapper.text()).not.toContain('Page 2 of 1')
    expect(wrapper.get('article').text()).toContain('Alpha')
    expect(wrapper.text()).toContain('scenario estimates')
    expect(overview).toHaveBeenCalledTimes(1)
  })
})
