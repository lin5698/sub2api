import {
  getBatchImageJob, listBatchImageItems, listBatchImageJobs,
  type BatchImageItem, type BatchImageJob, type BatchImageJobsListOptions,
  type BatchImageSubmitItem, type BatchImageSubmitRequest,
} from '@/api/batchImage'

export const terminalStatuses = new Set(['completed', 'failed', 'cancelled', 'output_deleted'])

export interface BatchIntent {
  id: string
  keyId: number
  groupId?: number
  payload: BatchImageSubmitRequest
  projectId?: string
  shotIds?: string[]
  slotNumbers?: number[]
}

export type BatchHeader = Pick<BatchImageJob, 'id' | 'parent_batch_id' | 'model' | 'provider' | 'created_at' | 'status' | 'item_count' | 'success_count' | 'fail_count'>
export type FamilyRow = { job: BatchHeader; items: BatchImageItem[] }
export type BatchFamily = ReturnType<typeof evaluateFamily>

export class BatchRecoveryError extends Error {
  constructor(readonly reason: 'retryMissingInputs' | 'incompleteHistory' | 'nothingToRetry' | 'duplicateCustomId' | 'pricingMissing' | 'modelUnavailable' | 'loadModelsFailed' | 'pendingRequest' | 'requestResolved' | 'storageUnavailable' | 'deliveryFailed' | 'quoteChanged' | 'insufficientBalance') {
    super(reason)
  }
}

// Match validateSubmitRequest in batch_image_public.go. A retry item always
// represents exactly one of these slots, regardless of the initial repeat count.
export function batchSlots(intent: BatchIntent) {
  const ids = new Set<string>()
  return intent.payload.items.flatMap((item, index) => {
    const count = item.output_count ?? 1
    if (!item.prompt?.trim() || !item.custom_id || !Number.isInteger(count) || count < 1 || count > 4 ||
      (intent.projectId && !intent.shotIds?.[index]) ||
      item.reference_images?.some(ref => !ref.mime_type || (!ref.data && !ref.file_uri))) {
      throw new BatchRecoveryError('retryMissingInputs')
    }
    return Array.from({ length: count }, (_, n) => {
      const id = count === 1 ? item.custom_id : item.custom_id + '_' + String(n + 1).padStart(2, '0')
      if (ids.has(id)) throw new BatchRecoveryError('duplicateCustomId')
      ids.add(id)
      return { id, item, shotId: intent.shotIds?.[index] }
    })
  })
}

// New retries reuse the original slot ID in a different batch. Previous builds
// added a suffix each time. Do not truncate a legitimate user-defined ID.
function originalSlot(id: string, originals: Set<string>) {
  if (originals.has(id)) return id
  let source = id
  while (/_retry_[a-z0-9]+$/i.test(source)) {
    source = source.replace(/_retry_[a-z0-9]+$/i, '')
    if (originals.has(source)) return source
  }
}

export function evaluateFamily(rows: FamilyRow[]) {
  const [base] = rows
  const originals = new Set(base.items.map(item => item.custom_id))
  const succeeded = new Set<string>()
  const recovered = new Set<string>()
  const pending = new Set<string>()
  const failures = new Map<string, Set<string>>()
  let complete = !base.job.parent_batch_id && originals.size > 0
  for (const { job, items } of rows) {
    const isRoot = job.id === base.job.id
    if ((!isRoot && job.parent_batch_id !== base.job.id) || items.length !== job.item_count || job.model !== base.job.model) complete = false
    const failed = new Set<string>()
    const seen = new Set<string>()
    let successes = 0
    for (const item of items) {
      const slot = originalSlot(item.custom_id, originals)
      if (!slot || seen.has(slot)) {
        complete = false
        continue
      }
      seen.add(slot)
      if ((item.status === 'succeeded' || item.status === 'success') && item.image_count > 0) {
        successes++
        succeeded.add(slot)
        if (!isRoot) recovered.add(slot)
      } else if (!terminalStatuses.has(job.status)) {
        pending.add(slot)
      } else if (item.status === 'failed') {
        failed.add(slot)
      } else {
        complete = false
      }
    }
    if (terminalStatuses.has(job.status) && (successes !== job.success_count || failed.size !== job.fail_count)) complete = false
    failures.set(job.id, failed)
  }
  const failed = [...(failures.get(base.job.id) ?? [])].filter(id => !succeeded.has(id) && !pending.has(id))
  return { complete, originals, failed, succeeded, pending, recovered, failures }
}

export function retrySlots(family: BatchFamily, jobId: string) {
  return family.failed.filter(id => family.failures.get(jobId)?.has(id))
}

export function makeRetry(original: BatchIntent | undefined, family: BatchFamily, job: BatchHeader, title: string): BatchIntent {
  if (!family.complete) throw new BatchRecoveryError('incompleteHistory')
  if (!original || original.payload.model !== job.model || original.payload.parent_batch_id) throw new BatchRecoveryError('retryMissingInputs')
  const failed = new Set(retrySlots(family, job.id))
  if (!failed.size) throw new BatchRecoveryError('nothingToRetry')
  const slots = batchSlots(original)
  if (slots.length !== family.originals.size || slots.some(slot => !family.originals.has(slot.id))) throw new BatchRecoveryError('retryMissingInputs')
  const items: BatchImageSubmitItem[] = []
  const shotIds: string[] = []
  const slotNumbers: number[] = []
  slots.forEach(({ id, item, shotId }, index) => {
    if (!failed.has(id)) return
    items.push({ ...item, custom_id: id, output_count: 1 })
    slotNumbers.push(index + 1)
    if (shotId) shotIds.push(shotId)
  })
  return {
    id: 'sub2api-ui-retry-' + crypto.randomUUID(),
    keyId: original.keyId,
    groupId: original.groupId,
    projectId: original.projectId,
    shotIds,
    slotNumbers,
    payload: {
      // The response provider is the last route, not a request to pin this retry.
      ...original.payload, task_name: title,
      parent_batch_id: job.parent_batch_id || job.id, items,
    },
  }
}

// With a search or status filter the root may never appear in the listing.
// Stop at the requested number of distinct matching families, not child rows.
export async function readHistory(key: string, parentCount: number, filters: BatchImageJobsListOptions) {
  const jobs: BatchImageJob[] = []
  const seen = new Set<string>()
  const parents = new Set<string>()
  const filtered = filters.taskName || filters.status || filters.downloaded
  while (parents.size < parentCount) {
    const page = await listBatchImageJobs(key, { ...filters, limit: 100, cursor: String(jobs.length) })
    for (const job of page.data) {
      if (!job.id || seen.has(job.id)) throw new BatchRecoveryError('incompleteHistory')
      seen.add(job.id)
      if (filtered || !job.parent_batch_id) parents.add(job.parent_batch_id || job.id)
      jobs.push(job)
    }
    if (!page.has_more) break
    if (!page.data.length) throw new BatchRecoveryError('incompleteHistory')
  }
  return jobs
}

// Each result retains its originating key. Only the visible page needs parent
// lookups or an unfiltered sibling scan to compute all successful retry slots.
export async function readHistoryPage<K extends { key: string }>(keys: K[], page: number, size: number, filters: BatchImageJobsListOptions) {
  const end = page * size
  const filtered = filters.taskName || filters.status || filters.downloaded
  const results = await Promise.all(keys.map(async key => {
    const rows = await readHistory(key.key, end + 1, filters)
    const roots = new Map(rows.filter(row => !row.parent_batch_id).map(row => [row.id, row]))
    const matches = new Map<string, BatchImageJob>()
    for (const row of rows) {
      if (!filtered && row.parent_batch_id) continue
      const id = row.parent_batch_id || row.id
      if (!matches.has(id)) matches.set(id, row)
    }
    return [...matches].map(([id, match]) => ({ key, id, match, rows, root: roots.get(id) }))
  }))
  const matches = results.flat().sort((a, b) => b.match.created_at - a.match.created_at)
  const visible = matches.slice(end - size, end)
  await Promise.all(visible.map(async entry => {
    if (entry.root) return
    try {
      const root = await getBatchImageJob(entry.key.key, entry.id)
      if (root.id !== entry.id || root.parent_batch_id) throw new BatchRecoveryError('incompleteHistory')
      entry.root = root
    } catch (error) {
      // A deleted root is hidden by the API. Never join its children to a
      // similarly named task fetched with another key.
      if ((error as { status?: number })?.status !== 404) throw error
    }
  }))
  const groups = visible.flatMap(({ root, key, match, rows }) => root
    ? [{ key, root, expanded: !!match.parent_batch_id, rows }]
    : [])
  if (filtered) {
    await Promise.all([...new Set(groups.map(group => group.key))].map(async key => {
      const owned = groups.filter(group => group.key === key)
      const from = Math.min(...owned.map(group => group.root.created_at))
      const history = await readHistory(key.key, Infinity, { from: String(from) })
      for (const group of owned) group.rows = history
    }))
  }
  // Batch IDs are unique server-side. A conflict cannot be represented safely
  // by the table or the retry state, both of which are keyed by batch ID.
  const ids = new Set<string>()
  const families = groups.map(({ root, key, expanded, rows }) => {
    const children = rows.filter(row => row.parent_batch_id === root.id)
    for (const row of [root, ...children]) {
      if (ids.has(row.id)) throw new BatchRecoveryError('incompleteHistory')
      ids.add(row.id)
    }
    return { key, root, children, expanded }
  })
  return { families, hasMore: matches.length > end }
}

export async function readItems(key: string, batchId: string) {
  const items: BatchImageItem[] = []
  const seen = new Set<string>()
  for (;;) {
    const page = await listBatchImageItems(key, batchId, '', items.length)
    for (const item of page.data) {
      if (!item.custom_id || seen.has(item.custom_id)) throw new BatchRecoveryError('incompleteHistory')
      seen.add(item.custom_id)
      items.push(item)
    }
    if (!page.has_more) return items
    if (!page.data.length) throw new BatchRecoveryError('incompleteHistory')
  }
}

export async function readFamily(key: string, jobs: BatchHeader[]) {
  const rows = await Promise.all(jobs.map(async job => ({ job, items: await readItems(key, job.id) })))
  return { rows, family: evaluateFamily(rows) }
}

// Search/status/page filters may hide a successful retry. Re-read all records
// since the root was created before authorising another paid submission.
export async function refreshFamily(key: string, root: BatchHeader, knownIds: string[]) {
  const history = await readHistory(key, Infinity, { from: String(root.created_at) })
  const current = history.find(job => job.id === root.id)
  const children = history.filter(job => job.parent_batch_id === root.id)
  if (!current || knownIds.some(id => id !== root.id && !children.some(job => job.id === id))) {
    throw new BatchRecoveryError('incompleteHistory')
  }
  const jobs = [current, ...children]
  return { jobs, ...await readFamily(key, jobs) }
}
