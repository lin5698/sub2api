import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import en from '@/i18n/locales/en'
import type { GuardPolicy } from '@/api/admin/guard'
import GuardPolicyForm from '../GuardPolicyForm.vue'
import GuardReviewQueue from '../GuardReviewQueue.vue'
import AdminGuardReviewsView from '../AdminGuardReviewsView.vue'

const { get, put, post, showError, showSuccess } = vi.hoisted(() => ({
  get: vi.fn(), put: vi.fn(), post: vi.fn(), showError: vi.fn(), showSuccess: vi.fn(),
}))
vi.mock('@/api/client', () => ({ apiClient: { get, put, post } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: {
  props: ['controller'],
  template: '<div v-if="controller.visible.value"><button id="verify" @click="controller.onVerified()"/><button id="cancel" @click="controller.onCancel()"/></div>',
} }))
const global = {
  plugins: [createI18n({ legacy: false, locale: 'en', messages: { en } })],
  stubs: {
    Pagination: true,
    BaseDialog: {
      props: ['show'],
      template: '<section v-if="show" role="dialog"><slot /><slot name="footer" /></section>',
    },
  },
}
const policy: GuardPolicy = {
  mode: 'observe', register_limit: null, login_limit: 2, window_days: 30, register_action: 'review',
  review_shared_device: true, review_refund_cluster: true, review_first: false,
  inviter_limit_7d: 0.00000001, site_limit_24h: null, allow_redeem: true, allow_admin_credit: false,
}
const entry = {
  id: 39, inviter_id: 71, invitee_id: 29, amount: 12.00000001, source_kind: 'payment', source_order_id: 20,
  status: 'pending', reason: 'shared_device,refund_cluster', created_at: '2026-12-18T00:00:00Z',
}
const device = {
  id: 8, masked_email: 'a***@example.com', action: 'register', registered_count: 3, login_count: 5,
  status: 'pending', reason: 'register_limit', created_at: '2026-12-18T00:00:00Z', expires_at: '2026-12-19T00:00:00Z',
}
function page(...items: unknown[]) {
  return { data: { items, page: 1, page_size: 20, total: items.length, pages: 1 } }
}

beforeEach(() => {
  vi.resetAllMocks()
  get.mockResolvedValue({ data: policy })
  put.mockImplementation(async (_url, data) => ({ data }))
})

describe('GuardPolicyForm', () => {
  it('keeps explicit zero, small credit limits and unlimited values distinct across a step-up retry', async () => {
    put.mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' })
    const wrapper = mount(GuardPolicyForm, { global })
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/admin/guard/policy')
    expect((wrapper.get('#inviter_limit_7d').element as HTMLInputElement).value).toBe('0.00000001')
    await wrapper.get('#guard-mode').setValue('enforce')
    await wrapper.get('#register_limit').setValue('1')
    await wrapper.get('#login_limit').setValue('  ')
    await wrapper.get('#site_limit_24h').setValue('0')
    await wrapper.get('#register_action').setValue('block')
    await wrapper.get('[aria-labelledby="allow_redeem-label"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    expect(put).toHaveBeenCalledTimes(1)
    await wrapper.get('#verify').trigger('click')
    await flushPromises()
    const expected = {
      ...policy, mode: 'enforce', register_limit: 1, login_limit: null, site_limit_24h: 0,
      register_action: 'block', allow_redeem: false,
    }
    expect(put.mock.calls).toEqual([['/admin/guard/policy', expected], ['/admin/guard/policy', expected]])
    expect(showSuccess).toHaveBeenCalledTimes(1)
  })

  it('shows precise field errors and refuses invalid limits even on form submission', async () => {
    const wrapper = mount(GuardPolicyForm, { global })
    await flushPromises()
    for (const [id, value] of Object.entries({
      register_limit: '0', login_limit: '1.5', window_days: '91', inviter_limit_7d: '1e3', site_limit_24h: '0.000000001',
    })) {
      await wrapper.get('#' + id).setValue(value)
      expect(wrapper.get('#' + id).attributes('aria-describedby')).toBe(id + '-error')
      expect(wrapper.get('#' + id + '-error').text()).toBeTruthy()
    }
    await wrapper.get('form').trigger('submit')
    expect(put).not.toHaveBeenCalled()
  })

  it('never substitutes defaults if the policy fails to load', async () => {
    get.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = mount(GuardPolicyForm, { global })
    await flushPromises()
    expect(wrapper.find('form').exists()).toBe(false)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.get('form').exists()).toBe(true)
    expect(put).not.toHaveBeenCalled()
  })
})

describe('GuardReviewQueue', () => {
  it('displays the captured evidence in the queue and decision dialog, with zero and absent limits kept distinct', async () => {
    const snapshot = {
      version: 1, mode: 'enforce', window_days: 14, evaluated_at: '2026-12-18T02:00:00Z',
      inviter_login_at: '2026-12-17T01:00:00Z', invitee_login_at: '2026-12-17T05:30:00Z',
      refunded_peers: 3, last_refund_at: '2026-12-18T01:00:00Z',
      inviter_used_7d: 0.00000001, inviter_limit_7d: 0, site_used_24h: 0, site_limit_24h: 100,
    }
    const observed = { version: 1, mode: 'observe', window_days: 30, evaluated_at: snapshot.evaluated_at, refunded_peers: 0 }
    get.mockResolvedValueOnce(page({ ...entry, evidence: snapshot }, { ...entry, id: 40, evidence: observed }, { ...entry, id: 41 }))
    const wrapper = mount(GuardReviewQueue, { props: { type: 'affiliate' }, global })
    await flushPromises()
    const [first, second, legacy] = wrapper.findAll('article')
    const fields = Object.fromEntries(first.findAll('dl > div').map(row => [row.get('dt').text(), row.get('dd').text()]))
    const labels = en.affiliateGuard.evidence
    expect(fields[labels.mode]).toBe(en.affiliateGuard.modes.enforce)
    expect(fields[labels.window_days]).toBe('14')
    expect(fields[labels.inviter_login_at]).not.toBe(fields[labels.invitee_login_at])
    expect(fields[labels.last_refund_at]).toBeTruthy()
    expect(fields[labels.refunded_peers]).toBe('3')
    expect(fields[labels.inviter_used_7d]).toBe('0.00000001 Credit')
    expect(fields[labels.inviter_limit_7d]).toBe('0.00 Credit')
    expect(fields[labels.site_used_24h]).toBe('0.00 Credit')
    expect(fields[labels.site_limit_24h]).toBe('100.00 Credit')
    expect(second.get('details').text()).toContain(en.affiliateGuard.modes.observe)
    expect(second.get('details').text()).toContain(labels.refunded_peers)
    expect(second.get('details').text()).not.toContain('Credit')
    expect(second.get('details').text()).not.toContain(labels.last_refund_at)
    expect(legacy.find('details').exists()).toBe(false)
    await first.get('.btn-primary').trigger('click')
    expect(wrapper.get('[role="dialog"] details[open] dl').text()).toBe(first.get('dl').text())
    expect(post).not.toHaveBeenCalled()
  })

  it('requires a reason, allows cancelling step-up and retries only the selected rebate with a verified grant', async () => {
    get.mockResolvedValueOnce(page(entry)).mockResolvedValueOnce(page())
    post.mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' }).mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' })
      .mockResolvedValueOnce({ data: { ...entry, status: 'frozen' } })
    const wrapper = mount(GuardReviewQueue, { props: { type: 'affiliate' }, global })
    await flushPromises()
    expect(wrapper.get('article').text()).toContain('12.00000001 Credit')
    expect(wrapper.get('article').text()).toContain(en.affiliateGuard.reason.shared_device)
    expect(wrapper.get('article').text()).toContain(en.affiliateGuard.reason.refund_cluster)
    await wrapper.get('article .btn-primary').trigger('click')
    const confirm = '[role="dialog"] .btn-primary'
    for (const invalid of [' ', '🐈'.repeat(501)]) {
      await wrapper.get('textarea').setValue(invalid)
      expect(wrapper.get(confirm).attributes('disabled')).toBeDefined()
    }
    const note = '🐈'.repeat(500)
    await wrapper.get('textarea').setValue(' ' + note + ' ')
    await wrapper.get(confirm).trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    await wrapper.get('#cancel').trigger('click')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).not.toHaveBeenCalled()
    await wrapper.get(confirm).trigger('click')
    await flushPromises()
    await wrapper.get('#verify').trigger('click')
    await flushPromises()
    const call = ['/admin/guard/affiliate-reviews/39/decision', { approve: true, reason: note }]
    expect(post.mock.calls).toEqual([call, call, call])
    expect(showSuccess).toHaveBeenCalledWith('#39 · Frozen · 12.00000001 Credit')
    expect(wrapper.find('article').exists()).toBe(false)
  })

  it('shows a final refund rejection instead of implying a successful payout', async () => {
    get.mockResolvedValueOnce(page(entry)).mockResolvedValueOnce(page())
    post.mockResolvedValueOnce({ data: { ...entry, status: 'rejected', reason: 'refunded' } })
    const wrapper = mount(GuardReviewQueue, { props: { type: 'affiliate' }, global })
    await flushPromises()
    await wrapper.get('article .btn-primary').trigger('click')
    await wrapper.get('textarea').setValue('Reviewed the invitation')
    await wrapper.get('[role="dialog"] .btn-primary').trigger('click')
    await flushPromises()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith('#39 · Rejected · Order refunded')
  })

  it('distinguishes a current hold from a past release and shows the net after reversals', async () => {
    get.mockResolvedValueOnce(page({ ...entry, status: 'released', amount: 0.00000001, withheld_amount: 0.00000001, reversed_amount: 4 }))
    const wrapper = mount(GuardReviewQueue, { props: { type: 'affiliate' }, global })
    await flushPromises()
    const row = wrapper.get('article')
    expect(row.get('strong').text()).toBe('0.00000001 Credit')
    expect(row.text()).toContain('0.00000001 Credit on hold')
    expect(row.text()).toContain('4.00 Credit reversed')
    expect(row.text()).not.toContain(en.affiliateGuard.status.released)
    expect(row.find('button').exists()).toBe(false)
  })

  it('refreshes conflicts, shows device counts and keeps completed decisions read-only', async () => {
    get.mockResolvedValueOnce(page(device)).mockResolvedValueOnce(page({ ...device, status: 'expired' }))
    post.mockRejectedValueOnce({ reason: 'DEVICE_REVIEW_CONFLICT' })
    const wrapper = mount(GuardReviewQueue, { props: { type: 'device' }, global })
    await flushPromises()
    expect(wrapper.text()).toContain('3 registered accounts, 5 signed-in accounts')
    expect(wrapper.find('#guard-inviter').exists()).toBe(false)
    await wrapper.get('article .btn-secondary').trigger('click')
    await wrapper.get('textarea').setValue('  expired request  ')
    await wrapper.get('[role="dialog"] .btn-danger').trigger('click')
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/admin/guard/device-reviews/8/decision', { approve: false, reason: 'expired request' })
    expect(showError).toHaveBeenCalledWith(en.affiliateGuard.conflict)
    expect(wrapper.find('article button').exists()).toBe(false)
    expect(wrapper.find('textarea').exists()).toBe(false)
  })

  it('filters by exact inviter ID and discards older responses when status changes', async () => {
    let finish!: (data: unknown) => void
    get.mockReturnValueOnce(new Promise(resolve => { finish = resolve })).mockResolvedValueOnce(page({ ...entry, id: 41, status: 'retry' }))
    const wrapper = mount(GuardReviewQueue, { props: { type: 'affiliate' }, global })
    await wrapper.get('#guard-inviter').setValue('1.5')
    await wrapper.get('form').trigger('submit')
    expect(get).toHaveBeenCalledTimes(1)
    await wrapper.get('#guard-inviter').setValue('71')
    await wrapper.get('select').setValue('retry')
    await flushPromises()
    expect(get).toHaveBeenLastCalledWith('/admin/guard/affiliate-reviews', { params: { status: 'retry', page: 1, page_size: 20, inviter_id: 71 } })
    finish(page(entry))
    await flushPromises()
    expect(wrapper.get('article').text()).toContain('#41')
    expect(wrapper.find('article button').exists()).toBe(false)
  })

  it('opens the linked device tab and resets the filters when navigating back to rebates', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/affiliates/reviews', component: AdminGuardReviewsView }] })
    await router.push('/admin/affiliates/reviews?tab=device')
    get.mockResolvedValueOnce(page(device)).mockResolvedValueOnce(page(entry))
    const wrapper = mount(AdminGuardReviewsView, { global: { ...global, plugins: [...global.plugins, router] } })
    await flushPromises()
    expect(wrapper.text()).toContain(device.masked_email)
    await wrapper.get('nav a').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain(device.masked_email)
    expect(get).toHaveBeenLastCalledWith('/admin/guard/affiliate-reviews', { params: { page: 1, page_size: 20, status: 'pending' } })
  })
})
