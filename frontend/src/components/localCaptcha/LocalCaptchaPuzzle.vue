<template>
  <div class="pb-4" :aria-busy="busy">
    <div class="flex min-h-[3.75rem] items-center justify-between gap-2 py-2">
      <h4 :id="promptID" class="text-sm font-semibold text-ink">
        {{ t('localCaptcha.' + puzzle.kind + 'Prompt') }}
      </h4>
      <ol v-if="puzzle.kind === 'click'" class="mr-auto flex gap-1.5">
        <li v-for="(fragment, index) in puzzle.fragments" :key="index" class="sample" :class="{ selected: index < points.length }">
          <img :src="fragment" :alt="t('localCaptcha.fragment', { index: index + 1 })" draggable="false" @error="emit('imageError')" />
          <span aria-hidden="true">{{ index + 1 }}</span>
        </li>
      </ol>
      <button
        type="button" class="btn btn-ghost btn-icon -mr-1.5 shrink-0" :disabled="busy"
        :aria-label="t('localCaptcha.refresh')" :title="t('localCaptcha.refresh')" @click="emit('refresh')"
      >
        <Icon name="refresh" aria-hidden="true" />
      </button>
    </div>
    <div class="board" dir="ltr">
      <img class="pointer-events-none absolute inset-0 size-full" :src="puzzle.image" alt="" draggable="false" @error="emit('imageError')" />
      <button
        v-if="puzzle.kind === 'click'"
        type="button" class="target" :disabled="busy" :aria-label="t('localCaptcha.clickTarget')" :aria-describedby="helpID"
        @pointerdown="pointerInput" @pointermove="trackPointer" @keydown="onTargetKey" @click="selectPoint"
      >
        <span v-for="(point, index) in points" :key="index" :style="pointStyle(point)" class="marker" aria-hidden="true">{{ index + 1 }}</span>
        <span v-if="points.length < 3" class="crosshair" :style="pointStyle(cursor)" aria-hidden="true"></span>
      </button>
      <img
        v-else class="piece" :class="{ disk: puzzle.kind === 'rotate' }" :src="puzzle.piece" alt="" draggable="false"
        :style="pieceStyle" @error="emit('imageError')"
        @pointerdown="startDrag" @pointermove="drag" @pointerup="endDrag" @pointercancel="endDrag" @lostpointercapture="endDrag"
      />
    </div>
    <div v-if="puzzle.kind !== 'click'" class="track" dir="ltr" :style="{ '--ratio': value / maximum }">
      <div class="fill"></div>
      <span class="thumb" aria-hidden="true">
        <svg viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" fill="none" class="size-5">
          <path d="m6 6 6 6-6 6m7-12 6 6-6 6" />
        </svg>
      </span>
      <span v-if="!value" class="text-sm text-ink-soft" aria-hidden="true">{{ t('localCaptcha.' + puzzle.kind + 'Handle') }}</span>
      <input
        type="range" min="0" :max="maximum" step="1" :value="value" :disabled="busy"
        :aria-labelledby="promptID" :aria-describedby="helpID" :aria-valuetext="valueText"
        @pointerdown="pointerInput" @keydown="source = 'keyboard'" @input="onRange"
        @keydown.enter.prevent="confirm"
      />
    </div>
    <p :id="helpID" class="key-help text-xs text-ink-soft">
      {{ t(puzzle.kind === 'click' ? 'localCaptcha.clickHelp' : 'localCaptcha.sliderHelp') }}
    </p>
    <span v-if="puzzle.kind === 'click'" role="status" class="sr-only">{{ t('localCaptcha.clickCount', { count: points.length }) }}</span>
    <div class="mt-3 flex gap-2.5">
      <button v-if="puzzle.kind === 'click'" type="button" class="btn btn-secondary min-h-11 w-2/5" :disabled="busy || !points.length" @click="undo">
        {{ t('localCaptcha.undo') }}
      </button>
      <button type="button" class="btn btn-primary min-h-11 flex-1" :disabled="busy || !ready" @click="confirm">
        {{ t(busy ? 'localCaptcha.submitting' : 'localCaptcha.confirm') }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { LocalCaptchaInput, LocalCaptchaPoint, LocalCaptchaPuzzle, LocalCaptchaSample, LocalCaptchaSubmission } from '@/api/localCaptcha'

const props = defineProps<{ puzzle: LocalCaptchaPuzzle; busy: boolean }>()
const emit = defineEmits<{ submit: [submission: LocalCaptchaSubmission]; refresh: []; imageError: [] }>()
const { t } = useI18n()
const promptID = useId()
const helpID = useId()
const width = 360
const height = 200
const value = ref(0)
const points = ref<LocalCaptchaPoint[]>([])
const cursor = ref({ x: width / 2, y: height / 2 })
const maximum = computed(() => props.puzzle.kind === 'slide' ? width - props.puzzle.piece_size : 359)
const ready = computed(() => props.puzzle.kind === 'click' ? points.value.length === 3 : value.value !== 0)
const valueText = computed(() => props.puzzle.kind === 'slide'
  ? t('localCaptcha.position', { value: Math.round(value.value * 100 / maximum.value) })
  : t('localCaptcha.angle', { value: value.value }))

function pointStyle({ x, y }: LocalCaptchaPoint) {
  return { left: x / width * 100 + '%', top: y / height * 100 + '%' }
}
const pieceStyle = computed(() => {
  const puzzle = props.puzzle
  if (puzzle.kind === 'click') return {}
  const size = { width: puzzle.piece_size / width * 100 + '%' }
  if (puzzle.kind === 'slide') return { ...size, ...pointStyle({ x: value.value, y: puzzle.piece_y }) }
  return { ...size, transform: 'translate(-50%, -50%) rotate(' + value.value + 'deg)' }
})

let source: LocalCaptchaInput = 'unknown'
let input: LocalCaptchaInput = 'unknown'
const trace: LocalCaptchaSample[] = []
const start = performance.now()
function pointerInput(event: PointerEvent) {
  source = event.pointerType === 'touch' ? 'touch' : 'pointer'
}
function record(point: LocalCaptchaPoint) {
  if (input === 'unknown') input = source
  else if (input !== source) input = 'mixed'
  const t = Math.min(180000, Math.round(performance.now() - start))
  // Retain a bounded sample across the whole gesture, including the last adjustment.
  if (trace.length >= 64) trace.splice(0, trace.length, ...trace.filter((_, i) => i % 2 === 0))
  trace.push({ ...point, t })
}
function clamp(n: number, min: number, max: number) {
  return Math.round(Math.max(min, Math.min(max, n)))
}
function adjust(amount: number) {
  if (props.busy) return
  const next = clamp(amount, 0, maximum.value)
  if (next === value.value) return
  value.value = next
  const p = props.puzzle
  if (p.kind === 'slide') record({ x: next + Math.round(p.piece_size / 2), y: p.piece_y + Math.round(p.piece_size / 2) })
  if (p.kind === 'rotate') {
    const angle = next * Math.PI / 180
    record({ x: Math.round(width / 2 + Math.sin(angle) * p.piece_size / 2), y: Math.round(height / 2 - Math.cos(angle) * p.piece_size / 2) })
  }
}
function onRange(event: Event) { adjust((event.target as HTMLInputElement).valueAsNumber) }

let dragStart: { id: number; left: number; angle: number; amount: number; board: DOMRect } | undefined
function angleAt(event: PointerEvent, board: DOMRect) {
  return Math.atan2(event.clientY - board.top - board.height / 2, event.clientX - board.left - board.width / 2) * 180 / Math.PI
}
function startDrag(event: PointerEvent) {
  if (props.busy || dragStart || event.button !== 0) return
  const piece = event.currentTarget as HTMLImageElement
  const board = piece.parentElement!.getBoundingClientRect()
  if (!board.width) return
  pointerInput(event)
  piece.setPointerCapture(event.pointerId)
  dragStart = { id: event.pointerId, left: event.clientX, angle: angleAt(event, board), amount: value.value, board }
}
function drag(event: PointerEvent) {
  if (dragStart?.id !== event.pointerId) return
  const { left, angle, amount, board } = dragStart
  if (props.puzzle.kind === 'slide') adjust(amount + (event.clientX - left) * width / board.width)
  else adjust((Math.round(amount + angleAt(event, board) - angle) + 360) % 360)
}
function endDrag(event: PointerEvent) {
  if (dragStart?.id === event.pointerId) dragStart = undefined
}

function boardPoint(event: MouseEvent) {
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  if (!rect.width || !rect.height || event.clientX < rect.left || event.clientX > rect.right
    || event.clientY < rect.top || event.clientY > rect.bottom) return
  return {
    x: clamp((event.clientX - rect.left) * width / rect.width, 1, width - 1),
    y: clamp((event.clientY - rect.top) * height / rect.height, 1, height - 1)
  }
}
function trackPointer(event: PointerEvent) {
  if (props.busy || points.value.length >= 3 || event.isPrimary === false) return
  const last = trace[trace.length - 1]
  if (last && performance.now() - start - last.t < 50) return
  const point = boardPoint(event)
  if (!point) return
  pointerInput(event)
  record(point)
}
function selectPoint(event: MouseEvent) {
  if (props.busy || points.value.length >= 3) return
  if (event.detail === 0) {
    source = 'keyboard'
  } else {
    const point = boardPoint(event)
    if (!point) return
    cursor.value = point
  }
  points.value.push({ ...cursor.value })
  record(cursor.value)
}
function undo() {
  if (!props.busy) points.value.pop()
}
function onTargetKey(event: KeyboardEvent) {
  if (event.key === 'Backspace') {
    event.preventDefault()
    return undo()
  }
  const step = event.shiftKey ? 1 : 8
  const moves: Record<string, [number, number]> = { ArrowRight: [step, 0], ArrowLeft: [-step, 0], ArrowDown: [0, step], ArrowUp: [0, -step] }
  const move = moves[event.key]
  if (!move) return
  event.preventDefault()
  source = 'keyboard'
  cursor.value = { x: clamp(cursor.value.x + move[0], 1, width - 1), y: clamp(cursor.value.y + move[1], 1, height - 1) }
  record(cursor.value)
}
function confirm() {
  if (!ready.value || props.busy) return
  const answer = props.puzzle.kind === 'click' ? { points: [...points.value] }
    : props.puzzle.kind === 'slide' ? { x: value.value } : { angle: value.value }
  emit('submit', { answer, input, trace: [...trace] })
}
</script>

<style scoped>
.sample {
  @apply relative rounded-md border border-rule-strong;
  width: clamp(32px, 12cqw, 44px);
}
.sample img { @apply aspect-square w-full rounded-[5px]; }
.sample span {
  @apply absolute -bottom-0.5 -right-0.5 grid size-4 place-items-center rounded-full border border-surface bg-ink text-[10px] font-semibold text-surface;
}
.sample.selected { box-shadow: 0 0 0 2px rgb(var(--signal)); }
.sample.selected span { @apply bg-signal text-signal-ink; }
.board {
  @apply relative w-full select-none overflow-hidden rounded-lg bg-paper-inset;
  aspect-ratio: 360 / 200;
}
.piece {
  @apply absolute cursor-grab touch-none active:cursor-grabbing;
  filter: drop-shadow(0 2px 3px rgb(0 0 0 / 0.4));
}
.disk {
  @apply left-1/2 top-1/2 rounded-full;
  box-shadow: 0 0 0 1px rgb(255 255 255 / 0.6);
  filter: none;
}
.target { @apply absolute inset-0 size-full cursor-crosshair touch-manipulation; }
.board:has(.target:focus-visible), .track:has(input:focus-visible) {
  outline: 2px solid rgb(var(--signal));
  outline-offset: 3px;
}
.marker, .crosshair {
  @apply pointer-events-none absolute grid size-6 -translate-x-1/2 -translate-y-1/2 place-items-center rounded-full border-2 border-white;
  box-shadow: 0 1px 5px rgb(0 0 0 / 0.65);
}
.marker { @apply bg-signal text-xs font-bold text-signal-ink; }
.crosshair { display: none; background: rgb(0 0 0 / 0.15); }
.target:focus-visible .crosshair { display: grid; }
.crosshair::after, .crosshair::before {
  @apply absolute h-0.5 w-3 bg-white;
  content: '';
  box-shadow: 0 0 2px #111;
}
.crosshair::before { transform: rotate(90deg); }
.track {
  @apply relative mt-3 flex h-12 items-center justify-center overflow-hidden rounded-lg bg-paper-inset;
  --handle: 44px;
  --travel: calc((100% - var(--handle)) * var(--ratio));
  box-shadow: inset 0 0 0 1px rgb(var(--rule));
}
.thumb {
  @apply absolute grid h-11 place-items-center rounded-md bg-signal text-signal-ink shadow-sm;
  left: var(--travel);
  width: var(--handle);
}
.fill {
  @apply absolute inset-y-0 left-0 bg-signal/15;
  width: calc(var(--travel) + var(--handle) / 2);
}
.track input { @apply absolute inset-0 m-0 size-full cursor-grab touch-pan-y appearance-none opacity-0 active:cursor-grabbing; }
.track input::-webkit-slider-thumb { width: var(--handle); height: var(--handle); appearance: none; }
.track input::-moz-range-thumb { width: var(--handle); height: var(--handle); border: none; }
.key-help { display: none; }
.board:has(.target:focus-visible) ~ .key-help, .track:has(input:focus-visible) ~ .key-help {
  @apply mt-2.5 block;
}
@media (forced-colors: active) {
  .track input { opacity: 1; appearance: auto; }
  .track input::-webkit-slider-thumb { appearance: auto; }
  .thumb, .fill { display: none; }
}
</style>
