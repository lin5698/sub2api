import { ref, shallowRef, watch } from 'vue'
import { getUserBreakdown, type UserBreakdownParams } from '@/api/admin/dashboard'
import type { UsageStatsCoverage, UserBreakdownItem } from '@/types'
import { getUsageCoverage, isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'

interface BreakdownScope {
  startDate?: string
  endDate?: string
  filters?: UserBreakdownParams
  source?: string
  loading?: boolean
  enableBreakdown?: boolean
}

export function useUserBreakdown<Key extends string | number>(
  scope: BreakdownScope,
  dimension: (key: Key) => UserBreakdownParams,
  onCoverageChange: (coverage: UsageStatsCoverage) => void,
) {
  const expandedKey = shallowRef<Key | null>(null)
  const breakdownItems = ref<UserBreakdownItem[]>([])
  const breakdownLoading = ref(false)
  const breakdownError = ref<'incomplete' | 'failed'>()
  let request = 0

  function collapse() {
    request++
    expandedKey.value = null
    breakdownItems.value = []
    breakdownLoading.value = false
    breakdownError.value = undefined
  }

  watch(
    () => [scope.startDate, scope.endDate, scope.filters, scope.source, scope.loading, scope.enableBreakdown],
    collapse,
    { deep: true },
  )

  async function toggleBreakdown(key: Key) {
    const closing = expandedKey.value === key
    collapse()
    if (closing) return

    // Reopening the same row must not let the original response change it.
    const current = request
    expandedKey.value = key
    breakdownLoading.value = true
    const params = { ...scope.filters, ...dimension(key) }
    if (params.start_time || params.end_time) {
      delete params.start_date
      delete params.end_date
    } else {
      if (scope.startDate) params.start_date = scope.startDate
      if (scope.endDate) params.end_date = scope.endDate
    }
    try {
      const { users } = await getUserBreakdown(params)
      if (current === request) breakdownItems.value = users ?? []
    } catch (error) {
      if (current !== request) return
      const coverage = getUsageCoverage(error)
      if (coverage) {
        collapse()
        onCoverageChange(coverage)
      } else {
        breakdownError.value = isUsageStatsIncomplete(error) ? 'incomplete' : 'failed'
      }
    } finally {
      if (current === request) breakdownLoading.value = false
    }
  }

  return { expandedKey, breakdownItems, breakdownLoading, breakdownError, toggleBreakdown }
}
