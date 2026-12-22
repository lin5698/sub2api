<template>
  <div class="card p-4">
    <h3 class="mb-4 text-sm font-semibold text-gray-900 dark:text-on-signal">
      {{ t('admin.dashboard.tokenUsageTrend') }}
      <span v-if="partial && rows.length" class="ml-2 text-xs font-normal text-ink-soft">
        {{ t(localBasis ? 'usageCoverage.localTrend' : 'usageCoverage.partialTrend') }}
      </span>
      <span v-else-if="localBasis" class="ml-2 text-xs font-normal text-ink-soft">{{ t('usageCoverage.localLabel') }}</span>
      <span v-if="excludeProbes" class="ml-2 text-xs font-normal text-ink-faint">{{ t('usage.probeRateNote') }}</span>
    </h3>
    <div v-if="loading" class="flex h-48 items-center justify-center">
      <LoadingSpinner />
    </div>
    <div v-else-if="chartData" class="h-48">
      <Line :data="chartData" :options="lineOptions" :plugins="plugins" />
    </div>
    <div
      v-else
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-ink-soft"
    >
      {{ t(localBasis ? 'usageCoverage.localEmpty' : 'admin.dashboard.noDataAvailable') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { formatUsageCredit } from '@/utils/billingCredits'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Title,
  Tooltip,
  Legend,
  Filler
} from 'chart.js'
import { Line } from 'vue-chartjs'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { withAlpha } from '@/styles/chartPalette'
import type { TrendDataPoint, UsageStatsCoverage } from '@/types'
import { useTrendCoverage } from './useTrendCoverage'

ChartJS.register(
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Title,
  Tooltip,
  Legend,
  Filler
)

const { t } = useI18n()

const props = defineProps<{
  trendData: TrendDataPoint[]
  coverage?: UsageStatsCoverage
  granularity?: 'hour' | 'day'
  loading?: boolean
  excludeProbes?: boolean
}>()

const { rows, labels, partial, localBasis, tooltipFilter, plugins, palette } = useTrendCoverage(
  () => props.trendData, () => props.coverage, () => props.granularity
)

// 图表配色一律来自 chartPalette（唯一来源），主题切换时自动重取
const chartColors = computed(() => {
  const series = palette.value.series
  return {
    text: palette.value.ink,
    grid: palette.value.grid,
    input: series[0],
    output: series[2],
    cacheCreation: series[1],
    cacheRead: series[5],
    cacheHitRate: series[4],
  }
})

const chartData = computed(() => {
  if (!rows.value.length) return null

  return {
    labels: labels.value,
    datasets: [
      {
        label: 'Input',
        data: rows.value.map(d => d?.input_tokens ?? null),
        borderColor: chartColors.value.input,
        backgroundColor: withAlpha(chartColors.value.input, 0.12),
        fill: true,
        tension: 0.3
      },
      {
        label: 'Output',
        data: rows.value.map(d => d?.output_tokens ?? null),
        borderColor: chartColors.value.output,
        backgroundColor: withAlpha(chartColors.value.output, 0.12),
        fill: true,
        tension: 0.3
      },
      {
        label: 'Cache Creation',
        data: rows.value.map(d => d?.cache_creation_tokens ?? null),
        borderColor: chartColors.value.cacheCreation,
        backgroundColor: withAlpha(chartColors.value.cacheCreation, 0.12),
        fill: true,
        tension: 0.3
      },
      {
        label: 'Cache Read',
        data: rows.value.map(d => d?.cache_read_tokens ?? null),
        borderColor: chartColors.value.cacheRead,
        backgroundColor: withAlpha(chartColors.value.cacheRead, 0.12),
        fill: true,
        tension: 0.3
      },
      {
        label: 'Cache Hit Rate',
        data: rows.value.map((d) => {
          if (!d) return null
          if (d.requests === 0) return 0
          const totalPromptTokens = d.input_tokens + d.cache_read_tokens + d.cache_creation_tokens
          if (props.excludeProbes) {
            const prompt = totalPromptTokens - (d.probe_prompt_tokens ?? 0)
            const reads = d.cache_read_tokens - (d.probe_read_tokens ?? 0)
            return prompt > 0 ? reads * 100 / prompt : null
          }
          return totalPromptTokens > 0 ? (d.cache_read_tokens / totalPromptTokens) * 100 : 0
        }),
        borderColor: chartColors.value.cacheHitRate,
        backgroundColor: withAlpha(chartColors.value.cacheHitRate, 0.12),
        borderDash: [5, 5],
        fill: false,
        tension: 0.3,
        yAxisID: 'yPercent'
      }
    ]
  }
})

const lineOptions = computed(() => ({
  spanGaps: false,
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
        color: chartColors.value.text,
        usePointStyle: true,
        pointStyle: 'circle',
        padding: 15,
        font: {
          size: 11
        }
      }
    },
    tooltip: {
      filter: tooltipFilter,
      callbacks: {
        label: (context: any) => {
          if (context.dataset.yAxisID === 'yPercent') {
            return `${context.dataset.label}: ${context.raw.toFixed(1)}%`
          }
          return `${context.dataset.label}: ${formatTokens(context.raw)}`
        },
        footer: (tooltipItems: any) => {
          const data = rows.value[tooltipItems[0]?.dataIndex]
          if (data) {
            return `Actual: ${formatUsageCredit(data.actual_cost)} | Standard: ${formatUsageCredit(data.cost)}`
          }
          return ''
        }
      }
    }
  },
  scales: {
    x: {
      offset: partial.value,
      grid: {
        color: chartColors.value.grid
      },
      ticks: {
        color: chartColors.value.text,
        font: {
          size: 10
        }
      }
    },
    y: {
      grid: {
        color: chartColors.value.grid
      },
      ticks: {
        color: chartColors.value.text,
        font: {
          size: 10
        },
        callback: (value: string | number) => formatTokens(Number(value))
      }
    },
    yPercent: {
      position: 'right' as const,
      min: 0,
      max: 100,
      grid: {
        drawOnChartArea: false
      },
      ticks: {
        color: chartColors.value.cacheHitRate,
        font: {
          size: 10
        },
        callback: (value: string | number) => `${value}%`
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
</script>
