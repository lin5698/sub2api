import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import AffiliateOfflineWithdrawDialog from '../AffiliateOfflineWithdrawDialog.vue'

const { lookupUsers, getUserOverview, withdrawUserQuota, showError, showSuccess } = vi.hoisted(() => ({
  lookupUsers: vi.fn(),
  getUserOverview: vi.fn(),
  withdrawUserQuota: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}))

const { listPayouts, reservePayout, decidePayout } = vi.hoisted(() => ({
  listPayouts: vi.fn(), reservePayout: vi.fn(), decidePayout: vi.fn(),
}))

vi.mock('@/api/admin/guard', () => ({ guardAPI: { listPayouts, reservePayout, decidePayout } }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: {
  props: ['controller'],
  template: '<div v-if="controller.visible.value"><button id="verify" @click="controller.onVerified()"/><button id="cancel" @click="controller.onCancel()"/></div>',
} }))

vi.mock('@/api/admin/affiliates', () => ({
  affiliatesAPI: { lookupUsers, getUserOverview, withdrawUserQuota },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showSuccess }),
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key} ${JSON.stringify(params)}` : key,
    }),
  }
})

const BaseDialogStub = {
  props: ['show', 'title'],
  emits: ['close'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
}

function mountDialog() {
  return mount(AffiliateOfflineWithdrawDialog, {
    props: { show: true },
    global: { stubs: { BaseDialog: BaseDialogStub } },
  })
}

function overviewWithQuota(availableQuota: number) {
  return {
    user_id: 42,
    email: 'inviter@example.com',
    username: 'inviter',
    aff_code: 'INVITER',
    rebate_rate_percent: 20,
    invited_count: 3,
    rebated_invitee_count: 2,
    available_quota: availableQuota,
    history_quota: 50,
  }
}

function withdrawResponse(amount: number, availableAfter: number, replayed = false) {
  return {
    result: {
      ledger_id: 9,
      user_id: 42,
      amount,
      available_quota_after: availableAfter,
      frozen_quota_after: 0,
      history_quota_after: 50,
    },
    replayed,
  }
}

async function pickUser(wrapper: VueWrapper, availableQuota: number) {
  lookupUsers.mockResolvedValue([{ id: 42, email: 'inviter@example.com', username: 'inviter' }])
  getUserOverview.mockResolvedValue(overviewWithQuota(availableQuota))
  await wrapper.get('[data-test="withdraw-user-search"]').setValue('inviter')
  vi.advanceTimersByTime(300)
  await flushPromises()
  await wrapper.get('[data-test="withdraw-user-option"]').trigger('click')
  await flushPromises()
}

const reservation = {
  id: 73, user_id: 42, amount: 5, status: 'reserved', created_by: 7,
  created_at: '2026-12-18T02:00:00Z', payout_blocked: false,
}

async function submit(wrapper: VueWrapper) {
  await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
  await flushPromises()
}

describe('AffiliateOfflineWithdrawDialog', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    localStorage.clear()
    sessionStorage.clear()
    listPayouts.mockResolvedValue([])
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('reserves first, refreshes the open reservation, and requires explicit confirmation after external payment', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    expect(listPayouts).toHaveBeenCalledWith(42)
    expect((wrapper.get('input[value="reserve"]').element as HTMLInputElement).checked).toBe(true)
    await wrapper.get('#payout-amount').setValue('5')
    reservePayout.mockResolvedValue(reservation)
    getUserOverview.mockResolvedValue(overviewWithQuota(5))
    listPayouts.mockResolvedValue([reservation])
    await submit(wrapper)
    expect(reservePayout).toHaveBeenCalledWith(42, 5, expect.stringMatching(/^affiliate-reserve-/))
    expect(wrapper.get('[data-test="withdraw-available-quota"]').text()).toBe('5.00 Credit')
    expect(wrapper.get('[data-test="payout-reserved"]').text()).toContain('"id":73')
    expect(wrapper.find('input[value="withdraw"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
    expect(decidePayout).not.toHaveBeenCalled()
    expect(wrapper.emitted('success')).toBeUndefined()
    await wrapper.get('input[value="paid"]').setValue()
    decidePayout.mockResolvedValue({ ...reservation, status: 'paid' })
    await submit(wrapper)
    expect(decidePayout).toHaveBeenCalledWith(42, 73, 'paid')
    expect(reservePayout).toHaveBeenCalledTimes(1)
    expect(withdrawUserQuota).not.toHaveBeenCalled()
    expect(wrapper.emitted('success')?.[0][0]).toMatchObject({ status: 'paid', id: 73 })
  })

  it('resumes reservations on reopen, blocks payment after a refund, and allows only an unpaid cancellation', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    listPayouts.mockResolvedValue([{ ...reservation, payout_blocked: true }])
    await pickUser(wrapper, -1)
    expect(wrapper.get('[role="alert"]').text()).toBe('affiliateGuard.payout.blocked')
    expect(wrapper.get('input[value="paid"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('#payout-amount').exists()).toBe(false)
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('input[value="cancelled"]').setValue()
    decidePayout.mockResolvedValue({ ...reservation, status: 'cancelled' })
    await submit(wrapper)
    expect(decidePayout).toHaveBeenCalledWith(42, 73, 'cancelled')
    expect(showSuccess).toHaveBeenCalledWith('affiliateGuard.payout.cancelSuccess {"id":73,"amount":"5.00 Credit"}')
    expect(reservePayout).not.toHaveBeenCalled()
    expect(withdrawUserQuota).not.toHaveBeenCalled()
  })

  it('closes both payout paths when the open-reservation check fails or returns another user', async () => {
    const wrapper = mountDialog()
    listPayouts.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce([{ ...reservation, user_id: 8 }])
    await pickUser(wrapper, 10)
    for (let i = 0; i < 2; i++) {
      expect(wrapper.find('#payout-amount').exists()).toBe(false)
      expect(wrapper.find('input[value="paid"]').exists()).toBe(false)
      expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
      await wrapper.get('[role="alert"] button').trigger('click')
      await flushPromises()
    }
    expect(wrapper.get('#payout-amount')).toBeTruthy()
  })

  it('cancels the step-up prompt without recording anything and preserves the request key on verification', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.get('#payout-amount').setValue('5')
    reservePayout.mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' }).mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' }).mockResolvedValueOnce(reservation)
    await submit(wrapper)
    await wrapper.get('#cancel').trigger('click')
    await flushPromises()
    expect(reservePayout).toHaveBeenCalledTimes(1)
    expect(showError).not.toHaveBeenCalled()
    expect(wrapper.get('#payout-amount').attributes('disabled')).toBeUndefined()
    await submit(wrapper)
    listPayouts.mockResolvedValue([reservation])
    await wrapper.get('#verify').trigger('click')
    await flushPromises()
    expect(reservePayout.mock.calls[2]).toEqual(reservePayout.mock.calls[1])
    expect(wrapper.find('[data-test="payout-reserved"]').exists()).toBe(true)
  })

  it('recovers the open reservation instead of submitting another debit when the reserve response is lost', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.get('#payout-amount').setValue('5')
    reservePayout.mockRejectedValueOnce({ status: 408 })
    listPayouts.mockResolvedValue([reservation])
    await submit(wrapper)
    expect(wrapper.find('[data-test="payout-reserved"]').exists()).toBe(true)
    expect(wrapper.find('#payout-amount').exists()).toBe(false)
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
    expect(reservePayout).toHaveBeenCalledTimes(1)
    expect(decidePayout).not.toHaveBeenCalled()
  })

  it('recovers the original operation after a reload even if a different payout mode is selected', async () => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 501 }))
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.get('#payout-amount').setValue('5')
    reservePayout.mockRejectedValueOnce({ status: 502 })
    await submit(wrapper)
    wrapper.unmount()
    const reopened = mountDialog()
    await pickUser(reopened, 10)
    await reopened.get('input[value="withdraw"]').setValue()
    await reopened.get('#payout-amount').setValue('5')
    await submit(reopened)
    expect(withdrawUserQuota).not.toHaveBeenCalled()
    expect(reopened.get('[data-test="withdraw-uncertain-hint"]').text()).toBe('affiliateGuard.payout.uncertainReserve')
    reservePayout.mockResolvedValueOnce(reservation)
    listPayouts.mockResolvedValue([reservation])
    await submit(reopened)
    expect(reservePayout.mock.calls[1]).toEqual(reservePayout.mock.calls[0])
    expect(reopened.find('[data-test="payout-reserved"]').exists()).toBe(true)
  })

  it('retries only the same decision and reservation after an uncertain payment confirmation', async () => {
    const wrapper = mountDialog()
    listPayouts.mockResolvedValue([reservation])
    await pickUser(wrapper, 0)
    await wrapper.get('input[value="paid"]').setValue()
    decidePayout.mockRejectedValueOnce({ status: 502 }).mockResolvedValueOnce({ ...reservation, status: 'paid' })
    await submit(wrapper)
    expect(wrapper.get('[role="alert"]').text()).toBe('affiliateGuard.payout.uncertainDecision')
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-test="withdraw-clear-user"]').attributes('disabled')).toBeDefined()
    await submit(wrapper)
    expect(decidePayout.mock.calls).toEqual([[42, 73, 'paid'], [42, 73, 'paid']])
    expect(wrapper.emitted('success')).toHaveLength(1)
  })

  it('refreshes a decision conflict without carrying the selection to a different reservation', async () => {
    const wrapper = mountDialog()
    listPayouts.mockResolvedValue([reservation])
    await pickUser(wrapper, 0)
    await wrapper.get('input[value="cancelled"]').setValue()
    decidePayout.mockRejectedValueOnce({ status: 409, reason: 'AFFILIATE_PAYOUT_CONFLICT' })
    listPayouts.mockResolvedValue([{ ...reservation, id: 75 }])
    await submit(wrapper)
    expect(wrapper.get('[data-test="payout-reserved"]').text()).toContain('"id":75')
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
    expect(wrapper.emitted('success')).toBeUndefined()
  })

  it('preserves the smallest ledger amount and prevents precision loss and implicit submission', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 0.00000001)
    await wrapper.get('#payout-amount').setValue('0.000000011')
    expect(wrapper.get('[data-test="withdraw-amount-error"]').text()).toBe('affiliateGuard.payout.precision')
    await wrapper.get('[data-test="withdraw-fill-all"]').trigger('click')
    expect((wrapper.get('#payout-amount').element as HTMLInputElement).value).toBe('0.00000001')
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    expect(reservePayout).not.toHaveBeenCalled()
  })

  it('records the exact available quota as the withdrawal amount', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 12.34567891)
    await wrapper.get('input[value="withdraw"]').setValue()

    expect(lookupUsers).toHaveBeenCalledWith('inviter')
    expect(getUserOverview).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-test="withdraw-available-quota"]').text()).toBe('12.34567891 Credit')

    await wrapper.get('[data-test="withdraw-fill-all"]').trigger('click')
    expect((wrapper.get('[data-test="withdraw-amount"]').element as HTMLInputElement).value).toBe('12.34567891')

    withdrawUserQuota.mockResolvedValue(withdrawResponse(12.34567891, 0))
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()

    expect(withdrawUserQuota).toHaveBeenCalledWith(42, { amount: 12.34567891 }, expect.stringMatching(/^affiliate-withdraw-/))
    expect(showSuccess).toHaveBeenCalledWith(
      'admin.affiliates.withdraw.success {"amount":"12.34567891 Credit","remaining":"0.00 Credit"}',
    )
    expect(wrapper.emitted('success')?.[0]?.[0]).toMatchObject({ ledger_id: 9 })
  })

  it('blocks amounts above the available quota', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)

    await wrapper.get('[data-test="withdraw-amount"]').setValue('10.00000001')

    expect(wrapper.get('[data-test="withdraw-amount-error"]').text()).toBe('admin.affiliates.withdraw.amountExceeds')
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()
    expect(withdrawUserQuota).not.toHaveBeenCalled()
  })

  it('treats a user without an affiliate profile as having no available quota', async () => {
    lookupUsers.mockResolvedValue([{ id: 7, email: 'fresh@example.com', username: 'fresh' }])
    getUserOverview.mockRejectedValue({ reason: 'USER_NOT_FOUND', message: 'user not found' })
    const wrapper = mountDialog()

    await wrapper.get('[data-test="withdraw-user-search"]').setValue('fresh')
    vi.advanceTimersByTime(300)
    await flushPromises()
    await wrapper.get('[data-test="withdraw-user-option"]').trigger('click')
    await flushPromises()

    expect(showError).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="withdraw-selected-user"]').text()).toContain('fresh@example.com')
    expect(wrapper.get('[data-test="withdraw-available-quota"]').text()).toBe('0.00 Credit')
    expect(wrapper.get('[data-test="withdraw-fill-all"]').attributes('disabled')).toBeDefined()

    await wrapper.get('[data-test="withdraw-amount"]').setValue('1')
    expect(wrapper.get('[data-test="withdraw-amount-error"]').text()).toBe('admin.affiliates.withdraw.amountExceeds')
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeDefined()
  })

  it('shows the API error and reloads the available quota when recording fails', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.get('input[value="withdraw"]').setValue()

    withdrawUserQuota.mockRejectedValue({ status: 400, reason: 'AFFILIATE_QUOTA_INSUFFICIENT', message: 'insufficient' })
    await wrapper.get('[data-test="withdraw-amount"]').setValue('5')
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('admin.affiliates.errors.AFFILIATE_QUOTA_INSUFFICIENT {}')
    expect(getUserOverview).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('success')).toBeUndefined()
  })

  it.each([
    ['a network error', { status: 0, message: 'Network error. Please check your connection.' }],
    ['a gateway error', { status: 502, message: 'Bad Gateway' }],
    ['a request timeout', { status: 408, message: 'Request Timeout' }],
  ])('retries the same registration with the same key after %s', async (_label, failure) => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.get('input[value="withdraw"]').setValue()
    await wrapper.get('[data-test="withdraw-fill-all"]').trigger('click')

    // 服务端其实已登记，只是响应丢失：刷新后的可提取额度已扣到 0。
    withdrawUserQuota.mockRejectedValueOnce(failure)
    getUserOverview.mockResolvedValue(overviewWithQuota(0))
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="withdraw-available-quota"]').text()).toBe('0.00 Credit')
    expect(wrapper.get('[data-test="withdraw-uncertain-hint"]').text()).toBe('admin.affiliates.withdraw.uncertainHint')
    expect(wrapper.get('[data-test="withdraw-amount"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-test="withdraw-fill-all"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-test="withdraw-clear-user"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-test="withdraw-amount-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="withdraw-submit"]').attributes('disabled')).toBeUndefined()

    withdrawUserQuota.mockResolvedValueOnce(withdrawResponse(10, 0, true))
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()

    expect(withdrawUserQuota).toHaveBeenCalledTimes(2)
    const [firstCall, retryCall] = withdrawUserQuota.mock.calls
    expect(firstCall).toEqual([42, { amount: 10 }, expect.stringMatching(/^affiliate-withdraw-/)])
    expect(retryCall).toEqual(firstCall)
    expect(showSuccess).toHaveBeenCalledWith(
      'admin.affiliates.withdraw.replayed {"amount":"10.00 Credit","remaining":"0.00 Credit"}',
    )
    expect(wrapper.emitted('success')).toHaveLength(1)
  })

  it('starts a new registration with a fresh key after a definite rejection', async () => {
    const wrapper = mountDialog()
    await pickUser(wrapper, 10)
    await wrapper.get('input[value="withdraw"]').setValue()
    await wrapper.get('[data-test="withdraw-amount"]').setValue('6')

    withdrawUserQuota.mockRejectedValueOnce({ status: 400, reason: 'AFFILIATE_QUOTA_INSUFFICIENT', message: 'insufficient' })
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="withdraw-uncertain-hint"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="withdraw-amount"]').attributes('disabled')).toBeUndefined()

    await wrapper.get('[data-test="withdraw-amount"]').setValue('5')
    withdrawUserQuota.mockResolvedValueOnce(withdrawResponse(5, 5))
    await wrapper.get('[data-test="withdraw-submit"]').trigger('click')
    await flushPromises()

    expect(withdrawUserQuota).toHaveBeenCalledTimes(2)
    const [rejectedCall, nextCall] = withdrawUserQuota.mock.calls
    expect(nextCall[1]).toEqual({ amount: 5 })
    expect(nextCall[2]).not.toBe(rejectedCall[2])
    expect(showSuccess).toHaveBeenCalledWith('admin.affiliates.withdraw.success {"amount":"5.00 Credit","remaining":"5.00 Credit"}')
  })
})
