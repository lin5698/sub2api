import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { en, zh } from '@/i18n/locales/cachePlanHistory'
import CachePlanHistory from '../CachePlanHistory.vue'

const getModelStats = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { dashboard: { getModelStats } } }))
enableAutoUnmount(afterEach)

const sample = {
  model: 'request-alias', requests: 23, input_tokens: 810, cache_read_tokens: 320,
  cache_creation_tokens: 130, output_tokens: 17, total_tokens: 1277, actual_cost: 5
}

function panel(props = {}, locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: {
    zh: { cachePlanHistory: zh }, en: { cachePlanHistory: en }
  } })
  return mount(CachePlanHistory, {
    props: { groupId: 31, hours: 24, model: 'manual-model', ...props },
    global: { plugins: [i18n] }
  })
}

beforeEach(() => {
  getModelStats.mockReset().mockResolvedValue({ models: [sample] })
  vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-12-26T05:30:12.123Z'))
})
afterEach(() => vi.restoreAllMocks())

describe('CachePlanHistory', () => {
  it.each([[1, '26T04'], [24, '25T05'], [168, '19T05']])('loads only this group for the last %i hours', async (hours, start) => {
    const wrapper = panel({ hours })
    await flushPromises()
    expect(getModelStats).toHaveBeenCalledTimes(1)
    expect(getModelStats).toHaveBeenCalledWith({
      group_id: 31, model_source: 'requested', billing_mode: 'token',
      start_time: '2026-12-' + start + ':30:12.123Z', end_time: '2026-12-26T05:30:12.123Z'
    })
    expect(wrapper.text()).toContain('探针')
    expect(wrapper.text()).toContain('上游')
    expect(wrapper.emitted('select')).toBeUndefined()
    await wrapper.get('[data-testid="history-row"]').trigger('click')
    expect(wrapper.emitted('select')).toEqual([[{
      model: 'request-alias', source: 'history', requests: 23,
      usage: { input: 810, read: 320, write: 130, output: 17 }
    }]])
  })

  it('keeps individual model rows, excludes zero-only summaries and removes the last group before a new response', async () => {
    getModelStats.mockResolvedValueOnce({ models: [
      sample,
      { ...sample, model: 'empty', input_tokens: 0, output_tokens: 0, cache_creation_tokens: 0, cache_read_tokens: 0, total_tokens: 0 },
      { ...sample, model: 'other', requests: 1, input_tokens: 0, cache_read_tokens: 1200 }
    ] }).mockReturnValueOnce(new Promise(() => {}))
    const wrapper = panel({}, 'en')
    await flushPromises()
    const rows = wrapper.findAll('[data-testid="history-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('23 requests')
    expect(rows[1].text()).toContain('1 request')
    expect(rows[1].text()).toContain('1,200')
    await rows[1].trigger('click')
    expect(wrapper.emitted('select')?.[0][0]).toMatchObject({ model: 'other', requests: 1, usage: { input: 0, read: 1200 } })
    await wrapper.setProps({ groupId: 55 })
    expect(wrapper.text()).toContain(en.loading)
    expect(wrapper.find('[data-testid="history-row"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="history-refresh"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ groupId: 0 })
    expect(wrapper.get('[role="alert"]').text()).toBe(en.invalid)
    expect(getModelStats).toHaveBeenCalledTimes(2)
  })

  it('switches groups and periods without letting stale results overwrite the active panel', async () => {
    let finish!: (data: unknown) => void
    let fail!: (error: Error) => void
    getModelStats.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
      .mockResolvedValueOnce({ models: [{ ...sample, model: 'current' }] })
    const wrapper = panel()
    await wrapper.setProps({ groupId: 44 })
    await wrapper.setProps({ hours: 1 })
    await flushPromises()
    expect(getModelStats).toHaveBeenLastCalledWith(expect.objectContaining({ group_id: 44, start_time: '2026-12-26T04:30:12.123Z' }))
    finish({ models: [sample] })
    fail(new Error('old error'))
    await flushPromises()
    expect(wrapper.get('[data-testid="history-row"]').text()).toContain('current')
    expect(wrapper.text()).not.toContain('request-alias')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })

  it.each([{ groupId: 0 }, { groupId: -1 }, { groupId: 1.5 }, { hours: 0 }, { hours: 169 }])('never sends an unscoped request for %o', async invalid => {
    const wrapper = panel(invalid)
    await flushPromises()
    expect(getModelStats).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="history-row"]').exists()).toBe(false)
  })

  it('clears stale rows and distinguishes failed, malformed, empty and unverified history on refresh', async () => {
    const wrapper = panel({}, 'en')
    await flushPromises()
    getModelStats.mockRejectedValueOnce(new Error('private server detail'))
      .mockResolvedValueOnce({ models: [{ ...sample, cache_read_tokens: null }] })
      .mockResolvedValueOnce({ models: [] })
      .mockResolvedValueOnce({ models: [sample], usage_coverage: { excluded: [{}] } })
    const refresh = async () => {
      await wrapper.get('[data-testid="history-refresh"]').trigger('click')
      await flushPromises()
    }
    for (let i = 0; i < 2; i++) {
      await refresh()
      expect(wrapper.get('[role="alert"]').text()).toContain(en.failed)
      expect(wrapper.text()).not.toContain('private server detail')
      expect(wrapper.find('[data-testid="history-row"]').exists()).toBe(false)
    }
    await refresh()
    expect(wrapper.text()).toContain(en.empty)
    expect(wrapper.find('[data-testid="history-row"]').exists()).toBe(false)
    await refresh()
    expect(wrapper.text()).toContain(en.unverified)
    expect(wrapper.find('[data-testid="history-row"]').exists()).toBe(true)
    expect(wrapper.emitted('select')).toBeUndefined()
  })

  it('accepts a manual example during an outage without changing stored history or reloading on model edits', async () => {
    getModelStats.mockRejectedValueOnce(new Error('offline'))
    const wrapper = panel()
    await flushPromises()
    await wrapper.get('[data-testid="history-manual"]').trigger('click')
    const field = (name: string) => wrapper.get('input[name="' + name + '"]')
    const apply = wrapper.get('[data-testid="manual-apply"]')
    expect((field('model').element as HTMLInputElement).value).toBe('manual-model')
    expect(apply.attributes('disabled')).toBeDefined()
    await field('model').setValue('  custom  ')
    await field('input').setValue('1000')
    await field('write').setValue('150')
    await field('requests').setValue('4')
    await apply.trigger('click')
    expect(wrapper.emitted('select')).toEqual([[{
      model: 'custom', source: 'manual', requests: 4, usage: { input: 1000, read: 0, write: 150, output: 0 }
    }]])
    await field('write').setValue('500')
    expect(wrapper.emitted('select')?.[0][0]).toMatchObject({ usage: { write: 150 } })
    await wrapper.setProps({ model: 'other' })
    expect(getModelStats).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ groupId: 45 })
    await wrapper.get('[data-testid="history-manual"]').trigger('click')
    expect((field('input').element as HTMLInputElement).value).toBe('')
    expect((field('model').element as HTMLInputElement).value).toBe('other')
  })

  it('disallows negative, fractional and unsafe token counts, missing models and nonpositive request counts', async () => {
    const wrapper = panel()
    await wrapper.get('[data-testid="history-manual"]').trigger('click')
    const input = wrapper.get('input[name="input"]')
    const apply = wrapper.get('[data-testid="manual-apply"]')
    await wrapper.get('input[name="read"]').setValue('7')
    for (const invalid of ['-2', '1.5', '1e3', '9007199254740992']) {
      await input.setValue(invalid)
      expect(apply.attributes('disabled')).toBeDefined()
      await input.trigger('keydown.enter')
    }
    await input.setValue('10')
    await wrapper.get('input[name="requests"]').setValue('0')
    expect(apply.attributes('disabled')).toBeDefined()
    await wrapper.get('input[name="requests"]').setValue('1')
    await wrapper.get('input[name="model"]').setValue('   ')
    expect(apply.attributes('disabled')).toBeDefined()
    expect(wrapper.emitted('select')).toBeUndefined()
  })
})
