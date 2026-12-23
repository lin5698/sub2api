<template>
  <section class="min-w-0 space-y-2" :aria-label="t('portal.story')">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
      <strong>{{ t('portal.story') }}</strong>
      <span class="mr-auto text-xs tabular-nums text-ink-soft">{{ t('portal.confirmedCount', { count: confirmed.length, total: project.shots.length }) }}</span>
      <button type="button" class="timeline-action" :title="t('portal.coverOnly')" :disabled="!confirmed.length" @click="play">
        <Icon name="play" size="xs" />{{ t('portal.play') }}
      </button>
      <button type="button" class="timeline-action" :title="t('portal.exportNote')" :disabled="!confirmed.length" @click="exportShots">
        <Icon name="download" size="xs" />{{ t('portal.export') }}
      </button>
    </div>
    <div class="flex min-w-0 items-center gap-2">
      <button class="move" :aria-label="t('portal.up')" :title="t('portal.up')" :disabled="locked || selected === 0" @click="emit('move', selected, selected - 1)"><Icon name="chevronLeft" size="sm" /></button>
      <div ref="strip" class="flex flex-1 items-stretch gap-2 overflow-x-auto p-1">
        <button v-for="(s,i) in project.shots" :key="s.localId" class="clip" :aria-pressed="i === selected" :title="s.prompt"
          :draggable="!locked" @dragstart="dragFrom = i" @dragend="dragFrom = undefined" @dragover.prevent @drop.prevent="drop(i)" @click="emit('select', s.localId)">
          <img v-if="cover(s)" :src="cover(s)" referrerpolicy="no-referrer" class="h-12 w-14 rounded object-cover" loading="lazy" alt="" draggable="false" />
          <span v-else class="grid h-12 w-14 place-items-center rounded bg-paper-inset text-ink-soft" :title="t('portal.noCover')"><Icon name="grid" size="sm" /></span>
          <span class="pr-1 text-left text-xs tabular-nums"><strong class="block">{{ String(i+1).padStart(2, '0') }}</strong>{{ s.duration }} s</span>
        </button>
        <button v-if="showAdd" type="button" class="clip justify-center text-signal" :disabled="locked" @click="emit('add')"><Icon name="plus" size="sm" />{{ t('portal.add') }}</button>
      </div>
      <button class="move" :aria-label="t('portal.down')" :title="t('portal.down')" :disabled="locked || selected === project.shots.length - 1" @click="emit('move', selected, selected + 1)"><Icon name="chevronRight" size="sm" /></button>
    </div>
    <BaseDialog :show="playing >= 0" :title="project.title + ' · ' + (playing + 1) + ' / ' + confirmed.length" width="extra-wide" @close="stop">
      <template v-if="confirmed[playing]">
        <img :src="confirmed[playing].picture" referrerpolicy="no-referrer" class="max-h-[65dvh] w-full object-contain" :alt="confirmed[playing].prompt" />
        <p class="mt-3 break-words text-center">{{ confirmed[playing].prompt }}</p>
      </template>
    </BaseDialog>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { saveBlob } from '@/api/batchImage'
import { cover, storyboard } from './canvasExport'
import type { Project } from './projects'

const props = defineProps<{ project: Project; selected: number; locked: boolean; showAdd: boolean }>()
const emit = defineEmits<{ select: [id: string]; move: [from: number, to: number]; add: [] }>()
const { t } = useI18n()
const dragFrom = ref<number>()
const strip = ref<HTMLElement>()
const playing = ref(-1)
const confirmed = computed(() => storyboard(props.project))
let timer: ReturnType<typeof setTimeout>
function stop() {
  clearTimeout(timer)
  playing.value = -1
}
function play() {
  stop()
  function advance() {
    playing.value++
    const frame = confirmed.value[playing.value]
    if (!frame) stop()
    else timer = setTimeout(advance, frame.duration * 1000)
  }
  advance()
}
function drop(to: number) {
  if (!props.locked && dragFrom.value != null && dragFrom.value !== to) emit('move', dragFrom.value, to)
  dragFrom.value = undefined
}
function exportShots() {
  const shots = confirmed.value.map(({ number, prompt, duration, candidate }) => ({ number, prompt, duration, candidate }))
  saveBlob(new Blob([JSON.stringify({ title: props.project.title, shots }, null, 2)], { type: 'application/json' }), props.project.title + '.json')
}
watch(() => props.selected, i => {
  const el = strip.value?.children[i] as HTMLElement | undefined
  const parent = strip.value
  if (!el || !parent) return
  const item = el.getBoundingClientRect()
  const bounds = parent.getBoundingClientRect()
  if (item.left < bounds.left || item.right > bounds.right) parent.scrollLeft += item.left - bounds.left - 4
}, { flush: 'post' })
watch(() => props.project.id, stop)
onBeforeUnmount(stop)
</script>
<style scoped>
.clip { @apply flex shrink-0 items-center gap-2 rounded-lg border border-rule bg-surface p-1 text-sm; min-width: 6rem; }
.clip[aria-pressed='true'] { @apply border-signal ring-1 ring-signal; }
.timeline-action { @apply inline-flex items-center gap-1 py-1 text-signal disabled:cursor-not-allowed disabled:text-ink-faint; }
.move { @apply grid h-10 w-7 shrink-0 place-items-center rounded-md text-ink hover:bg-paper-inset disabled:opacity-30; }
</style>
