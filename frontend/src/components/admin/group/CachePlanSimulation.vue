<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { invalidSimulationField, simulateCachePlan, simulationLimits } from '@/utils/cachePlanSimulation'
import { additionalCacheTokens } from '@/utils/cachePlanPricing'
import type { CacheSample } from './cachePlanEditor'

const props = defineProps<{ targetPct: number; lossPct: number; hours: number }>()
const emit = defineEmits<{ select: [sample: CacheSample] }>()
const { t, locale } = useI18n()
const numbers = computed(() => new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }))
const settings = reactive({ requests: 50, averageInput: 200000, reusablePct: 99, severityPct: 100 })
const result = computed(() => simulateCachePlan({ ...settings, lossPct: props.lossPct }))
const validPlan = computed(() => [props.targetPct, props.lossPct].every(n => Number.isFinite(n) && n >= 0 && n <= 100) &&
  Number.isFinite(props.hours) && props.hours > 0)

const extra = computed(() => result.value && validPlan.value
  ? additionalCacheTokens(result.value.input, result.value.reused, props.targetPct) : 0)
function useSample() {
  const scenario = result.value
  if (!scenario || !validPlan.value) return
  emit('select', {
    model: '', source: 'synthetic', requests: scenario.rows.length,
    usage: { input: scenario.input - scenario.reused, read: scenario.reused, write: 0, output: 0 }
  })
}

const comparison = computed(() => {
  if (!result.value) return ''
  const difference = result.value.rate - props.targetPct
  if (!difference) return t('cachePlanSimulation.matched')
  const gap = Math.abs(difference) < 0.005 ? '<0.01' : numbers.value.format(Math.abs(difference))
  if (props.targetPct > result.value.ceiling) return t('cachePlanSimulation.unreachable', { gap })
  return t(difference < 0 ? 'cachePlanSimulation.below' : 'cachePlanSimulation.above', { gap })
})

// Start at the first event so that one step forward shows the next cache read.
const cursor = ref(1)
watch(result, run => {
  const first = run?.rows.findIndex(row => row.stage === 'interrupted') ?? -1
  cursor.value = first < 0 ? run?.rows.length ?? 1 : first + 1
}, { immediate: true })
const selected = computed(() => result.value?.rows[cursor.value - 1])
const x = (index: number) => settings.requests === 1 ? 300 : index * 600 / (settings.requests - 1)
const cursorX = computed(() => x(cursor.value - 1))
const currentRate = computed(() => selected.value ? 100 * selected.value.reused / selected.value.input : 0)
const chart = computed(() => {
  const rows = result.value?.rows ?? []
  return {
    current: rows.map((row, i) => [x(i), 100 - 100 * row.reused / row.input].join(',')).join(' '),
    cumulative: rows.map((row, i) => [x(i), 100 - row.cumulativeRate].join(',')).join(' ')
  }
})
</script>

<template>
  <section class="min-w-0 space-y-3 text-sm text-ink" :aria-label="t('cachePlanSimulation.title')">
    <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <h4 class="font-semibold">{{ t('cachePlanSimulation.title') }}</h4>
      <p class="text-xs leading-relaxed text-ink-soft">{{ t('cachePlanSimulation.scope') }}</p>
    </div>

    <div class="grid grid-cols-2 gap-3 md:grid-cols-4" @keydown.enter.prevent>
      <label v-for="(limits, key) in simulationLimits" :key="key" class="flex min-w-0 flex-col">
        <span class="input-label grow">{{ t('cachePlanSimulation.' + key) }}</span>
        <input v-model.number="settings[key]" class="input min-w-0 tabular-nums" type="number" inputmode="numeric"
          :min="limits.min" :max="limits.max" :aria-invalid="invalidSimulationField(key, settings[key])" autocomplete="off" />
        <span v-if="invalidSimulationField(key, settings[key])" role="alert" class="input-error-text">
          {{ t('cachePlanSimulation.range', { min: limits.min, max: numbers.format(limits.max) }) }}
        </span>
      </label>
    </div>
    <p v-if="!validPlan" role="alert" class="input-error-text">{{ t('cachePlanSimulation.invalidPlan') }}</p>
    <template v-else-if="result && selected">
      <div class="space-y-2 border-y border-rule py-3" aria-live="polite">
        <dl class="grid grid-cols-3 gap-2">
          <div v-for="(value, key) in { target: targetPct, rate: result.rate, ceiling: result.ceiling }" :key="key"
            class="flex min-w-0 flex-col gap-1">
            <dt class="grow text-xs text-ink-soft">{{ t('cachePlanSimulation.' + key, { hours }) }}</dt>
            <dd class="font-read text-base font-semibold tabular-nums sm:text-xl" :class="{ 'text-signal': key === 'rate' }">
              {{ numbers.format(value) }}%
            </dd>
          </div>
        </dl>
        <p class="text-xs leading-relaxed text-ink-soft tabular-nums">
          {{ t('cachePlanSimulation.weighted', { reused: numbers.format(result.reused), input: numbers.format(result.input) }) }}
          <span :class="result.rate < targetPct ? 'text-status-warning' : 'text-status-success'">{{ comparison }}</span>
        </p>
        <p v-if="result.rows.length === 1" class="text-xs text-ink-soft">{{ t('cachePlanSimulation.coldOnly') }}</p>
        <p v-else class="text-xs leading-relaxed text-ink-soft tabular-nums">
          {{ t('cachePlanSimulation.events', { loss: numbers.format(lossPct), count: result.interruptions,
            followUps: result.rows.length - 1, recoveries: result.recoveries, lost: numbers.format(result.lost) }) }}
        </p>
      </div>

      <figure class="text-xs text-ink-soft">
        <figcaption class="mb-1.5 flex flex-wrap gap-x-4 gap-y-1">
          <span class="inline-flex items-center gap-1.5"><span class="w-4 border-t-2 border-signal"></span>{{ t('cachePlanSimulation.perRequest') }}</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-4 border-t-2 border-dashed border-ink"></span>{{ t('cachePlanSimulation.cumulative') }}</span>
          <span class="inline-flex items-center gap-1.5"><span class="w-4 border-t-2 border-dotted border-warning-500"></span>{{ t('cachePlanSimulation.benchmark') }}</span>
        </figcaption>
        <div class="grid grid-cols-[auto_1fr] gap-x-2">
          <div aria-hidden="true" class="flex flex-col justify-between text-right text-ink-faint tabular-nums">
            <span>100%</span><span>50%</span><span>0%</span>
          </div>
          <svg role="img" :aria-label="t('cachePlanSimulation.chart')" viewBox="0 -6 600 112" preserveAspectRatio="none"
            class="h-28 w-full overflow-visible">
            <path d="M0 0 H600 M0 50 H600 M0 100 H600" class="stroke-rule" vector-effect="non-scaling-stroke" />
            <line x1="0" x2="600" :y1="100 - targetPct" :y2="100 - targetPct" stroke-dasharray="2 4" stroke-width="1.5"
              class="stroke-warning-500" vector-effect="non-scaling-stroke" />
            <polyline :points="chart.current" fill="none" class="stroke-signal" stroke-width="2"
              stroke-linejoin="round" vector-effect="non-scaling-stroke" />
            <polyline :points="chart.cumulative" fill="none" class="stroke-ink" stroke-width="1.5" stroke-dasharray="5 4"
              vector-effect="non-scaling-stroke" />
            <line :x1="cursorX" :x2="cursorX" y1="0" y2="100" class="stroke-ink-faint" vector-effect="non-scaling-stroke" />
            <line :x1="cursorX" :x2="cursorX" :y1="100 - currentRate"
              :y2="100 - currentRate" stroke-width="8" stroke-linecap="round"
              class="stroke-signal" vector-effect="non-scaling-stroke" />
          </svg>
          <input v-if="result.rows.length > 1" v-model.number="cursor" type="range" min="1" :max="result.rows.length"
            class="col-start-2 h-11 w-full min-w-0 cursor-pointer accent-signal md:h-8" :aria-label="t('cachePlanSimulation.inspect')" />
        </div>
        <output class="mt-1 flex flex-wrap items-baseline gap-x-3 gap-y-1 bg-paper-inset px-3 py-2 leading-relaxed tabular-nums">
          <strong class="font-medium text-ink">{{ t('cachePlanSimulation.round', { index: cursor, stage: t('cachePlanSimulation.' + selected.stage) }) }}</strong>
          {{ t('cachePlanSimulation.readout', { input: numbers.format(selected.input), reused: numbers.format(selected.reused),
            lost: numbers.format(selected.lost), current: numbers.format(currentRate), rate: numbers.format(selected.cumulativeRate) }) }}
        </output>
      </figure>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p data-testid="cache-simulation-coverage" class="min-w-0 flex-1 basis-52 text-xs leading-5 text-ink-soft tabular-nums">
          {{ t('cachePlanSimulation.coverage', { amount: numbers.format(extra), rate: numbers.format((result.reused + extra) * 100 / result.input) }) }}
        </p>
        <button type="button" class="btn btn-secondary btn-sm" data-testid="cache-use-simulation" @click="useSample">
          {{ t('cachePlanSimulation.apply') }}
        </button>
      </div>
      <p class="text-xs leading-relaxed text-ink-faint">{{ t('cachePlanSimulation.assumptions') }}</p>
    </template>
  </section>
</template>
