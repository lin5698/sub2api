<template>
  <div class="bg-gray-50/50 dark:bg-dark-700/30">
    <div v-if="loading" class="flex items-center justify-center py-3">
      <LoadingSpinner />
    </div>
    <p v-else-if="error" role="status" class="p-3 text-center text-xs text-ink-soft">
      {{ t(error === 'incomplete' ? 'admin.dashboard.chartsUnavailable' : 'admin.dashboard.failedToLoad') }}
    </p>
    <div v-else-if="items.length === 0" class="py-2 text-center text-xs text-gray-400">
      {{ t('admin.dashboard.noDataAvailable') }}
    </div>
    <table v-else class="w-full text-xs">
      <tbody>
        <tr
          v-for="user in items"
          :key="user.user_id"
          class="border-t border-gray-100/50 dark:border-dark-700/50"
        >
          <td class="max-w-[120px] truncate py-1 pl-6 text-gray-600 dark:text-ink-soft" :title="user.email">
            {{ user.email || `User #${user.user_id}` }}
          </td>
          <td class="py-1 text-right text-gray-500 dark:text-ink-soft">
            {{ user.requests.toLocaleString() }}
          </td>
          <td class="py-1 text-right text-gray-500 dark:text-ink-soft">
            {{ formatTokens(user.total_tokens) }}
          </td>
          <td class="py-1 text-right text-success-600 dark:text-success-400">
            {{ formatDistributionCost(user.actual_cost) }}
          </td>
          <td v-if="showAccountCost" class="py-1 text-right text-warning-500 dark:text-warning-400">
            {{ user.account_cost == null ? t('admin.dashboard.unavailable') : formatDistributionCost(user.account_cost, true) }}
          </td>
          <td class="py-1 pr-1 text-right text-gray-400 dark:text-ink-faint">
            {{ formatDistributionCost(user.cost) }}
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { formatDistributionCost } from '@/utils/billingCredits'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import type { UserBreakdownItem } from '@/types'

const { t } = useI18n()

const props = withDefaults(defineProps<{
  items: UserBreakdownItem[]
  error?: 'incomplete' | 'failed'
  loading?: boolean
  showAccountCost?: boolean
}>(), {
  loading: false,
  showAccountCost: true,
})

const showAccountCost = computed(() => props.showAccountCost)

const formatTokens = (value: number): string => {
  if (value >= 1_000_000_000) return `${(value / 1_000_000_000).toFixed(2)}B`
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`
  if (value >= 1_000) return `${(value / 1_000).toFixed(2)}K`
  return value.toLocaleString()
}
</script>
