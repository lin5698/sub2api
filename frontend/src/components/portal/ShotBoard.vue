<template>
  <section ref="board" class="work" :aria-label="t('portal.board')">
    <VueFlow
      :key="project.id"
      v-model:nodes="nodes"
      :edges="edges"
      :default-viewport="storedViewport"
      :nodes-draggable="!locked"
      :nodes-connectable="false"
      :nodes-focusable="false"
      :edges-focusable="false"
      :elements-selectable="false"
      :delete-key-code="null"
      :selection-key-code="null"
      :pan-activation-key-code="null"
      :zoom-on-double-click="false"
      :min-zoom="0.025"
      :max-zoom="2"
      :only-render-visible-elements="nodes.length > 40"
      attribution-position="top-right"
      @init="initialize"
      @node-click="emit('select', $event.node.id)"
      @node-drag-start="emit('select', $event.node.id)"
      @node-drag-stop="finishDrag"
      @move="updateViewport($event.viewport, !!$event.event)"
      @viewport-change-end="flushViewport"
    >
      <Background :gap="20" color="rgb(var(--ink) / 0.18)" />
      <template #node-shot="{ id }">
        <button
          v-if="cards[id]"
          type="button"
          class="shot-card"
          :aria-pressed="selectedId === id"
          :aria-description="t('portal.boardKeys')"
          @keydown="onKeydown($event, cards[id].shot)"
          @focus="revealIfHidden($event, id)"
        >
          <span class="flex items-center justify-between px-3 text-xs tabular-nums">
            <strong>{{ t('portal.shot') }} {{ cards[id].number }}</strong>
            <span class="flex items-center gap-1 text-ink-soft">
              <Icon v-if="cards[id].shot.run?.failure" name="exclamationCircle" class="text-danger-600" :aria-label="t('portal.resultError')" size="sm" />
              <Icon v-else-if="cards[id].shot.run?.pending" name="clock" :aria-label="t('portal.loading')" size="sm" />
              {{ cards[id].shot.duration }} s
            </span>
          </span>
          <span class="relative grid min-h-0 place-items-center overflow-hidden bg-paper-inset">
            <img
              v-if="cards[id].image"
              :src="cards[id].image"
              alt=""
              loading="lazy"
              decoding="async"
              referrerpolicy="no-referrer"
              draggable="false"
              class="absolute inset-0 h-full w-full object-contain"
            />
            <video
              v-else-if="videoResults?.[id]?.url"
              :src="videoResults[id].url"
              muted playsinline preload="metadata"
              class="pointer-events-none absolute inset-0 h-full w-full object-contain"
            />
            <span v-else class="placeholder" aria-hidden="true">{{ cards[id].number }}</span>
            <span v-if="cards[id].label" class="tag left-2">{{ t(cards[id].label) }}</span>
            <span v-if="videoResults?.[id]" class="tag right-2" :title="videoTitle(videoResults[id].state)">
              <Icon :name="videoResults[id].url ? 'play' : videoResults[id].state === 'waiting' ? 'clock' : 'exclamationCircle'" size="xs" />
              {{ videoResults[id].state === 'waiting' ? t('mediaCanvas.waiting') : t('mediaCanvas.video') }}
            </span>
          </span>
          <span class="self-center truncate px-3 text-sm" :class="{ 'text-ink-soft': !cards[id].shot.prompt }">
            {{ cards[id].shot.prompt || t('portal.prompt') }}
          </span>
        </button>
        <Handle type="target" :position="Position.Left" />
        <Handle type="source" :position="Position.Right" />
      </template>
    </VueFlow>
    <div class="board-tools" role="group" :aria-label="t('portal.board')">
      <button type="button" :aria-label="t('mediaCanvas.zoomOut')" @click="flow?.zoomOut()">−</button>
      <span class="min-w-10 text-center text-xs tabular-nums text-ink-soft">{{ Math.round((flow?.viewport?.value ?? movingViewport ?? storedViewport).zoom * 100) }}%</span>
      <button type="button" :aria-label="t('mediaCanvas.zoomIn')" @click="flow?.zoomIn()">+</button>
      <button type="button" :aria-label="t('mediaCanvas.fit')" :title="t('mediaCanvas.fit')" @click="fit">
        <svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true">
          <path d="M4 9V4h5m6 0h5v5m0 6v5h-5m-6 0H4v-5" />
        </svg>
        <span>{{ t('mediaCanvas.fit') }}</span>
      </button>
      <button type="button" :aria-label="t('portal.locateShot')" :title="t('portal.locateShot')" @click="locate(selectedId)">
        <svg viewBox="0 0 24 24" class="h-4 w-4" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" aria-hidden="true">
          <circle cx="12" cy="12" r="7.5"/><circle cx="12" cy="12" r="2"/><path d="M12 2v3m0 14v3M2 12h3m14 0h3"/>
        </svg>
        <span>{{ t('portal.locateShot') }}</span>
      </button>
      <button type="button" class="add" :disabled="locked" :aria-label="t('portal.add')" :title="t('portal.add')" @click="emit('add')">
        <Icon name="plus" size="sm" /><span>{{ t('portal.add') }}</span>
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Background, Handle, MarkerType, Position, VueFlow, type Edge, type Node, type NodeDragEvent, type Viewport, type VueFlowInstance } from '@xyflow/vue'
import '@xyflow/vue/style.css'
import Icon from '@/components/icons/Icon.vue'
import type { Project, Shot } from './projects'
import { shotReferences, shotSize } from './shotLayout'

const props = defineProps<{
  project: Project
  selectedId: string
  locked: boolean
  videoResults?: Record<string, { url?: string; state: string }>
}>()
const emit = defineEmits<{
  select: [id: string]
  move: [id: string, x: number, y: number]
  viewport: [viewport: Viewport]
  add: []
}>()
const { t } = useI18n()
const board = ref<HTMLElement>()
const flow = shallowRef<VueFlowInstance>()
const nodes = shallowRef<Node[]>([])
const { width, height } = shotSize

// Only Vue Flow owns intermediate drag positions. The project gets a single
// change per completed gesture and can replace these positions on undo/redo.
watch(() => props.project.shots.map(({ localId, x, y }) => ({ id: localId, position: { x, y } })), positions => {
  const previous = new Map(nodes.value.map(node => [node.id, node]))
  nodes.value = positions.map(({ id, position }): Node => {
    const existing = previous.get(id)
    if (existing && existing.position.x === position.x && existing.position.y === position.y) return existing
    // Fixed dimensions and port positions let Vue Flow cull offscreen shots and
    // fit a whole project without mounting every image first.
    return {
      id, position, type: 'shot', data: {}, width, height, measured: { width, height },
      handles: [
        { type: 'target', position: Position.Left, x: -3, y: height / 2 - 3, width: 6, height: 6 },
        { type: 'source', position: Position.Right, x: width - 3, y: height / 2 - 3, width: 6, height: 6 }
      ]
    }
  })
}, { immediate: true })

const edges = computed<Edge[]>(() => shotReferences(props.project.shots).map(({ source, target }) => ({
  id: source + ':' + target, source, target,
  style: { stroke: 'rgb(var(--signal))', strokeWidth: 2 },
  markerEnd: { type: MarkerType.ArrowClosed, color: 'rgb(var(--signal))' }
})))

const cards = computed(() => Object.fromEntries(props.project.shots.map((shot, i) => {
  const reference = shot.reference_images[0]
  const cover = shot.coverIndex == null ? undefined : shot.outputs?.[shot.coverIndex]
  const result = cover || shot.outputs?.[shot.previewIndex ?? 0] || shot.outputs?.[0]
  const image = result || (reference?.data ? 'data:' + reference.mime_type + ';base64,' + reference.data : '')
  const label = cover ? 'portal.coverLabel' : result ? 'portal.outputs' : image ? 'portal.referenceLabel' : ''
  return [shot.localId, { shot, number: String(i + 1).padStart(2, '0'), image, label }]
})))

function videoTitle(state: string) {
  return t(state === 'done' ? 'mediaCanvas.video' : 'mediaCanvas.' + state)
}

function finishDrag({ node }: NodeDragEvent) {
  const shot = cards.value[node.id]?.shot
  const { x, y } = node.position
  if (shot && !props.locked && (shot.x !== x || shot.y !== y)) emit('move', node.id, x, y)
}

function onKeydown(event: KeyboardEvent, shot: Shot) {
  if (props.locked || event.altKey || event.ctrlKey || event.metaKey) return
  const step = event.shiftKey ? 40 : 8
  let { x, y } = shot
  switch (event.key) {
    case 'ArrowLeft': x -= step; break
    case 'ArrowRight': x += step; break
    case 'ArrowUp': y -= step; break
    case 'ArrowDown': y += step; break
    default: return
  }
  event.preventDefault()
  event.stopPropagation()
  if (props.selectedId !== shot.localId) emit('select', shot.localId)
  emit('move', shot.localId, x, y)
}

const storedViewport = computed(() => {
  const { x, y, zoom } = props.project
  return { x, y, zoom }
})
const movingViewport = shallowRef<Viewport>()
watch(() => props.project.id, () => { movingViewport.value = undefined })
function updateViewport(viewport: Viewport, gesture: boolean) {
  // Vue Flow delays its end event. Report button changes and the first frame
  // immediately, then keep the rest of a continuous gesture out of the project watch.
  const previous = storedViewport.value
  const changed = viewport.x !== previous.x || viewport.y !== previous.y || viewport.zoom !== previous.zoom
  const continuing = gesture && movingViewport.value !== undefined
  movingViewport.value = gesture && changed ? viewport : undefined
  if (changed && !continuing) emit('viewport', viewport)
}
function flushViewport() {
  if (movingViewport.value) updateViewport(movingViewport.value, false)
}
onBeforeUnmount(flushViewport)

function fit() {
  void flow.value?.fitView({ maxZoom: 1, padding: { x: '20px', top: '20px', bottom: '76px' } })
}
async function initialize(instance: VueFlowInstance) {
  flow.value = instance
  await nextTick()
  const area = board.value
  const selected = cards.value[props.selectedId]?.shot
  if (!area?.clientWidth || area.clientWidth > 470 || !selected || flow.value !== instance) return
  // A desktop viewport can put the selected shot outside a phone's visible area.
  const { x, y, zoom } = storedViewport.value
  const left = x + selected.x * zoom
  const top = y + selected.y * zoom
  if (left < 0 || top < 0 || left + width * zoom > area.clientWidth || top + height * zoom > area.clientHeight - 60) {
    locate(selected.localId)
  }
}
function locate(id: string) {
  const shot = cards.value[id]?.shot
  if (!shot || !board.value) return
  const zoom = Math.max(0.025, Math.min(1, (board.value.clientWidth - 36) / width, (board.value.clientHeight - 92) / height))
  void flow.value?.setCenter(shot.x + width / 2, shot.y + height / 2 + 28 / zoom, { zoom })
}
function revealIfHidden(event: FocusEvent, id: string) {
  const card = event.currentTarget as HTMLElement
  if (!board.value || !card.matches(':focus-visible')) return
  const area = board.value.getBoundingClientRect()
  const rect = card.getBoundingClientRect()
  if (rect.left < area.left || rect.top < area.top || rect.right > area.right || rect.bottom > area.bottom - 64) locate(id)
}

defineExpose({ locate, fit, flushViewport })
</script>

<style scoped>
.work {
  @apply relative min-w-0 overflow-hidden rounded-xl border border-rule bg-paper-inset;
  container-type: inline-size;
  height: clamp(450px, 55dvh, 590px);
  --xy-background-color: transparent;
  --xy-handle-background-color: rgb(var(--signal));
  --xy-handle-border-color: rgb(var(--surface));
}
.shot-card {
  @apply grid h-full w-full overflow-hidden rounded-xl border border-rule-strong bg-surface text-left text-ink shadow-sm;
  grid-template-rows: 36px minmax(0, 1fr) 40px;
  cursor: inherit;
}
.shot-card[aria-pressed='true'] {
  border-color: rgb(var(--signal));
  box-shadow: 0 0 0 2px rgb(var(--signal) / 0.3), 0 6px 16px rgb(var(--ink) / 0.08);
}
.shot-card:focus-visible, .board-tools button:focus-visible {
  outline: 2px solid rgb(var(--signal));
  outline-offset: 3px;
}
.placeholder {
  @apply grid h-full w-full place-items-center text-5xl font-light tabular-nums;
  color: rgb(var(--signal) / 0.74);
  background: linear-gradient(135deg, rgb(var(--signal) / 0.13), rgb(var(--signal) / 0.02));
}
.tag {
  @apply absolute bottom-2 inline-flex items-center gap-1 rounded bg-black/70 px-1.5 py-0.5 text-xs text-white;
}
.board-tools {
  @apply absolute bottom-3 left-3 z-10 flex items-center gap-1 rounded-xl border border-rule bg-surface p-1 text-sm text-ink shadow-sm;
}
.board-tools button {
  @apply inline-flex h-9 min-w-9 shrink-0 items-center justify-center gap-1 rounded-lg px-2 hover:bg-paper-inset disabled:opacity-40;
}
.board-tools .add {
  @apply bg-signal text-on-signal hover:bg-signal hover:opacity-90;
}
@container (max-width: 470px) {
  .board-tools button span { display: none; }
}
@container (max-width: 277px) {
  .board-tools { left: 6px; gap: 0; }
  .board-tools button { min-width: 32px; }
}
@media (max-width: 767px) {
  .work { height: clamp(246px, 40dvh, 380px); }
}
</style>
