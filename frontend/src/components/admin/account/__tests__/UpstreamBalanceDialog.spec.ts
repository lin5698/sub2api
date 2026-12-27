import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import { saveBalance, testBalance, type BalanceItem, type BalanceReading } from '@/api/admin/upstreamBalance'
import UpstreamBalanceDialog from '../UpstreamBalanceDialog.vue'

vi.mock('@/api/admin/upstreamBalance', () => ({ saveBalance: vi.fn(), testBalance: vi.fn() }))
enableAutoUnmount(afterEach)

const reading: BalanceReading = { kind: 'wallet', amount: 6.28, unit: 'CNY' }
const account: BalanceItem = {
  account_id: 17, name: 'Relay', platform: 'anthropic', account_type: 'apikey', source: 'relay.example',
  source_id: 17, shared: 2, templates: ['sub2api', 'newapi'], template: 'sub2api', threshold: 10,
  interval_minutes: 0, version: 3, has_access_token: false, state: 'low', reading,
  success_at: '2026-12-27T06:58:00Z'
}
const newApi = { template: 'newapi', has_access_token: true, user_id: 177, target_revision: 'site-1' } as const

function dialog(overrides: Partial<BalanceItem> = {}, locale = 'zh') {
  const wrapper = mount(UpstreamBalanceDialog, {
    props: { item: { ...account, ...overrides }, busy: false },
    global: { plugins: [createI18n({ legacy: false, locale, messages: { zh, en } })], stubs: { teleport: true } }
  })
  const field = (name: string) => wrapper.get('[data-testid="balance-' + name + '"]')
  const button = (name: string) => field(name).element as HTMLButtonElement
  return { wrapper, field, button }
}

beforeEach(() => {
  vi.mocked(testBalance).mockReset().mockResolvedValue({ ...reading, amount: 12.21 })
  vi.mocked(saveBalance).mockReset().mockResolvedValue(undefined)
})

describe('UpstreamBalanceDialog', () => {
  it('shows when rate limits expire, disables early retries and preserves settings editing', async () => {
    const { wrapper, button } = dialog({ state: 'failed', error_code: 'rate_limited', retry_at: '2100-01-01T12:00:00Z' })
    expect(wrapper.text()).toContain('可重试')
    expect(button('refresh').disabled).toBe(true)
    expect(button('test').disabled).toBe(true)
    expect(button('save').disabled).toBe(false)
    await wrapper.setProps({ item: { ...account, state: 'failed', error_code: 'rate_limited', retry_at: '2020-01-01T12:00:00Z' } })
    expect(button('refresh').disabled).toBe(false)
    expect(button('test').disabled).toBe(false)
  })

  it('only applies a saved rate limit to the matching query identity', async () => {
    const { wrapper, button } = dialog({ ...newApi, state: 'failed', error_code: 'rate_limited', retry_at: '2100-01-01T12:00:00Z' }, 'en')
    expect(button('test').disabled).toBe(true)
    expect(wrapper.text()).toContain('Retry after')
    await wrapper.get('input[type=password]').setValue('synthetic-replacement')
    expect(button('test').disabled).toBe(false)
    expect(wrapper.text()).not.toContain('Retry after')
    await wrapper.get('input[type=password]').setValue('')
    expect(button('test').disabled).toBe(true)
  })

  it('distinguishes a live, saved refresh from a test of unsaved settings', async () => {
    const { wrapper, field } = dialog()
    expect(wrapper.text()).toContain('6.28')
    expect(wrapper.text()).toContain('2 个账号共用')
    expect(wrapper.text()).toContain('低于提醒阈值')
    expect(wrapper.text()).not.toMatch(/CNY|USD|¥|\$/)
    expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('false')
    await field('refresh').trigger('click')
    expect(wrapper.emitted('refresh')).toEqual([[17]])
    await wrapper.get('[role=switch]').trigger('click')
    expect(field('interval').findAll('option').map(o => o.element.value)).toEqual(['5', '15', '30', '60'])
    await field('interval').setValue('30')
    await field('threshold').setValue('5.123456')
    await field('test').trigger('click')
    await flushPromises()
    const payload = { template: 'sub2api', threshold: 5.123456, interval_minutes: 30, version: 3 }
    expect(testBalance).toHaveBeenCalledWith(17, payload, expect.any(AbortSignal))
    expect(saveBalance).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('12.21')
    expect(wrapper.text()).toContain('6.28')
    await field('threshold').setValue('5')
    expect(wrapper.text()).not.toContain('12.21')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(saveBalance).toHaveBeenCalledWith(17, { ...payload, threshold: 5 }, expect.any(AbortSignal))
    expect(wrapper.emitted('saved')).toEqual([[]])
  })

  it('requires a valid New API user ID and a fresh token for a different identity', async () => {
    const { wrapper, field, button } = dialog({ ...newApi, source: 'relay.example:8443' })
    const password = wrapper.get('input[type=password]')
    expect((password.element as HTMLInputElement).value).toBe('')
    expect(password.attributes('placeholder')).toContain('留空')
    await field('test').trigger('click')
    await flushPromises()
    expect(vi.mocked(testBalance).mock.calls[0][1]).toEqual({
      template: 'newapi', threshold: 10, interval_minutes: 0, version: 3, user_id: 177
    })
    for (const id of ['0', '2.1', '-4', '9e1', '999999999999999999999', '178']) {
      await field('user-id').setValue(id)
      expect(button('test').disabled).toBe(true)
      expect(button('save').disabled).toBe(true)
    }
    for (const token of ['abc xyz', '测试', 'x'.repeat(4097)]) {
      await password.setValue(token)
      expect(button('save').disabled).toBe(true)
    }
    await password.setValue('ephemeral-test-value')
    const changed = { template: 'newapi', threshold: 10, interval_minutes: 0, version: 3, user_id: 178,
      access_token: 'ephemeral-test-value', expected_source: 'relay.example:8443', target_revision: 'site-1' }
    await field('test').trigger('click')
    await flushPromises()
    expect(testBalance).toHaveBeenLastCalledWith(17, changed, expect.any(AbortSignal))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(saveBalance).toHaveBeenCalledWith(17, changed, expect.any(AbortSignal))
    expect((password.element as HTMLInputElement).value).toBe('')
  })

  it('clears unsaved tokens on template changes and sends no credentials when disabled', async () => {
    const { wrapper, field, button } = dialog({ ...newApi, interval_minutes: 15 })
    await wrapper.get('input[type=password]').setValue('discard-this')
    await field('template').setValue('sub2api')
    expect(wrapper.find('input[type=password]').exists()).toBe(false)
    await field('template').setValue('newapi')
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
    await field('threshold').setValue('-1')
    await field('template').setValue('')
    expect(button('save').disabled).toBe(false)
    expect(button('test').disabled).toBe(true)
    await wrapper.get('form').trigger('submit')
    expect(saveBalance).toHaveBeenCalledWith(17, {
      template: '', version: 3, threshold: 0, interval_minutes: 0
    }, expect.any(AbortSignal))
  })

  it('rejects invalid thresholds, including percentages above 100', async () => {
    const { wrapper, field, button } = dialog({ account_type: 'oauth', template: 'native', templates: ['native'],
      reading: { kind: 'subscription', amount: 6, unit: '%' } })
    for (const value of ['', '-1', '100.000001', '5.0000001', '1000000000001']) {
      await field('threshold').setValue(value)
      expect(button('save').disabled).toBe(true)
      await wrapper.get('form').trigger('submit')
    }
    expect(saveBalance).not.toHaveBeenCalled()
    await field('threshold').setValue('100')
    expect(button('save').disabled).toBe(false)
    expect(wrapper.text()).toContain('6%')
  })

  it('validates native OAuth percentages even before the first successful check', async () => {
    const { field, button } = dialog({ account_type: 'oauth', state: 'off', template: '', templates: ['native'],
      reading: undefined, success_at: undefined })
    await field('template').setValue('native')
    expect(field('threshold').attributes('max')).toBe('100')
    await field('threshold').setValue('150')
    expect(button('save').disabled).toBe(true)
    await field('threshold').setValue('25')
    expect(button('save').disabled).toBe(false)
  })

  it('requires fresh credentials after a source change and treats a conflict as stale settings', async () => {
    const { wrapper, button } = dialog({ ...newApi, state: 'failed', error_code: 'source_changed', reading: undefined, success_at: undefined })
    expect(button('test').disabled).toBe(true)
    expect(button('save').disabled).toBe(true)
    expect(wrapper.find('[data-testid="balance-refresh"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('0.00')
    await wrapper.get('input[type=password]').setValue('new-account-token')
    expect(button('save').disabled).toBe(false)
    vi.mocked(saveBalance).mockRejectedValueOnce({ status: 409, message: 'untrusted-message' })
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('刷新列表')
    expect(wrapper.html()).not.toContain('untrusted-message')
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('does not overwrite edits on a snapshot refresh and cancels an outstanding test on close', async () => {
    const { wrapper, field, button } = dialog()
    await field('threshold').setValue('3')
    await wrapper.setProps({ busy: true })
    expect(button('test').disabled).toBe(true)
    expect(button('save').disabled).toBe(true)
    await wrapper.setProps({ busy: false, item: { ...account, reading: { ...reading, amount: 4.12 } } })
    expect(wrapper.text()).toContain('4.12')
    expect((field('threshold').element as HTMLInputElement).value).toBe('3')
    let finish!: (value: BalanceReading) => void
    vi.mocked(testBalance).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await field('test').trigger('click')
    const signal = vi.mocked(testBalance).mock.calls[0][2]
    expect(button('test').disabled).toBe(true)
    expect(button('save').disabled).toBe(true)
    await field('cancel').trigger('click')
    expect(wrapper.emitted('close')).toEqual([[]])
    expect(signal?.aborted).toBe(true)
    finish({ ...reading, amount: 6.18 })
    await flushPromises()
    expect(wrapper.text()).not.toContain('6.18')
  })

  it('keeps failure history distinct from zero and never prints untrusted error details', async () => {
    const { wrapper, field } = dialog({ state: 'failed', error_code: 'timeout', ...newApi })
    expect(wrapper.text()).toContain('上次记录')
    expect(wrapper.text()).toContain('6.28')
    for (const api of [testBalance, saveBalance]) vi.mocked(api).mockRejectedValueOnce({ message: 'do-not-display' })
    await field('test').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('测试失败')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('保存失败')
    expect(wrapper.html()).not.toContain('do-not-display')
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it.each([
    { change: 'account', patch: { account_id: 18 } },
    { change: 'same-host target revision', patch: { target_revision: 'site-2' } },
    { change: 'missing target revision', patch: { target_revision: undefined } }
  ])('aborts stale tests and clears credentials after a $change change', async ({ patch }) => {
    const { wrapper, field } = dialog(newApi)
    let complete!: (value: BalanceReading) => void
    vi.mocked(testBalance).mockImplementationOnce(() => new Promise(resolve => { complete = resolve }))
    await wrapper.get('input[type=password]').setValue('discard-on-change')
    await field('test').trigger('click')
    const signal = vi.mocked(testBalance).mock.calls[0][2]
    await wrapper.setProps({ item: { ...account, ...newApi, ...patch } })
    expect(signal?.aborted).toBe(true)
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
    complete({ ...reading, amount: 129.47 })
    await flushPromises()
    expect(wrapper.text()).not.toContain('129.47')
  })

  it('ignores a late save when only the same-host target revision has changed', async () => {
    const { wrapper, button } = dialog(newApi)
    let complete!: () => void
    vi.mocked(saveBalance).mockImplementationOnce(() => new Promise(resolve => { complete = resolve }))
    await wrapper.get('input[type=password]').setValue('discard-on-change')
    await wrapper.get('form').trigger('submit')
    const signal = vi.mocked(saveBalance).mock.calls[0][2]
    expect(button('cancel').disabled).toBe(true)
    await wrapper.setProps({ item: { ...account, ...newApi, target_revision: 'site-2' } })
    expect(signal?.aborted).toBe(true)
    expect(button('cancel').disabled).toBe(false)
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('')
    complete()
    await flushPromises()
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('supports unconfigured and unsupported accounts without inventing a zero value', async () => {
    const { wrapper, field, button } = dialog({
      state: 'off', template: '', version: 0, reading: undefined, success_at: undefined, templates: ['native']
    }, 'en')
    expect(button('test').disabled).toBe(true)
    expect(button('save').disabled).toBe(true)
    expect(wrapper.text()).not.toContain('0.00')
    await field('template').setValue('native')
    expect(button('test').disabled).toBe(false)
    await wrapper.setProps({ item: { ...account, account_id: 19, state: 'unsupported', templates: [], template: '', reading: undefined } })
    expect(wrapper.text()).toContain('unavailable for this account')
    expect(wrapper.find('[data-testid="balance-save"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="balance-refresh"]').exists()).toBe(false)
  })
})
