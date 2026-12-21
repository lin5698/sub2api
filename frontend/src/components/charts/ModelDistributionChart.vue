<template>
  <div class="model-card card min-w-0 p-4">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-on-signal">
        {{ !enableRankingView || activeView === 'model_distribution'
          ? t('admin.dashboard.modelDistribution')
          : t('admin.dashboard.spendingRankingTitle') }}
      </h3>
      <div class="flex min-w-0 flex-wrap items-center justify-end gap-2">
        <div
          v-if="showSourceToggle"
          class="inline-flex flex-wrap rounded-lg border border-gray-200 bg-gray-50 p-0.5 dark:border-dark-700 dark:bg-dark-800"
        >
          <button
            type="button"
            class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
            :class="source === 'requested'
              ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
              : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'"
            @click="emit('update:source', 'requested')"
          >
            {{ t('usage.requestedModel') }}
          </button>
          <button
            type="button"
            class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
            :class="source === 'upstream'
              ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
              : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'"
            @click="emit('update:source', 'upstream')"
          >
            {{ t('usage.upstreamModel') }}
          </button>
          <button
            type="button"
            class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
            :class="source === 'mapping'
              ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
              : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'"
            @click="emit('update:source', 'mapping')"
          >
            {{ t('usage.mapping') }}
          </button>
        </div>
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
        <div v-if="enableRankingView" class="inline-flex flex-wrap rounded-lg bg-gray-100 p-1 dark:bg-dark-800">
          <button
            type="button"
            class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
            :aria-pressed="activeView === 'model_distribution'"
            :class="
              activeView === 'model_distribution'
                ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
                : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'
            "
            @click="activeView = 'model_distribution'"
          >
            {{ t('admin.dashboard.viewModelDistribution') }}
          </button>
          <button
            type="button"
            class="rounded-md px-2.5 py-1 text-xs font-medium transition-colors min-h-[44px] sm:min-h-0"
            :aria-pressed="activeView === 'spending_ranking'"
            :class="
              activeView === 'spending_ranking'
                ? 'bg-white text-gray-900 dark:bg-dark-700 dark:text-on-signal'
                : 'text-gray-500 hover:text-gray-700 dark:text-ink-soft dark:hover:text-ink'
            "
            @click="activeView = 'spending_ranking'"
          >
            {{ t('admin.dashboard.viewSpendingRanking') }}
          </button>
        </div>
      </div>
    </div>

    <div v-if="activeView === 'model_distribution' && loading" class="flex h-48 items-center justify-center">
      <LoadingSpinner />
    </div>
    <div v-else-if="activeView === 'model_distribution' && $slots.unavailable" class="text-sm text-ink-soft">
      <slot name="unavailable" />
    </div>
    <div
      v-else-if="activeView === 'model_distribution' && displayModelStats.length > 0 && chartData"
      class="distribution flex flex-col items-center gap-4"
    >
      <div class="h-48 w-48 shrink-0">
        <Doughnut :data="chartData" :options="doughnutOptions" />
      </div>
      <div class="max-h-48 w-full min-w-0 flex-1 overflow-auto">
        <table class="model-table w-full text-xs">
          <thead>
            <tr class="text-gray-500 dark:text-ink-soft">
              <th class="pb-2 text-left">{{ t('admin.dashboard.model') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.requests') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.tokens') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.actual') }}</th>
              <th v-if="showAccountCost" class="pb-2 text-right">{{ t('admin.dashboard.accountCost') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.standard') }}</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="model in displayModelStats" :key="model.model">
              <tr
                class="border-t border-gray-100 transition-colors dark:border-dark-700"
                :class="enableBreakdown ? 'cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700/40' : ''"
                @click="enableBreakdown && toggleBreakdown('model', model.model)"
              >
                <td
                  class="max-w-[100px] truncate py-1.5 font-medium"
                  :class="enableBreakdown ? 'text-primary-600 hover:text-primary-800 dark:text-primary-400 dark:hover:text-primary-300' : 'text-gray-900 dark:text-on-signal'"
                  :title="model.model"
                >
                  <component
                    :is="enableBreakdown ? 'button' : 'span'"
                    :type="enableBreakdown ? 'button' : undefined"
                    :aria-expanded="enableBreakdown ? expandedKey === `model-${model.model}` : undefined"
                    class="inline-flex max-w-full items-center gap-1 focus-visible:-outline-offset-2"
                  >
                    <svg v-if="enableBreakdown && expandedKey === `model-${model.model}`" class="h-3 w-3 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7"/></svg>
                    <svg v-else-if="enableBreakdown" class="h-3 w-3 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 5l7 7-7 7"/></svg>
                    <span class="truncate">{{ model.model }}</span>
                  </component>
                </td>
                <td :data-label="t('admin.dashboard.requests')" class="py-1.5 text-right text-gray-600 dark:text-ink-soft">
                  {{ formatNumber(model.requests) }}
                </td>
                <td :data-label="t('admin.dashboard.tokens')" class="py-1.5 text-right text-gray-600 dark:text-ink-soft">
                  {{ formatTokens(model.total_tokens) }}
                </td>
                <td :data-label="t('admin.dashboard.actual')" class="py-1.5 text-right text-success-600 dark:text-success-400">
                  {{ formatDistributionCost(model.actual_cost) }}
                </td>
                <td v-if="showAccountCost" :data-label="t('admin.dashboard.accountCost')" class="py-1.5 text-right text-warning-500 dark:text-warning-400">
                  {{ model.account_cost == null ? t('admin.dashboard.unavailable') : formatDistributionCost(model.account_cost, true) }}
                </td>
                <td :data-label="t('admin.dashboard.standard')" class="py-1.5 text-right text-ink-soft dark:text-ink-faint">
                  {{ formatDistributionCost(model.cost) }}
                </td>
              </tr>
              <tr v-if="expandedKey === `model-${model.model}`">
                <td :colspan="distributionColspan" class="p-0">
                  <p v-if="breakdownError" role="status" class="p-3 text-center text-xs text-ink-soft">
                    {{ t(breakdownError === 'incomplete' ? 'admin.dashboard.chartsUnavailable' : 'admin.dashboard.failedToLoad') }}
                  </p>
                  <UserBreakdownSubTable
                    v-else
                    :items="breakdownItems"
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
      v-else-if="activeView === 'model_distribution'"
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-ink-soft"
    >
      {{ t('admin.dashboard.noDataAvailable') }}
    </div>

    <div v-else-if="rankingLoading" class="flex h-48 items-center justify-center">
      <LoadingSpinner />
    </div>
    <div
      v-else-if="rankingError"
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-ink-soft"
    >
      {{ t('admin.dashboard.failedToLoad') }}
    </div>
    <div v-else-if="rankingDisplayItems.length > 0 && rankingChartData" class="distribution flex flex-col items-center gap-4">
      <div class="h-48 w-48 shrink-0">
        <Doughnut :data="rankingChartData" :options="rankingDoughnutOptions" />
      </div>
      <div class="max-h-48 w-full min-w-0 flex-1 overflow-auto">
        <table class="model-table w-full text-xs">
          <caption v-if="filters?.start_time" class="pb-2 text-left text-ink-soft">
            {{ t('admin.dashboard.rankingExactRange') }}
          </caption>
          <thead>
            <tr class="text-gray-500 dark:text-ink-soft">
              <th class="pb-2 text-left">{{ t('admin.dashboard.spendingRankingUser') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.spendingRankingRequests') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.spendingRankingTokens') }}</th>
              <th class="pb-2 text-right">{{ t('admin.dashboard.spendingRankingSpend') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="(item, index) in rankingDisplayItems"
              :key="item.isOther ? 'others' : `${item.user_id}-${index}`"
              class="border-t border-gray-100 transition-colors dark:border-dark-700"
              :class="item.isOther
                ? 'bg-gray-50/70 dark:bg-dark-700/20'
                : 'cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700/40'"
              @click="item.isOther ? undefined : emit('ranking-click', item)"
            >
              <td class="py-1.5">
                <div class="flex min-w-0 items-center gap-2">
                  <span class="shrink-0 text-[11px] font-semibold text-gray-500 dark:text-ink-soft">
                    {{ item.isOther ? 'Σ' : `#${index + 1}` }}
                  </span>
                  <component
                    :is="item.isOther ? 'span' : 'button'"
                    :type="item.isOther ? undefined : 'button'"
                    class="block max-w-[140px] truncate font-medium text-gray-900 focus-visible:-outline-offset-2 dark:text-on-signal"
                    :title="getRankingRowLabel(item)"
                  >
                    {{ getRankingRowLabel(item) }}
                  </component>
                </div>
              </td>
              <td :data-label="t('admin.dashboard.spendingRankingRequests')" class="py-1.5 text-right text-gray-600 dark:text-ink-soft">
                {{ formatNumber(item.requests) }}
              </td>
              <td :data-label="t('admin.dashboard.spendingRankingTokens')" class="py-1.5 text-right text-gray-600 dark:text-ink-soft">
                {{ formatTokens(item.tokens) }}
              </td>
              <td :data-label="t('admin.dashboard.spendingRankingSpend')" class="py-1.5 text-right text-success-600 dark:text-success-400">
                {{ formatDistributionCost(item.actual_cost) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
    <div
      v-else
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-ink-soft"
    >
      {{ t('admin.dashboard.noDataAvailable') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { formatDistributionCost } from '@/utils/billingCredits'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Chart as ChartJS, ArcElement, Tooltip, Legend } from 'chart.js'
import { Doughnut } from 'vue-chartjs'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import UserBreakdownSubTable from './UserBreakdownSubTable.vue'
import { useChartTheme } from '@/features/chart-theme/useChartTheme'
import type { ModelStat, UserSpendingRankingItem, UserBreakdownItem } from '@/types'
import { getUserBreakdown } from '@/api/admin/dashboard'
import { isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'

ChartJS.register(ArcElement, Tooltip, Legend)

const { t } = useI18n()

type DistributionMetric = 'tokens' | 'actual_cost'
type ModelSource = 'requested' | 'upstream' | 'mapping'
type RankingDisplayItem = UserSpendingRankingItem & { isOther?: boolean }
const props = withDefaults(defineProps<{
  modelStats: ModelStat[]
  upstreamModelStats?: ModelStat[]
  mappingModelStats?: ModelStat[]
  source?: ModelSource
  enableRankingView?: boolean
  rankingItems?: UserSpendingRankingItem[]
  rankingTotalActualCost?: number
  rankingTotalRequests?: number
  rankingTotalTokens?: number
  loading?: boolean
  metric?: DistributionMetric
  showSourceToggle?: boolean
  showMetricToggle?: boolean
  enableBreakdown?: boolean
  showAccountCost?: boolean
  rankingLoading?: boolean
  rankingError?: boolean
  startDate?: string
  endDate?: string
  filters?: Record<string, any>
}>(), {
  upstreamModelStats: () => [],
  mappingModelStats: () => [],
  source: 'requested',
  enableRankingView: false,
  rankingItems: () => [],
  rankingTotalActualCost: 0,
  rankingTotalRequests: 0,
  rankingTotalTokens: 0,
  loading: false,
  metric: 'tokens',
  showSourceToggle: false,
  showMetricToggle: false,
  enableBreakdown: true,
  showAccountCost: true,
  rankingLoading: false,
  rankingError: false
})

const expandedKey = ref<string | null>(null)
const breakdownItems = ref<UserBreakdownItem[]>([])
const breakdownLoading = ref(false)
const breakdownError = ref<'incomplete' | 'failed' | null>(null)
let breakdownSeq = 0

watch(() => [props.startDate, props.endDate, props.filters, props.source], () => {
  breakdownSeq++
  expandedKey.value = null
})

const toggleBreakdown = async (type: string, id: string) => {
  const seq = ++breakdownSeq
  const key = `${type}-${id}`
  if (expandedKey.value === key) {
    expandedKey.value = null
    return
  }
  expandedKey.value = key
  breakdownLoading.value = true
  breakdownError.value = null
  breakdownItems.value = []
  try {
    const res = await getUserBreakdown({
      ...props.filters,
      ...(props.startDate && { start_date: props.startDate }),
      ...(props.endDate && { end_date: props.endDate }),
      model: id,
      model_source: props.source,
    })
    if (seq === breakdownSeq) breakdownItems.value = res.users
  } catch (error) {
    if (seq === breakdownSeq) {
      breakdownError.value = isUsageStatsIncomplete(error) ? 'incomplete' : 'failed'
    }
  } finally {
    if (seq === breakdownSeq) breakdownLoading.value = false
  }
}

const emit = defineEmits<{
  'update:metric': [value: DistributionMetric]
  'update:source': [value: ModelSource]
  'ranking-click': [item: UserSpendingRankingItem]
}>()

const enableRankingView = computed(() => props.enableRankingView)
const showAccountCost = computed(() => props.showAccountCost)
const distributionColspan = computed(() => showAccountCost.value ? 6 : 5)
const activeView = ref<'model_distribution' | 'spending_ranking'>('model_distribution')

// 序列色只来自 chartPalette（唯一来源），主题切换时自动重取
const { palette } = useChartTheme()

const displayModelStats = computed(() => {
  const sourceStats = props.source === 'upstream'
    ? props.upstreamModelStats
    : props.source === 'mapping'
      ? props.mappingModelStats
      : props.modelStats
  if (!sourceStats?.length) return []

  const metricKey = props.metric === 'actual_cost' ? 'actual_cost' : 'total_tokens'
  return [...sourceStats].sort((a, b) => toFiniteNumber(b[metricKey]) - toFiniteNumber(a[metricKey]))
})

const chartData = computed(() => {
  if (!displayModelStats.value.length) return null

  return {
    labels: displayModelStats.value.map((m) => m.model),
    datasets: [
      {
        data: displayModelStats.value.map((m) => toFiniteNumber(props.metric === 'actual_cost' ? m.actual_cost : m.total_tokens)),
        backgroundColor: displayModelStats.value.map(
          (_, index) => palette.value.series[index % palette.value.series.length]
        ),
        borderWidth: 0
      }
    ]
  }
})

const rankingChartData = computed(() => {
  if (!props.rankingItems?.length) return null

  const labels = props.rankingItems.map((item, index) => `#${index + 1} ${getRankingUserLabel(item)}`)
  const data = props.rankingItems.map((item) => toFiniteNumber(item.actual_cost))
  const series = palette.value.series
  const backgroundColor = props.rankingItems.map((_, index) => series[index % series.length])

  if (otherRankingItem.value) {
    labels.push(t('admin.dashboard.spendingRankingOther'))
    data.push(otherRankingItem.value.actual_cost)
    backgroundColor.push(palette.value.axis)
  }

  return {
    labels,
    datasets: [
      {
        data,
        backgroundColor,
        borderWidth: 0
      }
    ]
  }
})

const otherRankingItem = computed<RankingDisplayItem | null>(() => {
  if (!props.rankingItems?.length) return null

  const rankedActualCost = props.rankingItems.reduce((sum, item) => sum + toFiniteNumber(item.actual_cost), 0)
  const rankedRequests = props.rankingItems.reduce((sum, item) => sum + toFiniteNumber(item.requests), 0)
  const rankedTokens = props.rankingItems.reduce((sum, item) => sum + toFiniteNumber(item.tokens), 0)

  const otherActualCost = Math.max((props.rankingTotalActualCost || 0) - rankedActualCost, 0)
  const otherRequests = Math.max((props.rankingTotalRequests || 0) - rankedRequests, 0)
  const otherTokens = Math.max((props.rankingTotalTokens || 0) - rankedTokens, 0)

  if (otherActualCost <= 0.000001 && otherRequests <= 0 && otherTokens <= 0) return null

  return {
    user_id: 0,
    email: '',
    username: '',
    actual_cost: otherActualCost,
    requests: otherRequests,
    tokens: otherTokens,
    isOther: true
  }
})

const rankingDisplayItems = computed<RankingDisplayItem[]>(() => {
  if (!props.rankingItems?.length) return []
  return otherRankingItem.value
    ? [...props.rankingItems, otherRankingItem.value]
    : [...props.rankingItems]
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

const rankingDoughnutOptions = computed(() => ({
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
          return `${context.label}: ${formatDistributionCost(value)} (${percentage}%)`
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

const getRankingUserLabel = (item: UserSpendingRankingItem): string => {
  if (item.username?.trim()) return item.username.trim()
  if (item.email?.trim()) return item.email.trim()
  return t('admin.redeem.userPrefix', { id: item.user_id })
}

const getRankingRowLabel = (item: RankingDisplayItem): string => {
  if (item.isOther) return t('admin.dashboard.spendingRankingOther')
  return getRankingUserLabel(item)
}

const toFiniteNumber = (value: unknown): number => {
  const numberValue = Number(value)
  return Number.isFinite(numberValue) ? numberValue : 0
}
</script>

<style scoped>
.model-card { container-type: inline-size; }
@container (min-width: 40rem) {
  .distribution { flex-direction: row; }
}
@container (min-width: 26rem) {
  .model-table > :is(thead, tbody) > tr > :is(th, td) + :is(th, td) { padding-left: .5rem; }
}
@container (max-width: 26rem) {
  .model-table > thead th { @apply sr-only; }
  .model-table > tbody > tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    padding: .5rem 0;
  }
  .model-table > tbody > tr > td {
    max-width: none;
    padding: .125rem 0;
    overflow-wrap: anywhere;
  }
  .model-table > tbody > tr > td[colspan] { overflow-x: auto; }
  .model-table td[data-label] { display: flex; justify-content: space-between; gap: .5rem; }
  .model-table td[data-label]::before { content: attr(data-label); color: rgb(var(--ink-soft)); }
}
</style>
