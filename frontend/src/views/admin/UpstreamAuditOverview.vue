<template>
  <section aria-labelledby="upstream-overview-title" class="space-y-3 rounded-xl border border-rule bg-surface p-4 [overflow-wrap:anywhere]">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <h2 id="upstream-overview-title" class="text-base font-semibold">{{ tr('title') }}</h2>
      <div class="flex flex-wrap items-center gap-1" role="group" :aria-label="t('dates.selectDateRange')">
        <button
          v-for="period in periods" :key="period" type="button" class="btn btn-sm"
          :class="range.period === period ? 'btn-primary' : 'btn-ghost'"
          :aria-pressed="range.period === period" @click="select(period)"
        >{{ period === 'all' ? tr('all') : t('dates.' + periodLabels[period]) }}</button>
        <button type="button" class="btn btn-sm" :class="range.period === 'custom' ? 'btn-primary' : 'btn-ghost'"
          :aria-expanded="customOpen" @click="customOpen = !customOpen">{{ t('dates.custom') }}</button>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="reload">
          <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': loading }" />{{ t('common.refresh') }}
        </button>
      </div>
    </header>
    <form v-if="customOpen" class="flex flex-wrap items-end gap-2" @submit.prevent="applyCustom">
      <label class="min-w-0 text-xs">{{ t('dates.startDate') }}
        <input v-model="start" type="date" required :max="end" class="input mt-1" />
      </label>
      <label class="min-w-0 text-xs">{{ t('dates.endDate') }}
        <input v-model="end" type="date" required :min="start" class="input mt-1" />
      </label>
      <button class="btn btn-primary" :disabled="!start || !end || start > end">{{ t('common.apply') }}</button>
    </form>
    <p class="text-xs leading-5 text-ink-soft">{{ tr('scope') }}</p>
    <p v-if="loading" role="status">{{ t('common.loading') }}</p>
    <div v-else-if="error" role="alert" class="flex flex-wrap items-center gap-2 text-danger-700">
      {{ error }}
      <button type="button" class="btn btn-secondary btn-sm" @click="reload">{{ t('admin.upstreamAudit.retry') }}</button>
    </div>
    <template v-else-if="data">
      <p class="text-xs text-ink-soft">{{ data.from === null
        ? tr('retained', { until: timestamp(data.until) })
        : tr('range', { from: timestamp(data.from), until: timestamp(data.until) }) }}</p>
      <div v-if="data.requests" class="grid gap-3 xl:grid-cols-5">
        <dl class="grid gap-3 rounded-lg bg-paper p-3 sm:grid-cols-2 xl:col-span-2">
          <div>
            <dt>{{ tr('charged') }}</dt>
            <dd>{{ data.charged_credits }}</dd>
            <small>{{ tr('volume', { accounts: count(data.account_count), requests: count(data.requests) }) }}</small>
          </div>
          <div>
            <dt>{{ tr('cost') }}</dt>
            <dd>{{ money(data.estimated_cost_usd, '$') }}</dd>
            <small>{{ tr('costCoverage', { covered: count(data.cost_requests), total: count(data.requests) }) }}</small>
          </div>
        </dl>
        <div class="space-y-2 rounded-lg border border-rule p-3 xl:col-span-3">
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h3 class="font-semibold">{{ tr('estimates') }}</h3>
            <span v-if="data.priced_requests < data.requests" class="text-xs font-medium text-warning-700">
              {{ tr(data.priced_requests ? 'partial' : 'unavailable') }}
            </span>
            <small>{{ tr('coverage', { percent: coverage(data.priced_requests, data.requests),
              covered: count(data.priced_requests), total: count(data.requests) }) }}</small>
          </div>
          <dl class="grid gap-3 sm:grid-cols-3">
            <div><dt>{{ tr('revenue') }}</dt><dd>{{ money(data.estimated_revenue_cny) }}</dd></div>
            <div><dt>{{ tr('purchase') }}</dt><dd>{{ money(data.estimated_cost_cny) }}</dd></div>
            <div>
              <dt>{{ tr('profit') }}</dt>
              <dd :class="{ 'text-danger-700': data.estimated_profit_cny?.startsWith('-') }">{{ money(data.estimated_profit_cny) }}</dd>
              <small>{{ tr('margin', { value: data.estimated_margin_pct === null ? '—' : data.estimated_margin_pct + '%' }) }}</small>
            </div>
          </dl>
          <p v-if="!data.has_sale_price" class="text-xs text-warning-700">{{ tr('missingSale') }}</p>
        </div>
      </div>
      <p v-else class="text-ink-soft">{{ tr('empty') }}</p>
      <div class="text-xs leading-5 text-warning-700">
        <p v-if="!data.history_verified">{{ tr('unverified') }}</p>
        <p v-if="data.unlinked_requests">{{ tr('unlinked', { count: count(data.unlinked_requests) }) }}</p>
        <p v-if="data.unmatched_billing_keys">{{ tr('unmatched', { count: count(data.unmatched_billing_keys) }) }}</p>
      </div>
      <details v-if="data.requests" class="text-xs leading-5 text-ink-soft">
        <summary class="cursor-pointer font-medium text-signal">{{ tr('details') }}</summary>
        <p>{{ tr('basis') }}</p>
        <p>{{ tr('missing', {
          rate: count(data.missing_rate_requests), base: count(data.missing_base_requests),
          purchase: count(data.missing_purchase_requests), conversion: count(data.missing_conversion_requests)
        }) }}</p>
      </details>
      <slot :from="data.from" :until="data.until" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import Icon from '@/components/icons/Icon.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

interface Overview {
  from: string | null
  until: string
  account_count: number
  requests: number
  charged_credits: string
  estimated_cost_usd: string | null
  cost_requests: number
  estimated_revenue_cny: string | null
  estimated_cost_cny: string | null
  estimated_profit_cny: string | null
  estimated_margin_pct: string | null
  priced_requests: number
  missing_rate_requests: number
  missing_base_requests: number
  missing_purchase_requests: number
  missing_conversion_requests: number
  has_sale_price: boolean
  unlinked_requests: number
  unmatched_billing_keys: number
  history_verified: boolean
}

const { t, locale } = useI18n()
const tr = (key: string, args = {}) => t(`admin.upstreamAudit.overview.${key}`, args)
const count = (value: number) => value.toLocaleString(locale.value)
const money = (value: string | null, symbol = '¥') => value === null ? '—' : symbol + value
const timestamp = (iso: string) => new Date(iso).toLocaleString(locale.value, {
  timeZone: 'Asia/Shanghai', hourCycle: 'h23', dateStyle: 'medium', timeStyle: 'medium'
})

function coverage(covered: number, total: number) {
  const percent = covered * 100 / total
  if (percent > 0 && percent < 0.1) return '<0.1%'
  if (percent > 99.9 && percent < 100) return '>99.9%'
  return percent.toLocaleString(locale.value, { maximumFractionDigits: 1 }) + '%'
}

const periods = ['today', 'yesterday', '7d', 'month', 'all'] as const
type Preset = typeof periods[number]
const periodLabels = { today: 'today', yesterday: 'yesterday', '7d': 'last7Days', month: 'thisMonth' }
const range = ref<{ period: Preset } | { period: 'custom'; start_date: string; end_date: string }>({ period: 'today' })
const customOpen = ref(false)
const start = ref(''), end = ref('')
const loading = ref(false), error = ref('')
const data = ref<Overview>()
let controller: AbortController | undefined

function select(period: Preset) {
  customOpen.value = false
  range.value = { period }
  return reload()
}

function applyCustom() {
  customOpen.value = false
  range.value = { period: 'custom', start_date: start.value, end_date: end.value }
  return reload()
}

async function reload() {
  controller?.abort()
  controller = new AbortController()
  const { signal } = controller
  loading.value = true
  error.value = ''
  try {
    const response = await apiClient.get<Overview>('/admin/usage/upstream-audit/overview', {
      params: range.value, timeout: 120000, signal
    })
    if (!signal.aborted) data.value = response.data
  } catch (err) {
    if (!signal.aborted) error.value = extractApiErrorMessage(err, tr('loadError'))
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

onMounted(reload)
onUnmounted(() => controller?.abort())
defineExpose({ reload })
</script>

<style scoped>
dt, small { @apply text-xs text-ink-soft; }
dd { @apply my-1 text-xl font-semibold tabular-nums; }
</style>
