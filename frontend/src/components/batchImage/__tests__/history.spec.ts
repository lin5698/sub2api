import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { ref } from 'vue'
import BatchImageGuideView from '@/views/user/BatchImageGuideView.vue'
import SearchInput from '@/components/common/SearchInput.vue'
import { BatchRecoveryError, readHistoryPage } from '../recovery'

const api = vi.hoisted(() => ({
  list: vi.fn(), getBatchImageJob: vi.fn(), listBatchImageJobs: vi.fn(), listBatchImageModels: vi.fn(),
  listBatchImageItems: vi.fn(), showError: vi.fn(),
}))
vi.mock('@/api', () => ({ keysAPI: { list: api.list } }))
vi.mock('@/api/keys', () => ({ keysAPI: { list: api.list } }))
vi.mock('@/api/batchImage', () => api)
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: null }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: api.showError, fetchPublicSettings: vi.fn() }) }))
vi.mock('@/components/portal/usePortalModels', () => ({ usePortalModels: () => ({ models: ref([]), failed: ref(false) }) }))
vi.mock('@/components/portal/CreativeCanvas.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('vue-i18n', async (original) => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key, locale: ref('en') }),
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/components/layout/TablePageLayout.vue', () => ({ default: { template: '<div><slot name="filters"/><slot name="table"/></div>' } }))
vi.mock('@/components/common/DataTable.vue', () => ({ default: {
  inheritAttrs: false, props: ['data'], template: '<div v-for="row in data" :key="row.id" :data-row="row.id" :data-key="row.api_key_id"><slot name="cell-id" :row="row"/><slot name="cell-counts" :row="row"/></div>',
} }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { template: '<div />' } }))

const key = (id: number) => ({ id, key: 'fixture-' + id, name: 'Key ' + id, status: 'active', group_id: id,
  group: { id, platform: 'gemini', allow_batch_image_generation: true } })
const root = { id: 'main', task_name: 'Sunset', status: 'completed', model: 'sample', item_count: 2, fail_count: 2, success_count: 0, created_at: 10 }
const child = { ...root, id: 'child', parent_batch_id: root.id, task_name: 'Rose', item_count: 1, success_count: 1, fail_count: 0, created_at: 12 }
const sibling = { ...child, id: 'sibling', task_name: 'Sky', created_at: 11 }
const page = (data: unknown[], has_more = false) => ({ data, has_more })
let wrapper: VueWrapper
async function search(value: string) {
  const input = wrapper.getComponent(SearchInput)
  input.vm.$emit('update:modelValue', value)
  input.vm.$emit('search', value)
  await flushPromises()
}
const rowIds = () => wrapper.findAll('[data-row]').map(row => row.attributes('data-row'))

beforeEach(async () => {
  vi.resetAllMocks()
  api.list.mockResolvedValue({ items: [key(7), key(8)], pages: 1 })
  api.listBatchImageModels.mockResolvedValue(page([]))
  api.listBatchImageJobs.mockResolvedValue(page([]))
  api.getBatchImageJob.mockResolvedValue(root)
  api.listBatchImageItems.mockImplementation(async (_key, id) => page(id === 'main'
    ? ['a', 'b'].map(custom_id => ({ custom_id, status: 'failed', image_count: 0 }))
    : [{ custom_id: id === 'child' ? 'a' : 'b', status: 'succeeded', image_count: 1 }]))
  wrapper = mount(BatchImageGuideView, { global: { stubs: { Icon: true, RouterLink: true, Select: true, 'i18n-t': true, teleport: true } } })
  await flushPromises()
  api.listBatchImageJobs.mockClear()
})
afterEach(() => wrapper.unmount())

describe('filtered batch history', () => {
  it('shows a child-only name match under its expanded parent, counting siblings from the same key', async () => {
    api.listBatchImageJobs.mockImplementation(async (credential, options) => {
      if (credential === 'fixture-8') return page([])
      return options.taskName ? page([child]) : page([child, sibling, root])
    })
    await search('Rose')
    expect(rowIds()).toEqual(['main', 'sibling', 'child'])
    expect(wrapper.get('[data-row="main"]').text()).toContain('2/0')
    expect(wrapper.get('[data-row="child"]').text()).toContain('Rose')
    expect(wrapper.get('[data-row="child"]').attributes('data-key')).toBe('7')
    expect(api.getBatchImageJob).toHaveBeenCalledTimes(1)
    expect(api.getBatchImageJob).toHaveBeenCalledWith('fixture-7', 'main')
    expect(api.listBatchImageJobs).toHaveBeenCalledTimes(3)
    expect(api.listBatchImageJobs).toHaveBeenCalledWith('fixture-7', expect.objectContaining({ from: '10' }))
    await wrapper.get('[title="batchImage.list.collapseChildren"]').trigger('click')
    expect(rowIds()).toEqual(['main'])
    await search('Rose')
    expect(rowIds()).toContain('child')
    await search('')
    expect(rowIds()).toEqual(['main'])
    expect(api.showError).not.toHaveBeenCalled()
  })

  it('does not attach an unrelated key’s orphan to a visible root with the same ID', async () => {
    api.listBatchImageJobs.mockImplementation(async credential => page(credential === 'fixture-7' ? [root] : [child]))
    await search('')
    expect(rowIds()).toEqual(['main'])
    expect(wrapper.find('[title="batchImage.list.expandChildren"]').exists()).toBe(false)
    expect(api.listBatchImageItems).not.toHaveBeenCalled()
    expect(api.getBatchImageJob).not.toHaveBeenCalled()
  })

  it('pages by matching families and looks up only the displayed page, once per missing root', async () => {
    const nextChild = { ...child, id: 'next', parent_batch_id: 'later-page', created_at: 7 }
    api.listBatchImageJobs.mockImplementation(async (credential, options) => {
      if (credential === 'fixture-8') return page([{ ...root, id: 'other-root', created_at: 9 }])
      if (options.status) return page([child, sibling, nextChild], true)
      return page([child, sibling, root])
    })
    const result = await readHistoryPage([key(7), key(8)], 1, 1, { status: 'completed' })
    expect(result.hasMore).toBe(true)
    expect(result.families).toEqual([{ root, children: [child, sibling], expanded: true, key: key(7) }])
    expect(api.getBatchImageJob).toHaveBeenCalledTimes(1)
    expect(api.listBatchImageJobs).toHaveBeenCalledTimes(3)
    expect(api.listBatchImageJobs).not.toHaveBeenCalledWith('fixture-8', expect.objectContaining({ from: expect.anything() }))
  })

  it('ignores a hidden parent on its own key and never falls back to a matching ID on another key', async () => {
    api.listBatchImageJobs.mockImplementation(async credential => page(credential === 'fixture-7' ? [root] : [child]))
    api.getBatchImageJob.mockRejectedValueOnce({ status: 404 })
    await search('Rose')
    expect(api.getBatchImageJob).toHaveBeenCalledWith('fixture-8', 'main')
    expect(rowIds()).toEqual(['main'])
    expect(wrapper.get('[data-row="main"]').attributes('data-key')).toBe('7')
    expect(api.listBatchImageItems).not.toHaveBeenCalled()
    expect(api.showError).not.toHaveBeenCalled()
  })

  it('blocks mismatched or conflicting parent IDs and propagates lookup failures', async () => {
    api.listBatchImageJobs.mockResolvedValue(page([child]))
    api.getBatchImageJob.mockResolvedValueOnce({ ...root, id: 'wrong' })
    await expect(readHistoryPage([key(7)], 1, 20, { taskName: 'Rose' })).rejects.toThrow(BatchRecoveryError)
    api.getBatchImageJob.mockRejectedValueOnce(new Error('Unavailable'))
    await expect(readHistoryPage([key(7)], 1, 20, { taskName: 'Rose' })).rejects.toThrow('Unavailable')
    api.listBatchImageJobs.mockResolvedValue(page([root]))
    await expect(readHistoryPage([key(7), key(8)], 1, 20, {})).rejects.toThrow(BatchRecoveryError)
  })
})
