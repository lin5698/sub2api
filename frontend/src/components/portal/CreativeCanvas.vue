<template>
  <section class="studio mb-6 min-w-0 space-y-3" :aria-label="t('portal.canvas')">
    <header class="flex flex-wrap items-center gap-2">
      <h1 class="mr-1 text-xl font-semibold">{{ t('portal.canvas') }}</h1>
      <span class="save-status min-w-0 flex-1 text-xs text-ink-soft lg:order-3" role="status" :class="{ 'text-danger-600': storageError }">
        {{ status === 'idle' ? t('portal.autoSave') : t('portal.' + status) }}
      </span>
      <div class="project-chooser flex min-w-0 gap-2 lg:order-2">
        <input v-model="project.title" :disabled="opening" class="input min-w-0 flex-1" maxlength="120" :aria-label="t('portal.project')" />
        <select :disabled="switchLocked" class="input min-w-0 flex-1" :aria-label="t('portal.select')" :value="project.id" @change="open(($event.target as HTMLSelectElement).value)">
          <option v-if="!projects.some(p => p.id === project.id)" :value="project.id">{{ t('portal.newProject') }}</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.title || t('portal.untitled') }}</option>
        </select>
      </div>
      <div class="project-actions ml-auto flex flex-wrap items-center gap-1 lg:order-4">
        <button type="button" class="btn btn-secondary btn-sm" :aria-label="t('portal.save')" :title="t('portal.save')" :disabled="opening || status === 'saving'" @click="save"><Icon name="check" size="xs" /><span>{{ t('portal.save') }}</span></button>
        <button type="button" class="btn btn-ghost btn-sm" :aria-label="t('portal.newProject')" :title="t('portal.newProject')" :disabled="switchLocked" @click="open()"><Icon name="plus" size="xs" /><span>{{ t('portal.newProject') }}</span></button>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="opening || exporting" :aria-label="t('portal.backup')" :title="t('portal.backup')" @click="backupOpen = true"><Icon name="download" size="sm" /><span v-if="storageError">{{ t('portal.backup') }}</span></button>
      </div>
    </header>
    <nav class="flex min-w-0 items-center gap-1 border-b border-rule" :aria-label="t('portal.create')">
      <button v-for="tab in tabs" :key="tab" type="button" class="tab" :aria-pressed="mode === tab" @click="mode = tab">
        {{ t('portal.' + tab) }}<span v-if="tab === 'gallery' && resultCount" class="ml-1 text-xs tabular-nums">{{ resultCount }}</span>
      </button>
      <div class="ml-auto flex gap-1">
        <button type="button" class="history-button" :disabled="!canUndo || historyLocked" :aria-label="t('portal.undo')" :title="t('portal.undo')" @click="undo">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 5 4 10l5 5M4 10h10a6 6 0 0 1 6 6v3" /></svg><span>{{ t('portal.undo') }}</span>
        </button>
        <button type="button" class="history-button" :disabled="!canRedo || historyLocked" :aria-label="t('portal.redo')" :title="t('portal.redo')" @click="redo">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5 5 5-5 5m5-5H10a6 6 0 0 0-6 6v3" /></svg><span>{{ t('portal.redo') }}</span>
        </button>
      </div>
    </nav>
    <div v-if="mode === 'gallery'" class="grid grid-cols-2 gap-3 sm:grid-cols-3 2xl:grid-cols-4">
      <p v-if="!resultCount" class="col-span-full py-12 text-center text-ink-soft">{{ t('portal.noResults') }}</p>
      <VideoResult v-for="[id, job] in videos" :key="id" class="col-span-2 sm:col-span-1" :job="job" :busy="media.busy(job.source)" :linked="hasShot(job.source)"
        @stop="media.stop(id)" @resume="resume(id)" @view="inspectVideo(id)" @locate="showVideo(job.source)" />
      <figure v-for="{url, source, index, n} in artwork" :key="source.localId + '-' + n" class="min-w-0 rounded-xl border border-rule bg-surface p-2">
        <button class="relative w-full" @click="inspect(url, source.outputPrompts?.[n])">
          <img :src="url" referrerpolicy="no-referrer" :alt="source.outputPrompts?.[n] || t('portal.outputs')" class="aspect-square w-full rounded-lg bg-paper-inset object-contain" loading="lazy" decoding="async" />
          <span v-if="source.coverIndex === n" class="absolute bottom-2 left-2 rounded bg-black/70 px-2 py-1 text-xs text-white">{{ t('portal.coverLabel') }}</span>
        </button>
        <figcaption class="mt-2 flex flex-wrap gap-2 text-sm text-signal">
          <button v-if="index >= 0" @click="showImage(source, n)">{{ t('portal.shot') }} {{ index + 1 }} · {{ n + 1 }} ↗</button>
          <span v-else class="text-ink-soft">{{ t('portal.recovered') }}</span>
          <button v-if="limit || video" :disabled="locked" @click="add(url, '', source.localId)">{{ t('portal.nextRef') }}</button>
          <a :href="url" :download="'shot-' + (index + 1) + '-' + (n + 1)" target="_blank" rel="noreferrer">{{ t('portal.download') }}</a>
        </figcaption>
      </figure>
    </div>
    <div v-else class="studio-grid grid min-w-0 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_340px] 2xl:grid-cols-[minmax(0,1fr)_372px]">
      <div class="min-w-0 space-y-3">
        <ShotBoard v-if="mode === 'board'" ref="board" :project="project" :selected-id="shot.localId" :locked="locked" :video-results="videoResults"
          @select="focus($event, false)" @move="moveShot" @viewport="moveViewport" @add="add()" />
        <section v-else class="preview flex min-w-0 flex-col items-center justify-center gap-3 rounded-xl border border-rule bg-paper-inset p-4" @dragover.prevent @drop.prevent="dropImages">
          <template v-if="video && shotVideos.length">
            <VideoResult v-for="[id, job] of shotVideos" :key="id" class="w-full max-w-2xl" :job="job" :busy="media.busy(job.source)"
              @stop="media.stop(id)" @resume="resume(id)" @view="inspectVideo(id)" />
          </template>
          <template v-else-if="!video && displayed">
            <div class="flex max-w-full items-center gap-2 text-xs text-ink-soft">
              <span>{{ t('portal.shot') }} {{ selected + 1 }}</span>·
              <span>{{ t(!shot.outputs?.length ? 'portal.referenceLabel' : shot.coverIndex === previewIndex ? 'portal.coverLabel' : 'portal.candidates') }} {{ shot.outputs?.length ? previewIndex + 1 : 1 }}</span>
            </div>
            <button type="button" class="w-full" @click="inspect(displayed, shot.outputPrompts?.[previewIndex])"><img class="mx-auto w-full rounded-lg object-contain" :src="displayed" referrerpolicy="no-referrer" :alt="t('portal.previewImage')" /></button>
            <div class="flex flex-wrap justify-center gap-3 text-sm text-signal">
              <button @click="inspect(displayed, shot.outputPrompts?.[previewIndex])">{{ t('portal.previewImage') }}</button>
              <button v-if="limit" :disabled="locked" @click="add(displayed, '', shot.localId)">{{ t('portal.nextRef') }}</button>
              <a :href="displayed" download="image" target="_blank" rel="noreferrer">{{ t('portal.download') }} ↗</a>
            </div>
            <p v-if="displayed.startsWith('https:')" class="text-xs text-ink-soft">{{ t('portal.remoteResult') }}</p>
          </template>
          <div v-else class="max-w-sm text-center text-ink-soft">
            <Icon v-if="video" name="play" class="mx-auto mb-3 text-signal" size="xl" />
            <svg v-else class="mx-auto mb-3 h-12 w-12 text-signal" viewBox="0 0 48 48" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
              <rect x="5" y="7" width="38" height="34" rx="6" /><circle cx="17" cy="18" r="4" /><path d="M5 34l10-8 7 5 10-11 11 12" />
            </svg>
            <strong class="text-ink">{{ t(video ? 'portal.videoPreview' : shot.run?.pending ? 'portal.loading' : 'portal.ready') }}</strong>
            <p class="mt-1 text-sm leading-6">{{ t(video ? 'portal.videoHint' : 'portal.startImage') }}</p>
          </div>
        </section>
        <ShotCandidates v-if="!video" :key="shot.localId" :shot="shot" :locked="locked" :can-reference="!!limit && !inputLocked && shot.reference_images.length < limit"
          @preview="shot.previewIndex = $event" @cover="chooseCover" @reference="attach([$event])" />
        <ShotTimeline :project="project" :selected="selected" :locked="locked" :show-add="mode !== 'board'" @select="focus" @move="reorder" @add="add()" />
      </div>
      <aside class="inspector min-w-0 space-y-3 rounded-xl border border-rule bg-surface p-4 text-sm">
        <div class="flex items-center justify-between gap-2">
          <strong>{{ t('portal.shot') }} {{ String(selected + 1).padStart(2, '0') }}</strong>
          <button type="button" class="ml-auto flex items-center gap-1 text-signal lg:hidden" :aria-expanded="parametersOpen" aria-controls="shot-controls" @click="parametersOpen = !parametersOpen">
            {{ t('portal.parameters') }}<Icon :name="parametersOpen ? 'chevronUp' : 'chevronDown'" size="sm" />
          </button>
          <button type="button" class="flex items-center gap-1 text-ink-soft hover:text-danger-600 disabled:opacity-40" :disabled="inputLocked || media.busy(shot.localId) || project.shots.length === 1" @click="remove"><Icon name="trash" size="xs" />{{ t('portal.remove') }}</button>
        </div>
        <fieldset :disabled="locked" class="min-w-0 space-y-3">
          <slot name="kind" />
          <textarea v-model="shot.prompt" :disabled="inputLocked" rows="3" class="input resize-y" :placeholder="t(video ? 'mediaCanvas.placeholder' : 'portal.prompt')" :aria-label="t('portal.prompt')" />
          <div id="shot-controls" class="min-w-0 space-y-3" :class="{ 'hidden lg:block': !parametersOpen }">
            <slot />
            <fieldset :disabled="inputLocked" class="min-w-0 space-y-3">
              <div v-if="!video" class="flex flex-wrap items-center gap-2 text-sm">
                <label>{{ t('batchImage.create.estimatedOutput') }}
                  <select v-model.number="shot.output_count" class="setting" :aria-label="t('batchImage.create.estimatedOutput')"><option v-for="n in 4" :key="n">{{ n }}</option></select>
                </label>
                <span v-if="model && (batch || grok)">1K</span>
                <template v-else-if="model && availableSizes.length">
                  <select v-model="size" class="setting" :disabled="!availableSizes.length" :aria-label="t('portal.size')"><option v-for="label in availableSizes" :key="label">{{ label }}</option></select>
                  <select v-model="ratio" class="setting" :aria-label="t('portal.aspect')"><option v-for="r in ratios" :key="r">{{ r }}</option></select>
                </template>
              </div>
              <label v-if="!video && limit" class="reference-field" @dragover.prevent @drop.prevent="dropImages">
                <Icon name="upload" size="sm" />{{ t('portal.ref') }} ({{ shot.reference_images.length }}/{{ limit }})
                <input type="file" multiple class="sr-only" :disabled="shot.reference_images.length >= limit" accept="image/png,image/jpeg,image/webp" @change="upload" />
              </label>
              <div v-if="!video && shot.reference_images.length" class="flex flex-wrap gap-2">
                <button v-for="(img,n) in shot.reference_images" :key="img.id || n" type="button" class="relative" :title="t('portal.remove')" :aria-label="t('portal.remove') + ' ' + t('portal.referenceLabel') + ' ' + (n+1)" @click="removeReference(n)">
                  <img class="h-14 w-14 rounded-md object-cover" :src="dataUrl(img)" alt="" />
                  <span class="absolute bottom-0 left-0 rounded bg-black/70 px-1 text-xs text-white">{{ n+1 }}</span><span class="absolute right-0 top-0 rounded bg-black/70 px-1 text-white">×</span>
                </button>
              </div>
              <label v-if="!video && project.shots.length > 1" class="flex items-center gap-2"><input type="checkbox" v-model="allShots" />{{ t('portal.allShots') }}</label>
            </fieldset>
            <label class="flex items-center gap-2 text-xs text-ink-soft">{{ t('portal.shotDuration') }}
              <select v-model.number="shot.duration" class="setting"><option v-for="n in 15" :key="n">{{ n }}</option></select> {{ t('portal.seconds') }}
            </label>
          </div>
        </fieldset>
        <div v-if="!parametersOpen" class="text-xs text-ink-soft lg:hidden">
          <button type="button" class="max-w-full truncate text-left" @click="parametersOpen = true">{{ model ? model + ' · ' + (video ? videoSpec : batch || grok ? '1K' : size + ' · ' + ratio) : t('portal.chooseModel') }}</button>
        </div>
        <div v-if="failures.length" role="alert" class="space-y-1 text-danger-600">
          <button v-for="item in failures" :key="item.target.localId" class="mr-2 underline" @click="focus(item.target.localId)">
            {{ t('portal.shot') }} {{ project.shots.indexOf(item.target) + 1 }} · {{ item.run.uncertain ? t('portal.checkUsage') : item.run.failure }}
          </button>
          <p>{{ t('portal.resultError') }} <RouterLink to="/usage" class="underline">{{ t('portal.usage') }}</RouterLink></p>
          <button v-if="uncertain.length" type="button" class="btn btn-secondary btn-sm" @click="acknowledge">{{ t('portal.checkedUsage') }}</button>
        </div>
        <p v-if="video" class="text-xs leading-5 text-ink-soft">{{ videoSpec }} · {{ t('portal.videoHint') }}</p>
        <p v-if="invalidRefs" role="alert">{{ t('portal.invalidRef') }}</p>
        <p v-if="quoteFailed || (!batch && pricing && !quote)" role="alert">{{ t('portal.quoteError') }}</p>
        <dl class="space-y-1 rounded-lg bg-paper-inset px-3 py-2 text-xs tabular-nums">
          <div v-for="(amount, key) in amounts" :key="key" class="flex justify-between gap-1">
            <dt>{{ t('portal.' + key) }}</dt><dd>{{ amount == null ? '—' : formatCustomerCredit(amount, 4) }}</dd>
          </div>
        </dl>
        <p v-if="insufficient" role="alert" class="text-danger-600">{{ t('portal.insufficient') }}</p>
        <p class="text-xs text-ink-soft">{{ t('portal.priceNote') }}</p>
        <div class="action-bar" aria-live="polite">
          <button type="button" class="btn btn-primary w-full" :disabled="!canSubmit" @click="submit">
            <template v-if="running">{{ t('portal.loading') }} · {{ progress.done }} / {{ progress.total }}</template>
            <template v-else-if="preparing">{{ t('portal.checking') }}</template>
            <template v-else-if="video && media.busy(shot.localId)">{{ t('mediaCanvas.waiting') }}</template>
            <template v-else><Icon name="sparkles" size="sm" />{{ t('portal.' + action) }}<span v-if="!video">· {{ count }}</span>
              <span v-if="quote && count" class="ml-1">{{ formatCustomerCredit(amounts.estimate, 4) }}</span>
            </template>
          </button>
        </div>
        <div v-if="mode === 'board' && video" class="space-y-2">
          <VideoResult v-for="[id, job] in shotVideos" :key="id" :job="job" :busy="media.busy(job.source)" @stop="media.stop(id)" @resume="resume(id)" @view="inspectVideo(id)" />
        </div>
      </aside>
    </div>
    <footer class="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-signal">
      <a v-if="hasBatch" href="#jobs">{{ t('portal.history') }} ↓</a>
      <RouterLink v-if="!auth.isSimpleMode" to="/video-tasks">{{ t('portal.video') }} ↗</RouterLink>
      <span v-if="mode === 'board'" class="ml-auto text-xs text-ink-soft">{{ t('mediaCanvas.hint') }}</span>
    </footer>
    <BaseDialog :show="!!preview" :title="t('mediaCanvas.view')" width="extra-wide" @close="preview = undefined">
      <template v-if="preview">
        <video v-if="preview.video" class="max-h-[70dvh] w-full" :src="preview.url" controls playsinline />
        <img v-else :src="preview.url" referrerpolicy="no-referrer" class="max-h-[75dvh] w-full object-contain" :alt="t('portal.outputs')" />
        <p v-if="preview.prompt" class="mt-3 break-words">{{ preview.prompt }}</p>
      </template>
    </BaseDialog>
    <BaseDialog :show="confirmVideo" :title="t('portal.confirmVideo')" @close="confirmVideo = false">
      <p class="break-words">{{ shot.prompt }}</p>
      <p class="mt-3 break-words text-sm text-ink-soft">{{ model }} · {{ videoSpec }} · #{{ keyId }}</p>
      <p v-if="shotVideos.some(([,job]) => !job.url && job.state !== 'rejected')" class="mt-3 text-sm text-danger-600">{{ t('portal.previousVideo') }}</p>
      <p class="mt-3 font-medium">{{ t('portal.estimate') }} · {{ formatCustomerCredit(amounts.estimate, 4) }}</p>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="confirmVideo = false">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" :disabled="!canSubmit || !video" @click="createVideo">{{ t('portal.confirmVideo') }}</button>
      </template>
    </BaseDialog>
    <BaseDialog :show="backupOpen" :title="t('portal.backup')" @close="backupOpen = false">
      <p>{{ t('portal.backupNote') }}</p>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="backupOpen = false">{{ t('common.cancel') }}</button>
        <button type="button" class="btn btn-primary" :disabled="exporting" @click="backup">{{ t('portal.backup') }}</button>
      </template>
    </BaseDialog>
  </section>
</template>
<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import { saveBlob, type BatchImageReferenceImage } from '@/api/batchImage'
import { generateMedia, videoDefaults } from '@/api/mediaCanvas'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useMediaJobs } from '@/components/mediaCanvas/useMediaJobs'
import { formatCustomerCredit } from '@/utils/billingCredits'
import { generateImage, referenceFromImage } from './generate'
import type { Project, Shot } from './projects'
import { asDataURL, exportArtwork } from './canvasExport'
import { appendCandidate, newShot, useCanvasProject } from './useCanvasProject'
import { useCanvasBilling, type CanvasProps } from './useCanvasBilling'
import { useShotHistory } from './useShotHistory'
import ShotBoard from './ShotBoard.vue'
import ShotTimeline from './ShotTimeline.vue'
import ShotCandidates from './ShotCandidates.vue'
import VideoResult from './VideoResult.vue'

const props = defineProps<CanvasProps>()
const emit = defineEmits<{
  generate: [shots: Shot[], title: string, projectId: string, quote: { price: number; hold: number }]
  restoreSettings: [settings: Project['settings'], first: boolean]
  changeKind: [kind: 'direct' | 'batch' | 'video']
}>()
const auth = useAuthStore()
const app = useAppStore()
const { t } = useI18n()
const board = ref<InstanceType<typeof ShotBoard>>()
const { project, projects, opening, status, open, checkpoint, receiveBatchResult, moveViewport } = useCanvasProject(
  auth.user!.id, () => t('portal.story'), onOpen, () => board.value?.flushViewport()
)
const storageError = computed(() => status.value === 'saveError' || status.value === 'loadError')
const selected = computed(() => Math.max(0, project.value.shots.findIndex(s => s.localId === project.value.selectedId)))
const shot = computed(() => project.value.shots[selected.value])
const tabs = ['studio', 'board', 'gallery'] as const
const mode = computed({ get: () => project.value.mode ?? 'studio', set: (value: typeof tabs[number]) => { project.value.mode = value } })
const parametersOpen = ref(false)
const importing = ref(false)
const preparing = ref(false)
const running = ref(false)
const queued = ref(new Set<string>())
const progress = ref({ done: 0, total: 0 })
const preview = ref<{ url: string; video?: boolean; prompt?: string }>()
const confirmVideo = ref(false)
const exporting = ref(false)
const backupOpen = ref(false)
const controller = new AbortController()
onBeforeUnmount(() => controller.abort())

const media = useMediaJobs(async snapshot => {
  project.value.mediaJobs = snapshot
  await checkpoint()
})
const videos = computed(() => auth.isSimpleMode ? [] : Object.entries(media.jobs).reverse())
const shotVideos = computed(() => videos.value.filter(([, job]) => job.source === shot.value.localId))
const videoResults = computed(() => Object.fromEntries([...videos.value].reverse().map(([, job]) => [job.source, job])))
const videoSpec = computed(() => videoDefaults.resolution + ' · ' + videoDefaults.duration + ' ' + t('portal.seconds'))
const locked = computed(() => opening.value || importing.value || preparing.value || props.busy)
const inputLocked = computed(() => locked.value || queued.value.has(shot.value.localId))
const historyLocked = computed(() => locked.value || running.value || videos.value.some(([,job]) => job.state === 'waiting'))
const switchLocked = computed(() => historyLocked.value || exporting.value)
const { edit, undo, redo, canUndo, canRedo, clear } = useShotHistory(() => historyLocked.value)
const {
  size, availableSizes, ratio, ratios, grok, allShots, settings, targets, pending, failures, uncertain, repeat, action,
  count, invalidRefs, quote, quoteFailed, amounts, insufficient
} = useCanvasBilling(props, project, shot, () => auth.user?.balance ?? 0)

function onOpen(current: Project, first: boolean) {
  clear()
  allShots.value = false
  preview.value = undefined
  confirmVideo.value = false
  media.restore(auth.isSimpleMode ? {} : current.mediaJobs ?? {})
  const saved = current.settings ?? (shot.value.run && { ...shot.value.run, kind: 'direct' as const })
  if (first && props.linked) current.mode = 'studio'
  size.value = saved?.size ?? '1K'
  ratio.value = saved?.ratio ?? '1:1'
  emit('restoreSettings', saved, first)
}
watch(() => auth.isSimpleMode, simple => {
  if (simple) {
    media.reset()
    confirmVideo.value = false
    if (preview.value?.video) preview.value = undefined
  }
})
watch([settings, () => props.batch, () => props.video, opening], () => {
  if (opening.value || !props.keyId || (!props.model && !props.rememberBlank) || status.value === 'loadError') return
  const kind = props.video ? 'video' : props.batch ? 'batch' : 'direct'
  const saved = project.value.settings
  const current = settings.value
  if (saved && saved.kind === kind && saved.keyId === current.keyId && saved.groupId === current.groupId && saved.model === current.model && saved.size === current.size && saved.ratio === current.ratio) return
  project.value.settings = { ...current, kind }
})
async function save() {
  try {
    await checkpoint()
  } catch {
    app.showError(t('portal.saveError'))
  }
}
async function backup() {
  exporting.value = true
  try {
    saveBlob(await exportArtwork(project.value, !auth.isSimpleMode), project.value.title + '-media.json')
    backupOpen.value = false
  } catch {
    app.showError(t('portal.exportError'))
  } finally {
    exporting.value = false
  }
}

const artwork = computed(() => [...project.value.shots, ...(project.value.recovered ?? [])].flatMap((source, i) =>
  (source.outputs ?? []).map((url, n) => ({ url, source, index: i < project.value.shots.length ? i : -1, n }))
))
const resultCount = computed(() => artwork.value.length + videos.value.length)
const previewIndex = computed(() => shot.value.previewIndex ?? shot.value.coverIndex ?? 0)
const displayed = computed(() => {
  const reference = shot.value.reference_images[0]
  return shot.value.outputs?.[previewIndex.value] ?? (reference?.data ? dataUrl(reference) : '')
})
function inspect(url: string, prompt?: string) {
  preview.value = { url, prompt }
}
function inspectVideo(id: string) {
  const job = media.jobs[id]
  if (!auth.isSimpleMode && job?.url) preview.value = { url: job.url, video: true, prompt: job.request.prompt }
}
function hasShot(id: string) {
  return project.value.shots.some(s => s.localId === id)
}
function showImage(source: Shot, index: number) {
  if (props.video) emit('changeKind', 'direct')
  source.previewIndex = index
  mode.value = 'studio'
  focus(source.localId)
}
function showVideo(id: string) {
  if (auth.isSimpleMode) return
  emit('changeKind', 'video')
  mode.value = 'studio'
  focus(id)
}
function focus(id: string, locate = true) {
  project.value.selectedId = id
  if (locate && mode.value === 'board') void nextTick(() => board.value?.locate(id))
}
function chooseCover(index: number) {
  const target = shot.value
  const before = target.coverIndex
  const previous = target.previewIndex
  const next = index === before ? undefined : index
  edit(() => { target.coverIndex = next; target.previewIndex = index },
    () => { target.coverIndex = before; target.previewIndex = previous })
}
function moveShot(id: string, x: number, y: number) {
  const target = project.value.shots.find(s => s.localId === id)
  if (locked.value || !target || (target.x === x && target.y === y)) return
  const start = { x: target.x, y: target.y }
  edit(() => Object.assign(target, { x, y }), () => Object.assign(target, start))
}
function reorder(from: number, to: number) {
  const list = project.value.shots
  if (locked.value || from === to || !list[from] || !list[to]) return
  const move = (start: number, end: number) => {
    list.splice(end, 0, ...list.splice(start, 1))
    focus(list[end].localId, false)
  }
  edit(() => move(from, to), () => move(to, from))
}
function remove() {
  const list = project.value.shots
  const index = selected.value
  const removed = shot.value
  if (inputLocked.value || media.busy(removed.localId) || list.length < 2) return
  edit(() => {
    list.splice(index, 1)
    focus(list[Math.max(0, index - 1)].localId)
  }, () => {
    list.splice(index, 0, removed)
    focus(removed.localId)
  })
}
async function add(image?: string, prompt = '', source?: string) {
  if (locked.value) return false
  if (image && props.video) {
    emit('changeKind', 'direct')
    await nextTick()
  }
  const list = project.value.shots
  const previous = shot.value.localId
  const added = newShot(list, prompt)
  if (image) {
    const refs = await readReferences(added, [image])
    if (!refs) return false
    added.reference_images = refs
    if (source && refs[0].id) added.referenceSources = { [refs[0].id]: source }
  }
  if (mode.value === 'gallery') mode.value = 'studio'
  allShots.value = false
  edit(() => { list.push(added); focus(added.localId) }, () => { list.pop(); focus(previous) })
  return true
}
defineExpose({ add, receiveBatchResult })

function dataUrl(img: BatchImageReferenceImage) {
  return 'data:' + img.mime_type + ';base64,' + img.data
}
async function readReferences(target: Shot, files: (string | Blob)[]) {
  if (!files.length) return
  if (files.length + target.reference_images.length > props.limit) {
    app.showError(t('portal.invalidRef'))
    return
  }
  importing.value = true
  try {
    return await Promise.all(files.map(referenceFromImage))
  } catch {
    app.showError(t('portal.refError'))
  } finally {
    importing.value = false
  }
}
async function attach(files: (string | Blob)[]) {
  if (inputLocked.value || props.video) return
  const target = shot.value
  const list = target.reference_images
  const refs = await readReferences(target, files)
  if (refs) edit(() => list.push(...refs), () => list.splice(-refs.length))
}
function removeReference(index: number) {
  const target = shot.value
  const item = target.reference_images[index]
  const origin = item.id && target.referenceSources?.[item.id]
  edit(() => {
    target.reference_images.splice(index, 1)
    if (item.id && target.referenceSources) delete target.referenceSources[item.id]
  }, () => {
    target.reference_images.splice(index, 0, item)
    if (origin && item.id) (target.referenceSources ??= {})[item.id] = origin
  })
}
function upload(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = ''
  void attach(files)
}
function dropImages(event: DragEvent) {
  if (event.dataTransfer?.files.length) void attach(Array.from(event.dataTransfer.files))
}
const canSubmit = computed(() => !!props.apiKey && !!props.keyId && !!props.model && !!quote.value && !locked.value && !running.value &&
  !insufficient.value && !invalidRefs.value && !uncertain.value.length && count.value > 0 &&
  (!props.video || (!auth.isSimpleMode && !media.busy(shot.value.localId))))
function acknowledge() {
  for (const { run } of uncertain.value) run.uncertain = false
}
// Refresh once for the selection the user reviewed. Never let a new tariff,
// size, platform, or key change that request while awaiting the catalog.
async function verifySelection() {
  const before = settings.value
  const { platform, video, apiKey } = props
  const price = quote.value?.price
  const target = shot.value
  preparing.value = true
  try {
    const loaded = await props.refreshDirect(controller.signal)
    await nextTick()
    if (controller.signal.aborted) return false
    if (!loaded || !props.model) {
      app.showError(t(loaded ? 'portal.modelMissing' : 'portal.modelsFailed'))
      return false
    }
    const current = settings.value
    if (props.batch || props.video !== video || props.apiKey !== apiKey || props.platform !== platform || target !== shot.value ||
      current.keyId !== before.keyId || current.groupId !== before.groupId || current.model !== before.model ||
      current.size !== before.size || current.ratio !== before.ratio || quote.value?.price !== price) {
      app.showError(t('portal.selectionChanged'))
      return false
    }
  } finally {
    preparing.value = false
  }
  return canSubmit.value
}
async function createVideo() {
  if (!confirmVideo.value || !props.video || !canSubmit.value) return
  confirmVideo.value = false
  if (!await verifySelection()) return
  const target = shot.value
  await media.run(crypto.randomUUID(), target.localId, {
    kind: 'video', prompt: target.prompt.trim(), keyId: props.keyId, model: props.model, groupId: props.groupId
  })
  if (!controller.signal.aborted) await auth.refreshUser()
}
async function resume(id: string) {
  if (auth.isSimpleMode || opening.value) return
  await media.resume(id)
  if (!controller.signal.aborted) await auth.refreshUser()
}
async function submit() {
  if (!canSubmit.value) return
  if (props.video) {
    confirmVideo.value = true
    return
  }
  if (props.batch) {
    preparing.value = true
    const projectId = project.value.id
    const title = project.value.title
    const source = targets.value.map(s => ({ ...s, reference_images: s.reference_images.map(ref => ({ ...ref })) }))
    const { keyId, groupId, model } = props
    const quoted = { ...quote.value! }
    try {
      await checkpoint()
      if (!controller.signal.aborted && props.batch && props.keyId === keyId && props.groupId === groupId && props.model === model) {
        emit('generate', source, title, projectId, quoted)
      }
    } catch {
      app.showError(t('portal.saveError'))
    } finally {
      preparing.value = false
    }
    return
  }
  if (!await verifySelection()) return
  const { apiKey, platform, groupId } = props
  const useGrok = grok.value
  const total = count.value
  const repeatTarget = repeat.value ? shot.value : undefined
  const previous = repeatTarget?.run
  if (repeatTarget) delete repeatTarget.run
  const queue = pending.value.map(item => ({ ...item, references: item.target.reference_images.map(r => ({ ...r })) }))
  progress.value = { done: 0, total }
  queued.value = new Set(queue.map(item => item.target.localId))
  running.value = true
  try {
    for (const { target, run, count, references } of queue) {
      target.run = run
      delete target.run.failure
      for (let i = 0; i < count; i++) {
        if (controller.signal.aborted) return
        target.run.pending = true
        try {
          await checkpoint()
        } catch {
          target.run.pending = false
          if (target === repeatTarget && i === 0) target.run = previous
          return
        }
        if (controller.signal.aborted) return
        try {
          const url = useGrok
            ? await asDataURL(await generateMedia({ kind: 'image', model: run.model, prompt: run.prompt, keyId: run.keyId, groupId }, controller.signal, () => {}))
            : await generateImage(apiKey, platform, run.model, run.size, { prompt: run.prompt, reference_images: references }, run.ratio, controller.signal)
          if (controller.signal.aborted) return
          appendCandidate(target, url, run.prompt)
          target.run.completed++
        } catch (error) {
          if (controller.signal.aborted) return
          const code = error instanceof Error && /^HTTP [0-9]{3}$/.test(error.message) ? error.message : ''
          target.run.failure = code || t('portal.unknownResult')
          target.run.uncertain = !code || code === 'HTTP 408' || code.startsWith('HTTP 5')
        }
        target.run.pending = false
        progress.value.done++
        try {
          await checkpoint()
        } catch {
          return // A visible unsaved result is preferable to silently charging for more work.
        }
        if (target.run.failure) break
      }
      queued.value.delete(target.localId)
    }
  } finally {
    queued.value.clear()
    running.value = false
    if (!controller.signal.aborted) await auth.refreshUser()
  }
}
</script>
<style scoped>
.project-chooser { width: min(100%, 22rem); }
.tab {
  @apply min-w-0 border-b-2 border-transparent py-3 text-sm text-ink-soft;
  padding-inline: clamp(0.35rem, 1.2vw, 1.1rem);
}
.tab[aria-pressed='true'] { @apply border-signal font-semibold text-signal; }
.history-button { @apply flex h-9 min-w-8 items-center justify-center gap-1 rounded-md p-1 text-sm text-ink-soft hover:bg-paper-inset disabled:opacity-40; }
.history-button svg { width: 18px; height: 18px; stroke: currentColor; stroke-width: 1.75; stroke-linecap: round; stroke-linejoin: round; fill: none; }
.preview {
  min-height: clamp(335px, 49dvh, 590px);
  background-image: radial-gradient(rgb(var(--ink) / 0.1) 0.8px, transparent 0.8px);
  background-size: 19px 19px;
}
.preview img { height: clamp(255px, 40dvh, 530px); }
.setting { @apply rounded-md border border-rule bg-surface px-2 py-1 text-sm text-ink; }
.reference-field { @apply flex min-h-11 cursor-pointer items-center justify-center gap-2 rounded-lg border border-dashed border-rule-strong px-2 py-2 text-sm text-signal hover:bg-paper-inset focus-within:ring-2 focus-within:ring-signal; }
.inspector :deep(label) { overflow-wrap: anywhere; }
.inspector :deep(.input) { font-size: 0.875rem; }
@media (max-width: 1023px) {
  .project-chooser { order: 4; width: 100%; }
  .preview { min-height: clamp(165px, 29dvh, 320px); }
  .preview img { height: clamp(154px, 27dvh, 300px); }
  .action-bar { position: sticky; z-index: 10; bottom: calc(3.4rem + env(safe-area-inset-bottom)); background: rgb(var(--surface)); padding-block: 0.5rem; }
}
@media (max-width: 639px) {
  .history-button span, .project-actions button span { display: none; }
  .project-actions button { min-width: 2.5rem; min-height: 2.5rem; padding: 0.5rem; }
  .project-actions :deep(svg) { width: 1.125rem; height: 1.125rem; }
  .save-status { order: 3; flex-basis: 100%; }
  .tab { font-size: 0.8125rem; padding-block: 0.5rem; }
  .inspector :deep(.input) { font-size: 1rem; }
}
</style>
