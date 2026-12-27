<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminGroup } from '@/types'
import type { CachePlan } from '@/api/admin/cachePlan'
import type { CachePlanParams, CachePrices, CacheUsage } from '@/utils/cachePlanPricing'
import { perTokenToMTok } from '@/components/admin/channel/types'
import Toggle from '@/components/common/Toggle.vue'
import CachePlanQuote from './CachePlanQuote.vue'
import CachePlanReduction from './CachePlanReduction.vue'
import { exampleUsage, targetForModel, type CacheSample } from './cachePlanEditor'

const props = defineProps<{
  group: AdminGroup | null; plan: CachePlan; sample: CacheSample; reduction: boolean; invalid: boolean
}>()
const emit = defineEmits<{
  quote: []
  applyReduction: [target: number]
  change: [values: Partial<Pick<CachePlan, 'target_pct' | 'margin_pct' | 'upstream_multiplier' | 'include_writes'>>]
  sample: [sample: CacheSample]
  models: []
}>()
const { t, locale } = useI18n()
const fields = ['input', 'read', 'write', 'output'] as const
const factors = reactive({ currentMultiplier: props.group?.rate_multiplier ?? 0.3, peakFactor: 1, feePct: 0, extraCost: 0 })
const examplePrices: CachePrices = { input: 100, read: 10, write: 125, output: 500 }
const prices = ref({ ...examplePrices })
const priceSource = ref<'examplePrices' | 'manualPrices' | 'groupPrices'>('examplePrices')
const priceModel = ref('')
const numbers = computed(() => new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }))
const locked = computed(() => props.plan.mode === 'inherit')
const model = computed(() => props.sample.model.trim().toLowerCase())
const override = computed(() => targetForModel(props.plan, model.value))
const candidates = computed(() => [...new Set([
  ...Object.keys(props.plan.model_targets), ...(props.group?.model_allowlist?.models ?? []),
  ...(props.group?.model_pricing ?? []).flatMap(p => p.models)
])])
// Import only a unique, flat token price card. An aggregate cannot determine per-request tiers.
const card = computed(() => {
  const matches = (props.group?.model_pricing ?? []).filter(entry => entry.billing_mode === 'token' &&
    entry.models.some(name => name.trim().toLowerCase() === model.value))
  if (!model.value || matches.length !== 1 || matches[0].intervals?.length || matches[0].time_pricing) return null
  return matches[0]
})
function importPrices() {
  const row = card.value
  if (!row) return
  prices.value = {
    input: perTokenToMTok(row.input_price) ?? 0, read: perTokenToMTok(row.cache_read_price) ?? 0,
    write: perTokenToMTok(row.cache_write_price) ?? 0, output: perTokenToMTok(row.output_price) ?? 0
  }
  priceSource.value = 'groupPrices'
  priceModel.value = model.value
}
// Price card fields cannot carry over piecemeal to another model.
watch(model, next => {
  if (!priceModel.value || priceModel.value === next) return
  prices.value = { input: 0, read: 0, write: 0, output: 0 }
  priceModel.value = ''
  priceSource.value = 'manualPrices'
})
function resetPrices() {
  prices.value = { ...examplePrices }
  priceModel.value = ''
  priceSource.value = 'examplePrices'
}
function markManual() {
  priceSource.value = 'manualPrices'
  priceModel.value = model.value
}
const total = computed(() => props.sample.usage.input + props.sample.usage.read + props.sample.usage.write)
const totalLabel = computed(() => Number.isSafeInteger(total.value) && total.value >= 0 ? numbers.value.format(total.value) : '—')
const readPct = computed(() => total.value > 0 ? Number((props.sample.usage.read * 100 / total.value).toFixed(4)) : null)
const params = computed<CachePlanParams>(() => ({
  usage: props.sample.usage, prices: prices.value, ...factors,
  upstreamMultiplier: props.plan.upstream_multiplier, targetPct: override.value ?? props.plan.target_pct,
  marginPct: props.plan.margin_pct, includeWrites: props.plan.include_writes
}))
function valueOf(event: Event) {
  return (event.target as HTMLInputElement).valueAsNumber
}
function changeReadShare(event: Event) {
  const pct = valueOf(event)
  const read = pct >= 0 && pct <= 100 && pct === Number(pct.toFixed(4)) ? Math.round(pct * 10000) : NaN
  emit('sample', { ...props.sample, usage: { ...props.sample.usage, input: 1_000_000 - read, read } })
}
function changeUsage(field: keyof CacheUsage, event: Event) {
  emit('sample', { ...props.sample, source: 'manual', usage: { ...props.sample.usage, [field]: valueOf(event) } })
}
function changeModel(event: Event) {
  const sample = props.sample
  emit('sample', { ...sample, model: (event.target as HTMLInputElement).value,
    source: sample.source === 'history' ? 'manual' : sample.source })
}
</script>

<template>
  <div class="min-w-0">
    <KeepAlive>
      <CachePlanReduction v-if="reduction" :params="params" :sample="sample" :price-source="priceSource"
        :scope="override != null ? 'model' : group ? 'group' : 'global'" :locked="locked" :invalid="invalid"
        @apply="emit('applyReduction', $event)" @edit="emit('quote')" />
    </KeepAlive>
    <div v-show="!reduction" class="min-w-0 space-y-3">
      <div class="grid grid-cols-2 gap-3 md:grid-cols-[1.4fr_repeat(4,minmax(0,1fr))]">
        <label class="col-span-2 flex min-w-0 flex-col md:col-span-1">
          <span class="input-label grow">{{ t('cachePlan.model') }}</span>
          <input :value="sample.model" type="text" autocomplete="off" list="cache-models" data-testid="cache-model"
            class="input w-full" :placeholder="t('cachePlan.baseModel')" @input="changeModel" />
          <datalist id="cache-models">
            <option v-for="name in candidates" :key="name" :value="name" />
          </datalist>
        </label>
        <label class="flex min-w-0 flex-col">
          <span class="input-label grow">{{ t('cachePlan.upstream') }}</span>
          <input :value="plan.upstream_multiplier" type="number" inputmode="decimal" min="0.000001" step="0.000001"
            :disabled="locked" class="input w-full tabular-nums" data-testid="cache-upstream"
            @input="emit('change', { upstream_multiplier: valueOf($event) })" />
        </label>
        <label class="flex min-w-0 flex-col">
          <span class="input-label grow">{{ t('cachePlan.readShare') }}</span>
          <input :value="readPct" type="number" inputmode="decimal" min="0" max="100" step="0.0001"
            :disabled="sample.source !== 'example'" class="input w-full tabular-nums" data-testid="cache-read-pct"
            @input="changeReadShare" />
        </label>
        <label class="flex min-w-0 flex-col">
          <span class="input-label grow">{{ t(override == null ? 'cachePlan.target' : 'cachePlan.modelTarget') }}</span>
          <input :value="params.targetPct" type="number" inputmode="decimal" min="0" max="100" step="0.01"
            :disabled="locked || override != null" class="input w-full tabular-nums" data-testid="cache-target"
            @input="emit('change', { target_pct: valueOf($event) })" />
        </label>
        <label class="flex min-w-0 flex-col">
          <span class="input-label grow">{{ t('cachePlan.margin') }}</span>
          <input :value="plan.margin_pct" type="number" inputmode="decimal" min="0" max="99.99" step="0.01"
            :disabled="locked" class="input w-full tabular-nums" data-testid="cache-margin"
            @input="emit('change', { margin_pct: valueOf($event) })" />
        </label>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-ink-soft">
        <p v-if="sample.source === 'example'">{{ t('cachePlan.exampleUsage') }}</p>
        <p v-else class="min-w-0 break-words">
          {{ t('cachePlan.' + sample.source, { count: numbers.format(sample.requests), total: totalLabel }) }}
          <button type="button" class="ml-1 font-medium text-signal" @click="emit('sample', exampleUsage())">{{ t('cachePlan.resetUsage') }}</button>
        </p>
        <button v-if="override != null" type="button" class="font-medium text-signal" @click="emit('models')">{{ t('cachePlan.editOverride') }}</button>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-y border-rule py-0.5">
        <div class="flex items-center gap-1.5">
          <Toggle :model-value="plan.include_writes" :disabled="locked" data-testid="cache-writes"
            :aria-label="t('cachePlan.writes')" @update:model-value="emit('change', { include_writes: $event })" />
          <span class="text-sm text-ink">{{ t('cachePlan.writes') }}</span>
        </div>
        <span class="text-xs text-ink-soft">{{ t(plan.include_writes ? 'cachePlan.withWrites' : 'cachePlan.withoutWrites') }}</span>
      </div>
      <details class="group min-w-0" data-testid="cache-assumptions">
        <summary class="cursor-pointer text-xs leading-5 text-ink-soft">
          <span class="mr-2 font-semibold text-signal">{{ t('cachePlan.assumptions') }}</span>
          {{ t('cachePlan.' + priceSource) }} · {{ t('cachePlan.priceSummary', prices) }}
        </summary>
        <div class="mt-3 space-y-3 rounded-lg border border-rule bg-paper-inset/30 p-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="text-sm font-semibold text-ink">{{ t('cachePlan.prices') }}</h4>
            <button v-if="priceSource !== 'examplePrices'" type="button" class="btn btn-ghost btn-sm" @click="resetPrices">
              {{ t('cachePlan.resetPrices') }}
            </button>
            <button v-if="card" type="button" data-testid="cache-import-prices" class="btn btn-secondary btn-sm" @click="importPrices">
              {{ t('cachePlan.importCard', { currency: card.currency ?? 'USD' }) }}
            </button>
            <span v-else-if="model" class="text-xs text-ink-soft">{{ t('cachePlan.noCard') }}</span>
          </div>
          <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <label v-for="key in fields" :key="key" class="min-w-0">
              <span class="input-label">{{ t('cachePlanHistory.' + key) }}</span>
              <input v-model.number="prices[key]" :data-testid="'cache-price-' + key" class="input w-full tabular-nums" type="number"
                inputmode="decimal" min="0" step="any" @input="markManual" />
            </label>
          </div>
          <h4 class="text-sm font-semibold text-ink">{{ t('cachePlan.tokenCounts') }}</h4>
          <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <label v-for="field in fields" :key="field" class="min-w-0">
              <span class="input-label">{{ t('cachePlanHistory.' + field) }}</span>
              <input :value="sample.usage[field]" type="number" min="0" step="1" inputmode="numeric" class="input w-full tabular-nums"
                :data-testid="'cache-tokens-' + field" @input="changeUsage(field, $event)" />
            </label>
            <label v-for="(_, key) in factors" :key="key" class="flex min-w-0 flex-col">
              <span class="input-label grow">{{ t('cachePlan.' + key) }}</span>
              <input v-model.number="factors[key]" type="number" min="0" step="any" inputmode="decimal" class="input w-full tabular-nums"
                :data-testid="'cache-factor-' + key" />
            </label>
          </div>
          <p class="text-xs leading-relaxed text-ink-soft">{{ t('cachePlan.factorsHint') }}</p>
          <p class="text-xs leading-relaxed text-ink-soft">{{ t('cachePlan.formula') }}</p>
        </div>
      </details>
      <CachePlanQuote v-if="!invalid" :params="params" />
    </div>
  </div>
</template>
