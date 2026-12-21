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

  watch(() => [scope.startDate, scope.endDate, scope.filters, scope.source, scope.loading], () => {
    request++
    expandedKey.value = null
  })

  async function toggleBreakdown(key: Key) {
    // Reopening the same row must not let the original response change it.
    const current = ++request
    if (expandedKey.value === key) {
      expandedKey.value = null
      return
    }
    expandedKey.value = key
    breakdownLoading.value = true
    breakdownError.value = undefined
    breakdownItems.value = []
    try {
      const { users } = await getUserBreakdown({
        ...scope.filters,
        ...(scope.startDate && { start_date: scope.startDate }),
        ...(scope.endDate && { end_date: scope.endDate }),
        ...dimension(key),
      })
      if (current === request) breakdownItems.value = users
    } catch (error) {
      if (current !== request) return
      const coverage = getUsageCoverage(error)
      if (coverage) {
        expandedKey.value = null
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
