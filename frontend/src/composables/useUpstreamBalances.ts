import { computed, onScopeDispose, ref, shallowRef, watch, type Ref } from 'vue'
import { adminAPI } from '@/api/admin'
import type { BalanceBatchResult, BalanceList, BalanceQuery } from '@/api/admin/upstreamBalance'
import { canRefreshBalance } from '@/components/admin/account/upstreamBalanceDisplay'

const BATCH_SIZE = 12

type RefreshResult = BalanceBatchResult | 'empty' | 'busy' | 'failed' | null

export function useUpstreamBalances(query: Readonly<Ref<BalanceQuery>>) {
  const data = shallowRef<BalanceList | null>(null)
  const loading = ref(false)
  const error = ref(false)
  const available = ref(Boolean(adminAPI.upstreamBalance))
  const busy = shallowRef(new Set<number>())
  const byId = computed(() => new Map(data.value?.items.map(item => [item.account_id, item])))
  let snapshotRequest: AbortController | undefined
  let refreshRequest: AbortController | undefined

  function invalidate() {
    snapshotRequest?.abort()
    refreshRequest?.abort()
    snapshotRequest = refreshRequest = undefined
    data.value = null
    busy.value = new Set()
    loading.value = error.value = false
  }

  function denied(reason: unknown) {
    if ((reason as { status?: number } | null)?.status !== 403) return false
    available.value = false
    invalidate()
    return true
  }

  // Invalidate immediately, before the debounced account search has started.
  watch(query, invalidate, { flush: 'sync' })
  onScopeDispose(() => {
    available.value = false
    invalidate()
  })

  // This endpoint reads stored snapshots only. No list refresh should contact an upstream.
  async function load() {
    if (!available.value) return
    snapshotRequest?.abort()
    const controller = new AbortController()
    snapshotRequest = controller
    loading.value = true
    error.value = false
    try {
      const result = await adminAPI.upstreamBalance.listBalances({ ...query.value }, controller.signal)
      if (!Array.isArray(result?.items) || result.items.some(item =>
        !Number.isSafeInteger(item?.account_id) || !Array.isArray(item.templates)
      )) throw new Error('Invalid upstream balance snapshot')
      if (!controller.signal.aborted) data.value = result
    } catch (reason) {
      if (controller.signal.aborted || denied(reason)) return
      data.value = null
      error.value = true
    } finally {
      if (snapshotRequest === controller) {
        snapshotRequest = undefined
        loading.value = false
      }
    }
  }

  async function refresh(ids: number[]): Promise<RefreshResult> {
    if (refreshRequest) return 'busy'
    if (!data.value || loading.value) return null
    // Select one of the requested accounts per source. Its canonical source_id
    // may refer to a sibling outside the current group or selection.
    const representatives = new Map<number, number>()
    for (const id of ids) {
      const item = byId.value.get(id)
      if (!item || !canRefreshBalance(item)) continue
      if (!representatives.has(item.source_id)) representatives.set(item.source_id, id)
    }
    if (!representatives.size) return 'empty'
    const targets = [...representatives.values()]
    const controller = new AbortController()
    refreshRequest = controller
    busy.value = new Set(data.value.items.filter(item => representatives.has(item.source_id)).map(item => item.account_id))
    const total = { queried: 0, updated: 0, failed: 0, skipped: 0 }
    let outcome: RefreshResult = total
    try {
      for (let offset = 0; offset < targets.length; offset += BATCH_SIZE) {
        const result = await adminAPI.upstreamBalance.refreshBalances(targets.slice(offset, offset + BATCH_SIZE), controller.signal)
        if (controller.signal.aborted) return null
        total.queried += result.queried
        total.updated += result.updated
        total.failed += result.failed
        total.skipped += result.skipped
      }
    } catch (reason) {
      if (controller.signal.aborted || denied(reason)) return null
      outcome = 'failed'
    }
    // A failed later batch does not roll back successful earlier batches.
    await load()
    if (controller.signal.aborted) return null
    refreshRequest = undefined
    busy.value = new Set()
    return outcome
  }

  return { data, byId, loading, error, available, busy, load, refresh, invalidate }
}
