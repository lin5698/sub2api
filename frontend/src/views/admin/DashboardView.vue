<template>
  <AppLayout :portal="!isClassic">
    <div :class="isClassic ? 'space-y-6' : 'gateway-dashboard space-y-4'">
      <header v-if="!isClassic">
        <p class="text-sm text-ink-soft">{{ t('portal.platformSummary') }}</p>
      </header>

      <div v-if="loading" role="status" :aria-label="t('common.loading')" class="flex items-center justify-center py-12">
        <LoadingSpinner />
      </div>

      <template v-else-if="stats">
        <div v-if="!localCards && hasPartialUsage && !hasGap" role="status" data-testid="usage-partial-notice"
          class="border-l-2 border-l-warning-500 border-y border-r border-rule bg-warning-50 px-4 py-3 text-sm text-warning-900 dark:bg-warning-900/20 dark:text-warning-200">
          {{ t('admin.dashboard.partialUsage') }}
        </div>

        <section v-if="verifiedTotals" data-testid="verified-totals" :class="isClassic ? 'card p-4' : 'panel p-4'">
          <h2 class="flex flex-wrap items-baseline gap-x-2 text-sm font-semibold text-ink">
            {{ acceptedDate ? t('admin.dashboard.intervalCoverage') : t('admin.dashboard.verifiedCoverage') }}
            <span class="font-normal text-ink-soft">
              {{ verifiedTotals.start_date }} → {{ verifiedTotals.end_date }} ({{ verifiedTotals.timezone }})
            </span>
          </h2>
          <p class="mt-1 text-xs text-ink-soft">
            {{ t(acceptedDate ? 'usageCoverage.acceptedTotalsHint' : 'usageCoverage.verifiedTotalsHint') }}
          </p>
          <p v-if="acceptedDate" class="mt-1 text-sm text-warning-700 dark:text-warning-300">
            {{ t('admin.dashboard.acceptedDay', { date: acceptedDate }) }}
          </p>
          <dl class="mt-3 grid grid-cols-2 items-end gap-4 break-words text-sm tabular-nums text-ink sm:grid-cols-3 xl:grid-cols-6">
            <div>
              <dt class="stat-label">{{ t('admin.dashboard.requests') }}</dt>
              <dd>{{ formatNumber(verifiedTotals.total_requests) }}</dd>
            </div>
            <div>
              <dt class="stat-label">{{ t('admin.dashboard.tokens') }}</dt>
              <dd>{{ formatNumber(verifiedTotals.total_tokens) }}</dd>
            </div>
            <div>
              <dt class="stat-label">{{ t(acceptedDate ? 'admin.dashboard.intervalAvgResponse' : 'admin.dashboard.verifiedAvgResponse') }}</dt>
              <dd>{{ formatDuration(verifiedTotals.average_duration_ms) }}</dd>
            </div>
            <div>
              <dt class="stat-label">{{ t('admin.dashboard.actual') }}</dt>
              <dd>{{ formatUsageCost(verifiedTotals.total_actual_cost) }}</dd>
            </div>
            <div>
              <dt class="stat-label">{{ t('admin.dashboard.accountCost') }}</dt>
              <dd>{{ formatUsageCost(verifiedTotals.total_account_cost, true) }}</dd>
            </div>
            <div>
              <dt class="stat-label">{{ t('admin.dashboard.standard') }}</dt>
              <dd>{{ formatUsageCost(verifiedTotals.total_cost) }}</dd>
            </div>
          </dl>
        </section>

        <p v-if="localCards" class="text-sm text-ink-soft">
          {{ stats.archived_daily_days
            ? t('admin.dashboard.archivedUsageHint', { days: stats.archived_daily_days })
            : t('usageCoverage.localCards') }}
        </p>
        <ClassicDashboardStats
          v-if="isClassic"
          :stats="stats"
          :usage-available="usageAvailable"
          :format-tokens="formatTokens"
          :format-number="formatNumber"
          :format-usage-cost="formatUsageCost"
          :format-duration="formatDuration"
        />

        <!-- 读数册：核心计数 -->
        <section v-else class="panel">
          <div class="panel-header flex-wrap gap-2">
            <h2 class="text-sm font-semibold text-ink">{{ t('admin.dashboard.apiKeys') }} · {{ t('admin.dashboard.accounts') }}</h2>
            <span class="font-read text-[0.6875rem] text-ink-faint">{{ t('common.total') }}</span>
          </div>
          <div class="grid grid-cols-2 divide-rule border-t-0 sm:grid-cols-4 sm:divide-x">
            <div class="border-b border-rule p-4 sm:border-b-0">
              <p class="stat-label">{{ t('admin.dashboard.apiKeys') }}</p>
              <p class="stat-value mt-1">{{ stats.total_api_keys }}</p>
              <p class="stat-trend stat-trend-up">{{ stats.active_api_keys }} {{ t('common.active') }}</p>
            </div>
            <div class="border-b border-rule p-4 sm:border-b-0">
              <p class="stat-label">{{ t('admin.dashboard.accounts') }}</p>
              <p class="stat-value mt-1">{{ stats.total_accounts }}</p>
              <p class="stat-trend">
                <span class="text-success-600 dark:text-success-400">{{ stats.normal_accounts }} {{ t('common.active') }}</span>
                <span v-if="stats.error_accounts > 0" class="ml-1 text-danger-600 dark:text-danger-400">
                  {{ stats.error_accounts }} {{ t('common.error') }}
                </span>
              </p>
            </div>
            <div class="border-b border-rule p-4 sm:border-b-0">
              <p class="stat-label">{{ t('admin.dashboard.todayRequests') }}</p>
              <p class="stat-value mt-1">{{ formatNumber(usageAvailable('today') ? stats.today_requests : null) }}</p>
              <p class="stat-trend">{{ t('common.total') }} {{ formatNumber(usageAvailable('total') ? stats.total_requests : null) }}</p>
            </div>
            <div class="p-4">
              <p class="stat-label">{{ t('admin.dashboard.users') }}</p>
              <p class="stat-value mt-1">+{{ stats.today_new_users }}</p>
              <p class="stat-trend">{{ t('common.total') }} {{ formatNumber(stats.total_users) }}</p>
            </div>
          </div>
        </section>

        <!-- 读数册：用量与性能 -->
        <section v-if="!isClassic" class="panel">
          <div class="panel-header flex-wrap gap-2">
            <h2 class="text-sm font-semibold text-ink">{{ t('admin.dashboard.todayTokens') }} · {{ t('admin.dashboard.performance') }}</h2>
          </div>
          <div class="grid grid-cols-1 divide-rule sm:grid-cols-2 sm:divide-x lg:grid-cols-4">
            <div class="border-b border-rule p-4 lg:border-b-0">
              <p class="stat-label">{{ t('admin.dashboard.todayTokens') }}</p>
              <p class="stat-value mt-1">{{ formatTokens(usageAvailable('today') ? stats.today_tokens : null) }}</p>
              <p v-if="usageAvailable('today')" class="stat-trend">
                <span class="text-success-600 dark:text-success-400" :title="t('admin.dashboard.actual')">
                  {{ formatUsageCost(stats.today_actual_cost) }}
                </span>
                <span class="text-ink-faint">/</span>
                <span class="text-warning-600 dark:text-warning-400" :title="t('admin.dashboard.accountCost')">
                  {{ formatUsageCost(stats.today_account_cost, true) }}
                </span>
                <span class="text-ink-faint">/</span>
                <span class="text-ink-faint" :title="t('admin.dashboard.standard')">
                  {{ formatUsageCost(stats.today_cost) }}
                </span>
              </p>
              <p v-else class="stat-trend text-warning-700 dark:text-warning-300">{{ t('admin.dashboard.unavailable') }}</p>
            </div>
            <div class="border-b border-rule p-4 lg:border-b-0">
              <p class="stat-label">{{ t('admin.dashboard.totalTokens') }}</p>
              <p data-testid="total-tokens" class="stat-value mt-1">{{ formatTokens(usageAvailable('total') ? stats.total_tokens : null) }}</p>
              <p v-if="usageAvailable('total')" class="stat-trend">
                <span class="text-success-600 dark:text-success-400" :title="t('admin.dashboard.actual')">
                  {{ formatUsageCost(stats.total_actual_cost) }}
                </span>
                <span class="text-ink-faint">/</span>
                <span class="text-warning-600 dark:text-warning-400" :title="t('admin.dashboard.accountCost')">
                  {{ formatUsageCost(stats.total_account_cost, true) }}
                </span>
                <span class="text-ink-faint">/</span>
                <span class="text-ink-faint" :title="t('admin.dashboard.standard')">
                  {{ formatUsageCost(stats.total_cost) }}
                </span>
              </p>
              <p v-else class="stat-trend text-warning-700 dark:text-warning-300">{{ t('admin.dashboard.unavailable') }}</p>
            </div>
            <div class="border-b border-rule p-4 lg:border-b-0">
              <p class="stat-label">
                {{ t('admin.dashboard.performance') }}
                <span class="font-normal">· {{ t('admin.dashboard.performanceWindow') }}</span>
              </p>
              <p class="stat-value mt-1">{{ formatTokens(usageAvailable('performance') ? stats.rpm : null) }}<span class="ml-1 font-read text-[11px] text-ink-faint">RPM</span></p>
              <p class="stat-trend">{{ formatTokens(usageAvailable('performance') ? stats.tpm : null) }} TPM</p>
            </div>
            <div class="p-4">
              <p class="stat-label">{{ t('usageCoverage.averageAllTime') }}</p>
              <p class="stat-value mt-1">{{ formatDuration(usageAvailable('total') ? stats.average_duration_ms : null) }}</p>
              <p class="stat-trend">
                {{ formatNumber(usageAvailable('today') ? stats.active_users : null) }} {{ t('usageCoverage.activeToday') }}
              </p>
              <p class="stat-trend">
                {{ formatNumber(usageAvailable('hourly') ? stats.hourly_active_users : null) }} {{ t('usageCoverage.activeThisHour') }}
              </p>
            </div>
          </div>
        </section>

        <!-- 图表 -->
        <section :class="isClassic ? 'space-y-6' : 'panel'">
          <div :class="isClassic ? 'card p-4' : 'panel-header flex-wrap gap-2'">
            <h2 v-if="!isClassic" class="text-sm font-semibold text-ink">{{ t('admin.dashboard.timeRange') }}</h2>
            <div class="flex min-w-0 flex-wrap items-center" :class="isClassic ? 'gap-4' : 'gap-2'">
              <div class="flex flex-wrap items-center gap-2">
                <span v-if="isClassic" class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.timeRange') }}</span>
                <DateRangePicker
                  v-model:start-date="startDate"
                  v-model:end-date="endDate"
                  :applied-preset="appliedPreset"
                  :exact-range="fixedRange"
                  @change="onDateRangeChange"
                />
              </div>
              <button @click="loadDashboardStats" :disabled="chartsLoading" class="btn btn-secondary" :class="{ 'order-last': !isClassic }">
                {{ t('common.refresh') }}
              </button>
              <div class="flex items-center gap-2" :class="{ 'ml-auto': isClassic }">
                <span v-if="isClassic" class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.granularity') }}</span>
                <Select
                  v-model="granularity"
                  class="w-28"
                  :aria-label="t('admin.dashboard.granularity')"
                  :options="granularityOptions"
                  @change="loadChartData"
                />
              </div>
            </div>
          </div>

          <UsageCoverageNotice
            v-if="!chartsLoading && coverage?.excluded.length"
            :coverage="coverage" scope="admin" :rolling-hours="rollingHours"
            :selectable="canSelectSegment" @select="selectCoveredRange"
          />
          <UsageStatsIncompleteNotice
            v-else-if="!chartsLoading && (trendUnavailable || modelsUnavailable)"
            data-testid="charts-unavailable"
          />
          <p v-if="snapshotFailed && !chartsLoading" role="alert" class="px-4 py-3 text-sm text-ink-soft">
            {{ t('admin.dashboard.failedToLoad') }}
          </p>
          <div v-else-if="!modelsUnavailable || !trendUnavailable || chartsLoading" class="grid grid-cols-1"
            :class="[isClassic ? 'gap-6' : 'gap-4 border-t border-rule p-4 sm:p-5',
              !modelsUnavailable && !trendUnavailable && (isClassic ? 'lg:grid-cols-2' : 'xl:grid-cols-2')]">
            <ModelDistributionChart
              v-if="!modelsUnavailable"
              :local="localCharts"
              :key="`${rankingAvailable}-${chartRange.start_time ?? startDate}-${chartRange.end_time ?? endDate}`"
              :model-stats="modelStats"
              :enable-ranking-view="rankingAvailable"
              :ranking-items="rankingItems"
              :ranking-total-actual-cost="rankingTotalActualCost"
              :ranking-total-requests="rankingTotalRequests"
              :ranking-total-tokens="rankingTotalTokens"
              :loading="chartsLoading"
              :ranking-loading="rankingLoading"
              :ranking-error="rankingError"
              :filters="snapshotRange"
              @ranking-click="goToUserUsage"
              @coverage-change="invalidateChartWindow"
            />
            <TokenUsageTrend v-if="!trendUnavailable" :trend-data="trendData" :loading="chartsLoading"
              :coverage="coverage" :granularity="granularity" />
          </div>
        </section>

        <!-- 用户用量趋势 -->
        <section v-if="showUsersTrend" :class="isClassic ? 'card p-4' : 'panel'">
          <div :class="isClassic ? 'mb-4 flex flex-wrap items-center justify-between gap-3' : 'panel-header flex-wrap gap-2'">
            <h2 class="text-sm font-semibold text-ink">
              {{ t('admin.dashboard.recentUsage') }}<span v-if="isClassic"> (Top 12)</span>
              <span v-else class="ml-1 font-read text-[11px] text-ink-faint">Top 12</span>
            </h2>
            <div class="flex gap-1" role="group" :aria-label="t('admin.dashboard.recentUsage')">
              <button v-for="metric in (['tokens', 'actual_cost'] as const)" :key="metric" type="button"
                :class="isClassic
                  ? ['rounded px-2 py-1 text-xs', userTrendMetric === metric ? 'bg-tax-blue-600 text-on-signal' : 'text-gray-600 dark:text-gray-300']
                  : ['btn btn-sm', userTrendMetric === metric ? 'btn-secondary text-ink' : 'btn-ghost']"
                :aria-pressed="userTrendMetric === metric" @click="setUserTrendMetric(metric)">
                {{ t(metric === 'tokens' ? 'admin.dashboard.tokens' : 'admin.dashboard.actualSpending') }}
              </button>
            </div>
          </div>
          <div class="h-64" :class="{ 'border-t border-rule p-4': !isClassic }">
            <div v-if="chartsLoading || userTrendLoading" class="flex h-full items-center justify-center">
              <LoadingSpinner size="md" />
            </div>
            <div v-else-if="userTrendFailed" role="alert" class="flex h-full items-center justify-center text-sm text-ink-soft">
              {{ t('admin.dashboard.failedToLoad') }}
            </div>
            <Line v-else-if="userTrendChartData" :data="userTrendChartData" :options="lineOptions" :plugins="plugins" />
            <div v-else class="flex h-full items-center justify-center text-sm text-ink-soft">
              {{ t(localCharts ? 'usageCoverage.localEmpty' : 'admin.dashboard.noDataAvailable') }}
            </div>
          </div>
        </section>
      </template>
      <div v-else role="alert" class="panel flex flex-wrap items-center justify-between gap-3 p-5">
        {{ t('admin.dashboard.failedToLoad') }}
        <button type="button" class="btn btn-secondary" @click="loadDashboardStats">{{ t('common.refresh') }}</button>
      </div>
    </div>
  </AppLayout>
</template>


<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { formatCustomerCredit, formatDistributionCost } from '@/utils/billingCredits'
import { formatDateLocalInput } from '@/utils/format'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
import { adminAPI } from '@/api/admin'
import type { DashboardRange } from '@/api/admin/dashboard'
import type {
  DashboardStats,
  UsageCoverageSegment,
  UsageStatsCoverage,
  TrendDataPoint,
  ModelStat,
  UserUsageTrendPoint,
  UserSpendingRankingItem
} from '@/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import { isClassic } from '@/composables/useInterface'
import ClassicDashboardStats from './ClassicDashboardStats.vue'
import { canSelectSegment, coveredRange } from './usageCoverageRange'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import UsageCoverageNotice from '@/components/common/UsageCoverageNotice.vue'
import UsageStatsIncompleteNotice from '@/components/common/UsageStatsIncompleteNotice.vue'
import Select from '@/components/common/Select.vue'
import ModelDistributionChart from '@/components/charts/ModelDistributionChart.vue'
import TokenUsageTrend from '@/components/charts/TokenUsageTrend.vue'
import { getUsageCoverage, isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'
import { useRollingUsageRefresh } from '@/views/useUsageRecordCoverage'
import { withAlpha } from '@/styles/chartPalette'
import { useTrendCoverage } from '@/components/charts/useTrendCoverage'

import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Tooltip,
  Legend,
  Filler
} from 'chart.js'
import { Line } from 'vue-chartjs'

// Register Chart.js components
ChartJS.register(
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Tooltip,
  Legend,
  Filler
)

const appStore = useAppStore()
const router = useRouter()
const stats = ref<DashboardStats | null>(null)
const loading = ref(true)
const chartsLoading = ref(false)
const snapshotFailed = ref(false)
const trendUnavailable = ref(false)
const modelsUnavailable = ref(false)
const coverage = ref<UsageStatsCoverage>()
const granularity = ref<'day' | 'hour'>('hour')
const trendData = ref<TrendDataPoint[]>([])
const { labels, plugins, palette, partial: hasGap, localBasis: localCharts } = useTrendCoverage(
  () => trendData.value, () => coverage.value, () => granularity.value,
)
const localCards = computed(() => stats.value?.usage_basis === 'local')
const userTrendFailed = ref(false)
const showUsersTrend = computed(() => !snapshotFailed.value && (localCharts.value || !hasGap.value)
  && !(modelsUnavailable.value && trendUnavailable.value))
const hasPartialUsage = computed(() => Object.values(stats.value?.usage_availability ?? {}).some(available => available === false))
// Verification flags do not hide local usage totals, including archived reports.
const usageAvailable = (section: 'total' | 'today' | 'hourly' | 'performance') =>
  localCards.value || stats.value?.usage_availability?.[section] !== false
const verifiedTotals = computed(() => stats.value?.usage_availability?.total === false ? stats.value.verified_totals : undefined)
const acceptedDate = computed(() => verifiedTotals.value?.accepted_date)
const rankingAvailable = computed(() => !snapshotFailed.value && !trendUnavailable.value && !modelsUnavailable.value)
const userTrendLoading = ref(false)
const rankingLoading = ref(false)
const rankingError = ref(false)

// Chart data
const modelStats = ref<ModelStat[]>([])
const userTrend = ref<UserUsageTrendPoint[]>([])
const userTrendMetric = ref<'tokens' | 'actual_cost'>('tokens')
const rankingItems = ref<UserSpendingRankingItem[]>([])
const rankingTotalActualCost = ref(0)
const rankingTotalRequests = ref(0)
const rankingTotalTokens = ref(0)
let chartLoadSeq = 0
let statsRefreshPending = false
let usersTrendLoadSeq = 0
let rankingLoadSeq = 0
const rankingLimit = 12

const appliedPreset = ref<string | null>('last24Hours')
const rollingHours = computed(() => appliedPreset.value === 'last24Hours' ? 24 : appliedPreset.value === '7days' ? 168 : undefined)
const fixedRange = ref<UsageCoverageSegment>()
const startDate = ref('')
const endDate = ref('')
const chartRange = ref<DashboardRange>({})
// Follow-up reads must use the same bucket labels even after a browser timezone change.
const snapshotRange = computed(() => coverage.value
  ? { ...chartRange.value, timezone: coverage.value.timezone }
  : chartRange.value)

// Granularity options for Select component
const granularityOptions = computed(() => [
  { value: 'day', label: t('admin.dashboard.day') },
  { value: 'hour', label: t('admin.dashboard.hour') }
])

// Line chart options (for user trend chart)
const lineOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: {
    intersect: false,
    mode: 'index' as const
  },
  plugins: {
    legend: {
      position: 'top' as const,
      labels: {
        color: palette.value.axis,
        usePointStyle: true,
        pointStyle: 'circle',
        padding: 15,
        font: {
          size: 11
        }
      }
    },
    tooltip: {
      itemSort: (a: any, b: any) => {
        const aValue = typeof a?.raw === 'number' ? a.raw : Number(a?.parsed?.y ?? 0)
        const bValue = typeof b?.raw === 'number' ? b.raw : Number(b?.parsed?.y ?? 0)
        return bValue - aValue
      },
      callbacks: {
        label: (context: any) => {
          return `${context.dataset.label}: ${formatUserTrendValue(context.raw)}`
        }
      }
    }
  },
  scales: {
    x: {
      offset: hasGap.value,
      grid: {
        color: palette.value.grid
      },
      ticks: {
        color: palette.value.axis,
        font: {
          size: 10
        }
      }
    },
    y: {
      grid: {
        color: palette.value.grid
      },
      ticks: {
        color: palette.value.axis,
        font: {
          size: 10
        },
        callback: (value: string | number) => formatUserTrendValue(Number(value))
      }
    }
  }
}))

// User trend chart data
const userTrendChartData = computed(() => {
  if (!userTrend.value?.length) return null

  const getDisplayName = (point: UserUsageTrendPoint): string => {
    const username = point.username?.trim()
    if (username) {
      return username
    }

    const email = point.email?.trim()
    if (email) {
      return email
    }

    return t('admin.redeem.userPrefix', { id: point.user_id })
  }

  // Group by user_id to avoid merging different users with the same display name
  const userGroups = new Map<number, { name: string; data: Map<string, number> }>()
  const allDates = new Set<string>()

  userTrend.value.forEach((point) => {
    allDates.add(point.date)
    const key = point.user_id
    if (!userGroups.has(key)) {
      userGroups.set(key, { name: getDisplayName(point), data: new Map() })
    }
    userGroups.get(key)!.data.set(point.date, userTrendMetric.value === 'tokens' ? point.tokens : point.actual_cost)
  })

  // Share the local window axis. Strict responses preserve the server's DST order.
  const orderedDates = localCharts.value ? labels.value : Array.from(allDates)
  // 序列色只有 palette 一个来源；超过 6 条时按顺序循环，保证第 1 条永远是信号色
  const colors = palette.value.series

  const datasets = Array.from(userGroups.values()).map((group, idx) => {
    const color = colors[idx % colors.length]
    return {
      label: group.name,
      data: orderedDates.map((date) => group.data.get(date) ?? (localCharts.value ? 0 : null)),
      borderColor: color,
      backgroundColor: withAlpha(color, 0.12),
      borderWidth: 1.5,
      fill: false,
      tension: 0.3
    }
  })

  return {
    labels: orderedDates,
    datasets
  }
})

// Format helpers
const formatUserTrendValue = (value: number | null): string =>
  userTrendMetric.value === 'tokens' ? formatTokens(value) : formatCustomerCredit(value)

const formatTokens = (value: number | null | undefined): string => {
  if (value == null) return t('admin.dashboard.unavailable')
  if (value >= 1_000_000_000) {
    return `${(value / 1_000_000_000).toFixed(2)}B`
  } else if (value >= 1_000_000) {
    return `${(value / 1_000_000).toFixed(2)}M`
  } else if (value >= 1_000) {
    return `${(value / 1_000).toFixed(2)}K`
  }
  return value.toLocaleString()
}

const formatNumber = (value: number | null | undefined): string => {
  if (value == null) return t('admin.dashboard.unavailable')
  return value.toLocaleString()
}

const formatUsageCost = (value: number | null | undefined, usd = false): string => {
  if (value == null) return t('admin.dashboard.unavailable')
  return formatDistributionCost(value, usd)
}

const formatDuration = (ms: number | null): string => {
  if (ms == null) return t('admin.dashboard.unavailable')
  if (ms >= 1000) {
    return `${(ms / 1000).toFixed(2)}s`
  }
  return `${Math.round(ms)}ms`
}

const goToUserUsage = (item: UserSpendingRankingItem) => {
  void router.push({
    path: '/admin/usage',
    query: {
      user_id: String(item.user_id),
      ...chartRange.value
    }
  })
}

// Date range change handler
const onDateRangeChange = (range: {
  startDate: string
  endDate: string
  preset: string | null
}) => {
  fixedRange.value = undefined
  appliedPreset.value = range.preset
  // Auto-select granularity based on date range
  const start = new Date(range.startDate)
  const end = new Date(range.endDate)
  const daysDiff = Math.ceil((end.getTime() - start.getTime()) / (1000 * 60 * 60 * 24))

  // If range is 1 day, use hourly granularity
  if (range.preset === 'last24Hours' || daysDiff <= 1) {
    granularity.value = 'hour'
  } else {
    granularity.value = 'day'
  }

  loadChartData()
}

const selectCoveredRange = (segment: UsageCoverageSegment) => {
  const range = coveredRange(segment)
  appliedPreset.value = null
  fixedRange.value = range.exactRange
  startDate.value = range.startDate
  endDate.value = range.endDate
  granularity.value = range.granularity
  loadChartData()
}

// Load data
const loadDashboardSnapshot = async (refreshStats: boolean) => {
  // A range change can supersede a full refresh. Keep requesting the cards until the latest snapshot supplies them.
  statsRefreshPending ||= refreshStats
  // Freeze one interval for the snapshot, subsequent metric switches and drill-downs.
  if (fixedRange.value) {
    chartRange.value = fixedRange.value
  } else if (rollingHours.value) {
    const end = new Date()
    const start = new Date(end.getTime() - rollingHours.value * 3_600_000)
    startDate.value = formatDateLocalInput(start)
    endDate.value = formatDateLocalInput(end)
    chartRange.value = { start_time: start.toISOString(), end_time: end.toISOString() }
  } else {
    chartRange.value = { start_date: startDate.value, end_date: endDate.value }
  }
  const currentSeq = ++chartLoadSeq
  usersTrendLoadSeq++
  rankingLoadSeq++
  userTrend.value = []
  userTrendLoading.value = false
  userTrendFailed.value = false
  rankingItems.value = []
  rankingLoading.value = true
  if (statsRefreshPending && !stats.value) {
    loading.value = true
  }
  chartsLoading.value = true
  try {
    const response = await adminAPI.dashboard.getSnapshotV2({
      ...chartRange.value,
      granularity: granularity.value,
      include_stats: statsRefreshPending,
      include_trend: true,
      include_model_stats: true,
      include_group_stats: false,
      include_users_trend: false
    })
    if (currentSeq !== chartLoadSeq) return false
    if (statsRefreshPending && response.stats) {
      stats.value = response.stats
      statsRefreshPending = false
    }
    snapshotFailed.value = false
    coverage.value = response.usage_coverage
    trendUnavailable.value = response.unavailable_sections?.includes('trend') === true || (!localCharts.value && coverage.value?.covered.length === 0)
    modelsUnavailable.value = response.unavailable_sections?.includes('models') === true || (!localCharts.value && hasGap.value)
    trendData.value = response.trend || []
    modelStats.value = response.models || []
  } catch (error) {
    if (currentSeq !== chartLoadSeq) return false
    snapshotFailed.value = true
    coverage.value = undefined
    trendUnavailable.value = false
    modelsUnavailable.value = false
    if (stats.value) appStore.showError(t('admin.dashboard.failedToLoad'))
    console.error('Error loading dashboard snapshot:', error)
  } finally {
    if (currentSeq === chartLoadSeq) {
      loading.value = false
      chartsLoading.value = false
      rankingLoading.value = false
    }
  }
  return true
}

const setUserTrendMetric = (metric: 'tokens' | 'actual_cost') => {
  if (userTrendMetric.value === metric) return
  userTrendMetric.value = metric
  userTrend.value = []
  if (!chartsLoading.value) loadUsersTrend()
}

// A subsequent strict request may observe a newer quarantine. Whole-window
// buckets from the earlier snapshot cannot be split at the new boundaries.
const invalidateChartWindow = (details?: UsageStatsCoverage) => {
  coverage.value = details
  trendUnavailable.value = true
  modelsUnavailable.value = true
}

const loadUsersTrend = async () => {
  if (!showUsersTrend.value) return
  const currentSeq = ++usersTrendLoadSeq
  userTrendLoading.value = true
  userTrendFailed.value = false
  try {
    const response = await adminAPI.dashboard.getUserUsageTrend({
      ...snapshotRange.value,
      granularity: granularity.value,
      limit: 12,
      metric: userTrendMetric.value
    })
    if (currentSeq !== usersTrendLoadSeq) return
    userTrend.value = response.trend || []
  } catch (error) {
    if (currentSeq !== usersTrendLoadSeq) return
    userTrend.value = []
    if (isUsageStatsIncomplete(error)) return invalidateChartWindow(getUsageCoverage(error))
    userTrendFailed.value = true
    console.error('Error loading users trend:', error)
  } finally {
    if (currentSeq === usersTrendLoadSeq) {
      userTrendLoading.value = false
    }
  }
}

const loadUserSpendingRanking = async () => {
  if (!rankingAvailable.value) return
  const currentSeq = ++rankingLoadSeq
  rankingLoading.value = true
  rankingError.value = false
  try {
    const response = await adminAPI.dashboard.getUserSpendingRanking({
      ...snapshotRange.value,
      limit: rankingLimit
    })
    if (currentSeq !== rankingLoadSeq) return
    rankingItems.value = response.ranking || []
    rankingTotalActualCost.value = response.total_actual_cost
    rankingTotalRequests.value = response.total_requests
    rankingTotalTokens.value = response.total_tokens
  } catch (error) {
    if (currentSeq !== rankingLoadSeq) return
    if (isUsageStatsIncomplete(error)) return invalidateChartWindow(getUsageCoverage(error))
    console.error('Error loading user spending ranking:', error)
    rankingItems.value = []
    rankingTotalActualCost.value = 0
    rankingTotalRequests.value = 0
    rankingTotalTokens.value = 0
    rankingError.value = true
  } finally {
    if (currentSeq === rankingLoadSeq) {
      rankingLoading.value = false
    }
  }
}

const loadDashboardStats = async () => {
  if (!await loadDashboardSnapshot(true) || !stats.value) return
  await Promise.all([loadUsersTrend(), loadUserSpendingRanking()])
}

const loadChartData = async () => {
  if (!await loadDashboardSnapshot(false)) return
  await Promise.all([loadUsersTrend(), loadUserSpendingRanking()])
}

useRollingUsageRefresh(() => chartsLoading.value ? undefined : rollingHours.value, coverage, loadDashboardStats)
onMounted(loadDashboardStats)
</script>
