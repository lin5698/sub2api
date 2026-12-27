import { mount, enableAutoUnmount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import type { BalanceItem, BalanceList } from '@/api/admin/upstreamBalance'
import { upstreamBalanceDisplayEn, upstreamBalanceDisplayZh } from '@/i18n/locales/upstreamBalanceDisplay'
import UpstreamBalanceCell from '../UpstreamBalanceCell.vue'
import UpstreamBalanceBar from '../UpstreamBalanceBar.vue'
import UpstreamBalanceWallets from '../UpstreamBalanceWallets.vue'
import { balanceErrorKey, formatBalanceAmount, formatBalanceReading } from '../upstreamBalanceDisplay'

enableAutoUnmount(afterEach)

function globalOptions(locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: {
    zh: { upstreamBalanceDisplay: upstreamBalanceDisplayZh },
    en: { upstreamBalanceDisplay: upstreamBalanceDisplayEn }
  } })
  return { plugins: [i18n] }
}

function account(id: number, patch: Partial<BalanceItem> = {}): BalanceItem {
  return {
    account_id: id, name: 'Relay ' + id, platform: 'anthropic', account_type: 'apikey',
    source: 'relay.example', source_id: id, shared: 1, templates: ['sub2api', 'newapi'],
    template: 'sub2api', version: 1, threshold: 10, interval_minutes: 0,
    has_access_token: false, state: 'ok', reading: { kind: 'wallet', amount: 128.60, unit: 'USD' },
    success_at: '2026-10-10T00:00:00Z', ...patch
  }
}
const sample: BalanceList = {
  items: [
    account(1, { shared: 2 }),
    account(2, { shared: 2, source_id: 1, state: 'low', threshold: 150 }),
    account(3, { reading: { kind: 'wallet', amount: 386.5, unit: 'CNY' } }),
    account(4, { state: 'failed', error_code: 'timeout', reading: { kind: 'wallet', amount: 46.2, unit: 'USD' } }),
    account(5, { state: 'empty', reading: { kind: 'key', amount: 0, unit: 'USD', limit: 50 } }),
    account(6, { reading: { kind: 'subscription', amount: 68, unit: '%', window: '5h' } }),
    account(7, { reading: { kind: 'credits', amount: 5, unit: 'credits' } }),
    account(8, { template: '', state: 'off', reading: undefined })
  ], wallet_total: 515.10, wallet_count: 2, excluded_count: 1
}

describe('UpstreamBalanceDisplay', () => {
  it('enables a rate-limited source at the reported time without reloading the list', async () => {
    vi.useFakeTimers()
    try {
      const item = account(1, { state: 'failed', error_code: 'rate_limited', retry_at: new Date(Date.now() + 2000).toISOString() })
      const wrapper = mount(UpstreamBalanceCell, { props: { item, busy: false }, global: globalOptions() })
      const retry = wrapper.get('[data-testid="upstream-balance-refresh"]')
      expect(retry.attributes('title')).toContain('可重试')
      expect(retry.attributes('disabled')).toBeDefined()
      await vi.advanceTimersByTimeAsync(2000)
      expect(retry.attributes('disabled')).toBeUndefined()
      await retry.trigger('click')
      expect(wrapper.emitted('refresh')).toEqual([[1]])
    } finally {
      vi.useRealTimers()
    }
  })

  it('distinguishes missing, exhausted, fractional, percentage and unlimited readings without currency labels', () => {
    expect(formatBalanceAmount(null, 'zh')).toBe('—')
    expect(formatBalanceAmount(Number.NaN, 'en')).toBe('—')
    expect(formatBalanceAmount(0, 'zh')).toBe('0.00')
    expect(formatBalanceAmount(0.00005, 'en')).toBe('0.00005')
    expect(formatBalanceReading(sample.items[2].reading, 'zh')).toBe('386.50')
    expect(formatBalanceReading(sample.items[5].reading, 'en')).toBe('68%')
    expect(formatBalanceReading({ kind: 'subscription', unit: 'USD', amount: null, unlimited: true }, 'zh')).toBe('不限量')
    expect(balanceErrorKey('unknown error from upstream')).toBe('upstreamBalanceDisplay.errors.unavailable')
  })

  it('marks a failed reading as historical and lets the operator retry without opening settings', async () => {
    const wrapper = mount(UpstreamBalanceCell, { props: { item: sample.items[3], busy: false }, global: globalOptions() })
    expect(wrapper.text()).toContain('上次')
    expect(wrapper.text()).toContain('46.20')
    expect(wrapper.text()).toContain('查询失败')
    expect(wrapper.get('time').attributes('datetime')).toBe('2026-10-10T00:00:00Z')
    await wrapper.get('[data-testid="upstream-balance-refresh"]').trigger('click')
    expect(wrapper.emitted('refresh')).toEqual([[4]])
    expect(wrapper.emitted('detail')).toBeUndefined()
    await wrapper.get('[data-testid="upstream-balance-details"]').trigger('click')
    expect(wrapper.emitted('detail')).toEqual([[4]])
    await wrapper.setProps({ busy: true })
    expect(wrapper.get('[data-testid="upstream-balance-refresh"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ busy: false, item: account(4, { state: 'failed', reading: undefined, success_at: undefined }) })
    expect(wrapper.text()).not.toContain('上次')
    expect(wrapper.text()).not.toContain('0.00')
  })

  it('offers configuration for unconfigured accounts without blindly querying them', async () => {
    const wrapper = mount(UpstreamBalanceCell, { props: { item: sample.items[7], busy: false }, global: globalOptions('en') })
    expect(wrapper.text()).toContain('Set up')
    expect(wrapper.find('[data-testid="upstream-balance-refresh"]').exists()).toBe(false)
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('detail')).toEqual([[8]])
    await wrapper.setProps({ item: account(9, { state: 'unsupported', templates: [], template: '', reading: undefined }) })
    expect(wrapper.text()).toContain('Unsupported')
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('keeps source changes and obsolete templates out of both refresh actions', async () => {
    const changed = account(9, { state: 'failed', error_code: 'source_changed', reading: undefined })
    const obsolete = account(10, { state: 'unsupported', templates: [], reading: undefined })
    const pending = account(11, { state: 'pending', reading: undefined, success_at: undefined })
    const cell = mount(UpstreamBalanceCell, { props: { item: changed, busy: false }, global: globalOptions() })
    expect(cell.text()).toContain('请重新配置')
    expect(cell.find('[data-testid="upstream-balance-refresh"]').exists()).toBe(false)
    await cell.setProps({ item: obsolete })
    expect(cell.find('[data-testid="upstream-balance-refresh"]').exists()).toBe(false)
    await cell.get('[data-testid="upstream-balance-details"]').trigger('click')
    expect(cell.emitted('detail')).toEqual([[10]])
    const bar = mount(UpstreamBalanceBar, { props: {
      items: [changed, obsolete, pending], wallets: false, busy: false, filter: 'all', selectedCount: 0, loading: false, error: false
    }, global: globalOptions() })
    const batch = bar.get('[data-testid="upstream-balance-batch"]')
    expect(batch.text()).toContain('（1）')
    await bar.setProps({ filter: 'failed' })
    expect(batch.attributes('disabled')).toBeDefined()
    await bar.setProps({ filter: 'pending' })
    expect(batch.attributes('disabled')).toBeUndefined()
  })

  it('presents one authoritative total and merges only confirmed shared wallets', async () => {
    const wrapper = mount(UpstreamBalanceWallets, { props: { data: sample, filter: 'all', busy: new Set<number>() }, global: globalOptions() })
    const total = () => wrapper.get('[data-testid="upstream-wallet-total"]').text()
    expect(total()).toBe('515.10')
    expect(wrapper.text()).not.toMatch(/USD|CNY|[$¥]/)
    const wallets = wrapper.findAll('[data-testid="upstream-wallet"]')
    expect(wallets).toHaveLength(3)
    expect(wallets[0].text()).toContain('Relay 1')
    expect(wallets[0].text()).toContain('Relay 2')
    expect(wallets[0].text()).toContain('余额偏低')
    expect(wallets[2].text()).toContain('查询失败')
    expect(wrapper.text()).toContain('未计入合计')
    expect(wrapper.text()).toContain('68%')
    expect(wrapper.text()).toContain('剩余积分')
    await wallets[0].get('[data-testid="upstream-balance-refresh"]').trigger('click')
    expect(wrapper.emitted('refresh')).toEqual([[2]])
    await wrapper.setProps({ filter: 'low', data: { ...sample, wallet_total: 515.15 } })
    expect(wrapper.findAll('[data-testid="upstream-wallet"]')).toHaveLength(1)
    expect(total()).toBe('515.15')
    await wrapper.setProps({ filter: 'off' })
    expect(wrapper.findAll('[data-testid="upstream-wallet"]')).toHaveLength(0)
    expect(total()).toBe('515.15')
    expect(wrapper.text()).toContain('Relay 8')
    await wrapper.setProps({ filter: 'all', data: { ...sample, items: [sample.items[3]], wallet_total: null, wallet_count: 0 } })
    expect(total()).toBe('—')
  })

  it('shows and clears an active filter when the snapshot failed to load', async () => {
    const wrapper = mount(UpstreamBalanceBar, { props: {
      items: [], wallets: false, busy: false, filter: 'low', selectedCount: 0, loading: false, error: true
    }, global: globalOptions() })
    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toContain('余额偏低')
    const clear = alert.get('[data-testid="upstream-balance-clear-filter"]')
    expect(clear.text()).toContain('清除筛选')
    expect(alert.find('[data-testid="upstream-balance-retry"]').exists()).toBe(true)
    await clear.trigger('click')
    expect(wrapper.emitted('filter')).toEqual([['all']])
    expect(wrapper.emitted('retry')).toBeUndefined()
    await wrapper.setProps({ filter: 'all' })
    expect(alert.find('[data-testid="upstream-balance-clear-filter"]').exists()).toBe(false)
    expect(alert.text()).not.toContain('余额偏低')
  })

  it('keeps state counts, selection, summary toggle and recovery actions separate', async () => {
    const wrapper = mount(UpstreamBalanceBar, { props: {
      items: sample.items, wallets: false, busy: false, filter: 'all', selectedCount: 2, loading: false, error: false
    }, global: globalOptions('en') })
    expect(wrapper.get('[data-balance-filter="all"]').text()).toContain('8')
    const failed = wrapper.get('[data-balance-filter="failed"]')
    expect(failed.text()).toContain('1')
    await failed.trigger('click')
    expect(wrapper.emitted('filter')).toEqual([['failed']])
    await wrapper.get('[data-testid="upstream-wallet-toggle"]').trigger('click')
    expect(wrapper.emitted('toggle')).toHaveLength(1)
    const batch = wrapper.get('[data-testid="upstream-balance-batch"]')
    expect(batch.text()).toContain('2')
    await batch.trigger('click')
    expect(wrapper.emitted('refresh')).toHaveLength(1)
    await wrapper.setProps({ busy: true })
    expect(batch.attributes('disabled')).toBeDefined()
    await wrapper.setProps({ busy: false, error: true })
    await wrapper.get('[data-testid="upstream-balance-retry"]').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('upstreamBalanceDisplay.')
  })
})
