import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import TLSFingerprintProfilesModal from '../TLSFingerprintProfilesModal.vue'

const mocks = vi.hoisted(() => ({ list: vi.fn(), update: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin', () => ({
  adminAPI: { tlsFingerprintProfiles: { list: mocks.list, create: vi.fn(), update: mocks.update } }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: mocks.showError, showSuccess: mocks.showSuccess }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
})

it('clearing a profile description on edit sends empty string', async () => {
  mocks.list.mockResolvedValue([{
    id: 9,
    name: 'Chrome',
    description: 'Old description',
    enable_grease: true,
    cipher_suites: [4865],
    curves: [29],
    point_formats: [0],
    signature_algorithms: [1027],
    alpn_protocols: ['h2'],
    supported_versions: [772],
    key_share_groups: [29],
    psk_modes: [1],
    extensions: [0],
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z'
  }])
  const wrapper = mount(TLSFingerprintProfilesModal, {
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
  await wrapper.get('input[placeholder="admin.tlsFingerprintProfiles.form.descriptionPlaceholder"]').setValue('')
  await wrapper.get('form').trigger('submit')
  await flushPromises()

  expect(mocks.update).toHaveBeenCalledOnce()
  expect(mocks.update.mock.calls[0][1]).toHaveProperty('description', '')
})
