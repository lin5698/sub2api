<template>
  <div class="space-y-6">
    <div v-if="loading" role="status" :aria-label="t('common.loading')" class="flex justify-center py-12">
      <LoadingSpinner />
    </div>
    <template v-else>
      <p v-if="!stats" role="alert" class="card p-4">{{ t('usage.statsUnavailable') }}</p>
      <p v-if="stats?.usage_basis === 'local'" class="text-sm text-ink-soft">{{ t('usageCoverage.localCards') }}</p>
      <p v-else-if="stats?.safe_since" data-testid="user-safe-since" class="text-sm text-ink-soft">
        {{ t('usageCoverage.totalsSince', { date: formatDateTime(stats.safe_since) }) }}
      </p>
      <div class="classic-stats grid grid-cols-2 gap-4 lg:grid-cols-4">
        <div v-if="!isSimple" class="card">
          <Icon name="creditCard" class="bg-success-100 text-success-600 dark:bg-success-900/30 dark:text-success-400" />
          <div>
            <p>{{ t('dashboard.balance') }}</p>
            <strong class="balance">{{ formatCustomerCredit(balance) }}</strong>
            <p v-if="balance != null">{{ t('common.available') }}</p>
            <p v-if="frozenBalance">{{ t('common.frozenBalance') }} · {{ cost(frozenBalance) }}</p>
          </div>
        </div>
        <template v-if="stats">
          <div class="card" :class="{ 'col-span-2': isSimple }">
            <Icon name="key" class="bg-tax-blue-100 text-tax-blue-600 dark:bg-tax-blue-900/30 dark:text-tax-blue-400" />
            <div>
              <p>{{ t('dashboard.apiKeys') }}</p>
              <strong>{{ stats.total_api_keys }}</strong>
              <p class="text-success-600 dark:text-success-400">{{ stats.active_api_keys }} {{ t('common.active') }}</p>
            </div>
          </div>
          <div class="card">
            <Icon name="chart" class="bg-success-100 text-success-600 dark:bg-success-900/30 dark:text-success-400" />
            <div>
              <p>{{ t('dashboard.todayRequests') }}</p>
              <strong>{{ stats.today_requests?.toLocaleString() ?? unavailable }}</strong>
              <p>{{ t('common.total') }}: {{ stats.total_requests?.toLocaleString() ?? unavailable }}</p>
            </div>
          </div>
          <div class="card">
            <Icon name="calculator" class="bg-tax-plum-100 text-tax-plum-600 dark:bg-tax-plum-900/30 dark:text-tax-plum-400" />
            <div>
              <p>{{ t('dashboard.todayCost') }} · {{ t('dashboard.actual') }} / {{ t('dashboard.standard') }}</p>
              <strong>
                <span class="text-tax-plum-600 dark:text-tax-plum-400">{{ cost(stats.today_actual_cost) }}</span>
                <span class="text-sm font-normal text-ink-soft"> / {{ cost(stats.today_cost) }}</span>
              </strong>
              <p>{{ t('common.total') }}: {{ cost(stats.total_actual_cost) }} / {{ cost(stats.total_cost) }}</p>
            </div>
          </div>
          <div v-for="period in (['today', 'total'] as const)" :key="period" class="card">
            <Icon v-if="period === 'today'" name="cube" class="bg-warning-100 text-warning-600 dark:bg-warning-900/30 dark:text-warning-400" />
            <Icon v-else name="database" class="bg-primary-100 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400" />
            <div>
              <p>{{ t(period === 'today' ? 'dashboard.todayTokens' : 'dashboard.totalTokens') }}</p>
              <strong>{{ tokens(stats[`${period}_tokens`]) }}</strong>
              <p v-if="stats[`${period}_tokens`] != null">
                {{ t('dashboard.input') }}: {{ tokens(stats[`${period}_input_tokens`]) }} /
                {{ t('dashboard.output') }}: {{ tokens(stats[`${period}_output_tokens`]) }} /
                {{ t('dashboard.cache') }}: {{ cacheTokens(stats[`${period}_cache_creation_tokens`], stats[`${period}_cache_read_tokens`]) }}
              </p>
            </div>
          </div>
          <div class="card">
            <Icon name="bolt" class="bg-tax-plum-100 text-tax-plum-600 dark:bg-tax-plum-900/30 dark:text-tax-plum-400" />
            <div>
              <p>{{ t('dashboard.performance') }}</p>
              <strong>{{ tokens(stats.rpm) }} <small class="text-xs font-normal text-ink-soft">RPM</small></strong>
              <p>{{ tokens(stats.tpm) }} TPM</p>
              <p>{{ t('usageCoverage.lastFiveMinutes') }}</p>
            </div>
          </div>
          <div class="card">
            <Icon name="clock" class="bg-danger-100 text-danger-600 dark:bg-danger-900/30 dark:text-danger-400" />
            <div>
              <p>{{ t('dashboard.avgResponse') }}</p>
              <strong>{{ duration }}</strong>
              <p>{{ stats.safe_since ? t('usageCoverage.since', { date: formatDateTime(stats.safe_since) }) : t('usageCoverage.allTime') }}</p>
            </div>
          </div>
        </template>
      </div>
      <p v-if="quotaFailed" role="status" class="card p-4">{{ t('portal.quotaFailed') }}</p>
      <UserDashboardStats platforms-only :stats="stats" :is-simple="isSimple" :platform-quotas="platformQuotas" />

      <div class="card flex flex-wrap items-center gap-4 p-4">
        <div class="flex flex-wrap items-center gap-2">
          <span class="text-sm font-medium">{{ t('dashboard.timeRange') }}</span>
          <DateRangePicker v-model:start-date="startDate" v-model:end-date="endDate"
            calendar-week :applied-preset="appliedPreset" :exact-range="exactRange" @change="$emit('preset', $event.preset)" />
        </div>
        <button type="button" class="btn btn-secondary" :disabled="loadingCharts || loadingUsage" @click="$emit('refresh')">
          {{ t('common.refresh') }}
        </button>
        <div class="ml-auto flex items-center gap-2">
          <span class="text-sm font-medium">{{ t('dashboard.granularity') }}</span>
          <div class="w-28">
            <Select v-model="granularity" :aria-label="t('dashboard.granularity')" :options="[{ value: 'day', label: t('dashboard.day') }, { value: 'hour', label: t('dashboard.hour') }]" />
          </div>
        </div>
      </div>

      <UsageCoverageNotice v-if="coverage?.excluded.length" :coverage="coverage" scope="user" selectable
        :rolling-hours="appliedPreset === 'last24Hours' ? 24 : undefined" @select="$emit('select', $event)" />
      <UsageStatsIncompleteNotice v-else-if="incomplete || Object.values(sectionErrors).includes('usage_stats_incomplete')" />
      <p v-else-if="local" class="text-sm text-ink-soft">{{ t('usageCoverage.localLabel') }}</p>
      <p v-if="failed" role="alert" class="card p-5">{{ t('dashboard.rangeFailed') }}</p>
      <div v-else-if="!incomplete" class="grid grid-cols-1 gap-6" :class="{ 'lg:grid-cols-2': showDistribution }">
        <p v-if="sectionErrors.models === 'failed'" role="alert" class="card p-5">{{ t('dashboard.chartFailed') }}</p>
        <section v-else-if="showDistribution && !sectionErrors.models" class="classic-models card min-w-0 p-4">
          <h3 class="mb-4 text-sm font-semibold">{{ t('dashboard.modelDistribution') }}</h3>
          <div v-if="loadingCharts" class="flex h-48 items-center justify-center"><LoadingSpinner /></div>
          <div v-else class="flex flex-col items-center gap-4">
            <div class="h-48 w-48 shrink-0">
              <Doughnut v-if="models.length" :data="modelData" :options="doughnutOptions" />
              <div v-else class="flex h-full items-center justify-center text-sm text-ink-soft">{{ t(local ? 'usageCoverage.localEmpty' : 'dashboard.noDataAvailable') }}</div>
            </div>
            <div class="max-h-48 w-full min-w-0 overflow-auto">
              <table class="w-full text-right text-xs">
                <thead class="text-ink-soft">
                  <tr>
                    <th scope="col" class="text-left">{{ t('dashboard.model') }}</th>
                    <th scope="col">{{ t('dashboard.requests') }}</th>
                    <th scope="col">{{ t('dashboard.tokens') }}</th>
                    <th scope="col">{{ t('dashboard.actual') }}</th>
                    <th scope="col">{{ t('dashboard.standard') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="model in models" :key="model.model" class="border-t border-rule">
                    <td class="max-w-[100px] truncate text-left font-medium" :title="model.model">{{ model.model }}</td>
                    <td>{{ model.requests.toLocaleString() }}</td>
                    <td>{{ tokens(model.total_tokens) }}</td>
                    <td class="text-success-600 dark:text-success-400">{{ cost(model.actual_cost) }}</td>
                    <td class="text-ink-soft">{{ cost(model.cost) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </section>
        <p v-if="sectionErrors.trend === 'failed'" role="alert" class="card p-5">{{ t('dashboard.chartFailed') }}</p>
        <TokenUsageTrend v-else-if="!sectionErrors.trend" :trend-data="trend" :loading="loadingCharts"
          :coverage="coverage" :granularity="granularity" />
      </div>

      <div class="grid grid-cols-1 items-start gap-6 lg:grid-cols-3">
        <section class="classic-recent card min-w-0 lg:col-span-2">
          <div class="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-6 py-4">
            <h2 class="text-lg font-semibold">{{ t('dashboard.recentUsage') }}</h2>
            <span v-if="exactRange" class="badge badge-gray">{{ formatDateTime(exactRange.start_time) }} – {{ formatDateTime(exactRange.end_time) }}</span>
            <span v-else-if="appliedPreset === 'last24Hours'" class="badge badge-gray">{{ t('dates.last24Hours') }}</span>
            <span v-else class="badge badge-gray">{{ startDate }} – {{ endDate }}</span>
          </div>
          <div class="space-y-3 p-4 sm:p-6">
            <div v-if="loadingUsage" class="flex justify-center py-12"><LoadingSpinner /></div>
            <p v-else-if="recentFailed" role="alert">{{ t('portal.recentFailed') }}</p>
            <EmptyState v-else-if="!recentUsage.length" :title="t(local ? 'usageCoverage.localEmpty' : 'dashboard.noUsageRecords')" :description="showFirstUse ? t('dashboard.startUsingApi') : undefined" />
            <template v-else>
              <div v-for="log in recentUsage" :key="log.id" class="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-gray-50 p-4 hover:bg-gray-100 dark:bg-dark-800/50 dark:hover:bg-dark-800">
                <div class="flex min-w-0 items-center gap-4">
                  <Icon name="beaker" class="h-10 w-10 shrink-0 rounded-xl bg-primary-100 p-2.5 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400" />
                  <div class="min-w-0">
                    <p class="text-sm font-medium [overflow-wrap:anywhere]">{{ log.model }}</p>
                    <p class="text-xs text-ink-soft">{{ formatDateTime(log.created_at) }}</p>
                  </div>
                </div>
                <div class="ml-auto text-right">
                  <p class="text-sm font-semibold">
                    <span class="text-success-600 dark:text-success-400" :title="t('dashboard.actual')">{{ formatStoredCustomerCredit(log.actual_cost, 4) }}</span>
                    <span class="font-normal text-ink-soft" :title="t('dashboard.standard')"> / {{ formatStoredCustomerCredit(log.total_cost, 4) }}</span>
                  </p>
                  <p class="text-xs text-ink-soft">{{ (log.input_tokens + log.output_tokens + log.cache_creation_tokens + log.cache_read_tokens).toLocaleString() }} tokens</p>
                </div>
              </div>
              <RouterLink v-if="!isSimple" to="/usage" class="flex items-center justify-center gap-2 py-3 text-sm font-medium text-primary-600 dark:text-primary-400">
                {{ t('dashboard.viewAllUsage') }} <Icon name="arrowRight" size="sm" />
              </RouterLink>
            </template>
          </div>
        </section>
        <nav class="card" :aria-label="t('dashboard.quickActions')">
          <h2 class="border-b border-rule px-6 py-4 text-lg font-semibold">{{ t('dashboard.quickActions') }}</h2>
          <div class="space-y-3 p-4">
            <RouterLink v-for="action in actions" :key="action.to" :to="action.to"
              class="group flex items-center gap-4 rounded-xl bg-gray-50 p-4 transition-colors hover:bg-gray-100 dark:bg-dark-800/50 dark:hover:bg-dark-800">
              <span class="grid h-12 w-12 shrink-0 place-items-center rounded-xl transition-transform group-hover:scale-105" :class="action.tone">
                <Icon :name="action.icon" size="lg" />
              </span>
              <div class="min-w-0 flex-1">
                <p class="text-sm font-medium">{{ t(action.label) }}</p>
                <p class="text-xs text-ink-soft">{{ t(action.description) }}</p>
              </div>
              <Icon name="chevronRight" class="text-ink-faint group-hover:text-primary-500" />
            </RouterLink>
          </div>
        </nav>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArcElement, Chart as ChartJS, Tooltip, type ChartOptions } from 'chart.js'
import { Doughnut } from 'vue-chartjs'
import type { UsageSectionErrors, UserDashboardStats as UserStats } from '@/api/usage'
import type { TrendDataPoint, ModelStat, PlatformQuotaItem, UsageLog, UsageStatsCoverage, UsageCoverageSegment } from '@/types'
import { useBatchImageAccess } from '@/composables/useBatchImageAccess'
import { useChartTheme } from '@/features/chart-theme/useChartTheme'
import { formatCustomerCredit, formatStoredCustomerCredit, formatUsageCredit } from '@/utils/billingCredits'
import { formatDateTime, formatTokensK } from '@/utils/format'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Select from '@/components/common/Select.vue'
import UsageStatsIncompleteNotice from '@/components/common/UsageStatsIncompleteNotice.vue'
import UsageCoverageNotice from '@/components/common/UsageCoverageNotice.vue'
import Icon from '@/components/icons/Icon.vue'
import TokenUsageTrend from '@/components/charts/TokenUsageTrend.vue'
import UserDashboardStats from './UserDashboardStats.vue'

ChartJS.register(ArcElement, Tooltip)
const props = defineProps<{
  loading: boolean
  stats: UserStats | null
  balance?: number
  frozenBalance?: number
  isSimple: boolean
  platformQuotas: PlatformQuotaItem[] | null
  quotaFailed: boolean
  loadingCharts: boolean
  loadingUsage: boolean
  incomplete: boolean
  failed: boolean
  sectionErrors: UsageSectionErrors
  coverage?: UsageStatsCoverage
  appliedPreset: string | null
  exactRange?: UsageCoverageSegment
  trend: TrendDataPoint[]
  models: ModelStat[]
  recentFailed: boolean
  showFirstUse: boolean
  recentUsage: UsageLog[]
}>()
defineEmits<{ refresh: [], preset: [preset: string | null], select: [segment: UsageCoverageSegment] }>()
const startDate = defineModel<string>('startDate', { required: true })
const endDate = defineModel<string>('endDate', { required: true })
const granularity = defineModel<'day' | 'hour'>('granularity', { required: true })
const { t } = useI18n()
const local = computed(() => props.coverage?.basis === 'local')
const showDistribution = computed(() => local.value || !props.coverage?.excluded.length)
const unavailable = computed(() => t('usageStatsIncomplete.short'))
const tokens = (n: number | null) => n == null ? unavailable.value : formatTokensK(n)
const cacheTokens = (created: number | null, read: number | null) =>
  created == null || read == null ? unavailable.value : formatTokensK(created + read)
const cost = (n: number | null) => n == null ? unavailable.value : formatUsageCredit(n)
const duration = computed(() => {
  const ms = props.stats?.average_duration_ms
  if (ms == null) return unavailable.value
  return ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${ms.toFixed(0)}ms`
})

const { palette } = useChartTheme()
const modelData = computed(() => ({
  labels: props.models.map(model => model.model),
  datasets: [{
    data: props.models.map(model => model.total_tokens),
    backgroundColor: props.models.map((_, i) => palette.value.series[i % palette.value.series.length]),
    borderColor: palette.value.surface,
  }],
}))
const doughnutOptions: ChartOptions<'doughnut'> = {
  responsive: true,
  maintainAspectRatio: false,
  plugins: {
    legend: { display: false },
    tooltip: { callbacks: { label: item => `${item.label}: ${formatTokensK(item.parsed)} tokens` } },
  },
}

const { canUseBatchImage } = useBatchImageAccess()
const actions = computed(() => ([
  { to: '/keys', icon: 'key', label: 'dashboard.createApiKey', description: 'dashboard.generateNewKey', tone: 'bg-primary-100 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400' },
  { to: '/usage', icon: 'chart', label: 'dashboard.viewUsage', description: 'dashboard.checkDetailedLogs', tone: 'bg-success-100 text-success-600 dark:bg-success-900/30 dark:text-success-400' },
  { to: '/batch-image', icon: 'sparkles', label: 'dashboard.batchImageAgent', description: 'dashboard.batchImageAgentDesc', tone: 'bg-accent-100 text-accent-600 dark:bg-accent-900/30 dark:text-accent-400' },
  { to: '/redeem', icon: 'gift', label: 'dashboard.redeemCode', description: 'dashboard.addBalanceWithCode', tone: 'bg-warning-100 text-warning-600 dark:bg-warning-900/30 dark:text-warning-400' },
] as const).filter(action => props.isSimple ? action.to === '/keys' : action.to !== '/batch-image' || canUseBatchImage.value))
</script>

<style scoped>
.classic-stats > .card {
  @apply flex min-w-0 flex-col items-start gap-3 p-4 text-xs text-ink-soft sm:flex-row sm:items-center;
  overflow-wrap: anywhere;
}
.classic-stats > .card > svg {
  @apply h-9 w-9 shrink-0 rounded-lg p-2;
}
.classic-stats strong {
  @apply block text-xl font-bold text-ink;
}
.classic-stats strong.balance {
  @apply text-success-600 dark:text-success-400;
}
.classic-models { container-type: inline-size; }
@container (min-width: 39rem) {
  .classic-models > .flex-col { flex-direction: row; gap: 1.5rem; }
}
.classic-models :is(th, td) { @apply whitespace-nowrap py-1.5; }
.classic-models :is(th, td) + :is(th, td) { @apply pl-2; }
</style>
