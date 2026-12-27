<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CachePeriodLoader, UserCachePlanPreview } from '@/api/groups'
import type { UsageLog, UserFacingGroup } from '@/types'
import { BILLING_MODE_TOKEN, getDisplayBillingMode } from '@/utils/billingMode'
import { additionalCacheTokens } from '@/utils/cachePlanPricing'
import CachePlanPeriod from './CachePlanPeriod.vue'

type Entry = Pick<UsageLog, 'group_id' | 'input_tokens' | 'cache_read_tokens' | 'cache_creation_tokens' | 'created_at'> &
  Partial<Pick<UsageLog, 'id' | 'billing_mode' | 'image_count' | 'is_probe'>>

const props = defineProps<{
  groups: readonly Pick<UserFacingGroup, 'id' | 'name'>[]
  previews: readonly UserCachePlanPreview[]
  logs: readonly Entry[]
  loadPeriod?: CachePeriodLoader
}>()
const emit = defineEmits<{ unavailable: [groupId: number] }>()
const { t } = useI18n()
const tokens = (n: number) => n.toLocaleString()

function summarize(plan: UserCachePlanPreview, entries: Entry[]) {
  const { target_pct: target, include_writes: includeWrites } = plan
  if (!Number.isFinite(target) || target < 0 || target > 100 || typeof includeWrites !== 'boolean') return null
  const samples = entries.filter(row => {
    const counts = [row.input_tokens, row.cache_read_tokens, row.cache_creation_tokens]
    return counts.every(n => Number.isSafeInteger(n) && n >= 0) &&
      row.input_tokens + row.cache_read_tokens + (includeWrites ? row.cache_creation_tokens : 0) > 0
  })
  if (!samples.length) return null

  // Only the local copy is sorted. Each point uses the entire prefix and the
  // same rounding as the final result, never a sum of per-request top-ups.
  const replay = plan.dynamic_enabled === true && samples.every(row => Number.isFinite(Date.parse(row.created_at)))
  if (replay) samples.sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at) || (a.id ?? 0) - (b.id ?? 0))
  const points = []
  // Up to five evenly spaced checkpoints including the first and last request.
  const stride = Math.max(1, (samples.length - 1) / 4)
  let eligible = 0
  let read = 0
  for (const [i, row] of samples.entries()) {
    eligible += row.input_tokens + row.cache_read_tokens + (includeWrites ? row.cache_creation_tokens : 0)
    if (!Number.isSafeInteger(eligible)) return null
    read += row.cache_read_tokens
    if (replay && i === Math.round(points.length * stride)) {
      points.push({ count: i + 1, eligible, read, additional: additionalCacheTokens(eligible, read, target) })
    }
  }
  return { target, includeWrites, count: samples.length, eligible, read, additional: additionalCacheTokens(eligible, read, target), points }
}

const rows = computed(() => {
  const names = new Map(props.groups.map(group => [group.id, group.name]))
  const byGroup = new Map<number, Entry[]>()
  for (const log of props.logs) {
    const mode = getDisplayBillingMode({ billing_mode: log.billing_mode, image_count: log.image_count ?? 0 })
    if (log.is_probe || (mode && mode !== BILLING_MODE_TOKEN)) continue
    // Both the usage filters and the period aggregate use the recorded billing group.
    const group = log.group_id
    if (group == null || !names.has(group)) continue
    const entries = byGroup.get(group) ?? []
    entries.push(log)
    byGroup.set(group, entries)
  }
  return props.previews.flatMap(plan => {
    const entries = byGroup.get(plan.group_id)
    const summary = entries && summarize(plan, entries)
    return summary ? [{ ...summary, id: plan.group_id, name: names.get(plan.group_id), dynamic: plan.dynamic_enabled === true }] : []
  })
})
</script>

<template>
  <section v-if="rows.length" data-testid="customer-cache-plan" class="card min-w-0 p-4" :aria-label="t('cachePlanCustomer.title')">
    <h3 class="text-sm font-semibold text-ink">{{ t('cachePlanCustomer.title') }}</h3>
    <p class="mt-1 text-xs leading-5 text-ink-soft">{{ t('cachePlanCustomer.scope') }}</p>
    <article v-for="row in rows" :key="row.id" class="mt-3 min-w-0 border-t border-rule pt-3">
      <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-xs text-ink-soft">
        <h4 class="break-all text-sm font-medium text-ink">{{ row.name }}</h4>
        <span>{{ t('cachePlanCustomer.sample', row.count) }}</span>
        <span>{{ t(row.includeWrites ? 'cachePlanCustomer.writesIncluded' : 'cachePlanCustomer.writesExcluded') }}</span>
      </div>
      <dl class="mt-2 grid grid-cols-2 gap-3 text-xs text-ink-soft sm:grid-cols-4">
        <div>
          <dt>{{ t('cachePlanCustomer.target') }}</dt>
          <dd class="mt-1 text-base font-semibold tabular-nums text-ink">{{ row.target }}%</dd>
        </div>
        <div>
          <dt>{{ t('cachePlanCustomer.eligible') }}</dt>
          <dd class="mt-1 break-all text-base tabular-nums text-ink">{{ tokens(row.eligible) }}</dd>
        </div>
        <div>
          <dt><span class="mr-1 inline-block size-2 rounded-sm bg-primary-500" />{{ t('cachePlanCustomer.recorded') }}</dt>
          <dd class="mt-1 break-all text-base tabular-nums text-ink">{{ tokens(row.read) }}</dd>
        </div>
        <div>
          <dt><span class="mr-1 inline-block size-2 rounded-sm bg-warning-500" />{{ t('cachePlanCustomer.additional') }}</dt>
          <dd data-testid="additional-cache-input" class="mt-1 break-all text-base font-semibold tabular-nums text-ink">{{ tokens(row.additional) }}</dd>
        </div>
      </dl>
      <figure v-if="row.points.length" class="mt-3 space-y-1.5 text-xs text-ink-soft" data-testid="cache-plan-trajectory">
        <figcaption>{{ t('cachePlanCustomer.trajectory') }}</figcaption>
        <div v-for="point in row.points" :key="point.count" class="flex items-center gap-2 tabular-nums">
          <span class="w-24 shrink-0">{{ t('cachePlanCustomer.checkpoint', point.count) }}</span>
          <div class="flex h-2 min-w-0 flex-1 overflow-hidden rounded-sm bg-paper-inset" role="img"
            :aria-label="t('cachePlanCustomer.progress', point)" :title="t('cachePlanCustomer.progress', point)">
            <span class="bg-primary-500" :style="{ width: point.read / point.eligible * 100 + '%' }" />
            <span class="bg-warning-500" :style="{ width: point.additional / point.eligible * 100 + '%' }" />
          </div>
          <span class="shrink-0 text-right">+{{ tokens(point.additional) }}</span>
        </div>
      </figure>
      <CachePlanPeriod v-if="row.dynamic && loadPeriod" :group-id="row.id" :load="loadPeriod"
        @unavailable="emit('unavailable', row.id)" />
    </article>
  </section>
</template>
