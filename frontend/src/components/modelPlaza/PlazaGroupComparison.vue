<template>
  <div class="comparison space-y-3 text-ink">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="min-w-0 text-xl font-semibold tracking-tight [overflow-wrap:anywhere]">
        {{ groups[0].models[0].name }} <span class="ml-1 text-sm font-medium text-ink-soft">{{ t('modelPlaza.compare.title') }}</span>
      </h2>
      <nav v-if="groups.length > visible" class="flex items-center gap-2 text-sm text-ink-soft" :aria-label="t('modelPlaza.compare.title')">
        <button type="button" :aria-label="t('modelPlaza.compare.previous')" :disabled="start === 0" @click="move(-1)">
          <Icon name="chevronLeft" size="sm" />
        </button>
        <span aria-live="polite" class="tabular-nums">{{ start + 1 }}<template v-if="visible > 1">–{{ start + visible }}</template> / {{ groups.length }}</span>
        <button type="button" :aria-label="t('modelPlaza.compare.next')" :disabled="start + visible >= groups.length" @click="move(1)">
          <Icon name="chevronRight" size="sm" />
        </button>
      </nav>
    </div>
    <div v-if="auth.isAuthenticated && errors.length" role="alert" class="flex flex-wrap items-center justify-between gap-2 text-sm text-ink-soft">
      <span>{{ errors.join(' · ') }}</span>
      <button type="button" class="font-semibold text-signal" @click="$emit('retry')">{{ t('modelPlaza.retry') }}</button>
    </div>
    <div ref="track" class="track" @scroll.passive="measure">
      <PlazaComparisonCard
        v-for="group in groups" :key="group.id" :group="group" :comparison="comparison"
        :hour="hour" @inspect="hour = $event"
      />
    </div>
    <details v-if="auth.isAuthenticated && comparison.access === 'ready' && comparison.estimates === 'ready'" class="text-xs leading-relaxed text-ink-soft">
      <summary tabindex="0" class="w-fit cursor-pointer font-medium">{{ t('modelPlaza.compare.method') }}</summary>
      <p class="mt-1">{{ t('modelPlaza.compare.methodNote') }}</p>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useResizeObserver } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import type { ModelPlazaGroup, PlazaComparison } from '@/api/modelPlaza'
import { useAuthStore } from '@/stores/auth'
import Icon from '@/components/icons/Icon.vue'
import PlazaComparisonCard from './PlazaComparisonCard.vue'

const props = defineProps<{ groups: ModelPlazaGroup[]; comparison: PlazaComparison }>()
defineEmits<{ retry: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const errors = computed(() => (['access', 'monitor', 'estimates'] as const)
  .filter(key => props.comparison[key] === 'error')
  .map(key => t('modelPlaza.compare.' + key + 'Failed')))
const hour = ref<string | null>(null)
const track = ref<HTMLElement>()
const start = ref(0)
const visible = ref(1)

function measure() {
  const el = track.value
  if (!el?.clientWidth) return
  visible.value = Number(getComputedStyle(el).getPropertyValue('--columns')) || 1
  const max = props.groups.length - visible.value
  start.value = max > 0 && el.scrollWidth > el.clientWidth
    ? Math.max(0, Math.min(max, Math.round(el.scrollLeft * max / (el.scrollWidth - el.clientWidth))))
    : 0
}
function move(step: number) {
  const el = track.value
  if (!el) return
  const max = props.groups.length - visible.value
  el.scrollTo({ left: (start.value + step) * (el.scrollWidth - el.clientWidth) / max })
}
useResizeObserver(track, measure)
watch(() => props.groups, () => {
  hour.value = null
  if (track.value) track.value.scrollLeft = 0
  measure()
}, { flush: 'post' })
</script>

<style scoped>
.comparison { container-type: inline-size; }
nav button { @apply flex h-9 w-9 items-center justify-center rounded-lg border border-rule enabled:hover:bg-paper-inset disabled:opacity-40; }
.track {
  --columns: 1;
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: 100%;
  gap: 14px;
  overflow-x: auto;
  overscroll-behavior-x: contain;
  scroll-snap-type: x mandatory;
  scrollbar-width: none;
}
.track::-webkit-scrollbar { display: none; }
@container (min-width: 676px) {
  .track:has(> :nth-child(2)) { --columns: 2; grid-auto-columns: calc((100% - 14px) / 2); }
}
@media (prefers-reduced-motion: no-preference) { .track { scroll-behavior: smooth; } }
@media (pointer: coarse) { nav button { @apply h-11 w-11; } }
</style>
