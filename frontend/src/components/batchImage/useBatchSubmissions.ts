import { onBeforeUnmount, ref, shallowRef } from 'vue'
import { getBatchImageItemContent, getBatchImageJob, quoteBatchImage, submitBatchImageJob, type BatchImageJob } from '@/api/batchImage'
import type { ApiKey } from '@/types'
import { batchStorage, type BatchReceipt, type PendingBatch } from './storage'
import { BatchRecoveryError, batchSlots, readItems, terminalStatuses, type BatchIntent } from './recovery'

interface BatchReview {
  intent: BatchIntent
  count: number
  estimate: number
  hold: number
  pending?: PendingBatch
}

export interface BatchQuote { price: number; hold: number }

interface Hooks {
  user: () => { id: number; balance: number } | null | undefined
  key: (id: number) => ApiKey | undefined
  canvas: () => boolean
  accepted: (job: BatchImageJob, key: ApiKey) => void
  updated: (job: BatchImageJob, key: ApiKey) => void
  checkRetry: (intent: BatchIntent) => Promise<void>
  refreshBatch: (key: ApiKey, signal: AbortSignal) => Promise<string[] | undefined>
  deliver: (projectId: string, shotId: string, itemId: string, url: string, prompt: string) => Promise<boolean>
  error: (error: unknown) => void
}

export function useBatchSubmissions(hooks: Hooks) {
  const userId = hooks.user()?.id ?? 0
  const db = batchStorage(userId)
  const review = shallowRef<BatchReview>()
  const pendingRequests = shallowRef<PendingBatch[]>([])
  const syncFailed = ref(false)
  const submitting = ref(false)
  const controller = new AbortController()
  const active = new Map<string, BatchReceipt>()
  const syncing = new Set<string>()
  const paused = new Set<string>()
  let timer: ReturnType<typeof setTimeout> | undefined
  const currentUser = () => !controller.signal.aborted && !!userId && hooks.user()?.id === userId

  function resolveKey(keyId: number) {
    const key = hooks.key(keyId)
    if (!currentUser() || !key?.key) throw new BatchRecoveryError('retryMissingInputs')
    return key
  }

  async function price(intent: BatchIntent, pending?: PendingBatch): Promise<BatchReview> {
    const count = batchSlots(intent).length
    const key = resolveKey(intent.keyId)
    // Quote can also serve SDK wildcard routes. A canvas retry must still be
    // listed by the original key, including while its confirmation was open.
    const models = await hooks.refreshBatch(key, controller.signal)
    if (!currentUser() || !models || !models.includes(intent.payload.model) ||
      (intent.groupId != null && intent.groupId !== key.group?.id) || resolveKey(intent.keyId) !== key) {
      review.value = undefined
      throw new BatchRecoveryError(models ? 'modelUnavailable' : 'loadModelsFailed')
    }
    const quote = await quoteBatchImage(key.key, intent.payload.model, controller.signal)
    if (!currentUser()) throw new BatchRecoveryError('retryMissingInputs')
    if (!count || !Number.isFinite(quote?.price) || !Number.isFinite(quote?.hold) || quote.price < 0 || quote.hold < quote.price) {
      throw new BatchRecoveryError('pricingMissing')
    }
    return { intent, count, estimate: count * quote.price, hold: count * quote.hold, pending }
  }

  async function refreshPending() {
    const records = await db.pending()
    if (currentUser()) pendingRequests.value = records
  }

  async function checkPending(record: PendingBatch) {
    await refreshPending()
    if (!currentUser() || !pendingRequests.value.some(item => item.keyId === record.keyId && item.id === record.id)) {
      review.value = undefined
      throw new BatchRecoveryError('requestResolved')
    }
  }

  async function exclusive(action: () => Promise<void>) {
    if (submitting.value || !currentUser()) return
    submitting.value = true
    try {
      await action()
    } catch (error) {
      if (currentUser()) hooks.error(error)
    } finally {
      submitting.value = false
    }
  }

  // A response can be lost after the server created the job. Keep the exact
  // request until a receipt is committed or the user explicitly discards it.
  async function send(checked: BatchReview) {
    const { intent, count, pending } = checked
    const key = resolveKey(intent.keyId)
    const record = pending ?? { id: intent.id, keyId: key.id, title: intent.payload.task_name ?? '', count }
    if (!pending) {
      if (checked.hold > (hooks.user()?.balance ?? 0)) throw new BatchRecoveryError('insufficientBalance')
      try {
        await db.reserve(record, intent)
      } catch (error) {
        await refreshPending()
        throw error
      }
    }
    review.value = undefined
    let submitted = false
    try {
      // A retry can become stale while the user is reviewing its price. Check
      // again after acquiring the per-key reservation and before the POST.
      if (pending) await checkPending(pending)
      else if (intent.payload.parent_batch_id) await hooks.checkRetry(intent)
      const freshKey = resolveKey(intent.keyId)
      if (freshKey !== key || (intent.groupId != null && freshKey.group?.id !== intent.groupId)) {
        throw new BatchRecoveryError('modelUnavailable')
      }
      submitted = true
      const job = await submitBatchImageJob(freshKey.key, intent.payload, intent.id)
      if (!job?.id || job.model !== intent.payload.model || (job.parent_batch_id || '') !== (intent.payload.parent_batch_id || '')) {
        throw new BatchRecoveryError('incompleteHistory')
      }
      const receipt: BatchReceipt = {
        id: job.id, rootId: job.parent_batch_id || job.id, keyId: key.id,
        projectId: intent.projectId, requestId: intent.id, state: 'active',
      }
      await db.resolvePending(record, receipt)
      if (!currentUser()) return
      pendingRequests.value = pendingRequests.value.filter(entry => entry.id !== intent.id)
      hooks.accepted(job, key)
      active.set(job.id, receipt)
      if (terminalStatuses.has(job.status)) void sync(receipt, job)
      else schedule()
    } catch (error) {
      const status = (error as { status?: number })?.status
      if (!pending && (!submitted || (status && status >= 400 && status < 500 && ![408, 409].includes(status)))) {
        await db.resolvePending(record)
      }
      await refreshPending()
      throw error
    } finally {
      if (!currentUser()) db.close()
    }
  }

  function prepare(create: () => BatchIntent | Promise<BatchIntent>, quoted?: BatchQuote) {
    return exclusive(async () => {
      if (review.value) return
      const intent = await create()
      if (pendingRequests.value.some(item => item.keyId === intent.keyId)) throw new BatchRecoveryError('pendingRequest')
      const checked = await price(intent)
      if (quoted && checked.estimate === quoted.price * checked.count && checked.hold === quoted.hold * checked.count) {
        await send(checked)
      } else {
        review.value = checked
        if (quoted) throw new BatchRecoveryError('quoteChanged')
      }
    })
  }

  function confirmSubmission() {
    return exclusive(async () => {
      if (!review.value) return
      const previous = review.value
      const checked = await price(previous.intent, previous.pending)
      if (checked.estimate !== previous.estimate || checked.hold !== previous.hold) {
        review.value = checked
        throw new BatchRecoveryError('quoteChanged')
      }
      await send(checked)
    })
  }

  function resumeSubmission(pending: PendingBatch) {
    return exclusive(async () => {
      await checkPending(pending)
      const intent = await db.input(pending.id)
      if (!intent || intent.keyId !== pending.keyId) {
        await refreshPending()
        throw new BatchRecoveryError('retryMissingInputs')
      }
      review.value = await price(intent, pending)
    })
  }

  function discardSubmission(pending: PendingBatch) {
    return exclusive(async () => {
      await db.resolvePending(pending)
      await refreshPending()
    })
  }

  async function deliverResults(receipt: BatchReceipt, job: BatchImageJob, key: ApiKey) {
    if (!receipt.projectId || !job.success_count || job.status === 'output_deleted') return
    const input = await db.original(receipt.rootId)
    if (!currentUser() || !active.has(receipt.id)) return
    if (!input || input.keyId !== key.id || input.projectId !== receipt.projectId) throw new BatchRecoveryError('retryMissingInputs')
    const slots = new Map(batchSlots(input).map(slot => [slot.id, slot]))
    const items = await readItems(key.key, job.id)
    const success = items.filter(item => ['succeeded', 'success'].includes(item.status) && item.image_count > 0)
    if (success.length !== job.success_count) throw new BatchRecoveryError('incompleteHistory')
    for (const item of success) {
      if (!currentUser() || !active.has(receipt.id)) return
      const source = slots.get(item.custom_id)
      if (!source?.shotId) throw new BatchRecoveryError('retryMissingInputs')
      const blob = await getBatchImageItemContent(key.key, job.id, item.custom_id)
      const mime = blob.type === 'application/octet-stream' ? item.mime_type : blob.type
      if (!blob.size || !mime || !['image/png', 'image/jpeg', 'image/webp'].includes(mime)) throw new BatchRecoveryError('deliveryFailed')
      const url = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader()
        reader.onerror = () => reject(reader.error)
        reader.onload = () => resolve(String(reader.result))
        reader.readAsDataURL(blob.type === mime ? blob : blob.slice(0, blob.size, mime))
      })
      if (!currentUser() || !active.has(receipt.id)) return
      const delivered = await hooks.deliver(receipt.projectId, source.shotId, receipt.rootId + ':' + source.id, url, source.item.prompt)
      if (!delivered) throw new BatchRecoveryError('deliveryFailed')
    }
  }

  function schedule() {
    if (timer || !currentUser() || ![...active.keys()].some(id => !paused.has(id))) return
    timer = setTimeout(() => {
      timer = undefined
      for (const receipt of active.values()) if (!paused.has(receipt.id)) void sync(receipt)
    }, 8000)
  }

  async function sync(receipt: BatchReceipt, accepted?: BatchImageJob) {
    if (syncing.has(receipt.id) || !currentUser()) return
    syncing.add(receipt.id)
    try {
      const key = resolveKey(receipt.keyId)
      const job = accepted ?? await getBatchImageJob(key.key, receipt.id)
      if (!currentUser() || !active.has(receipt.id)) return
      if (job.id !== receipt.id || (job.parent_batch_id || job.id) !== receipt.rootId) throw new BatchRecoveryError('incompleteHistory')
      if (!accepted) hooks.updated(job, key)
      if (!terminalStatuses.has(job.status)) return
      if (receipt.projectId && !hooks.canvas()) {
        // Leave the durable receipt for the next visit to the canvas.
        active.delete(receipt.id)
        return
      }
      await deliverResults(receipt, job, key)
      if (!currentUser() || !active.has(receipt.id)) return
      await db.finish(receipt)
      active.delete(receipt.id)
    } catch (error) {
      if (!currentUser()) return
      paused.add(receipt.id)
      syncFailed.value = true
      hooks.error(error)
    } finally {
      syncing.delete(receipt.id)
      schedule()
    }
  }

  async function restore() {
    if (!currentUser()) return
    try {
      await refreshPending()
      if (!currentUser()) return
      const receipts = await db.active()
      if (!currentUser()) return
      paused.clear()
      syncFailed.value = false
      for (const receipt of receipts) {
        if (!currentUser()) return
        active.set(receipt.id, receipt)
        void sync(receipt)
      }
    } catch (error) {
      if (!currentUser()) return
      syncFailed.value = true
      hooks.error(error)
    }
  }

  async function forgetBatch(id: string) {
    if (!currentUser()) return
    for (const receipt of active.values()) {
      if (receipt.id === id || receipt.rootId === id) active.delete(receipt.id)
    }
    await db.remove(id)
  }

  onBeforeUnmount(() => {
    controller.abort()
    clearTimeout(timer)
    db.close()
  })

  return {
    db, review, pendingRequests, submitting, syncFailed, prepare, confirmSubmission,
    resumeSubmission, discardSubmission, restore, forgetBatch,
  }
}
