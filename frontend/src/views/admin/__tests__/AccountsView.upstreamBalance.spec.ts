import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import type { BalanceItem, BalanceList } from '@/api/admin/upstreamBalance'
import AccountsView from '../AccountsView.vue'
import UpstreamBalanceBar from '@/components/admin/account/UpstreamBalanceBar.vue'
import UpstreamBalanceDialog from '@/components/admin/account/UpstreamBalanceDialog.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'
import AccountTableActions from '@/components/admin/account/AccountTableActions.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import { BulkEditAccountModal, EditAccountModal } from '@/components/account'

const { accounts, balance, store } = vi.hoisted(() => ({
  accounts: {
    list: vi.fn(), listWithEtag: vi.fn(), getBatchTodayStats: vi.fn(), exportData: vi.fn(),
    getUpstreamBillingProbeSettings: vi.fn(), getUpstreamBillingRatesWithEtag: vi.fn()
  },
  balance: { listBalances: vi.fn(), refreshBalances: vi.fn() },
  store: { showError: vi.fn(), showSuccess: vi.fn(), showInfo: vi.fn() }
}))
vi.mock('@/api/admin', () => ({ adminAPI: {
  accounts, upstreamBalance: balance,
  proxies: { getAllWithCount: async () => [] }, groups: { getAll: async () => [] }
} }))
vi.mock('@/stores/app', () => ({ useAppStore: () => store }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isSimpleMode: false }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'zh-CN' } })
}))

function item(id: number, source: number, amount: number): BalanceItem {
  return {
    account_id: id, name: 'account-' + id, platform: id === 3 ? 'openai' : 'anthropic', account_type: 'apikey',
    source: 'wallet-' + source + '.example.test', source_id: source, shared: source === 1 ? 2 : 1,
    templates: ['sub2api'], template: 'sub2api', threshold: 10, interval_minutes: 0, version: 1,
    has_access_token: false, state: amount < 10 ? 'low' : 'ok',
    reading: { kind: 'wallet', amount, unit: id === 3 ? 'CNY' : 'USD' }
  }
}
let snapshot: BalanceList
const mountView = () => shallowMount(AccountsView, {
  global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
    DataTable: {
      props: ['columns', 'data'],
      template: '<section data-test="table"><span v-for="column in columns" :key="column.key" :data-col="column.key" /><div v-for="row in data" :key="row.id"><slot name="cell-select" :row="row" /><slot name="cell-upstream_balance" :row="row" /><slot name="cell-usage" :row="row" /></div></section>'
    },
    AccountUsageCell: {
      props: ['suppressNativeBalance'],
      template: '<span data-test="native-suppressed">{{ String(suppressNativeBalance) }}</span>'
    },
    UpstreamBalanceBar: false, UpstreamBalanceCell: false, UpstreamBalanceWallets: false
  } }
})
let view: ReturnType<typeof mountView>
async function mountAccounts() {
  view = mountView()
  await flushPromises()
}
async function filterLow() {
  await view.get('[data-balance-filter="low"]').trigger('click')
  await flushPromises()
}
async function exportFiltered() {
  const dialog = view.findAllComponents(ConfirmDialog).find(wrapper => wrapper.props('title') === 'admin.accounts.dataExport')!
  dialog.vm.$emit('confirm')
  await flushPromises()
}

beforeEach(() => {
  vi.resetAllMocks()
  localStorage.clear()
  snapshot = { items: [item(1, 1, 24), item(2, 1, 24), item(3, 3, 3), item(4, 4, 7)], wallet_total: 34, wallet_count: 3, excluded_count: 0 }
  balance.listBalances.mockImplementation(async () => snapshot)
  balance.refreshBalances.mockResolvedValue({ queried: 1, updated: 1, failed: 0, skipped: 0 })
  accounts.getBatchTodayStats.mockResolvedValue({ stats: {} })
  accounts.getUpstreamBillingProbeSettings.mockResolvedValue({ enabled: false })
  accounts.listWithEtag.mockResolvedValue({ notModified: true })
  accounts.list.mockImplementation(async (page, size, filters) => {
    const rows = snapshot.items.filter(row => !filters.balance_status || row.state === filters.balance_status)
    const perPage = size === 1000 ? size : 1
    const items = rows.slice((page - 1) * perPage, page * perPage).map(row => ({
      id: row.account_id, name: row.name, platform: row.platform, type: row.account_type, status: 'active'
    }))
    return { items, pages: Math.ceil(rows.length / perPage), total: rows.length }
  })
})
afterEach(() => {
  view?.unmount()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('account pool upstream balances', () => {
  it('ignores a late response when switching status filters before the first list load settles', async () => {
    await mountAccounts()
    let resolve!: (value: unknown) => void
    accounts.list.mockReturnValueOnce(new Promise(done => { resolve = done }))
    await filterLow()
    expect(view.find('[data-testid="upstream-balance-details"]').exists()).toBe(false)
    await view.get('[data-balance-filter="ok"]').trigger('click')
    await flushPromises()
    resolve({ items: [{ id: 3, name: 'obsolete', type: 'apikey', platform: 'openai' }], total: 1, pages: 1 })
    await flushPromises()
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-1')
    expect(view.getComponent(Pagination).props('total')).toBe(2)
  })

  it('recovers from a page removed by an external update without duplicate snapshot requests', async () => {
    await mountAccounts()
    await filterLow()
    snapshot = { ...snapshot, items: snapshot.items.filter(row => row.account_id !== 4) }
    const reads = balance.listBalances.mock.calls.length
    view.getComponent(Pagination).vm.$emit('update:page', 2)
    await flushPromises()
    expect(view.getComponent(Pagination).props('page')).toBe(1)
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-3')
    expect(balance.listBalances).toHaveBeenCalledTimes(reads + 1)
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('also clamps the active page when scheduled snapshots shrink a filtered ETag list', async () => {
    vi.useFakeTimers()
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    await mountAccounts()
    await filterLow()
    view.getComponent(Pagination).vm.$emit('update:page', 2)
    await flushPromises()
    snapshot = { ...snapshot, items: snapshot.items.filter(row => row.account_id !== 4) }
    const reads = balance.listBalances.mock.calls.length
    accounts.listWithEtag.mockResolvedValueOnce({ notModified: false, data: { items: [], pages: 1, total: 1 } })
    await vi.advanceTimersByTimeAsync(6500)
    expect(view.getComponent(Pagination).props('page')).toBe(1)
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-3')
    expect(balance.listBalances).toHaveBeenCalledTimes(reads + 1)
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('does not expose old rows or broad operations after a filtered account request fails, then supports retry', async () => {
    await mountAccounts()
    await view.get('input[type="checkbox"]').setValue(true)
    accounts.list.mockRejectedValueOnce(new Error('list unavailable'))
    await filterLow()
    expect(view.find('[data-testid="upstream-balance-details"]').exists()).toBe(false)
    expect(view.find('input[type="checkbox"]').exists()).toBe(false)
    expect(view.findComponent(Pagination).exists()).toBe(false)
    expect(view.getComponent(UpstreamBalanceBar).props('selectedCount')).toBe(0)
    expect(view.findComponent(AccountBulkActionsBar).exists()).toBe(false)
    await view.get('[data-testid="upstream-balance-batch"]').trigger('click')
    expect(balance.refreshBalances).not.toHaveBeenCalled()
    await exportFiltered()
    expect(accounts.exportData).not.toHaveBeenCalled()
    await view.get('[data-testid="balance-list-retry"]').trigger('click')
    await flushPromises()
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-3')
  })

  it('rereads each snapshot exactly once on filter changes and page navigation after another admin updates results', async () => {
    await mountAccounts()
    snapshot = { ...snapshot, items: snapshot.items.map(row => row.account_id === 2 ? item(2, 2, 2) : row) }
    await filterLow()
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('2.00')
    expect(balance.listBalances).toHaveBeenCalledTimes(2)
    snapshot = { ...snapshot, items: snapshot.items.map(row => row.account_id === 3 ? item(3, 3, 9) : row) }
    view.getComponent(Pagination).vm.$emit('update:page', 2)
    await flushPromises()
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('9.00')
    expect(balance.listBalances).toHaveBeenCalledTimes(3)
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('discards obsolete rows after an account credential change and reloads the last valid page only once', async () => {
    await mountAccounts()
    await filterLow()
    view.getComponent(Pagination).vm.$emit('update:page', 2)
    await flushPromises()
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-4')
    await view.get('input[type="checkbox"]').setValue(true)
    snapshot = { ...snapshot, items: snapshot.items.map(row => row.account_id === 4
      ? { ...row, state: 'failed', error_code: 'source_changed', reading: undefined } : row) }
    const reads = balance.listBalances.mock.calls.length
    const lists = accounts.list.mock.calls.length
    view.getComponent(EditAccountModal).vm.$emit('updated', { id: 4, name: 'account-4', platform: 'anthropic', type: 'apikey', status: 'active' })
    await flushPromises()
    expect(balance.listBalances).toHaveBeenCalledTimes(reads + 1)
    expect(accounts.list).toHaveBeenCalledTimes(lists + 1)
    expect(accounts.list).toHaveBeenLastCalledWith(1, expect.any(Number), expect.objectContaining({ balance_status: 'low' }), expect.anything())
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-3')
    expect(view.getComponent(AccountBulkActionsBar).props('selectedIds')).toEqual([])
  })

  it.each([true, false])('suppresses duplicate native balances only when the new column is shown (%s)', async shown => {
    snapshot.items[0] = { ...snapshot.items[0], templates: ['native'], template: 'native' }
    if (!shown) localStorage.setItem('account-hidden-columns', JSON.stringify(['upstream_balance']))
    await mountAccounts()
    expect(view.get('[data-test="native-suppressed"]').text()).toBe(String(shown))
  })

  it('treats a fully skipped query as an informational result', async () => {
    await mountAccounts()
    balance.refreshBalances.mockResolvedValueOnce({ queried: 0, updated: 0, failed: 0, skipped: 1 })
    await view.get('[data-testid="upstream-balance-refresh"]').trigger('click')
    await flushPromises()
    expect(store.showInfo).toHaveBeenCalledWith('upstreamBalancePage.skipped')
    expect(store.showSuccess).not.toHaveBeenCalled()
  })

  it('explains a newly configured pending source without automatically querying it', async () => {
    snapshot.items[0] = { ...snapshot.items[0], template: '', state: 'off', reading: undefined }
    await mountAccounts()
    await view.get('[data-testid="upstream-balance-details"]').trigger('click')
    snapshot = { ...snapshot, items: snapshot.items.map(row => row.account_id === 1 ? { ...row, template: 'sub2api', state: 'pending' } : row) }
    view.getComponent(UpstreamBalanceDialog).vm.$emit('saved')
    await flushPromises()
    expect(store.showInfo).toHaveBeenCalledWith('upstreamBalancePage.pending')
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('renders a dedicated column and switches to the full 1:1 wallet total without re-querying upstream', async () => {
    await mountAccounts()
    expect(view.find('[data-col="upstream_balance"]').exists()).toBe(true)
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('24.00')
    expect(view.getComponent(UpstreamBalanceBar).props('items')).toHaveLength(4)
    await view.get('input[type="checkbox"]').setValue(true)
    await view.get('[data-testid="upstream-wallet-toggle"]').trigger('click')
    expect(view.get('[data-testid="upstream-wallet-total"]').text()).toBe('34.00')
    expect(view.findAll('[data-testid="upstream-wallet"]')).toHaveLength(3)
    expect(view.findComponent(AccountBulkActionsBar).exists()).toBe(false)
    expect(view.findComponent(Pagination).exists()).toBe(false)
    expect(view.getComponent(UpstreamBalanceBar).props('selectedCount')).toBe(0)
    await view.get('[data-testid="upstream-wallet-toggle"]').trigger('click')
    expect(view.findComponent(Pagination).exists()).toBe(true)
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('queries the selected account or every filtered source across pages and refreshes snapshots after save', async () => {
    await mountAccounts()
    await view.get('input[type="checkbox"]').setValue(true)
    await view.get('[data-testid="upstream-balance-batch"]').trigger('click')
    await flushPromises()
    expect(balance.refreshBalances).toHaveBeenLastCalledWith([1], expect.any(AbortSignal))
    await filterLow()
    expect(accounts.list).toHaveBeenLastCalledWith(1, expect.any(Number), expect.objectContaining({ balance_status: 'low' }), expect.anything())
    expect(view.getComponent(UpstreamBalanceBar).props('selectedCount')).toBe(0)
    await view.get('[data-testid="upstream-balance-batch"]').trigger('click')
    await flushPromises()
    expect(balance.refreshBalances).toHaveBeenLastCalledWith([3, 4], expect.any(AbortSignal))
    expect(balance.listBalances.mock.calls.at(-1)?.[0]).toEqual({ platform: '', type: '', status: '', group: '', search: '', privacy_mode: '' })
    await view.get('[data-testid="upstream-balance-details"]').trigger('click')
    const dialog = view.getComponent(UpstreamBalanceDialog)
    expect(dialog.props('item').account_id).toBe(3)
    snapshot = { ...snapshot, items: snapshot.items.map(row => row.account_id === 3 ? item(3, 3, 26) : row) }
    dialog.vm.$emit('saved')
    await flushPromises()
    expect(view.findComponent(UpstreamBalanceDialog).exists()).toBe(false)
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('account-4')
    expect(balance.refreshBalances).toHaveBeenCalledTimes(2)
  })

  it('keeps select-all, bulk edits and exports bound to the filtered IDs and prevents broadening an empty export', async () => {
    await mountAccounts()
    await filterLow()
    const bulk = view.getComponent(AccountBulkActionsBar)
    bulk.vm.$emit('select-all-results')
    await flushPromises()
    expect(accounts.list).toHaveBeenLastCalledWith(1, 1000, expect.objectContaining({ balance_status: 'low' }))
    expect(bulk.props('selectedIds')).toEqual([3, 4])
    bulk.vm.$emit('clear')
    bulk.vm.$emit('edit-filtered')
    await flushPromises()
    const modal = view.getComponent(BulkEditAccountModal)
    expect(modal.props('accountIds')).toEqual([3, 4])
    expect(modal.props('selectedPlatforms')).toEqual(['openai', 'anthropic'])
    expect(modal.props('target')?.mode).toBe('selected')
    modal.vm.$emit('close')
    accounts.exportData.mockRejectedValue({ code: 'STEP_UP_TOTP_NOT_ENABLED' })
    await exportFiltered()
    expect(accounts.exportData).toHaveBeenCalledWith({ ids: [3, 4], includeProxies: true })
    snapshot = { ...snapshot, items: [] }
    view.getComponent(AccountTableActions).vm.$emit('refresh')
    await flushPromises()
    await exportFiltered()
    expect(accounts.exportData).toHaveBeenCalledTimes(1)
    expect(store.showError).toHaveBeenCalledWith('upstreamBalancePage.unavailable')
  })

  it('passes ordinary search filters to snapshots and the active balance filter to automatic list refresh, using GET only', async () => {
    vi.useFakeTimers()
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    await mountAccounts()
    await filterLow()
    const filters = view.getComponent(AccountTableFilters)
    filters.vm.$emit('update:filters', { group: 'ungrouped', privacy_mode: '__unset__' })
    filters.vm.$emit('change')
    await vi.advanceTimersByTimeAsync(6500)
    expect(balance.listBalances.mock.calls.at(-1)?.[0]).toEqual({ group: 'ungrouped', privacy_mode: '__unset__', platform: '', type: '', search: '', status: '' })
    expect(accounts.listWithEtag.mock.calls.at(-1)?.[2]).toMatchObject({ group: 'ungrouped', balance_status: 'low' })
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('hides the entire feature on access denial and restores the unfiltered account table', async () => {
    await mountAccounts()
    await filterLow()
    await view.get('[data-testid="upstream-wallet-toggle"]').trigger('click')
    balance.listBalances.mockRejectedValueOnce({ status: 403 })
    view.getComponent(AccountTableActions).vm.$emit('refresh')
    await flushPromises()
    expect(view.findComponent(UpstreamBalanceBar).exists()).toBe(false)
    expect(view.find('[data-col="upstream_balance"]').exists()).toBe(false)
    expect(view.findComponent(AccountBulkActionsBar).exists()).toBe(true)
    expect(accounts.list.mock.calls.at(-1)?.[2]).not.toHaveProperty('balance_status')
  })

  it('drops a selected account as soon as a newer snapshot removes it from the active filter', async () => {
    await mountAccounts()
    await filterLow()
    await view.get('input[type="checkbox"]').setValue(true)
    expect(view.getComponent(AccountBulkActionsBar).props('selectedIds')).toEqual([3])
    snapshot = { ...snapshot, items: snapshot.items.map(row => row.account_id === 3 ? item(3, 3, 26) : row) }
    view.getComponent(AccountTableActions).vm.$emit('refresh')
    await flushPromises()
    expect(view.getComponent(AccountBulkActionsBar).props('selectedIds')).toEqual([])
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })

  it('retries a failed snapshot read without querying providers or retaining stale controls', async () => {
    await mountAccounts()
    balance.listBalances.mockRejectedValueOnce({ status: 503 })
    view.getComponent(AccountTableActions).vm.$emit('refresh')
    await flushPromises()
    expect(view.find('[data-testid="upstream-balance-details"]').exists()).toBe(false)
    expect(view.get('[data-testid="upstream-balance-batch"]').attributes('disabled')).toBeDefined()
    await view.get('[data-testid="upstream-balance-retry"]').trigger('click')
    await flushPromises()
    expect(view.get('[data-testid="upstream-balance-details"]').text()).toContain('24.00')
    expect(balance.refreshBalances).not.toHaveBeenCalled()
  })
})
