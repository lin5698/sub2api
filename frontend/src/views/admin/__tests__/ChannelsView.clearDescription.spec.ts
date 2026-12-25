import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import type { Channel, UpdateChannelRequest } from '@/api/admin/channels'
import ChannelsView from '@/views/admin/ChannelsView.vue'

const { listChannels, updateChannel, getGroups, showError } = vi.hoisted(() => ({
  listChannels: vi.fn(),
  updateChannel: vi.fn(),
  getGroups: vi.fn(),
  showError: vi.fn()
}))
vi.mock('@/api/admin', () => ({
  adminAPI: {
    channels: { list: listChannels, create: vi.fn(), update: updateChannel },
    groups: { getAll: getGroups, getAllIncludingInactive: getGroups },
    settings: { getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false }) }
  }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError }) }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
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
          props: ['data'],
          template: '<div v-for="row in data" :key="row.id"><slot name="cell-actions" :row="row" /></div>'
        },
        Pagination: true,
        ConfirmDialog: true,
        EmptyState: true,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        PricingEntryCard: true
      }
    }
  })
}

const channel: Channel = {
  id: 1,
  name: 'Relay',
  description: 'Old description',
  status: 'active',
  billing_model_source: 'channel_mapped',
  restrict_models: false,
  features_config: {},
  group_ids: [11],
  model_pricing: [],
  model_mapping: {},
  apply_pricing_to_account_stats: false,
  account_stats_pricing_rules: [],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z'
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  listChannels.mockResolvedValue({ items: [channel], total: 1 })
  getGroups.mockResolvedValue([{ id: 11, name: 'Anthropic group', platform: 'anthropic', rate_multiplier: 1 }])
  updateChannel.mockImplementation(async (_id: number, request: UpdateChannelRequest) => ({ ...channel, ...request }))
})

it('sends empty description when channel description is cleared', async () => {
  const wrapper = mountView()
  await flushPromises()
  const edit = wrapper.findAll('button').find(button => button.text() === 'common.edit')
  expect(edit).toBeDefined()
  await edit!.trigger('click')
  await flushPromises()
  await wrapper.get('textarea[placeholder="admin.channels.form.descriptionPlaceholder"]').setValue('')
  await wrapper.get('#channel-form').trigger('submit')
  await flushPromises()

  expect(showError).not.toHaveBeenCalled()
  expect(updateChannel).toHaveBeenCalledOnce()
  expect(updateChannel.mock.calls[0][1]).toHaveProperty('description', '')
  wrapper.unmount()
})
