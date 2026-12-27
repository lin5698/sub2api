import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import type { VerificationRecord } from '@/api/admin/localCaptcha'
import VerificationRecordsView from '../VerificationRecordsView.vue'

const { get, post, showError, showSuccess } = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), showError: vi.fn(), showSuccess: vi.fn(),
}))
vi.mock('@/api/client', () => ({ apiClient: { get, post } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot name="pageMeta" /><slot /></main>' } }))
vi.mock('@/components/auth/TotpStepUpDialog.vue', () => ({ default: {
  props: ['controller'],
  template: '<div v-if="controller.visible.value"><button id="verify" @click="controller.onVerified()"/><button id="cancel" @click="controller.onCancel()"/></div>',
} }))

const path = '/admin/local-captcha/records'
const text = en.verificationRecords
const puzzle: VerificationRecord = {
  id: 'puzzle-1', action: 'send_code', kind: 'slide', status: 'failed', mode: 'adaptive',
  created_at: '2026-12-27T00:00:00Z', masked_target: 'a***@example.test', reason: 'incorrect',
  input: 'keyboard', elapsed_ms: 450, moves: 3,
  trace: [{ x: 0, y: 80, t: 0 }, { x: 10, y: 80, t: 125 }, { x: 28, y: 80, t: 450 }],
  environment: { platform: 'desktop', language: 'zh-CN', max_touch_points: 0, timezone_offset: -345 },
  checks: { platform: true, timezone: false },
}
function assistance(): VerificationRecord {
  return {
    id: 'review-2', kind: 'assist', action: 'register', status: 'pending', mode: 'always', reason: 'assistance',
    created_at: new Date().toISOString(), expires_at: new Date(Date.now() + 900000).toISOString(),
    masked_target: 'm***@example.test', moves: 0, elapsed_ms: 0,
  }
}
function page(items: VerificationRecord[] = [], total = items.length, current = 1) {
  return { data: { items, total, page: current, page_size: 20, pages: Math.ceil(total / 20) } }
}
function render(locale = 'en') {
  return mount(VerificationRecordsView, {
    attachTo: document.body,
    global: {
      plugins: [createI18n({ legacy: false, locale, messages: { en, zh } })],
      stubs: { teleport: true },
    },
  })
}
async function open(record: VerificationRecord, locale = 'en') {
  get.mockResolvedValueOnce(page([record]))
  const wrapper = render(locale)
  await flushPromises()
  const button = wrapper.get<HTMLButtonElement>('li button[aria-haspopup="dialog"]')
  button.element.focus()
  await button.trigger('click')
  await flushPromises()
  return wrapper
}
const visiblePanel = '[role="tabpanel"]:not([hidden])'
const approve = '.modal-footer .btn-primary'
const reject = '.modal-footer .btn-danger'

enableAutoUnmount(afterEach)
beforeEach(() => vi.resetAllMocks())
afterEach(() => vi.useRealTimers())

describe('verification records', () => {
  it('distinguishes an unavailable list from an empty queue and retries the failed filter', async () => {
    get.mockResolvedValueOnce(page([puzzle])).mockRejectedValueOnce({ status: 503 }).mockResolvedValueOnce(page())
    const wrapper = render()
    await flushPromises()
    expect(get).toHaveBeenCalledWith(path, { params: { page: 1, page_size: 20, status: '' } })
    expect(wrapper.get('li').text()).toContain(puzzle.masked_target)
    await wrapper.get('button[aria-pressed]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain(text.loadFailed)
    expect(wrapper.find('li').exists()).toBe(false)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(get).toHaveBeenLastCalledWith(path, { params: { page: 1, page_size: 20, status: 'pending' } })
    expect(wrapper.get('[role="status"]').text()).toBe(text.queueEmpty)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it('discards late responses and moves back from a page that emptied during refresh', async () => {
    let finish!: (value: unknown) => void
    get.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce(page([puzzle], 21)).mockResolvedValueOnce(page([], 20, 2))
      .mockResolvedValueOnce(page([{ ...puzzle, id: 'last-result' }], 20))
    const wrapper = render()
    await wrapper.get('select').setValue('failed')
    await flushPromises()
    finish(page([assistance()]))
    await flushPromises()
    expect(wrapper.get('li').text()).toContain(puzzle.id)
    await wrapper.get('nav button:last-child').trigger('click')
    await flushPromises()
    expect(get.mock.calls.slice(-2).map(([, config]) => config.params)).toEqual([
      { page: 2, page_size: 20, status: 'failed' }, { page: 1, page_size: 20, status: 'failed' },
    ])
    expect(wrapper.get('li').text()).toContain('last-result')
  })

  it('supports keyboard tabs, distinguishes unchecked from mismatched values, and restores focus on Escape', async () => {
    const wrapper = await open(puzzle)
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs.map(tab => tab.text())).toEqual(Object.values(text.tabs))
    expect(tabs[0].attributes('tabindex')).toBe('0')
    await tabs[0].trigger('keydown', { key: 'End' })
    expect(document.activeElement).toBe(tabs[3].element)
    expect(wrapper.get(visiblePanel).attributes('id')).toBe(tabs[3].attributes('aria-controls'))
    expect(wrapper.get(visiblePanel).attributes('aria-labelledby')).toBe(tabs[3].attributes('id'))
    expect(tabs[3].attributes('aria-selected')).toBe('true')
    expect(tabs[0].attributes('tabindex')).toBe('-1')
    const values = wrapper.get(visiblePanel).findAll('dd').map(row => row.text())
    expect(values).toEqual(['Matches', 'Not checked', 'Differs', 'Not checked', 'Desktop', 'zh-CN', 'UTC+05:45', '0'])
    await tabs[3].trigger('keydown', { key: 'ArrowLeft' })
    expect(wrapper.get(visiblePanel).findAll('dd').map(row => row.text())).toEqual(['Keyboard', '450 ms', '3', '3'])
    await tabs[2].trigger('keydown', { key: 'ArrowLeft' })
    expect(wrapper.get(visiblePanel).text()).toContain(text.reason.incorrect)
    expect(wrapper.get(visiblePanel).text()).not.toContain('score')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(document.activeElement).toBe(wrapper.get('li button').element)
  })

  it('replays only sampled puzzle points at their recorded times, supports seeking and stops off tab', async () => {
    const wrapper = await open(puzzle)
    vi.useFakeTimers()
    const chart = wrapper.get('svg[role="img"]')
    expect(chart.attributes('viewBox')).toBe('0 0 360 200')
    expect(wrapper.find('[role="dialog"] img').exists()).toBe(false)
    const line = () => chart.get('polyline').attributes('points')
    expect(line()).toBe('0,80 10,80 28,80')
    await wrapper.get(visiblePanel + ' button').trigger('click')
    expect(line()).toBe('0,80')
    await vi.advanceTimersByTimeAsync(125)
    expect(line()).toBe('0,80 10,80')
    const range = wrapper.get('input[type="range"]')
    await range.setValue('2')
    expect(range.attributes('aria-valuetext')).toBe('Sample 3 of 3')
    expect(line()).toBe('0,80 10,80 28,80')
    await wrapper.get(visiblePanel + ' button').trigger('click')
    await wrapper.get('[role="tab"]').trigger('keydown', { key: 'ArrowRight' })
    // Let jsdom dispatch selectionchange after the focus moves, before the next 125 ms sample.
    await vi.advanceTimersByTimeAsync(0)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('retains the aggregate movement count without inventing a trace when replay is disabled', async () => {
    const wrapper = await open({ ...puzzle, trace: undefined, moves: 18, input: 'touch' })
    const tabs = wrapper.findAll('[role="tab"]')
    await tabs[0].trigger('click')
    expect(wrapper.get(visiblePanel).text()).toContain(text.replay.empty)
    expect(wrapper.find('svg[role="img"]').exists()).toBe(false)
    await tabs[2].trigger('click')
    expect(wrapper.get(visiblePanel).findAll('dd').map(row => row.text())).toEqual(['Touch', '450 ms', '18', '0'])
  })

  it('shows missing evidence explicitly and keeps completed reviews read-only in Chinese', async () => {
    const wrapper = await open({ ...assistance(), status: 'approved', reason: 'manual_approval', reviewed_by: 13, review_note: '已核实本人申请' }, 'zh')
    const tabs = wrapper.findAll('[role="tab"]')
    expect(wrapper.get(visiblePanel).text()).toContain('已核实本人申请')
    expect(wrapper.get(visiblePanel).text()).toContain('#13')
    expect(wrapper.find('textarea').exists()).toBe(false)
    await tabs[0].trigger('click')
    expect(wrapper.get(visiblePanel).text()).toContain(zh.verificationRecords.replay.empty)
    expect(wrapper.find('input[type="range"]').exists()).toBe(false)
    await tabs[2].trigger('click')
    expect(wrapper.get(visiblePanel).text()).toContain(zh.verificationRecords.motion.empty)
    await tabs[3].trigger('click')
    expect(wrapper.get(visiblePanel).findAll('dd').slice(-4).map(row => row.text())).toEqual(Array(4).fill(zh.common.unknown))
  })
})

describe('manual assistance decisions', () => {
  it('requires a valid note and verification of the requester, preserves both through step-up cancellation, and retries the same decision', async () => {
    const entry = assistance()
    const wrapper = await open(entry)
    expect(wrapper.get('[role="dialog"]').text()).toContain(entry.id)
    expect(wrapper.get('[role="dialog"]').text()).toContain(entry.masked_target)
    expect(wrapper.get('[role="dialog"]').text()).toContain(text.review.hint)
    const note = wrapper.get('textarea')
    for (const invalid of [' ', '🐈'.repeat(501)]) {
      await note.setValue(invalid)
      expect(note.attributes('aria-invalid')).toBe('true')
      expect(wrapper.get(reject).attributes('disabled')).toBeDefined()
    }
    await note.setValue('  Confirmed the review code  ')
    expect(wrapper.get(approve).attributes('disabled')).toBeDefined()
    expect(wrapper.get(reject).attributes('disabled')).toBeUndefined()
    await wrapper.get('input[type="checkbox"]').setValue(true)
    post.mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' }).mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' })
      .mockResolvedValueOnce({ data: { status: 'approved' } })
    get.mockResolvedValueOnce(page())
    await wrapper.get(approve).trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    await wrapper.get('#cancel').trigger('click')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toContain('Confirmed the review code')
    await wrapper.get(approve).trigger('click')
    await flushPromises()
    await wrapper.get('#verify').trigger('click')
    await flushPromises()
    const decision = [path + '/review-2/decision', { approve: true, reason: 'Confirmed the review code' }]
    expect(post.mock.calls).toEqual([decision, decision, decision])
    expect(showSuccess).toHaveBeenCalledWith('review-2 · Approved')
    expect(wrapper.get('[role="status"]').text()).toBe(text.empty)
  })

  it('allows rejection when identity is unconfirmed, retains the note on error and only submits once while busy', async () => {
    const wrapper = await open(assistance())
    await wrapper.get('textarea').setValue('  Request could not be confirmed  ')
    post.mockRejectedValueOnce({ status: 503 })
    await wrapper.get(reject).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe(text.review.failed)
    let finish!: (value: unknown) => void
    post.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    get.mockResolvedValueOnce(page())
    await wrapper.get(reject).trigger('click')
    await wrapper.get(reject).trigger('click')
    expect(post).toHaveBeenCalledTimes(2)
    expect(post).toHaveBeenLastCalledWith(path + '/review-2/decision', { approve: false, reason: 'Request could not be confirmed' })
    finish({ data: { status: 'rejected' } })
    await flushPromises()
    expect(showSuccess).toHaveBeenCalledWith('review-2 · Rejected')
    expect(wrapper.find('textarea').exists()).toBe(false)
  })

  it('turns an expired request read-only and refreshes rather than claiming success on a concurrent review', async () => {
    const expired = { ...assistance(), expires_at: new Date(Date.now() - 1000).toISOString() }
    const wrapper = await open(expired)
    expect(wrapper.get('[role="alert"]').text()).toBe(text.review.expired)
    expect(wrapper.find(reject).exists()).toBe(false)
    await wrapper.get('.modal-footer .btn-secondary').trigger('click')
    get.mockResolvedValueOnce(page([assistance()])).mockResolvedValueOnce(page())
    await wrapper.get('button[aria-pressed]').trigger('click')
    await flushPromises()
    await wrapper.get('li button').trigger('click')
    await wrapper.get('textarea').setValue('Request cancelled')
    post.mockRejectedValueOnce({ status: 409 })
    await wrapper.get(reject).trigger('click')
    await flushPromises()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith(text.review.conflict)
    expect(wrapper.get('[role="status"]').text()).toBe(text.queueEmpty)
  })
})
