import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))
enableAutoUnmount(afterEach)


import OpsAlertRulesCard from '../OpsAlertRulesCard.vue'
import { ref } from 'vue'
const { getGroups, listAlertRules, createAlertRule, updateAlertRule } = vi.hoisted(() => ({
  getGroups: vi.fn().mockResolvedValue([]), listAlertRules: vi.fn().mockResolvedValue([]),
  createAlertRule: vi.fn(), updateAlertRule: vi.fn()
}))
vi.mock('@vueuse/core', () => ({ useMediaQuery: () => ref(true) }))
vi.mock('@/api', () => ({ adminAPI: { groups: { getAll: getGroups } } }))
vi.mock('@/api/admin/ops', () => ({ opsAPI: { listAlertRules, createAlertRule, updateAlertRule } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))

async function openRule(edit = false) {
  const wrapper = shallowMount(OpsAlertRulesCard, {
    global: { stubs: { GroupLoadStatus: false, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } } },
  })
  await flushPromises()
  await wrapper.findAll('button').find(b => b.text().includes(edit ? 'common.edit' : 'admin.ops.alertRules.create'))!.trigger('click')
  await wrapper.find('input[type="text"]').setValue('Error rate')
  return wrapper
}
describe('alert rule group directory', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    getGroups.mockReset().mockResolvedValue([]).mockRejectedValueOnce(new Error('offline'))
    return () => error.mockRestore()
  })

  it('keeps the existing group and pending changes through retry and save', async () => {
    listAlertRules.mockResolvedValueOnce([{
      id: 8, name: 'Existing', metric_type: 'group_available_ratio', filters: { group_id: 21 },
      operator: '<', threshold: 1, window_minutes: 1, sustained_minutes: 2, cooldown_minutes: 10
    }])
    getGroups.mockResolvedValueOnce([{ id: 21, name: 'Gemini group' }])
    const wrapper = await openRule(true)
    expect(wrapper.text()).toContain('common.groupLoadFailed')
    expect(wrapper.text()).toContain('#21')
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    const selector = wrapper.findAllComponents({ name: 'Select' }).find(select => select.props('modelValue') === 21)!
    expect(selector.props('options')).toEqual([{ value: 21, label: 'Gemini group' }])
    expect(listAlertRules).toHaveBeenCalledTimes(1)
    await wrapper.findAll('button').find(b => b.text() === 'common.save')!.trigger('click')
    await flushPromises()
    expect(updateAlertRule).toHaveBeenCalledWith(8, expect.objectContaining({ name: 'Error rate', filters: { group_id: 21 } }))
  })

  it('allows saving an unscoped system rule while group loading is unavailable', async () => {
    const wrapper = await openRule()
    expect(wrapper.text()).toContain('common.groupLoadFailed')
    await wrapper.findAll('button').find(b => b.text() === 'common.save')!.trigger('click')
    await flushPromises()
    expect(createAlertRule).toHaveBeenCalledWith(expect.objectContaining({ name: 'Error rate', metric_type: 'error_rate' }))
    expect(createAlertRule.mock.calls[0][0].filters).toBeUndefined()
  })
})

describe('alert rule integer durations', () => {
  beforeEach(() => { vi.clearAllMocks() })
  it.each(['1.5', '0.5'])('rejects fractional duration %s before submitting', async value => {
    const wrapper = await openRule()
    const input = wrapper.find(value === '1.5' ? 'input[min="1"][max="1440"]' : 'input[min="0"][max="1440"]')
    await input.setValue(value)
    const save = wrapper.findAll('button').find(b => b.text() === 'common.save')!
    expect(wrapper.text()).toContain(value === '1.5' ? 'admin.ops.alertRules.validation.sustainedRange' : 'admin.ops.alertRules.validation.cooldownRange')
    await save.trigger('click')
    expect(createAlertRule).not.toHaveBeenCalled()
  })
  it('allows whole-minute boundaries and a fractional metric threshold', async () => {
    const wrapper = await openRule()
    await wrapper.get('input[min="1"][max="1440"]').setValue('1440')
    await wrapper.get('input[min="0"][max="1440"]').setValue('0')
    await wrapper.get('input[type="number"]:not([min])').setValue('1.25')
    const save = wrapper.findAll('button').find(b => b.text() === 'common.save')!
    expect(save.attributes('disabled')).toBeUndefined()
    await save.trigger('click')
    await flushPromises()
    expect(createAlertRule).toHaveBeenCalledWith(expect.objectContaining({ sustained_minutes: 1440, cooldown_minutes: 0, threshold: 1.25 }))
  })
})
