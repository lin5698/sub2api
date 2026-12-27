<template>
  <div v-if="points?.length && point" class="mx-auto max-w-md space-y-3 p-4">
    <div class="flex flex-wrap justify-between gap-2 text-xs text-ink-soft">
      <span class="inline-flex items-center gap-1.5"><span class="h-2 w-2 border-2 border-ink" />{{ t('verificationRecords.replay.start') }}</span>
      <span class="inline-flex items-center gap-1.5"><span class="h-2.5 w-2.5 rounded-full bg-signal" />{{ t('verificationRecords.replay.current') }}</span>
    </div>
    <svg viewBox="0 0 360 200" class="w-full overflow-visible border border-rule bg-paper-inset"
      role="img" :aria-label="t('verificationRecords.replay.chart', { count: points.length })">
      <g class="text-ink-faint" opacity="0.24" stroke="currentColor" stroke-width="0.5">
        <path v-for="n in 8" :key="'x' + n" :d="'M' + (n * 40) + ' 0v200'" />
        <path v-for="n in 4" :key="'y' + n" :d="'M0 ' + (n * 40) + 'h360'" />
      </g>
      <polyline :points="line" fill="none" class="text-signal" stroke="currentColor" stroke-width="2" stroke-linejoin="round" />
      <circle v-for="(sample, i) in visible" :key="i" :cx="sample.x" :cy="sample.y" r="1.7" class="fill-current text-signal" />
      <rect :x="points[0].x - 3" :y="points[0].y - 3" width="6" height="6" class="fill-current text-ink" />
      <circle :cx="point.x" :cy="point.y" r="8" class="fill-current text-signal" opacity="0.22" />
      <circle :cx="point.x" :cy="point.y" r="4" class="fill-current text-signal" stroke="rgb(var(--surface))" stroke-width="1.5" />
    </svg>
    <div v-if="points.length > 1" class="flex items-center gap-3">
      <button type="button" class="btn btn-secondary min-w-20" @click="toggle">
        <Icon v-if="!playing" name="play" size="sm" aria-hidden="true" />
        {{ t(playing ? 'verificationRecords.replay.pause' : 'verificationRecords.replay.play') }}
      </button>
      <input type="range" min="0" :max="points.length - 1" step="1" :value="index" class="h-9 min-w-0 flex-1 accent-signal"
        :aria-label="t('verificationRecords.replay.position')" :aria-valuetext="progress" @input="seek" />
    </div>
    <div class="flex flex-wrap justify-between gap-1 text-xs tabular-nums text-ink-soft">
      <span>{{ progress }}</span>
      <span class="font-read">{{ point.t }} ms · ({{ point.x }}, {{ point.y }})</span>
    </div>
  </div>
  <p v-else class="p-8 text-center text-ink-soft">{{ t('verificationRecords.replay.empty') }}</p>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { LocalCaptchaSample } from '@/api/localCaptcha'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ points?: LocalCaptchaSample[] }>()
const { t } = useI18n()
// Show the whole trace at rest. Replay starts only on request, at the recorded intervals.
const index = ref((props.points?.length ?? 0) - 1)
const playing = ref(false)
const point = computed(() => props.points?.[index.value])
const visible = computed(() => props.points?.slice(0, index.value + 1) ?? [])
const line = computed(() => visible.value.map(({ x, y }) => x + ',' + y).join(' '))
const progress = computed(() => t('verificationRecords.replay.progress', { index: index.value + 1, total: props.points?.length }))
let timer: ReturnType<typeof setTimeout> | undefined

function pause() {
  clearTimeout(timer)
  playing.value = false
}
function seek(event: Event) {
  pause()
  index.value = (event.target as HTMLInputElement).valueAsNumber
}
function nextSample() {
  const next = props.points?.[index.value + 1]
  if (!point.value || !next) return pause()
  timer = setTimeout(() => {
    index.value++
    nextSample()
  }, next.t - point.value.t)
}
function toggle() {
  if (playing.value) return pause()
  if (index.value === (props.points?.length ?? 0) - 1) index.value = 0
  playing.value = true
  nextSample()
}

onUnmounted(pause)
</script>
