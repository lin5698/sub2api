import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { ref } from 'vue'
import BatchImageGuideView from '../BatchImageGuideView.vue'
import type { BatchImageJob } from '@/api/batchImage'
import type { BatchIntent } from '@/components/batchImage/recovery'
import type { BatchReceipt, PendingBatch } from '@/components/batchImage/storage'

const disk = vi.hoisted(() => ({
  inputs: new Map<string, BatchIntent>(), pending: new Map<number, PendingBatch>(), receipts: new Map<string, BatchReceipt>(),
  reserve: vi.fn(),
}))
vi.mock('@/components/batchImage/storage', () => ({ batchStorage: () => ({
  pending: async () => [...disk.pending.values()],
  active: async () => [...disk.receipts.values()].filter(receipt => receipt.state === 'active'),
  family: async (id: string) => [...disk.receipts.values()].filter(receipt => receipt.rootId === id).map(row => row.id),
  input: async (id: string) => disk.inputs.get(id),
  original: async (id: string) => disk.inputs.get(disk.receipts.get(id)?.requestId ?? ''),
  reserve: disk.reserve,
  resolvePending: async (entry: PendingBatch, receipt?: BatchReceipt) => {
    disk.pending.delete(entry.keyId)
    if (receipt) disk.receipts.set(receipt.id, receipt)
  },
  finish: async (receipt: BatchReceipt) => disk.receipts.set(receipt.id, { ...receipt, state: 'done' }),
  close: vi.fn(),
}) }))

const api = vi.hoisted(() => ({
  user: { id: 8, balance: 50 },
  list: vi.fn(), listBatchImageJobs: vi.fn(), getBatchImageJob: vi.fn(), listBatchImageItems: vi.fn(),
  listBatchImageModels: vi.fn(), quoteBatchImage: vi.fn(), submitBatchImageJob: vi.fn(),
  getBatchImageItemContent: vi.fn(), showError: vi.fn(), receiveBatchResult: vi.fn(),
}))
vi.mock('@/api/keys', () => ({ keysAPI: { list: api.list } }))
vi.mock('@/api/batchImage', () => api)
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: api.user, refreshUser: vi.fn() }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: api.showError, showSuccess: vi.fn(), fetchPublicSettings: vi.fn() }) }))
vi.mock('@/components/portal/CreativeCanvas.vue', () => ({ default: {
  name: 'CreativeCanvas', emits: ['generate', 'restoreSettings'], methods: { receiveBatchResult: api.receiveBatchResult },
  mounted(this: { $emit: (event: string, value: undefined, first: boolean) => void }) { this.$emit('restoreSettings', undefined, true) },
  template: '<div><slot name="kind"/><slot/></div>',
} }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('vue-i18n', async (original) => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key, locale: ref('en') }),
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/components/layout/TablePageLayout.vue', () => ({ default: { template: '<div><slot name="filters"/><slot name="table"/></div>' } }))
vi.mock('@/components/common/DataTable.vue', () => ({ default: {
  inheritAttrs: false, props: ['data'], template: '<div v-for="row in data" :key="row.id" :data-row="row.id"><slot name="cell-counts" :row="row"/><slot name="cell-actions" :row="row"/></div>',
} }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: {
  props: ['show', 'title'], template: `<section v-if="show" :data-dialog="title"><button class="close" @click="$emit('close')"/><slot/><slot name="footer"/></section>`,
} }))

const model = 'gemini-2.5-flash-image'
const key = { id: 17, key: 'mock-key-only', name: 'Key', status: 'active', group: { id: 84, platform: 'gemini', allow_batch_image_generation: true } }
const reference_images = [{ id: 'ref', type: 'reference', mime_type: 'image/png', data: 'YWJj' }]
const shot = { localId: 'original-shot', custom_id: 'pond', prompt: 'The full prompt', output_count: 4, reference_images }
const root = { id: 'original', task_name: 'Lake', model, provider: 'gemini_api', status: 'completed', item_count: 4, success_count: 2, fail_count: 2, created_at: 20, estimated_cost: 4, hold_amount: 5, actual_cost: 2 } as BatchImageJob
const child = { ...root, id: 'child', parent_batch_id: root.id, item_count: 2, success_count: 1, fail_count: 1, created_at: 21, actual_cost: 1 }
const item = (custom_id: string, success: boolean) => ({ custom_id, status: success ? 'succeeded' : 'failed', image_count: success ? 1 : 0, prompt_preview: 'truncated' })
const originalItems = [item('pond_01', true), item('pond_02', true), item('pond_03', false), item('pond_04', false)]
const childItems = [item('pond_03_retry_abc', true), item('pond_04_retry_abc', false)]
const list = (data: unknown[], has_more = false) => ({ data, has_more })
let wrapper: VueWrapper
let jobs: BatchImageJob[]
async function mountView(canvas = true) {
  wrapper = mount(BatchImageGuideView, { props: { canvas }, global: { stubs: { Icon: true, RouterLink: true, Select: true, SearchInput: true, 'i18n-t': true, teleport: true } } })
  await flushPromises()
  if (canvas) await wrapper.get('select[aria-label="portal.model"]').setValue(model)
}
function start(quote = { price: 1, hold: 1.25 }) {
  wrapper.getComponent({ name: 'CreativeCanvas' }).vm.$emit('generate', [shot], 'Lake', 'original-project', quote)
}
async function submitOriginal() {
  start()
  await flushPromises()
  expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
}
function retryButton() {
  return wrapper.findAll('button').find(button => button.text() === 'batchImage.actions.retryFailedItems')
}
async function confirmAfterReview() {
  await flushPromises()
  const confirm = wrapper.find('[data-testid="batch-confirm"]')
  if (confirm.exists()) await confirm.trigger('click')
  await flushPromises()
}
async function loadChild() {
  jobs = [child, root]
  await wrapper.get('button[title="common.refresh"]').trigger('click')
  await flushPromises()
}

beforeEach(() => {
  vi.resetAllMocks()
  api.user.id = 8
  api.user.balance = 50
  jobs = []
  disk.inputs.clear()
  disk.receipts.clear()
  disk.pending.clear()
  disk.reserve.mockImplementation(async (entry: PendingBatch, intent: BatchIntent) => {
    disk.pending.set(entry.keyId, entry)
    disk.inputs.set(intent.id, structuredClone(intent))
  })
  api.list.mockResolvedValue({ items: [key], pages: 1 })
  api.listBatchImageModels.mockResolvedValue(list([{ id: model }]))
  api.listBatchImageJobs.mockImplementation(async () => list(jobs))
  api.listBatchImageItems.mockImplementation(async (_key, id) => list(id === root.id ? originalItems : childItems))
  api.getBatchImageJob.mockImplementation(async (_key, id) => jobs.find(job => job.id === id))
  api.quoteBatchImage.mockResolvedValue({ price: 1, hold: 1.25 })
  api.submitBatchImageJob.mockImplementation(async (_key, body) => {
    const job = body.parent_batch_id ? { ...child, id: 'next', status: 'queued', success_count: 0, fail_count: 0, item_count: body.items.length } : root
    jobs = [job, ...jobs]
    return job
  })
  api.getBatchImageItemContent.mockResolvedValue(new Blob(['image'], { type: 'image/png' }))
  api.receiveBatchResult.mockResolvedValue(true)
})
afterEach(() => { if (wrapper?.exists()) wrapper.unmount() })

describe('batch generation and recovery', () => {
  it('keeps the copied batch guide on the key-scoped catalog and requires explicit model selection', async () => {
    await mountView(false)
    const guide = wrapper.findAll('button').find(button => button.text() === 'batchImage.actions.usageGuide')!
    await guide.trigger('click')
    const text = wrapper.get<HTMLTextAreaElement>('[data-dialog="batchImage.guide.title"] textarea').element.value
    expect(text).toContain('/v1/images/batches/models?scope=canvas')
    expect(text).toContain('请用户明确选择')
    expect(text).not.toContain('默认/第一个')
  })

  it('uses the frozen full input and ordered reference images for each expanded failed output', async () => {
    await mountView()
    await submitOriginal()
    await retryButton()!.trigger('click')
    await confirmAfterReview()
    const retry = api.submitBatchImageJob.mock.calls[1][1]
    expect(retry.items).toHaveLength(2)
    expect(retry.items[0]).toMatchObject({ prompt: shot.prompt, reference_images, output_count: 1 })
    expect(retry.items[1]).toMatchObject({ prompt: shot.prompt, reference_images, output_count: 1 })
  })

  it('keeps the detail retry action visible when one of the two failed slots has been recovered', async () => {
    await mountView()
    await submitOriginal()
    await loadChild()
    await wrapper.get('[data-row="original"] [title="batchImage.actions.viewDetail"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('batchImage.itemResult.recoveredByRetry')
    expect(retryButton()).toBeDefined()
  })

  it('retries only the last failed slot when launched from the list', async () => {
    await mountView()
    await submitOriginal()
    await wrapper.get('[data-dialog="batchImage.detail.title"] .close').trigger('click')
    await loadChild()
    await wrapper.get('[data-row="original"] [title="batchImage.actions.moreActions"]').trigger('click')
    await retryButton()!.trigger('click')
    await flushPromises()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    const dialog = wrapper.get('[data-dialog="batchImage.recovery.confirm"]')
    expect(dialog.get('li').text()).toContain('#4')
    expect(dialog.findAll('li')).toHaveLength(1)
    expect(dialog.findAll('dd').map(row => row.text())).toEqual(['1.0000 Credit', '1.2500 Credit'])
    await confirmAfterReview()
    const retry = api.submitBatchImageJob.mock.calls[1][1]
    expect(retry.items).toHaveLength(1)
    expect(retry.items[0].custom_id).toBe('pond_04')
  })

  it('never sends a second intent when the first response is lost', async () => {
    api.submitBatchImageJob.mockRejectedValueOnce(new TypeError('network'))
    await mountView()
    await submitOriginal()
    wrapper.unmount()
    await mountView()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="batch-resume"]').trigger('click')
    await flushPromises()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(2)
    expect(api.submitBatchImageJob.mock.calls[1]).toEqual(api.submitBatchImageJob.mock.calls[0])
  })

  it('finds the parent and child on different history pages, independent of filters', async () => {
    await mountView()
    await submitOriginal()
    await wrapper.get('[data-dialog="batchImage.detail.title"] .close').trigger('click')
    api.listBatchImageJobs.mockImplementation(async (_key, options) => Number(options.cursor) ? list([root]) : list([child], true))
    await loadChild()
    expect(wrapper.get('[data-row="original"]').text()).toMatch(/^3\s*\/\s*1/)
    await wrapper.get('[data-row="original"] [title="batchImage.actions.moreActions"]').trigger('click')
    await retryButton()!.trigger('click')
    await confirmAfterReview()
    expect(api.submitBatchImageJob.mock.calls[1][1].items).toHaveLength(1)
  })

  it('never retries from a server prompt preview without the original input snapshot', async () => {
    jobs = [root]
    await mountView(false)
    await wrapper.get('[data-row="original"] [title="batchImage.actions.moreActions"]').trigger('click')
    await retryButton()!.trigger('click')
    await confirmAfterReview()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    expect(api.showError).toHaveBeenCalledWith('batchImage.messages.retryMissingInputs')
  })

  it('does not resubmit a slot that was fixed or is still being processed by a child', async () => {
    await mountView()
    await submitOriginal()
    jobs = [{ ...child, status: 'running', fail_count: 0 }, root]
    api.listBatchImageItems.mockImplementation(async (_key, id) => list(id === root.id ? originalItems : [childItems[0], { ...childItems[1], status: 'pending' }]))
    await retryButton()!.trigger('click')
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
  })

  it('refuses to submit a delisted model even when the SDK would still quote it', async () => {
    await mountView()
    api.listBatchImageModels.mockResolvedValue(list([{ id: 'replacement' }]))
    start()
    await flushPromises()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    expect(api.quoteBatchImage).not.toHaveBeenCalled()
    expect(api.showError).toHaveBeenCalledWith('batchImage.messages.modelUnavailable')
    expect(wrapper.get<HTMLSelectElement>('select[aria-label="portal.model"]').element.value).toBe('')
  })

  it('refuses a retry if the original key has moved to another group with the same model', async () => {
    await mountView()
    await submitOriginal()
    api.list.mockResolvedValue({ items: [{ ...key, group: { ...key.group, id: 89 } }], pages: 1 })
    await loadChild()
    await retryButton()!.trigger('click')
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    expect(api.showError).toHaveBeenCalledWith('batchImage.messages.modelUnavailable')
  })

  it('checks the original catalog again if a model disappears during retry confirmation', async () => {
    await mountView()
    await submitOriginal()
    await retryButton()!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="batch-confirm"]').exists()).toBe(true)
    api.listBatchImageModels.mockResolvedValue(list([]))
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="batch-confirm"]').exists()).toBe(false)
    expect(api.showError).toHaveBeenCalledWith('batchImage.messages.modelUnavailable')
  })

  it('requires a valid quote before retrying and does not send a missing price as zero', async () => {
    await mountView()
    await submitOriginal()
    api.quoteBatchImage.mockResolvedValue({ hold: 0 })
    await retryButton()!.trigger('click')
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
  })

  it('resumes accepted batch reads on reload and writes to the original project only once', async () => {
    await mountView()
    const queued = { ...root, status: 'queued', success_count: 0, fail_count: 0 }
    api.submitBatchImageJob.mockResolvedValueOnce(queued)
    jobs = [queued]
    await submitOriginal()
    wrapper.unmount()
    jobs = [root]
    await mountView()
    await vi.waitFor(() => expect(api.receiveBatchResult).toHaveBeenCalledTimes(2), { timeout: 500 })
    expect(api.receiveBatchResult).toHaveBeenCalledWith('original-project', 'original-shot', 'original:pond_02', expect.stringMatching(/^data:image/), shot.prompt)
    wrapper.unmount()
    await mountView()
    expect(api.receiveBatchResult).toHaveBeenCalledTimes(2)
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
  })

  it('requires confirmation if the canvas quote changed and re-checks changes while reviewing', async () => {
    await mountView()
    start({ price: 0.5, hold: 0.55 })
    await flushPromises()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    const dialog = wrapper.get('[data-dialog="batchImage.recovery.confirm"]')
    expect(dialog.findAll('dd').map(row => row.text())).toEqual(['4.0000 Credit', '5.0000 Credit'])
    api.quoteBatchImage.mockResolvedValue({ price: 2, hold: 2.5 })
    await confirmAfterReview()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    expect(dialog.findAll('dd').map(row => row.text())).toEqual(['8.0000 Credit', '10.0000 Credit'])
    const button = wrapper.get('[data-testid="batch-confirm"]')
    await Promise.all([button.trigger('click'), button.trigger('click')])
    await flushPromises()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
  })

  it('still supports the standalone batch form, with a priced confirmation before submission', async () => {
    await mountView(false)
    await wrapper.findAll('button').find(button => button.text() === 'batchImage.actions.createJob')!.trigger('click')
    await wrapper.get('form select[aria-label="portal.model"]').setValue(model)
    await wrapper.get('form textarea').setValue('Draw a lake')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    expect(wrapper.get('[data-dialog="batchImage.recovery.confirm"]').text()).toContain('Draw a lake')
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    expect(api.submitBatchImageJob.mock.calls[0][1].items).toEqual([{ prompt: 'Draw a lake', custom_id: 'img_001' }])
    expect(api.receiveBatchResult).not.toHaveBeenCalled()
  })

  it('does not re-send a pending request that another tab already resolved during review', async () => {
    api.submitBatchImageJob.mockRejectedValueOnce(new TypeError('network'))
    await mountView()
    await submitOriginal()
    await wrapper.get('[data-testid="batch-resume"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="batch-confirm"]').exists()).toBe(true)
    disk.pending.clear()
    await confirmAfterReview()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="batch-resume"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="batch-confirm"]').exists()).toBe(false)
  })

  it('prevents accidental double submission and persists only the key ID with the frozen request', async () => {
    await mountView()
    start()
    start()
    await flushPromises()
    expect(api.submitBatchImageJob).toHaveBeenCalledTimes(1)
    expect(disk.reserve).toHaveBeenCalledOnce()
    expect(disk.reserve.mock.calls[0][1].keyId).toBe(key.id)
    expect(JSON.stringify(disk.reserve.mock.calls[0])).not.toContain(key.key)
  })

  it('blocks paid submission if the local reservation cannot be saved', async () => {
    disk.reserve.mockRejectedValueOnce(new DOMException('No space', 'QuotaExceededError'))
    await mountView()
    start()
    await flushPromises()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    expect(api.showError).toHaveBeenCalledWith('batchImage.messages.storageUnavailable')
  })

  it('never sends a priced request if the signed-in user changed while the quote was loading', async () => {
    api.quoteBatchImage.mockImplementationOnce(async () => {
      api.user.id = 9
      return { price: 1, hold: 1.25 }
    })
    await mountView()
    start()
    await flushPromises()
    expect(api.submitBatchImageJob).not.toHaveBeenCalled()
    expect(disk.reserve).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="batch-confirm"]').exists()).toBe(false)
  })

  it('blocks and explains incomplete family data in the list and details', async () => {
    jobs = [child, root]
    api.listBatchImageItems.mockImplementation(async (_key, id) => list(id === root.id ? originalItems : [childItems[0]]))
    await mountView()
    expect(wrapper.get('[data-row="original"]').text()).toContain('batchImage.messages.incompleteHistory')
    await wrapper.get('[data-row="original"] [title="batchImage.actions.viewDetail"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-dialog="batchImage.detail.title"]').text()).toContain('batchImage.messages.incompleteHistory')
    expect(retryButton()).toBeUndefined()
  })
})
