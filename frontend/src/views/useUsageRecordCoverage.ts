import { computed, shallowReactive, shallowRef, watchEffect, type Ref } from 'vue'
import type { UsageQueryParams, UsageStatsCoverage, UsageStatsMetadata } from '@/types'
import { getUsageCoverage, isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'

type Source = 'stats' | 'models' | 'charts' | 'export' | 'list' | 'ranking' | 'breakdown'

// Each request owns its result. A successful parallel request must not clear another one's gap.
export function useUsageRecordCoverage(stats: Ref<UsageStatsMetadata | null>) {
  const issues = shallowReactive<Partial<Record<Source, UsageStatsCoverage | true>>>({})
  const trendCoverage = shallowRef<UsageStatsCoverage>()
  const local = computed(() => trendCoverage.value?.basis === 'local' || stats.value?.usage_basis === 'local')
  const coverage = computed(() => {
    if (trendCoverage.value?.excluded.length) return trendCoverage.value
    if (stats.value?.usage_coverage?.excluded.length) return stats.value.usage_coverage
    // A strict export error does not change the basis of a successful local read.
    if (local.value) return
    return Object.values(issues).find((value): value is UsageStatsCoverage => !!value && value !== true)
  })
  const incomplete = computed(() => !!coverage.value || Object.values(issues).some(Boolean))
  const billingReviewUntil = computed(() => trendCoverage.value?.billing_review_until ?? stats.value?.usage_coverage?.billing_review_until)
  const exportBlocked = computed(() => incomplete.value || !!billingReviewUntil.value)
  const canShowTotals = computed(() => local.value || !coverage.value)
  // Only a snapshot with its own coverage can supply a segmented trend.
  const canShowTrend = computed(() => canShowTotals.value || !!(trendCoverage.value?.excluded.length && trendCoverage.value.covered.length))

  function reportIncomplete(source: Source, error: unknown): boolean {
    if (!isUsageStatsIncomplete(error)) return false
    issues[source] = getUsageCoverage(error) ?? true
    return true
  }

  function recordSnapshot(value?: UsageStatsCoverage, sectionIncomplete = false) {
    trendCoverage.value = value
    issues.charts = sectionIncomplete || undefined
  }

  return { issues, coverage, trendCoverage, local, incomplete, billingReviewUntil, exportBlocked, canShowTotals, canShowTrend, reportIncomplete, recordSnapshot }
}

// Requery the whole window once a marked interval rolls out. Only the server can clear its status.
export function useRollingUsageRefresh(
  rollingHours: () => number | undefined,
  coverage: Ref<UsageStatsCoverage | undefined>,
  refresh: () => void,
  billingReviewUntil?: Ref<string | undefined>,
) {
  watchEffect(onCleanup => {
    const hours = rollingHours()
    if (!hours) return
    const range = coverage.value
    // Only the last exclusion can be clipped by the end of this snapshot.
    const gapEnd = range && range.excluded.length > 1 ? range.excluded[0].end_time : range?.safe_from
    const ends = [gapEnd, billingReviewUntil?.value].filter((end): end is string => !!end)
    if (!ends.length) return
    // Date.parse truncates sub-milliseconds. Round up to the first non-overlapping instant.
    const expires = Math.min(...ends.map(end => Date.parse(end) + Number(/\.\d{3}\d*[1-9]/.test(end)))) + hours * 3_600_000
    function refreshIfDue() {
      if (document.hidden || Date.now() < expires) return
      cancel()
      refresh()
    }
    function cancel() {
      window.clearTimeout(timer)
      document.removeEventListener('visibilitychange', refreshIfDue)
    }
    const timer = window.setTimeout(refreshIfDue, Math.max(0, expires - Date.now()))
    document.addEventListener('visibilitychange', refreshIfDue)
    onCleanup(cancel)
  })
}

export function usageExportRange(params: UsageQueryParams) {
  const start = params.start_time ?? params.start_date
  const end = params.end_time ?? params.end_date
  return (start + '_to_' + end).replace(/:/g, '-')
}
