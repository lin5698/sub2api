import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AffiliateView from '../AffiliateView.vue'

const { copyToClipboard, getAffiliateDetail, getAffiliateReviewSummary, transferAffiliateQuota } = vi.hoisted(() => ({
  copyToClipboard: vi.fn(),
  getAffiliateDetail: vi.fn(),
  getAffiliateReviewSummary: vi.fn(),
  transferAffiliateQuota: vi.fn(),
}))

vi.mock('@/api/user', () => ({
  default: {
    getAffiliateDetail,
    getAffiliateReviewSummary,
    transferAffiliateQuota,
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    contactInfo: 'Support Desk',
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    refreshUser: vi.fn().mockResolvedValue(undefined),
  }),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard }),
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, args?: Record<string, unknown>) => args ? key + ' ' + JSON.stringify(args) : key,
    }),
  }
})

describe('AffiliateView', () => {
  const affiliateCode = 'affiliate-code-that-is-long-enough-to-overflow-a-mobile-viewport'
  const detail = {
    user_id: 1,
    aff_code: affiliateCode,
    inviter_id: null,
    aff_count: 0,
    aff_quota: 0,
    aff_frozen_quota: 0,
    aff_history_quota: 0,
    effective_rebate_rate_percent: 10,
    invitees: [],
  }

  function mountView() {
    return mount(AffiliateView, {
      global: { stubs: { AppLayout: { template: '<main><slot /></main>' }, Icon: true } },
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    copyToClipboard.mockResolvedValue(true)
    getAffiliateReviewSummary.mockResolvedValue({ pending_amount: 0, pending_count: 0, retry_amount: 0, retry_count: 0 })
    getAffiliateDetail.mockResolvedValue(detail)
  })

  it('separates reviewed and processing amounts without enabling a transfer or exposing internal data', async () => {
    getAffiliateReviewSummary.mockResolvedValueOnce({
      pending_count: 2, pending_amount: 10.00000001, retry_count: 1, retry_amount: 2,
      reason: 'shared_device', review_note: 'private reviewer note',
    })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('10.00000001 Credit')
    expect(wrapper.text()).toContain('2.00 Credit')
    expect(wrapper.text()).toContain('Support Desk')
    expect(wrapper.text()).not.toMatch(/shared_device|private reviewer note/)
    expect(wrapper.get('button.btn-primary').attributes('disabled')).toBeDefined()
    await wrapper.get('button.btn-primary').trigger('click')
    expect(transferAffiliateQuota).not.toHaveBeenCalled()
  })

  it('keeps the detail available and retries the summary independently', async () => {
    getAffiliateReviewSummary.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain(affiliateCode)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(getAffiliateDetail).toHaveBeenCalledTimes(1)
    expect(getAffiliateReviewSummary).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('does not delay a transfer of available funds or show a late stale summary', async () => {
    getAffiliateDetail.mockResolvedValueOnce({ ...detail, aff_quota: 7 })
    let finish!: (data: unknown) => void
    getAffiliateReviewSummary.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    transferAffiliateQuota.mockResolvedValueOnce({ transferred_quota: 7 })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('7.00 Credit')
    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()
    expect(transferAffiliateQuota).toHaveBeenCalledTimes(1)
    expect(getAffiliateReviewSummary).toHaveBeenCalledTimes(2)
    finish({ pending_count: 1, pending_amount: 5, retry_count: 0, retry_amount: 0 })
    await flushPromises()
    expect(wrapper.text()).not.toContain('affiliateGuard.user.pending')
    expect(wrapper.get('button.btn-primary').attributes('disabled')).toBeDefined()
  })

  it('stacks long values and copy controls on mobile while retaining desktop rows', async () => {
    const wrapper = mountView()

    await flushPromises()

    const values = wrapper.findAll('code')
    expect(values).toHaveLength(2)
    for (const value of values) {
      expect(value.classes()).toEqual(expect.arrayContaining([
        'min-w-0',
        'break-all',
        'sm:flex-1',
        'sm:truncate',
      ]))
      expect(Array.from(value.element.parentElement?.classList ?? [])).toEqual(expect.arrayContaining([
        'flex-col',
        'items-stretch',
        'sm:flex-row',
        'sm:items-center',
      ]))
    }

    const copyButtons = wrapper.findAll('button').filter((button) =>
      ['affiliate.copyCode', 'affiliate.copyLink'].includes(button.text()),
    )
    expect(copyButtons).toHaveLength(2)
    for (const button of copyButtons) {
      expect(button.classes()).toEqual(expect.arrayContaining([
        'w-full',
        'sm:w-auto',
        'sm:shrink-0',
      ]))
    }

    await copyButtons[0].trigger('click')
    await copyButtons[1].trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenNthCalledWith(1, affiliateCode, 'affiliate.codeCopied')
    expect(copyToClipboard).toHaveBeenNthCalledWith(
      2,
      `${window.location.origin}/register?aff=${encodeURIComponent(affiliateCode)}`,
      'affiliate.linkCopied',
    )
  })
})
