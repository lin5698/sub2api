<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { quoteCachePlan, quoteCacheReduction, type CachePlanParams, type CacheReductionMode } from '@/utils/cachePlanPricing'
import { isPlanPercent, type CacheSample } from './cachePlanEditor'

const props = defineProps<{
  params: CachePlanParams
  sample: CacheSample
  priceSource: 'examplePrices' | 'manualPrices' | 'groupPrices'
  scope: 'group' | 'model' | 'global'
  locked: boolean
  invalid: boolean
}>()
const emit = defineEmits<{ apply: [target: number]; edit: [] }>()
const { t, locale } = useI18n()
const tr = (key: string, values: Record<string, string | number> = {}) => t('cachePlanReduction.' + key, values)
const modes = ['coverage', 'customerPrice', 'upstreamPrice'] as const
const mode = ref<CacheReductionMode>('coverage')
const coverage = computed(() => mode.value === 'coverage')
const upstream = computed(() => mode.value === 'upstreamPrice')
const rates = ['current', 'suggested'] as const
const rate = ref<typeof rates[number]>('current')
const drops = reactive({ coverage: 5, customerPrice: 10, upstreamPrice: 10 })
const drop = computed({ get: () => drops[mode.value], set: (value: number) => { drops[mode.value] = value } })
const max = computed(() => coverage.value ? props.params.targetPct : 100)
const validDrop = computed(() => isPlanPercent(drop.value) && drop.value <= max.value)
watch(() => props.params.targetPct, target => {
  if (isPlanPercent(target) && (!isPlanPercent(drops.coverage) || drops.coverage > target)) drops.coverage = Math.min(5, target)
}, { immediate: true })

const formats = computed(() => ({
  number: new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }),
  amount: new Intl.NumberFormat(locale.value, { minimumFractionDigits: 4, maximumFractionDigits: 4 }),
  precise: new Intl.NumberFormat(locale.value, { maximumSignificantDigits: 12 }),
  coverage: new Intl.NumberFormat(locale.value, { maximumFractionDigits: 6 }),
  rate: new Intl.NumberFormat(locale.value, { minimumFractionDigits: 3, maximumFractionDigits: 12 }),
}))
const num = (v: number) => formats.value.number.format(v)
const precise = (v: number) => formats.value.precise.format(v)
const money = (v: number, signed = false) => {
  const amount = Math.abs(v)
  const digits = amount > 0 && amount < 0.0001 ? amount.toPrecision(3) : formats.value.amount.format(amount)
  return (v < 0 ? '−' : signed && v > 0 ? '+' : '') + digits
}
const tone = (n: number) => n > 0 ? 'text-success-700 dark:text-success-400' : n < 0 ? 'text-danger-700 dark:text-danger-300' : 'text-ink'
const dropText = (n: number, long = false) => coverage.value ? tr(long ? 'pointsValue' : 'shortPoints', { n: num(n) }) : num(n) + '%'
function optionalQuote<T>(calculate: () => T) {
  try { return calculate() } catch (error) {
    if (error instanceof RangeError) return null
    throw error
  }
}
const base = computed(() => props.invalid ? null : optionalQuote(() => quoteCachePlan(props.params)))
// Freeze the sale rate at the baseline for every row, including peak-adjusted rates.
const multipliers = computed(() => ({ current: props.params.currentMultiplier, suggested: base.value?.targetMultiplier ?? 0 }))
const at = (cut: number) => quoteCacheReduction(props.params, mode.value, cut, multipliers.value[rate.value])
// For fixed usage and sale rate each mode is monotone, including the flat steps
// caused by rounding coverage to whole tokens. Search only selectable hundredths.
const boundary = computed(() => {
  if (!base.value) return null
  return optionalQuote(() => {
    const startsBelow = at(0).afterProfit < 0
    if ((at(max.value).afterProfit < 0) === startsBelow) return { type: startsBelow ? 'unreachable' : 'safe', cut: 0 }
    let low = 0
    let high = Math.round(max.value * 100)
    while (high - low > 1) {
      const mid = Math.floor((low + high) / 2)
      if ((at(mid / 100).afterProfit < 0) === startsBelow) low = mid
      else high = mid
    }
    return { type: startsBelow ? 'threshold' : 'ceiling', cut: (startsBelow ? high : low) / 100 }
  })
})
const selected = computed(() => base.value && validDrop.value ? optionalQuote(() => at(drop.value)) : null)
const floor = computed(() => {
  const q = selected.value
  if (!coverage.value || !q || q.coveragePct <= q.targetPct) return ''
  const pct = formats.value.coverage.format(q.coveragePct)
  return pct === num(q.targetPct) ? '> ' + pct : pct
})
function applyCoverage() {
  if (props.locked || !coverage.value || !selected.value || !drop.value) return
  emit('apply', selected.value.targetPct)
  // The target is now the new baseline. Reopening must not propose the same cut again.
  drops.coverage = 0
}
const rows = computed(() => {
  if (!selected.value) return []
  const cuts = new Set([1, 5, 10, 20, drop.value].filter(value => value <= max.value))
  if (max.value < 20) cuts.add(max.value)
  return [...cuts].sort((a, b) => a - b).flatMap(cut => {
    const result = cut === drop.value ? selected.value : optionalQuote(() => at(cut))
    return result ? [{ cut, result }] : []
  })
})
const largest = computed(() => Math.max(...rows.value.map(row => Math.abs(row.result.profitDelta)), 0))
const change = computed(() => {
  const q = selected.value
  if (!q) return ''
  if (coverage.value) return tr('changeCoverage', { removed: num(q.removedTokens), additional: num(q.additionalTokens) })
  const count = props.sample.usage.read + (upstream.value ? 0 : q.additionalTokens)
  return tr(upstream.value ? 'changeUpstream' : 'changeCustomer', { n: num(count) })
})
const metrics = computed(() => {
  const q = selected.value
  if (!q) return []
  return [
    { key: 'profitDelta', id: 'profit-delta', value: money(q.profitDelta, true), color: tone(q.profitDelta) },
    { key: 'perMillion', id: 'per-million', value: money(q.profitDeltaPerMillion, true), color: 'text-ink' },
    { key: 'afterProfit', id: 'profit-after', value: money(q.afterProfit), color: tone(q.afterProfit) },
    { key: 'afterMargin', id: 'margin', value: q.afterMarginPct === null ? '—' : num(q.afterMarginPct) + '%', color: 'text-ink' },
  ]
})
</script>

<template>
  <section class="min-w-0 space-y-3 text-sm text-ink" data-testid="cache-reduction" :aria-label="tr('title')">
    <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-ink-soft">
      <div v-if="base" class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 tabular-nums">
        <span class="break-all font-medium text-ink">{{ tr(sample.source) }}{{ sample.model ? ' · ' + sample.model : '' }}</span>
        <span>{{ tr('data', { eligible: num(base.eligibleInput), read: num(sample.usage.read) }) }}</span>
        <span>{{ tr(params.includeWrites ? 'withWrites' : 'withoutWrites') }}</span>
        <span>{{ t('cachePlan.' + priceSource) }}</span>
        <span>{{ tr('upstream', { value: formats.rate.format(params.upstreamMultiplier) }) }}</span>
        <span>{{ tr('fees', { fee: precise(params.feePct) }) }}</span>
      </div>
      <button type="button" class="font-medium text-signal hover:underline" data-testid="cache-reduction-edit" @click="emit('edit')">{{ tr('edit') }}</button>
    </div>
    <p v-if="!base && !invalid" role="alert" class="text-sm text-status-warning" data-testid="cache-reduction-unavailable">{{ t('cachePlanQuote.invalid') }}</p>
    <template v-else-if="base">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div role="group" :aria-label="tr('mode')" class="grid w-full grid-cols-3 gap-1 rounded-lg border border-rule p-0.5 sm:flex sm:w-auto">
          <button v-for="key in modes" :key="key" type="button" :aria-pressed="mode === key" :data-testid="'cache-reduction-mode-' + key"
            class="min-w-0 rounded-md px-2 py-2 text-xs font-medium sm:px-3" :class="mode === key ? 'bg-signal text-signal-ink' : 'text-ink-soft hover:text-ink'"
            @click="mode = key">{{ tr(key) }}</button>
        </div>
        <div role="group" :aria-label="tr('rate')" class="grid w-full grid-cols-2 gap-1 rounded-lg bg-paper-inset p-1 sm:flex sm:w-auto">
          <button v-for="key in rates" :key="key" type="button" :aria-pressed="rate === key" :data-testid="'cache-reduction-rate-' + key"
            class="min-w-0 break-words rounded-md px-2 py-1.5 text-xs font-medium tabular-nums" :class="rate === key ? 'bg-white text-signal shadow-sm dark:bg-dark-700' : 'text-ink-soft hover:text-ink'"
            @click="rate = key">{{ tr(key, { value: formats.rate.format(multipliers[key]) }) }}</button>
        </div>
      </div>
      <div class="grid grid-cols-[7rem_minmax(0,1fr)] items-center gap-x-4 gap-y-1 sm:grid-cols-[9rem_minmax(6rem,1fr)_auto]">
        <label class="min-w-0 sm:flex sm:flex-col">
          <span class="input-label">{{ tr(coverage ? 'points' : 'discount') }}</span>
          <input v-model.number="drop" class="input w-full tabular-nums" data-testid="cache-reduction-drop" type="number" min="0" :max="max" step="0.01"
            :aria-invalid="!validDrop" inputmode="decimal" autocomplete="off" />
        </label>
        <div class="flex min-w-0 flex-col gap-1 self-end">
          <input v-model.number="drop" :aria-label="tr(coverage ? 'points' : 'discount')" type="range" min="0" :max="max" step="0.01" :disabled="max === 0"
            class="h-5 w-full min-w-0 cursor-pointer accent-signal" data-testid="cache-reduction-slider" />
          <div class="flex justify-between text-xs tabular-nums text-ink-faint" aria-hidden="true"><span>0</span><span>{{ dropText(max) }}</span></div>
        </div>
        <div v-if="selected" class="col-span-2 min-w-0 space-y-0.5 sm:col-span-1 sm:max-w-80 sm:text-right">
          <p class="break-all font-read text-lg font-semibold tabular-nums text-signal" data-testid="cache-reduction-target">
            {{ coverage ? num(params.targetPct) + '%' : precise(params.prices.read) }} → {{ coverage ? num(selected.targetPct) + '%' : precise(selected.readPrice) }}
          </p>
          <p v-if="!coverage" class="text-xs text-ink-soft">{{ tr('changePrice') }}</p>
        </div>
      </div>
      <p v-if="!validDrop" role="alert" class="input-error-text" data-testid="cache-reduction-invalid">{{ tr('invalidDrop', { max: num(max) }) }}</p>
      <p v-else-if="!selected" role="alert" class="text-status-warning" data-testid="cache-reduction-unavailable">{{ t('cachePlanQuote.invalid') }}</p>
      <template v-else>
        <div class="space-y-2 rounded-lg border border-rule bg-paper-inset/30 p-3 sm:px-4" aria-live="polite">
          <dl class="grid grid-cols-2 gap-y-2 sm:grid-cols-4">
            <div v-for="(item, index) in metrics" :key="item.id" class="flex min-w-0 flex-col border-rule pr-2 last:pr-0"
              :class="index % 2 === 1 ? 'border-l pl-3' : index === 2 ? 'sm:border-l sm:pl-3' : ''">
              <dt class="grow text-xs text-ink-soft">{{ tr(item.key) }}</dt>
              <dd class="break-all font-read text-lg font-semibold tabular-nums sm:text-xl" :data-testid="'cache-reduction-' + item.id" :class="item.color">{{ item.value }}</dd>
            </div>
          </dl>
          <div class="flex flex-wrap justify-between gap-x-3 gap-y-1 border-t border-rule pt-2 text-xs tabular-nums text-ink-soft">
            <span class="break-words">{{ tr('customer') }} <strong class="font-medium text-ink">{{ money(selected.beforeCharge) }} → {{ money(selected.afterCharge) }}</strong></span>
            <span class="break-words">{{ tr('cost') }} <strong class="font-medium text-ink">{{ money(selected.beforeCost) }}<template v-if="selected.costDelta"> → {{ money(selected.afterCost) }}</template></strong></span>
            <span class="break-words">{{ tr('beforeProfit') }} <strong class="font-medium text-ink">{{ money(selected.beforeProfit) }}</strong></span>
          </div>
          <p class="text-xs leading-relaxed text-ink-soft" data-testid="cache-reduction-change">{{ change }}
            <span v-if="floor" data-testid="cache-reduction-floor">{{ tr('floor', { pct: floor }) }}</span>
          </p>
        </div>
        <div v-if="selected.afterProfit < 0 || boundary?.type === 'ceiling'" class="flex flex-wrap items-center justify-between gap-1 text-xs">
          <span v-if="selected.afterProfit < 0" role="status" data-testid="cache-reduction-loss" class="text-warning-800 dark:text-warning-300">
            {{ tr('loss', { amount: money(-selected.afterProfit) }) }} <template v-if="boundary?.type === 'unreachable'">{{ tr('unreachable') }}</template>
          </span>
          <button v-if="boundary && (boundary.type === 'threshold' || boundary.type === 'ceiling')" type="button" class="font-medium text-signal hover:underline"
            data-testid="cache-reduction-break-even" @click="drop = boundary.cut">{{ tr(boundary.type, { drop: dropText(boundary.cut, true) }) }}</button>
        </div>
        <table class="w-full table-fixed text-right text-xs tabular-nums" :aria-label="tr('compare')">
          <thead class="text-ink-soft">
            <tr class="border-b border-rule">
              <th scope="col" class="w-1/5 pb-2 pl-2 text-left font-medium sm:w-[15%]">{{ tr('drop') }}</th>
              <th scope="col" class="w-[22%] pb-2 font-medium sm:w-[16%]">{{ tr(coverage ? 'target' : 'price') }}</th>
              <th scope="col" class="hidden w-1/5 pb-2 font-medium sm:table-cell">{{ tr(upstream ? 'costDelta' : 'chargeDelta') }}</th>
              <th scope="col" class="pb-2 font-medium">{{ tr('profitDelta') }}</th>
              <th scope="col" class="w-[27%] pb-2 pr-2 font-medium sm:w-1/5">{{ tr('afterProfit') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="{ cut, result } in rows" :key="cut" class="border-b border-rule last:border-0" :class="{ 'bg-signal/10': drop === cut }">
              <th scope="row" class="text-left font-medium">
                <button type="button" :aria-pressed="drop === cut" class="w-full break-words py-2 pl-2 text-left text-signal hover:underline" :data-testid="'cache-reduction-preset-' + cut"
                  @click="drop = cut">{{ dropText(cut) }}</button>
              </th>
              <td class="break-all pl-1">{{ coverage ? num(result.targetPct) + '%' : precise(result.readPrice) }}</td>
              <td class="hidden break-all pl-1 sm:table-cell">{{ money(upstream ? result.costDelta : result.chargeDelta, true) }}</td>
              <td class="pl-2 sm:pl-5">
                <div class="flex items-center justify-end gap-2">
                  <div class="hidden h-1.5 min-w-0 flex-1 overflow-hidden rounded-sm bg-paper-inset sm:block" aria-hidden="true">
                    <div class="h-full" :class="result.profitDelta < 0 ? 'bg-status-danger' : 'bg-signal'" :style="{ width: (largest ? Math.abs(result.profitDelta) / largest * 100 : 0) + '%' }" />
                  </div>
                  <span class="break-all font-medium sm:min-w-16" :class="tone(result.profitDelta)">{{ money(result.profitDelta, true) }}</span>
                </div>
              </td>
              <td class="break-all pl-1 pr-2">{{ money(result.afterProfit) }}</td>
            </tr>
          </tbody>
        </table>
        <div class="flex flex-wrap items-center justify-between gap-2 border-t border-rule pt-2">
          <p class="min-w-0 flex-1 basis-60 text-xs leading-5 text-ink-soft">{{ tr('comparison') }}
            <span v-if="!coverage">{{ tr('temporary') }}</span><span v-else-if="locked">{{ tr('locked') }}</span>
          </p>
          <button v-if="coverage" type="button" class="btn btn-secondary btn-sm" :disabled="locked || !drop" data-testid="cache-reduction-apply"
            @click="applyCoverage">{{ tr(scope) }}</button>
        </div>
      </template>
    </template>
  </section>
</template>
