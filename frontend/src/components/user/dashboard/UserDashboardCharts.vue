<template>
  <section class="space-y-3" aria-labelledby="usage-board">
    <div class="flex flex-wrap items-center justify-between gap-3 pt-2">
      <h2 id="usage-board" class="text-lg font-semibold">{{ t('dashboard.rangeBoard') }}</h2>
      <div class="flex flex-wrap items-center gap-2">
        <DateRangePicker :start-date="startDate" :end-date="endDate"
          calendar-week :applied-preset="appliedPreset" :exact-range="exactRange" @change="$emit('preset', $event.preset)"
          @update:startDate="$emit('update:startDate', $event)" @update:endDate="$emit('update:endDate', $event)" />
        <div class="flex rounded-lg border border-rule p-1" role="group" :aria-label="t('dashboard.granularity')">
          <button v-for="unit in (['day', 'hour'] as const)" :key="unit" type="button"
            class="rounded-md px-3 py-1 text-sm hover:bg-paper-inset" :aria-pressed="granularity === unit"
            :class="granularity === unit ? 'bg-paper-inset font-semibold text-signal' : 'text-ink-soft'"
            @click="$emit('update:granularity', unit)">{{ t('dashboard.' + unit) }}</button>
        </div>
        <button type="button" class="btn btn-secondary" :disabled="loading || refreshing" @click="$emit('refresh')">{{ t('common.refresh') }}</button>
      </div>
    </div>
    <UsageCoverageNotice v-if="coverage?.excluded.length" :coverage="coverage" scope="user" selectable
      :rolling-hours="appliedPreset === 'last24Hours' ? 24 : undefined" @select="$emit('select', $event)" />
    <UsageStatsIncompleteNotice v-else-if="incomplete || Object.values(sectionErrors).includes('usage_stats_incomplete')" />
    <p v-else-if="local" class="text-sm text-ink-soft">{{ t('usageCoverage.localLabel') }}</p>
    <div v-if="loading" class="flex justify-center py-12"><LoadingSpinner /></div>
    <p v-else-if="failed" role="alert" class="card p-5 text-sm">{{ t('dashboard.rangeFailed') }}</p>
    <template v-else-if="!incomplete">
      <p v-if="partial && rows.length && !sectionErrors.trend && metric !== 'total_tokens'" class="text-xs text-ink-soft">{{ t(local ? 'usageCoverage.localTrend' : 'usageCoverage.partialTrend') }}</p>
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-3" role="group" :aria-label="t('dashboard.trendTitle')">
        <button v-for="item in metrics" :key="item.key" type="button" :aria-pressed="metric === item.key"
          class="card min-w-0 p-4 text-left tabular-nums hover:bg-paper-inset [overflow-wrap:anywhere]"
          :class="[metric === item.key && '!border-signal text-signal', item.key === 'actual_cost' && 'col-span-2 sm:col-span-1']"
          @click="metric = item.key">
          <span class="text-xs text-ink-soft">{{ item.label }}</span>
          <strong class="mt-1 block text-lg">{{ sectionErrors.trend ? '—' : item.value }}</strong>
        </button>
      </div>
      <div class="grid min-w-0 grid-cols-1 gap-3" :class="{ 'xl:grid-cols-2': showDistribution }">
        <p v-if="sectionErrors.trend === 'failed'" role="alert" class="card p-5 text-sm">{{ t('dashboard.chartFailed') }}</p>
        <TokenUsageTrend v-else-if="!sectionErrors.trend && metric === 'total_tokens'" :trend-data="trend"
          :coverage="coverage" :granularity="granularity" />
        <div v-else-if="!sectionErrors.trend" class="card min-w-0 p-4">
          <h3 class="mb-4 text-sm font-semibold text-ink">{{ t('dashboard.trendTitle') }} · {{ metricLabel }}</h3>
          <div class="h-48">
            <Line v-if="rows.length" :data="lineData" :options="lineOptions" :plugins="plugins" />
            <div v-else class="flex h-full items-center justify-center text-sm text-ink-soft">{{ t(local ? 'usageCoverage.localEmpty' : 'dashboard.noDataAvailable') }}</div>
          </div>
        </div>
        <div v-if="showDistribution" class="card min-w-0 p-4">
          <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
            <h3 class="text-sm font-semibold text-ink">{{ t(dimension === 'model' ? 'dashboard.modelDistribution' : 'dashboard.groupDistribution') }} · {{ metricLabel }}</h3>
            <div class="flex rounded-lg border border-rule p-1">
              <button v-for="key in (['model', 'group'] as const)" :key="key" type="button" :aria-pressed="dimension === key"
                class="rounded-md px-3 py-1 text-sm" :class="dimension === key ? 'bg-paper-inset font-semibold text-signal' : 'text-ink-soft'"
                @click="dimension = key">{{ t('dashboard.' + key) }}</button>
            </div>
          </div>
          <p v-if="distributionError === 'usage_stats_incomplete'" class="text-sm text-ink-soft">{{ t('usageStatsIncomplete.short') }}</p>
          <p v-else-if="distributionError" role="alert" class="p-5 text-sm">{{ t('dashboard.chartFailed') }}</p>
          <div v-else class="flex flex-col items-center gap-4 sm:flex-row xl:flex-col 2xl:flex-row">
            <div class="h-36 w-36 shrink-0">
              <Doughnut v-if="modelData" :data="modelData" :options="doughnutOptions" />
              <div v-else-if="distribution.length" class="flex h-full items-center justify-center text-sm tabular-nums text-ink">
                {{ metric === 'actual_cost' ? formatUsageCredit(distributionTotal) : formatNumber(distributionTotal) }}
              </div>
              <div v-else class="flex h-full items-center justify-center text-sm text-ink-soft">{{ t(local ? 'usageCoverage.localEmpty' : 'dashboard.noDataAvailable') }}</div>
            </div>
            <div v-if="distribution.length" class="max-h-48 w-full min-w-0 overflow-auto">
              <table class="w-full text-right text-xs tabular-nums">
                <thead>
                  <tr class="text-ink-soft">
                    <th class="pb-2 text-left">{{ t('dashboard.' + dimension) }}</th>
                    <th class="pb-2">{{ t('dashboard.requests') }}</th>
                    <th class="pb-2">{{ t('dashboard.tokens') }}</th>
                    <th class="pb-2">{{ t('dashboard.actual') }} / {{ t('dashboard.standard') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="(model, index) in distribution" :key="model.id" class="border-t border-rule">
                    <td class="max-w-[9rem] py-2 text-left font-medium [overflow-wrap:anywhere]">
                      <span class="mr-1 inline-block h-2 w-2 rounded-full" :style="{ backgroundColor: palette.series[index % palette.series.length] }"></span>
                      {{ model.label }}
                      <small v-if="distributionTotal" class="block pl-3 text-ink-soft">{{ (100 * model[metric] / distributionTotal).toFixed(1) }}%</small>
                    </td>
                    <td class="pl-2">{{ formatNumber(model.requests) }}</td>
                    <td class="pl-2">{{ formatTokens(model.total_tokens) }}</td>
                    <td class="whitespace-nowrap pl-2">
                      <span class="block text-success-600 dark:text-success-400">{{ formatUsageCredit(model.actual_cost) }}</span>
                      <span class="text-ink-soft">{{ formatUsageCredit(model.cost) }}</span>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </div>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { formatUsageCredit } from '@/utils/billingCredits'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import UsageStatsIncompleteNotice from '@/components/common/UsageStatsIncompleteNotice.vue'
import UsageCoverageNotice from '@/components/common/UsageCoverageNotice.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import { Doughnut, Line } from 'vue-chartjs'
import TokenUsageTrend from '@/components/charts/TokenUsageTrend.vue'
import { useTrendCoverage } from '@/components/charts/useTrendCoverage'
import type { UsageSectionErrors } from '@/api/usage'
import type { TrendDataPoint, ModelStat, GroupStat, UsageStatsCoverage, UsageCoverageSegment } from '@/types'
import { formatNumberLocaleString as formatNumber, formatTokensK as formatTokens } from '@/utils/format'
import { Chart as ChartJS, CategoryScale, LinearScale, PointElement, LineElement, ArcElement, Title, Tooltip, Legend, Filler } from 'chart.js'
import { withAlpha } from '@/styles/chartPalette'
import type { ChartOptions } from 'chart.js'
ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, ArcElement, Title, Tooltip, Legend, Filler)

const props = defineProps<{
  sectionErrors: UsageSectionErrors
  coverage?: UsageStatsCoverage
  appliedPreset: string | null
  exactRange?: UsageCoverageSegment
  loading: boolean
  refreshing: boolean
  incomplete: boolean
  failed: boolean
  startDate: string
  endDate: string
  granularity: 'day' | 'hour'
  trend: TrendDataPoint[]
  models: ModelStat[]
  groups: GroupStat[]
}>()
defineEmits(['update:startDate', 'update:endDate', 'update:granularity', 'refresh', 'preset', 'select'])
const { t } = useI18n()

type Metric = 'requests' | 'total_tokens' | 'actual_cost'
const metric = ref<Metric>('requests')
const metrics = computed(() => {
  const total = (key: Metric) => props.trend.reduce((sum, point) => sum + point[key], 0)
  return [
    { key: 'requests', label: t('dashboard.rangeRequests'), value: formatNumber(total('requests')) },
    { key: 'total_tokens', label: t('dashboard.rangeTokens'), value: formatNumber(total('total_tokens')) },
    { key: 'actual_cost', label: t('dashboard.rangeCost'), value: formatUsageCredit(total('actual_cost')) },
  ] as const
})
const metricLabel = computed(() => metrics.value.find(item => item.key === metric.value)!.label)
const { rows, labels, plugins, partial, localBasis: local, tooltipFilter, palette } = useTrendCoverage(
  () => props.trend, () => props.coverage, () => props.granularity,
)
const showDistribution = computed(() => local.value || !partial.value)
const lineData = computed(() => ({
  labels: labels.value,
  datasets: [{
    label: metricLabel.value,
    data: rows.value.map(point => point ? point[metric.value] : null),
    spanGaps: false,
    borderColor: palette.value.series[0],
    backgroundColor: withAlpha(palette.value.series[0], .1),
    fill: true,
    borderWidth: 2,
  }],
}))
const formatMetric = (value: number) => metric.value === 'actual_cost' ? formatUsageCredit(value) : formatNumber(value)
const lineOptions = computed<ChartOptions<'line'>>(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: { intersect: false, mode: 'index' },
  plugins: {
    legend: { display: false },
    tooltip: { filter: tooltipFilter, callbacks: { label: item => formatMetric(item.parsed.y!) } },
  },
  scales: {
    x: { offset: partial.value, ticks: { color: palette.value.ink, maxTicksLimit: 7 }, grid: { display: false } },
    y: { beginAtZero: true, ticks: { color: palette.value.ink, precision: metric.value === 'requests' ? 0 : undefined }, grid: { color: palette.value.grid } },
  },
}))

// 序列色只能来自 chartPalette（唯一来源）；超出 6 条时循环回第 1 条
const dimension = ref<'model' | 'group'>('model')
const distributionError = computed(() => props.sectionErrors[dimension.value === 'model' ? 'models' : 'groups'])
const distribution = computed(() => {
  const rows = dimension.value === 'model'
    ? props.models.map(m => ({ ...m, id: m.model, label: m.model }))
    : props.groups.map(g => ({ ...g, id: g.group_id, label: g.group_name || t('dashboard.noGroup') }))
  return rows.sort((a, b) => b[metric.value] - a[metric.value])
})
const distributionTotal = computed(() => distribution.value.reduce((sum, row) => sum + row[metric.value], 0))
const modelData = computed(() => {
  if (!distributionTotal.value) return null
  return {
   labels: distribution.value.map(m => m.label),
   datasets: [{
   data: distribution.value.map(m => m[metric.value]),
   backgroundColor: distribution.value.map((_, index) => palette.value.series[index % palette.value.series.length]),
   borderColor: palette.value.surface,
   borderWidth: 1
   }]
  }
})

const doughnutOptions: ChartOptions<'doughnut'> = {
  responsive: true,
  maintainAspectRatio: false,
  plugins: {
   legend: { display: false },
   tooltip: {
   callbacks: {
   label: context => `${context.label}: ${formatMetric(context.parsed)}`
   }
   }
  }
}
</script>
