import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AnnouncementsView from '../AnnouncementsView.vue'

const { getAll, list, update } = vi.hoisted(() => ({ getAll: vi.fn(), list: vi.fn(), update: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: { getAll }, announcements: { list, update } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ isSimpleMode: false }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))

const mountView = () => mount(AnnouncementsView, {
  global: {
    stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /></div>' },
      DataTable: { props: ['data'], template: '<div><slot v-for="row in data" name="cell-actions" :row="row" /></div>' },
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
      Icon: true, Select: true, GroupBadge: true, Pagination: true, ConfirmDialog: true,
      AnnouncementReadStatusDialog: true, AnnouncementPopup: true
    }
  }
})

enableAutoUnmount(afterEach)
afterEach(() => vi.restoreAllMocks())
beforeEach(() => {
  getAll.mockReset().mockResolvedValue([
    { id: 8, name: 'Subscription', subscription_type: 'subscription' },
    { id: 9, name: 'Standard', subscription_type: 'standard' }
  ])
  list.mockReset().mockResolvedValue({
    items: [{ id: 4, title: 'News', content: 'Text', status: 'draft', notify_mode: 'silent',
      targeting: { any_of: [{ all_of: [{ type: 'subscription', operator: 'in', group_ids: [8] }] }] } }],
    total: 1, page: 1, pages: 1, page_size: 20
  })
  update.mockReset().mockResolvedValue({})
})

describe('admin announcement subscription groups', () => {
  it('renders the list and lets admins edit text before subscription groups arrive', async () => {
    let finish!: (groups: unknown[]) => void
    getAll.mockReturnValueOnce(new Promise((resolve) => { finish = resolve }))
    const wrapper = mountView()
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(1)
    await wrapper.get('button[title="common.edit"]').trigger('click')
    expect(wrapper.get('[role="status"]').text()).toContain('common.loading')
    expect(wrapper.text()).not.toContain('common.noGroupsAvailable')
    await wrapper.get('textarea').setValue('Draft')
    finish([])
    await flushPromises()
    expect(wrapper.text()).toContain('common.noGroupsAvailable')
    expect(wrapper.get('textarea').element.value).toBe('Draft')
  })

  it('retries from the subscription selector, keeping the draft and the original targeting', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    getAll.mockRejectedValueOnce(new Error('offline'))
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('button[title="common.edit"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('common.noGroupsAvailable')
    expect(wrapper.get('[role="alert"]').text()).toContain('common.groupLoadFailed')
    await wrapper.get('textarea').setValue('Edited')
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(1)
    expect(getAll).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[type="checkbox"][value="8"]').element.checked).toBe(true)
    expect(wrapper.find('input[type="checkbox"][value="9"]').exists()).toBe(false)
    await wrapper.get('#announcement-form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(4, { content: 'Edited' })
  })
})
