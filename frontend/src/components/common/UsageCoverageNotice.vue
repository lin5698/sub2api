<template>
  <section
    v-if="coverage.excluded.length"
    role="status"
    data-testid="usage-coverage-notice"
    class="flex min-w-0 gap-3 rounded-lg border border-warning-300 bg-warning-50 p-4 text-sm text-warning-900 dark:border-warning-800 dark:bg-warning-950/40 dark:text-warning-200"
  >
    <Icon name="exclamationTriangle" size="md" class="mt-0.5 shrink-0" aria-hidden="true" />
    <div class="min-w-0 space-y-2">
      <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h3 class="font-semibold">{{ t(local ? 'usageCoverage.localLabel' : 'usageStatsIncomplete.title') }}</h3>
        <span class="text-xs">{{ t('usageCoverage.timeBasis', { timezone: coverage.timezone }) }}</span>
      </div>
      <p v-if="local">{{ t('usageCoverage.localHint') }}</p>
      <p v-else>
        <span v-if="scope !== 'groups'">{{ t(coverage.covered.length ? 'usageCoverage.trendGaps' : 'usageCoverage.noTrend') }} </span>
        {{ t('usageCoverage.impact.' + scope) }}
      </p>
      <ul class="space-y-1.5">
        <li v-for="gap in coverage.excluded" :key="gap.start_time" class="flex flex-wrap items-baseline gap-x-2">
          <span class="font-medium">{{ t(local ? 'usageCoverage.unverified' : 'usageCoverage.unavailable') }}</span>
          <span class="tabular-nums">{{ interval(gap) }}</span>
          <span>{{ reasonLabel(gap.reason_code) }}</span>
        </li>
        <li v-for="segment in coverage.covered" :key="segment.start_time" class="flex flex-wrap items-baseline gap-x-2">
          <span class="font-medium">{{ t(local ? 'usageCoverage.verified' : 'usageCoverage.available') }}</span>
          <span class="tabular-nums">{{ interval(segment) }}</span>
          <button
            v-if="typeof selectable === 'function' ? selectable(segment) : selectable"
            type="button"
            data-testid="usage-coverage-select"
            class="rounded-sm py-1 font-semibold underline underline-offset-4 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2"
            :aria-label="switchLabel + ' ' + interval(segment)"
            @click="emit('select', segment)"
          >
            {{ switchLabel }}
          </button>
        </li>
      </ul>
      <p v-if="recoveryTime" class="text-xs">
        {{ t(local ? 'usageCoverage.localEstimate' : 'usageCoverage.estimate', { hours: rollingHours, date: recoveryTime }) }}
      </p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UsageCoverageSegment, UsageStatsCoverage } from '@/types'
import { usageTimeFormatter } from '@/utils/usageStatsAvailability'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{
  coverage: UsageStatsCoverage
  scope: 'admin' | 'user' | 'usage' | 'groups'
  rollingHours?: number
  selectable?: boolean | ((segment: UsageCoverageSegment) => boolean)
}>()
const emit = defineEmits<{ select: [segment: UsageCoverageSegment] }>()
const { t } = useI18n()
const local = computed(() => props.coverage.basis === 'local')
const switchLabel = computed(() => t(local.value ? 'usageCoverage.switchVerified' : 'usageCoverage.switchRange'))

const timestamp = computed(() => usageTimeFormatter(props.coverage.timezone))

function interval(segment: UsageCoverageSegment) {
  return timestamp.value(segment.start_time) + ' – ' + timestamp.value(segment.end_time)
}

// safe_from is the uncut end of the last gap. A clipped window can end earlier.
const recoveryTime = computed(() => {
  if (!props.rollingHours || !props.coverage.safe_from) return undefined
  return timestamp.value(props.coverage.safe_from, props.rollingHours)
})

function reasonLabel(reason?: string) {
  switch (reason) {
    case 'billing_usage_gap':
    case 'raw_history_incomplete':
    case 'timezone_changed':
    case 'day_end_mismatch':
    case 'quarantine':
    case 'dashboard_accepted_existing':
    case 'repair_failed':
    case 'timezone_mismatch':
    case 'control_missing':
      return t('usageCoverage.reasons.' + reason)
    default:
      return t('usageCoverage.reasons.unknown')
  }
}
</script>
