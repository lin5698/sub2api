import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import RedeemView from '../RedeemView.vue'

const { listRedeemCodes, batchUpdateRedeemCodes, generate, getAllGroups, showSuccess, showError, showInfo } =
  vi.hoisted(() => ({
    listRedeemCodes: vi.fn(),
    batchUpdateRedeemCodes: vi.fn(),
    generate: vi.fn(),
    getAllGroups: vi.fn(),
    showSuccess: vi.fn(),
    showError: vi.fn(),
    showInfo: vi.fn()
  }))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    redeem: {
      list: listRedeemCodes,
      generate,
      delete: vi.fn(),
      batchDelete: vi.fn(),
      batchUpdate: batchUpdateRedeemCodes,
      exportCodes: vi.fn()
    },
    groups: {
      getAll: getAllGroups
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showSuccess,
    showError,
    showInfo
  })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard: vi.fn()
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

const DataTableStub = {
  props: ['columns', 'data'],
  template: `
    <table>
      <thead>
        <tr>
          <th v-for="column in columns" :key="column.key">
            <slot :name="'header-' + column.key" :column="column">{{ column.label }}</slot>
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in data" :key="row.id">
          <td v-for="column in columns" :key="column.key">
            <slot :name="'cell-' + column.key" :row="row" :value="row[column.key]">
              {{ row[column.key] }}
            </slot>
          </td>
        </tr>
      </tbody>
    </table>
  `
}

const SelectStub = {
  props: ['modelValue', 'options'],
  emits: ['update:modelValue', 'change'],
  setup(props: { options: Array<{ value: unknown; label: string }> }, { emit }: { emit: (event: string, ...args: unknown[]) => void }) {
    const onChange = (event: Event) => {
      const raw = (event.target as HTMLSelectElement).value
      const option = props.options.find((item) => String(item.value ?? '') === raw)
      const value = option ? option.value : raw
      emit('update:modelValue', value)
      emit('change', value, option ?? null)
    }
    return { onChange }
  },
  template: `
    <select v-bind="$attrs" :value="modelValue ?? ''" @change="onChange">
      <option v-for="option in options" :key="String(option.value ?? '')" :value="option.value ?? ''">
        {{ option.label }}
      </option>
    </select>
  `
}

describe('admin RedeemView batch update', () => {
  beforeEach(() => {
    localStorage.clear()
    document.body.innerHTML = ''

    listRedeemCodes.mockReset()
    batchUpdateRedeemCodes.mockReset()
    generate.mockReset().mockResolvedValue([])
    getAllGroups.mockReset()
    showSuccess.mockReset()
    showError.mockReset()
    showInfo.mockReset()

    listRedeemCodes.mockResolvedValue({
      items: [
        {
          id: 1,
          code: 'CODE-1',
          type: 'balance',
          value: 10,
          status: 'unused',
          used_by: null,
          used_at: null,
          created_at: '2026-01-01T00:00:00Z',
          expires_at: null
        },
        {
          id: 2,
          code: 'CODE-2',
          type: 'balance',
          value: 20,
          status: 'unused',
          used_by: null,
          used_at: null,
          created_at: '2026-01-01T00:00:00Z',
          expires_at: null
        }
      ],
      total: 2,
      page: 1,
      page_size: 20,
      pages: 1
    })
    batchUpdateRedeemCodes.mockResolvedValue({ updated: 1, message: 'ok' })
    getAllGroups.mockResolvedValue([])
  })

  async function mountView() {
    const wrapper = mount(RedeemView, {
      attachTo: document.body,
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          Select: SelectStub,
          GroupBadge: true,
          GroupOptionItem: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()
    return wrapper
  }

  async function openBatch() {
    const wrapper = await mountView()
    await wrapper.findAll('[data-test="select-code"]')[0].setValue(true)
    await wrapper.get('[data-test="batch-update-open"]').trigger('click')
    await flushPromises()
    return wrapper
  }

  it('submits only checked fields for selected redeem codes even if groups failed', async () => {
    getAllGroups.mockRejectedValueOnce(new Error('offline'))
    const wrapper = await openBatch()
    const form = () => wrapper.get('[data-test="batch-update-form"]')
    expect(form().text()).toContain('common.groupLoadFailed')
    expect(form().findAll('input[type="checkbox"]').at(-1)!.attributes('disabled')).toBeDefined()

    await wrapper.get('[data-test="batch-field-status"]').setValue(true)
    await wrapper.get('[data-test="batch-status-select"]').setValue('disabled')
    await wrapper.get('[data-test="batch-field-notes"]').setValue(true)
    await wrapper.get('[data-test="batch-notes-input"]').setValue('maintenance')
    await wrapper.get('[data-test="batch-update-form"]').trigger('submit')
    await flushPromises()

    expect(batchUpdateRedeemCodes).toHaveBeenCalledWith([1], {
      status: 'disabled',
      notes: 'maintenance'
    })
    expect(showSuccess).toHaveBeenCalledWith('admin.redeem.batchUpdateSuccess')
    wrapper.unmount()
  })

  it('retries without losing notes and never defaults an enabled group edit to clearing', async () => {
    getAllGroups.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce([
      { id: 7, name: 'Premium', subscription_type: 'subscription', status: 'active' },
      { id: 9, name: 'Standard', subscription_type: 'standard', status: 'active' }
    ])
    const wrapper = await openBatch()
    const form = () => wrapper.get('[data-test="batch-update-form"]')
    await form().get('[data-test="batch-field-notes"]').setValue(true)
    await form().get('[data-test="batch-notes-input"]').setValue('keep')
    await form().findAll('button').find(btn => btn.text() === 'common.retry')!.trigger('click')
    await flushPromises()
    await form().findAll('input[type="checkbox"]').at(-1)!.setValue(true)
    expect(form().get('select').text()).toContain('Premium')
    expect(form().get('select').text()).not.toContain('Standard')
    expect(form().get('[type="submit"]').attributes('disabled')).toBeDefined()
    await form().trigger('submit')
    expect(batchUpdateRedeemCodes).not.toHaveBeenCalled()
    await form().get('select').setValue('7')
    await form().trigger('submit')
    expect(batchUpdateRedeemCodes).toHaveBeenCalledWith([1], { notes: 'keep', group_id: 7 })
    wrapper.unmount()
  })

  it('clears a binding only after the clear option is selected explicitly', async () => {
    const wrapper = await openBatch()
    const form = () => wrapper.get('[data-test="batch-update-form"]')
    await form().findAll('input[type="checkbox"]').at(-1)!.setValue(true)
    await form().trigger('submit')
    expect(batchUpdateRedeemCodes).not.toHaveBeenCalled()
    const clear = form().findAll('option').find(option => option.text() === 'admin.redeem.clearGroup')!
    await form().get('select').setValue((clear.element as HTMLOptionElement).value)
    await form().trigger('submit')
    expect(batchUpdateRedeemCodes).toHaveBeenCalledWith([1], { group_id: null })
    wrapper.unmount()
  })

  it('blocks only subscription generation on failure and retains the validity period on retry', async () => {
    getAllGroups.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce([
      { id: 7, name: 'Premium', subscription_type: 'subscription', status: 'active' }
    ])
    const wrapper = await mountView()
    await wrapper.findAll('button').find(btn => btn.text() === 'admin.redeem.generateCodes')!.trigger('click')
    const form = () => wrapper.get('form')
    expect(form().get('[type="submit"]').attributes('disabled')).toBeUndefined()
    await form().get('select').setValue('subscription')
    await form().get('input[max="36500"]').setValue(45)
    expect(form().text()).toContain('common.groupLoadFailed')
    expect(form().get('[type="submit"]').attributes('disabled')).toBeDefined()
    await form().trigger('submit')
    expect(generate).not.toHaveBeenCalled()
    await form().findAll('button').find(btn => btn.text() === 'common.retry')!.trigger('click')
    await flushPromises()
    await form().findAll('select')[1].setValue('7')
    await form().trigger('submit')
    expect(generate).toHaveBeenCalledWith(1, 'subscription', 10, 7, 45, undefined)
    wrapper.unmount()
  })
})
