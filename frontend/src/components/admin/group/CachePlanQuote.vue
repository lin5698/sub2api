<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { quoteCachePlan, type CachePlanParams } from '@/utils/cachePlanPricing'

const props = defineProps<{ params: CachePlanParams }>()
const { t, locale } = useI18n()
const quote = computed(() => {
  try {
    return quoteCachePlan(props.params)
  } catch (error) {
    if (error instanceof RangeError) return null
    throw error
  }
})

const formats = computed(() => ({
  amount: new Intl.NumberFormat(locale.value, { minimumFractionDigits: 4, maximumFractionDigits: 4 }),
  rate: new Intl.NumberFormat(locale.value, { minimumFractionDigits: 3, maximumFractionDigits: 10 }),
  pct: new Intl.NumberFormat(locale.value, { minimumFractionDigits: 2, maximumFractionDigits: 2 }),
  share: new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }),
  count: new Intl.NumberFormat(locale.value),
}))
const rate = (n: number) => formats.value.rate.format(n) + '×'
const sign = (n: number) => n > 0 ? '+' : n < 0 ? '−' : ''
const amount = (n: number) => n > 0 && n < 0.0001 ? n.toPrecision(3) : formats.value.amount.format(n)
const percent = (n: number, share = false) => {
  const value = n > 0 && n < 0.005 ? n.toPrecision(2) : formats.value[share ? 'share' : 'pct'].format(n)
  return value + '%'
}

const metrics = computed(() => {
  const q = quote.value
  if (!q) return []
  const change = q.changePct
  return [
    { key: 'recommended', label: props.params.peakFactor === 1 ? t('cachePlanQuote.recommended') : t('cachePlanQuote.effective'),
      value: rate(q.targetMultiplier), color: 'text-primary-700 dark:text-signal' },
    { key: 'break-even', label: props.params.peakFactor === 1 ? t('cachePlanQuote.breakEven') : t('cachePlanQuote.effectiveFloor'),
      value: rate(q.breakEven), color: 'text-ink' },
    { key: 'margin', label: t('cachePlanQuote.margin'), value: percent(q.achievedMarginPct), color: 'text-success-700 dark:text-success-400' },
    { key: 'change', label: t('cachePlanQuote.change'),
      value: change === null ? '—' : sign(change) + percent(Math.abs(change)),
      color: change === null || change === 0 ? 'text-ink' : change < 0 ? 'text-success-700 dark:text-success-400' : 'text-warning-800 dark:text-warning-300' },
  ]
})

const charges = computed(() => {
  const q = quote.value
  if (!q) return []
  return [
    { label: props.params.extraCost > 0 ? t('cachePlanQuote.totalCost') : t('cachePlanQuote.cost'), value: q.upstreamCost },
    { label: props.params.feePct > 0 ? t('cachePlanQuote.afterFees') : t('cachePlanQuote.profit'), value: q.profit },
    { label: t('cachePlanQuote.current'), value: q.currentCharge },
    { label: t('cachePlanQuote.projected'), value: q.projectedCharge },
  ]
})

const portions = computed(() => {
  const q = quote.value
  if (!q) return []
  return [
    { label: t('cachePlanQuote.read'), pct: q.readPct, color: 'bg-success-600 dark:bg-success-400' },
    { label: t('cachePlanQuote.additional'), pct: q.coveragePct - q.readPct, color: 'bg-tax-blue-500 dark:bg-tax-blue-400' },
    { label: t('cachePlanQuote.remaining'), pct: 100 - q.coveragePct, color: 'bg-ink-faint' },
  ]
})

const difference = computed(() => {
  const q = quote.value
  if (!q) return ''
  const delta = q.projectedCharge - q.currentCharge
  return sign(delta) + amount(Math.abs(delta))
})

// 当前倍率可能比展示的三位小数更精细，直接比较扣手续费后的收入与成本。
const loss = computed(() => {
  const q = quote.value
  if (!q) return 0
  const net = q.baseCharge * props.params.currentMultiplier * ((100 - props.params.feePct) / 100)
  const shortfall = q.upstreamCost - net
  return shortfall > 8 * Number.EPSILON * q.upstreamCost ? shortfall : 0
})
</script>

<template>
  <section class="min-w-0 space-y-4 text-sm text-ink" :aria-label="t('cachePlanQuote.title')">
    <p v-if="!quote" role="alert" class="rounded-lg border border-status-warning/40 bg-status-warning/5 p-3 text-warning-800 dark:text-warning-300">
      {{ t('cachePlanQuote.invalid') }}
    </p>
    <template v-else>
      <div data-testid="cache-quote-original" class="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-ink-soft tabular-nums">
        <h4 class="font-semibold text-ink">{{ t('cachePlanQuote.original') }}</h4>
        <span>{{ t('cachePlanQuote.groupFloor') }} <strong class="font-medium text-ink">{{ rate(quote.original.groupBreakEven) }}</strong></span>
        <span>{{ t('cachePlanQuote.recommended') }} <strong class="font-medium text-ink">{{ rate(quote.original.groupMultiplier) }}</strong></span>
        <span>{{ t('cachePlanQuote.originalProfit') }}
          <strong class="font-medium" :class="quote.original.currentProfit < 0 ? 'text-status-danger' : 'text-ink'">
            {{ sign(quote.original.currentProfit) + amount(Math.abs(quote.original.currentProfit)) }}
          </strong>
        </span>
      </div>
      <div class="rounded-lg border border-rule bg-paper-inset/30 p-3 sm:p-4">
        <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
          <h4 class="font-semibold">{{ t('cachePlanQuote.title') }}</h4>
          <span class="text-xs text-ink-soft">{{ t('cachePlanQuote.currency') }}</span>
        </div>
        <dl aria-live="polite" class="mt-3 grid grid-cols-2 gap-y-3 md:grid-cols-4">
          <div v-for="(item, index) in metrics" :key="item.key" class="flex min-w-0 flex-col border-rule pr-2 last:pr-0"
            :class="index % 2 === 1 ? 'border-l pl-3' : index === 2 ? 'md:border-l md:pl-3' : ''">
            <dt class="grow text-xs text-ink-soft">{{ item.label }}</dt>
            <dd class="mt-1 break-words font-read text-xl font-semibold tabular-nums sm:text-2xl"
              :data-testid="'cache-quote-' + item.key" :class="item.color">{{ item.value }}</dd>
          </div>
        </dl>
        <dl class="mt-3 grid gap-x-5 gap-y-1.5 border-t border-rule pt-3 text-xs sm:grid-cols-2 md:grid-cols-4">
          <div v-for="item in charges" :key="item.label" class="flex min-w-0 flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5">
            <dt class="text-ink-soft">{{ item.label }}</dt>
            <dd class="break-all font-read font-medium tabular-nums">{{ amount(item.value) }}</dd>
          </div>
        </dl>
        <div class="mt-1.5 flex flex-wrap items-baseline justify-end gap-x-2 text-xs text-ink-soft">
          <span v-if="quote.changePct === null">{{ t('cachePlanQuote.zeroCurrent') }}</span>
          <span class="break-words tabular-nums">{{ t('cachePlanQuote.difference', { amount: difference }) }}</span>
        </div>
        <p v-if="params.peakFactor !== 1" class="mt-3 flex flex-wrap items-baseline gap-x-2 gap-y-1 border-t border-rule pt-2 text-xs text-ink-soft">
          <span>{{ t('cachePlanQuote.groupFloor') }}</span>
          <strong data-testid="cache-quote-group-floor" class="font-read text-base text-ink tabular-nums">{{ rate(quote.groupBreakEven) }}</strong>
          <span>{{ t('cachePlanQuote.recommended') }}</span>
          <strong data-testid="cache-quote-group" class="font-read text-base text-primary-700 tabular-nums dark:text-signal">{{ rate(quote.groupMultiplier) }}</strong>
          <span>{{ t('cachePlanQuote.peak', { rate: rate(params.peakFactor) }) }}</span>
        </p>
      </div>

      <figure class="space-y-2">
        <figcaption class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
          <span class="font-semibold">{{ t('cachePlanQuote.distribution') }}</span>
          <span class="font-medium text-primary-700 dark:text-signal">{{ t('cachePlanQuote.coverage', { pct: percent(quote.coveragePct, true) }) }}</span>
        </figcaption>
        <div data-testid="cache-quote-bar" aria-hidden="true" class="flex h-2.5 overflow-hidden rounded-full bg-paper-inset">
          <span v-for="part in portions" :key="part.label" :class="part.color" :style="{ width: part.pct + '%' }"></span>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-xs text-ink-soft">
          <ul class="flex flex-wrap gap-x-4 gap-y-1.5">
            <li v-for="part in portions" :key="part.label" class="inline-flex items-center gap-1.5">
              <span aria-hidden="true" class="h-2 w-2 rounded-full" :class="part.color"></span>
              {{ part.label }} <strong class="font-medium text-ink tabular-nums">{{ percent(part.pct, true) }}</strong>
            </li>
          </ul>
          <span class="tabular-nums">
            {{ t('cachePlanQuote.tokens', { count: formats.count.format(quote.additionalTokens) }) }}
            <template v-if="!params.includeWrites"> · {{ t('cachePlanQuote.separate') }}</template>
          </span>
        </div>
      </figure>

      <p v-if="loss > 0" role="status" data-testid="cache-quote-loss"
        class="flex items-start gap-2 rounded-lg border border-status-warning/40 bg-status-warning/5 px-3 py-2 text-sm leading-5 text-warning-800 dark:text-warning-300">
        <Icon aria-hidden="true" name="exclamationTriangle" size="sm" class="mt-0.5 shrink-0" />
        <span class="break-words tabular-nums">{{ t('cachePlanQuote.loss', { rate: rate(params.currentMultiplier), amount: amount(loss) }) }}</span>
      </p>
    </template>
  </section>
</template>
