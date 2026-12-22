import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import ErrorPassthroughRulesModal from '../ErrorPassthroughRulesModal.vue'

const mocks = vi.hoisted(() => ({ list: vi.fn(), update: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin', () => ({
  adminAPI: { errorPassthrough: { list: mocks.list, create: vi.fn(), update: mocks.update } }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: mocks.showError, showSuccess: mocks.showSuccess }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
})

it('clearing a rule description on edit sends empty string', async () => {
  mocks.list.mockResolvedValue([{
    id: 7,
    name: 'Rule',
    enabled: true,
    priority: 1,
    error_codes: [429],
    keywords: [],
    platforms: [],
    match_mode: 'any',
    passthrough_code: true,
    response_code: null,
    passthrough_body: true,
    custom_message: null,
    skip_monitoring: false,
    description: 'Old description'
  }])
  const wrapper = mount(ErrorPassthroughRulesModal, {
    props: { show: false },
    global: {
      stubs: {
        BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' },
        ConfirmDialog: true,
        Icon: true
      }
    }
  })
  await wrapper.setProps({ show: true })
  await flushPromises()

  await wrapper.get('button[title="common.edit"]').trigger('click')
  await wrapper.get('input[placeholder="admin.errorPassthrough.form.descriptionPlaceholder"]').setValue('  ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(mocks.update).toHaveBeenCalledOnce()
  expect(mocks.update.mock.calls[0][1]).toHaveProperty('description', '')
})
