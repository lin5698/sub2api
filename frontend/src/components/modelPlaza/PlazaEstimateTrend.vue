<template>
  <div v-if="series.values.length" class="mt-2">
    <div class="plot">
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
        <defs>
          <linearGradient :id="gradientId" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="currentColor" stop-opacity=".2" />
            <stop offset="100%" stop-color="currentColor" stop-opacity="0" />
          </linearGradient>
        </defs>
        <g v-for="line in series.lines" :key="line.start">
          <path :d="line.path + ' V100 H' + line.start + ' Z'" :fill="'url(#' + gradientId + ')'" />
          <path :d="line.path" fill="none" stroke="currentColor" stroke-width="2" vector-effect="non-scaling-stroke" stroke-linecap="round" />
        </g>
        <path v-if="hour && point" :d="'M' + point.x + ' 0v100'" vector-effect="non-scaling-stroke" stroke="currentColor" stroke-dasharray="3 3" />
      </svg>
      <span v-for="p in series.dots" :key="p.x" class="dot" :style="{ left: p.x + '%', top: p.y + '%' }" />
      <span v-if="point && point.y != null" class="dot active" :style="{ left: point.x + '%', top: point.y + '%' }" />
      <input
        type="range" min="0" :max="hours.length - 1" :value="index" step="1"
        :aria-label="t('modelPlaza.compare.hourlyFor', { group: groupName })" :aria-valuetext="description"
        @input="inspect(($event.target as HTMLInputElement).valueAsNumber)"
        @pointermove="hover" @pointerleave="leave" @focus="inspect(index)" @blur="$emit('inspect', null)"
      />
    </div>
    <div class="mt-1 flex flex-wrap items-baseline justify-between gap-x-1 text-xs" :class="{ 'font-medium text-ink': hour }">
      <span>{{ hour ? timeLabel(hour) : t('modelPlaza.compare.hourly') }}</span>
      <span>{{ hour ? money(point?.value) : extent }}</span>
    </div>
  </div>
  <p v-else class="py-5 text-center text-xs">{{ t('modelPlaza.compare.noTrend') }}</p>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlazaEstimate, PlazaModel } from '@/api/modelPlaza'
import { formatPaidPrice } from './pricing'

const props = defineProps<{ hours: PlazaEstimate['hours']; hour: string | null; groupName: string; model: PlazaModel }>()
const emit = defineEmits<{ inspect: [hour: string | null] }>()
const { t } = useI18n()
const gradientId = useId()
const money = (value: number | null | undefined) => value == null ? '—' : formatPaidPrice(props.model, Number(value.toPrecision(6)), 1, 1)
const time = new Intl.DateTimeFormat(undefined, { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
const timeLabel = (hour: string) => time.format(new Date(hour))
const series = computed(() => {
  const values = props.hours.flatMap(h => h.price_per_million == null ? [] : [h.price_per_million])
  const min = Math.min(...values), max = Math.max(...values)
  const points = props.hours.map(({ price_per_million: value }, i) => ({
    value, x: props.hours.length > 1 ? i * 100 / (props.hours.length - 1) : 50,
    y: value == null ? null : max === min ? 50 : 90 - (value - min) * 80 / (max - min)
  }))
  // An absent bucket breaks the line. An isolated sample still gets a marker.
  const lines: Array<{ start: number; path: string }> = []
  const dots: Array<{ x: number; y: number }> = []
  points.forEach(({ x, y }, i) => {
    if (y == null) return
    const previous = points[i - 1]
    if (previous?.y != null) {
      const mid = (previous.x + x) / 2
      lines[lines.length - 1].path += ' C' + mid + ' ' + previous.y + ' ' + mid + ' ' + y + ' ' + x + ' ' + y
    } else if (points[i + 1]?.y != null) {
      lines.push({ start: x, path: 'M' + x + ' ' + y })
    } else {
      dots.push({ x, y })
    }
  })
  return { values, min, max, points, lines, dots }
})
const extent = computed(() => {
  const { min, max } = series.value
  return min === max ? money(min) : money(min) + ' – ' + money(max)
})
const index = computed(() => props.hour ? props.hours.findIndex(h => h.hour === props.hour) : props.hours.length - 1)
const point = computed(() => series.value.points[index.value])
const description = computed(() => {
  const hour = props.hour ?? props.hours[index.value]?.hour
  return hour ? timeLabel(hour) + ' · ' + money(point.value?.value) : '—'
})
function inspect(i: number) {
  emit('inspect', props.hours[i]?.hour ?? null)
}
function hover(e: PointerEvent) {
  if (e.pointerType === 'touch') return
  const bounds = (e.currentTarget as HTMLInputElement).getBoundingClientRect()
  const ratio = Math.min(1, Math.max(0, (e.clientX - bounds.left) / bounds.width))
  inspect(Math.round(ratio * (props.hours.length - 1)))
}
function leave(e: PointerEvent) {
  if (document.activeElement !== e.currentTarget) emit('inspect', null)
}
</script>

<style scoped>
.plot { position: relative; height: clamp(68px, 21cqw, 88px); margin-inline: 5px; color: var(--accent); }
.plot:focus-within { outline: 2px solid currentColor; outline-offset: 3px; border-radius: 6px; }
.plot svg, .plot input { position: absolute; inset: 0; width: 100%; height: 100%; }
.plot input { margin: 0; opacity: 0; cursor: crosshair; touch-action: pan-y; }
.dot { position: absolute; height: 5px; width: 5px; border-radius: 50%; transform: translate(-50%, -50%); background: currentColor; }
.active { height: 10px; width: 10px; border: 2px solid rgb(var(--surface)); }
</style>
