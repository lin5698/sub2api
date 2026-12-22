<template>
  <div class="distribution-card card min-w-0 p-4">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-on-signal">
        {{ t('admin.dashboard.groupDistribution') }}
      </h3>
      <div
        v-if="showMetricToggle"
        class="inline-flex flex-wrap rounded-lg border border-gray-200 bg-gray-50 p-0.5 dark:border-dark-700 dark:bg-dark-800"
      >
        <button
          type="button"
          class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
          :class="metric === 'tokens'
            ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
            : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'"
          @click="emit('update:metric', 'tokens')"
        >
          {{ t('admin.dashboard.metricTokens') }}
        </button>
        <button
          type="button"
          class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
          :class="metric === 'actual_cost'
            ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
            : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'"
          @click="emit('update:metric', 'actual_cost')"
        >
          {{ t('admin.dashboard.metricActualCost') }}
        </button>
      </div>
    </div>
    <div v-if="loading" class="flex h-48 items-center justify-center">
      <LoadingSpinner />
    </div>
    <div v-else-if="displayGroupStats.length > 0 && chartData" class="distribution flex flex-col items-center gap-4">
      <div class="distribution-chart h-48 w-48 shrink-0">
        <Doughnut :data="chartData" :options="doughnutOptions" />
      </div>
      <div class="distribution-list max-h-48 w-full min-w-0 flex-1 overflow-auto">
        <table class="distribution-table w-full text-xs">
          <thead>
            <tr class="text-gray-500 dark:text-ink-soft">
              <th class="pb-2 text-left">{{ t('admin.dashboard.group') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.requests') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.tokens') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.actual') }}</th>
              <th v-if="showAccountCost" class="pb-2 text-right">{{ t('admin.dashboard.accountCost') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.standard') }}</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="group in displayGroupStats" :key="group.group_id">
              <tr
                class="border-t border-gray-100 transition-colors dark:border-dark-700"
                :class="enableBreakdown && group.group_id > 0 ? 'cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700/40' : ''"
                @click="enableBreakdown && group.group_id > 0 && toggleBreakdown(group.group_id)"
              >
                <td
                  class="max-w-[100px] truncate py-1.5 font-medium"
                  :class="enableBreakdown && group.group_id > 0 ? 'text-signal hover:text-primary-700 dark:text-primary-300 dark:hover:text-primary-200' : 'text-gray-900 dark:text-on-signal'"
                  :title="group.group_name || String(group.group_id)"
                >
                  <component
                    :is="enableBreakdown && group.group_id > 0 ? 'button' : 'span'"
                    :type="enableBreakdown && group.group_id > 0 ? 'button' : undefined"
                    :aria-expanded="enableBreakdown && group.group_id > 0 ? expandedKey === group.group_id : undefined"
                    class="inline-flex max-w-full items-center gap-1 focus-visible:-outline-offset-2"
                  >
                    <svg v-if="enableBreakdown && group.group_id > 0 && expandedKey === group.group_id" class="h-3 w-3 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"/></svg>
                    <svg v-else-if="enableBreakdown && group.group_id > 0" class="h-3 w-3 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/></svg>
                    <span class="truncate">{{ group.group_name || t('admin.dashboard.noGroup') }}</span>
                  </component>
                </td>
                <td :data-label="t('admin.dashboard.requests')" class="py-1.5 text-right text-gray-600 dark:text-ink-soft">
                  {{ formatNumber(group.requests) }}
                </td>
                <td :data-label="t('admin.dashboard.tokens')" class="py-1.5 text-right text-gray-600 dark:text-ink-soft">
                  {{ formatTokens(group.total_tokens) }}
                </td>
                <td :data-label="t('admin.dashboard.actual')" class="py-1.5 text-right text-success-600 dark:text-success-400">
                  {{ formatDistributionCost(group.actual_cost) }}
                </td>
                <td v-if="showAccountCost" :data-label="t('admin.dashboard.accountCost')" class="py-1.5 text-right text-warning-500 dark:text-warning-400">
                  {{ group.account_cost == null ? t('admin.dashboard.unavailable') : formatDistributionCost(group.account_cost, true) }}
                </td>
                <td :data-label="t('admin.dashboard.standard')" class="py-1.5 text-right text-ink-soft dark:text-ink-faint">
                  {{ formatDistributionCost(group.cost) }}
                </td>
              </tr>
              <!-- User breakdown sub-rows -->
              <tr v-if="expandedKey === group.group_id">
                <td :colspan="distributionColspan" class="p-0">
                  <UserBreakdownSubTable
                    :items="breakdownItems"
                    :error="breakdownError"
                    :loading="breakdownLoading"
                    :show-account-cost="showAccountCost"
                  />
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </div>
    <div
      v-else
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-ink-soft"
    >
      {{ t(local ? 'usageCoverage.localEmpty' : 'admin.dashboard.noDataAvailable') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { formatDistributionCost } from '@/utils/billingCredits'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Chart as ChartJS, ArcElement, Tooltip, Legend } from 'chart.js'
import { Doughnut } from 'vue-chartjs'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { useChartTheme } from '@/features/chart-theme/useChartTheme'
import UserBreakdownSubTable from './UserBreakdownSubTable.vue'
import type { GroupStat, UsageStatsCoverage } from '@/types'
import { useUserBreakdown } from './useUserBreakdown'

ChartJS.register(ArcElement, Tooltip, Legend)

const { t } = useI18n()

type DistributionMetric = 'tokens' | 'actual_cost'

const props = withDefaults(defineProps<{
  groupStats: GroupStat[]
  local?: boolean
  loading?: boolean
  metric?: DistributionMetric
  showMetricToggle?: boolean
  enableBreakdown?: boolean
  showAccountCost?: boolean
  startDate?: string
  endDate?: string
  filters?: Record<string, any>
}>(), {
  loading: false,
  metric: 'tokens',
  showMetricToggle: false,
  enableBreakdown: true,
  showAccountCost: true,
})

const emit = defineEmits<{
  'coverage-change': [coverage: UsageStatsCoverage]
  'update:metric': [value: DistributionMetric]
}>()

const { expandedKey, breakdownItems, breakdownLoading, breakdownError, toggleBreakdown } = useUserBreakdown(
  props, (group_id: number) => ({ group_id }), coverage => emit('coverage-change', coverage),
)

const showAccountCost = computed(() => props.showAccountCost)
const distributionColspan = computed(() => showAccountCost.value ? 6 : 5)

// 序列色只来自 chartPalette（唯一来源），主题切换时自动重取
const { palette } = useChartTheme()

const displayGroupStats = computed(() => {
  if (!props.groupStats?.length) return []

  const metricKey = props.metric === 'actual_cost' ? 'actual_cost' : 'total_tokens'
  return [...props.groupStats].sort((a, b) => toFiniteNumber(b[metricKey]) - toFiniteNumber(a[metricKey]))
})

const chartData = computed(() => {
  if (!props.groupStats?.length) return null

  return {
    labels: displayGroupStats.value.map((g) => g.group_name || String(g.group_id)),
    datasets: [
      {
        data: displayGroupStats.value.map((g) => toFiniteNumber(props.metric === 'actual_cost' ? g.actual_cost : g.total_tokens)),
        backgroundColor: displayGroupStats.value.map(
          (_, index) => palette.value.series[index % palette.value.series.length]
        ),
        borderWidth: 0
      }
    ]
  }
})

const doughnutOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  plugins: {
    legend: {
      display: false
    },
    tooltip: {
      callbacks: {
        label: (context: any) => {
          const value = context.raw as number
          const total = context.dataset.data.reduce((a: number, b: number) => a + b, 0)
          const percentage = total > 0 ? ((value / total) * 100).toFixed(1) : '0.0'
          const formattedValue = props.metric === 'actual_cost'
            ? formatDistributionCost(value)
            : formatTokens(value)
          return `${context.label}: ${formattedValue} (${percentage}%)`
        }
      }
    }
  }
}))

const formatTokens = (value: number): string => {
  if (value >= 1_000_000_000) {
    return `${(value / 1_000_000_000).toFixed(2)}B`
  } else if (value >= 1_000_000) {
    return `${(value / 1_000_000).toFixed(2)}M`
  } else if (value >= 1_000) {
    return `${(value / 1_000).toFixed(2)}K`
  }
  return value.toLocaleString()
}

const formatNumber = (value: number): string => {
  return toFiniteNumber(value).toLocaleString()
}

const toFiniteNumber = (value: unknown): number => {
  const numberValue = Number(value)
  return Number.isFinite(numberValue) ? numberValue : 0
}
</script>

<style scoped src="./distribution.css"></style>
