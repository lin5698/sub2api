<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CachePeriodLoader, UserCachePlanPeriod } from '@/api/groups'
import { isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'

const props = defineProps<{ groupId: number; load: CachePeriodLoader }>()
const emit = defineEmits<{ unavailable: [] }>()
const { t, locale } = useI18n()
const open = ref(false)
const result = ref<UserCachePlanPeriod>()
const error = ref<'periodIncomplete' | 'periodError'>()
let request: AbortController | undefined

function close() {
  request?.abort()
  open.value = false
  result.value = undefined
  error.value = undefined
}
onBeforeUnmount(close)
watch(() => props.groupId, close)

async function show() {
  close()
  open.value = true
  request = new AbortController()
  const { signal } = request
  try {
    const period = await props.load(props.groupId, signal)
    if (!signal.aborted) result.value = period
  } catch (reason) {
    if (signal.aborted) return
    const status = (reason as { status?: number } | null)?.status
    if (status === 404 || status === 403 || status === 401) {
      close()
      emit('unavailable')
      return
    }
    error.value = isUsageStatsIncomplete(reason) ? 'periodIncomplete' : 'periodError'
  }
}

const dates = computed(() => new Intl.DateTimeFormat(locale.value, {
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', timeZoneName: 'shortOffset'
}))
const coverage = computed(() => {
  const row = result.value
  if (!row?.eligible_tokens) return '—'
  return new Intl.NumberFormat(locale.value, { style: 'percent', maximumFractionDigits: 2 })
    .format((row.read_tokens + row.additional_tokens) / row.eligible_tokens)
})
</script>

<template>
  <div class="mt-3 text-xs leading-5 text-ink-soft">
    <button type="button" class="font-medium text-signal hover:underline" :aria-expanded="open" data-testid="cache-view-period"
      @click="open ? close() : show()">{{ t(open ? 'cachePlanCustomer.collapse' : 'cachePlanCustomer.expand') }}</button>
    <div v-if="open" class="mt-2 space-y-2 rounded-lg border border-rule bg-paper-inset/30 p-3" aria-live="polite">
      <div v-if="error" role="alert" class="flex flex-wrap items-center gap-2">
        <p>{{ t('cachePlanCustomer.' + error) }}</p>
        <button type="button" data-testid="cache-period-retry" class="font-medium text-signal hover:underline" @click="show">
          {{ t('cachePlanCustomer.retry') }}
        </button>
      </div>
      <div v-else-if="result" class="space-y-2" data-testid="cache-period-summary">
        <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <h5 class="font-semibold text-ink">{{ t('cachePlanCustomer.period', { hours: result.window_hours, count: result.requests.toLocaleString() }, result.requests) }}</h5>
          <span>{{ dates.format(new Date(result.start_time)) }} – {{ dates.format(new Date(result.end_time)) }}</span>
          <span>{{ t(result.include_writes ? 'cachePlanCustomer.writesIncluded' : 'cachePlanCustomer.writesExcluded') }}</span>
        </div>
        <dl v-if="result.eligible_tokens" class="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div>
            <dt>{{ t('cachePlanCustomer.coverage') }}</dt>
            <dd class="break-all text-base font-semibold tabular-nums text-signal">{{ coverage }}</dd>
          </div>
          <div>
            <dt>{{ t('cachePlanCustomer.eligible') }}</dt>
            <dd class="break-all text-base tabular-nums text-ink">{{ result.eligible_tokens.toLocaleString() }}</dd>
          </div>
          <div>
            <dt>{{ t('cachePlanCustomer.recorded') }}</dt>
            <dd class="break-all text-base tabular-nums text-ink">{{ result.read_tokens.toLocaleString() }}</dd>
          </div>
          <div>
            <dt>{{ t('cachePlanCustomer.additional') }}</dt>
            <dd data-testid="cache-period-additional" class="break-all text-base font-semibold tabular-nums text-ink">{{ result.additional_tokens.toLocaleString() }}</dd>
          </div>
        </dl>
        <p v-else>{{ t('cachePlanCustomer.periodEmpty') }}</p>
        <p>{{ t('cachePlanCustomer.periodScope') }}</p>
      </div>
      <p v-else role="status">{{ t('cachePlanCustomer.loading') }}</p>
    </div>
  </div>
</template>
