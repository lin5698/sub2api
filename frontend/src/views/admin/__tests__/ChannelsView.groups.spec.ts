import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import ChannelsView from '@/views/admin/ChannelsView.vue'

const { listChannels, createChannel, updateChannel, getGroups, showError } = vi.hoisted(() => ({
  listChannels: vi.fn(),
  createChannel: vi.fn(),
  updateChannel: vi.fn(),
  getGroups: vi.fn(),
  showError: vi.fn()
}))
vi.mock('@/api/admin', () => ({
  adminAPI: {
    channels: { list: listChannels, create: createChannel, update: updateChannel },
    groups: { getAll: getGroups, getAllIncludingInactive: getGroups },
    settings: { getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false }) }
  }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string, params?: { ids?: string }) => params?.ids ? key + params.ids : key })
}))

function mountView() {
  return mount(ChannelsView, {
    global: {
      stubs: {
        AppLayout: defineComponent({ template: '<main><slot /></main>' }),
        TablePageLayout: defineComponent({
          template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>'
        }),
        BaseDialog: {
          props: ['show'],
          template: '<section v-if="show"><slot /><slot name="footer" /></section>'
        },
        DataTable: {
          inheritAttrs: false,
          props: ['data'],
          template: '<div v-for="row in data" :key="row.id"><slot name="cell-actions" :row="row" /></div>'
        },
        Pagination: true,
        ConfirmDialog: true,
        EmptyState: true,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        Toggle: true,
        PricingEntryCard: {
          name: 'PricingEntryCard',
          props: ['entry'],
          template: '<div class="pricing-entry">{{ entry.models.join(", ") }}</div>'
        }
      }
    }
  })
}

const gemini = { id: 11, name: 'Gemini pool', status: 'active', platform: 'gemini' }
const channel = { id: 1, name: 'Relay', group_ids: [11], status: 'active' }
type View = ReturnType<typeof mountView>

async function click(view: View, key: string) {
  await view.findAll('button').find(btn => btn.text() === key)!.trigger('click')
  await flushPromises()
}

async function openGemini(view: View) {
  const label = view.findAll('label').find(label => label.text() === 'admin.groups.platforms.gemini')!
  await label.get('input').setValue(true)
  await click(view, 'admin.groups.platforms.gemini')
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  listChannels.mockResolvedValue({ items: [], total: 0 })
  getGroups.mockResolvedValue([gemini])
})

it('retries a failed group load without discarding new channel pricing or offering inactive groups', async () => {
  getGroups.mockRejectedValue(new Error('offline'))
  const view = mountView()
  await flushPromises()
  await click(view, 'admin.channels.createChannel')
  await view.get('#channel-form input[required]').setValue('Draft')
  await openGemini(view)
  expect(view.get('[role="alert"]').text()).toContain('common.groupLoadFailed')
  expect(view.text()).not.toContain('admin.channels.form.noGroupsAvailable')
  expect(view.get('[form="channel-form"]').attributes('disabled')).toBeDefined()
  await view.get('#channel-form').trigger('submit')
  expect(createChannel).not.toHaveBeenCalled()
  const addButtons = view.findAll('button').filter(btn => btn.text() === '+ common.add')
  await addButtons[1].trigger('click')
  const card = view.findComponent({ name: 'PricingEntryCard' })
  card.vm.$emit('update', { ...card.props('entry'), models: ['gemini-draft'], input_price: 2 })
  getGroups.mockResolvedValue([gemini, { ...gemini, id: 12, status: 'inactive', name: 'Disabled pool' },
    { ...gemini, id: 13, platform: 'openai', name: 'Other pool' }])
  await click(view, 'common.retry')
  expect(view.find('[role="alert"]').exists()).toBe(false)
  expect(view.text()).not.toContain('Disabled pool')
  expect(view.text()).not.toContain('Other pool')
  expect(view.get('.pricing-entry').text()).toBe('gemini-draft')
  await view.findAll('label').find(el => el.text().includes(gemini.name))!.get('input').setValue(true)
  await view.get('#channel-form').trigger('submit')
  await flushPromises()
  expect(createChannel).toHaveBeenCalledWith(expect.objectContaining({
    name: 'Draft', group_ids: [11], model_pricing: [expect.objectContaining({ models: ['gemini-draft'] })]
  }))
  view.unmount()
})

it('prevents editing until all bound groups can be restored and saves their IDs on retry', async () => {
  listChannels.mockResolvedValue({ items: [{ ...channel, group_ids: [11, 12] }], total: 1 })
  getGroups.mockRejectedValue(new Error('offline'))
  const view = mountView()
  await flushPromises()
  await click(view, 'common.edit')
  expect(view.get('[role="alert"]').text()).toContain('common.groupLoadFailed')
  getGroups.mockResolvedValue([gemini])
  await click(view, 'common.retry')
  expect(view.get('[role="alert"]').text()).toContain('admin.channels.form.boundGroupsUnavailable#12')
  expect(view.get('[form="channel-form"]').attributes('disabled')).toBeDefined()
  expect(updateChannel).not.toHaveBeenCalled()
  getGroups.mockResolvedValue([gemini, { ...gemini, id: 12, name: 'Second pool' }])
  await click(view, 'common.retry')
  await view.get('#channel-form').trigger('submit')
  await flushPromises()
  expect(updateChannel).toHaveBeenCalledWith(1, expect.objectContaining({ group_ids: [11, 12] }))
  view.unmount()
})

it('preserves previously bound disabled groups without offering unrelated disabled groups', async () => {
  listChannels.mockResolvedValue({ items: [channel], total: 1 })
  getGroups.mockResolvedValue([
    { ...gemini, status: 'inactive' },
    { ...gemini, id: 12, name: 'Unavailable', status: 'inactive' },
    { ...gemini, id: 13, name: 'Active' }
  ])
  const view = mountView()
  await flushPromises()
  await click(view, 'common.edit')
  await click(view, 'admin.groups.platforms.gemini')
  const saved = view.findAll('label').find(label => label.text().includes(gemini.name))!
  expect(saved.text()).toContain('common.inactive')
  expect((saved.get('input').element as HTMLInputElement).checked).toBe(true)
  expect(view.text()).not.toContain('Unavailable')
  await view.get('#channel-form').trigger('submit')
  await flushPromises()
  expect(updateChannel).toHaveBeenCalledWith(1, expect.objectContaining({ group_ids: [11] }))
  view.unmount()
})

it('initializes edits from the fresh channel instead of overwriting newer bindings with the list row', async () => {
  listChannels.mockResolvedValueOnce({ items: [channel], total: 1 })
    .mockResolvedValue({ items: [{ ...channel, name: 'New name', group_ids: [11, 12] }], total: 1 })
  getGroups.mockResolvedValue([gemini, { ...gemini, id: 12, name: 'Pool added later' }])
  const view = mountView()
  await flushPromises()
  await click(view, 'common.edit')
  await view.get('#channel-form').trigger('submit')
  await flushPromises()
  expect(updateChannel).toHaveBeenCalledWith(1, expect.objectContaining({ name: 'New name', group_ids: [11, 12] }))
  view.unmount()
})

it('offers a basic-only update for unavailable historical IDs without replacing pricing or bindings', async () => {
  listChannels.mockResolvedValue({ items: [{ ...channel, group_ids: [12], model_pricing: [{ platform: 'gemini', models: ['gemini-test'] }] }], total: 1 })
  const view = mountView()
  await flushPromises()
  await click(view, 'common.edit')
  expect(view.get('[role="alert"]').text()).toContain('#12')
  expect(view.get('[form="channel-form"]').attributes('disabled')).toBeDefined()
  await click(view, 'admin.channels.form.editBasicsOnly')
  expect(view.find('[data-testid="channel-expose-response-model"]').exists()).toBe(false)
  expect(view.find('.pricing-entry').exists()).toBe(false)
  await view.get('#channel-form input[required]').setValue('Renamed')
  await view.get('#channel-form').trigger('submit')
  await flushPromises()
  expect(updateChannel).toHaveBeenCalledWith(1, { name: 'Renamed', description: '', status: 'active' })
  view.unmount()
})

it('never turns a removed channel or conflicting binding into a new or editable channel', async () => {
  listChannels.mockResolvedValueOnce({ items: [channel], total: 1 }).mockResolvedValueOnce({ items: [], total: 0 })
    .mockResolvedValue({ items: [channel, { ...channel, id: 2 }], total: 2 })
  const view = mountView()
  await flushPromises()
  await click(view, 'common.edit')
  expect(view.get('[role="alert"]').text()).toContain('admin.pricing.missing.channelNotFound')
  await click(view, 'common.retry')
  expect(view.get('[role="alert"]').text()).toContain('#11')
  expect(view.text()).not.toContain('admin.channels.form.editBasicsOnly')
  expect(view.get('[form="channel-form"]').attributes('disabled')).toBeDefined()
  expect(createChannel).not.toHaveBeenCalled()
  expect(updateChannel).not.toHaveBeenCalled()
  view.unmount()
})

it('fails closed on missing occupancy data and disables groups occupied on later pages', async () => {
  const view = mountView()
  await flushPromises()
  listChannels.mockRejectedValueOnce(new Error('offline'))
  await click(view, 'admin.channels.createChannel')
  await openGemini(view)
  expect(view.get('[role="alert"]').text()).toContain('admin.channels.form.groupConflictLoadFailed')
  expect(view.text()).not.toContain(gemini.name)
  listChannels.mockResolvedValueOnce({ items: [channel], total: 2 }).mockResolvedValueOnce({ items: [], total: 2 })
  await click(view, 'common.retry')
  expect(view.get('[role="alert"]').text()).toContain('admin.channels.form.groupConflictLoadFailed')
  expect(view.get('[form="channel-form"]').attributes('disabled')).toBeDefined()
  listChannels.mockResolvedValueOnce({ items: [{ ...channel, id: 2, group_ids: [] }], total: 2 })
    .mockResolvedValueOnce({ items: [channel], total: 2 })
  await click(view, 'common.retry')
  const occupied = view.findAll('label').find(el => el.text().includes(gemini.name))!
  expect(occupied.get('input').attributes('disabled')).toBeDefined()
  view.unmount()
})

it('shows an empty state only on successful loading and ignores a closed dialog’s response', async () => {
  const view = mountView()
  await flushPromises()
  let finish!: (groups: typeof gemini[]) => void
  getGroups.mockReturnValueOnce(new Promise(resolve => { finish = resolve })).mockResolvedValue([])
  await click(view, 'admin.channels.createChannel')
  await click(view, 'common.cancel')
  await click(view, 'admin.channels.createChannel')
  await openGemini(view)
  finish([gemini])
  await flushPromises()
  expect(view.text()).toContain('admin.channels.form.noGroupsAvailable')
  expect(view.text()).not.toContain(gemini.name)
  expect(view.find('[role="alert"]').exists()).toBe(false)
  view.unmount()
})
