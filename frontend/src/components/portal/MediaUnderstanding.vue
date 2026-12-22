<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores'
import type { PlazaModel } from '@/api/modelPlaza'
import {
  isLocalMode, LocalVideoError, maxLocalSeconds, validLocalRange,
  type LocalAnalysis, type LocalProgress
} from '@/utils/localVideo'
import {
  listMediaKeys, mediaExtensions, MediaError, supportsMediaStream, UnderstandingError, understandMedia,
  type HostedNotice, type UnderstandingMode, type KeyOption
} from '@/api/mediaCanvas'

const props = defineProps<{
  model: string
  models: { group: { id: number }; model: PlazaModel }[]
  enabled: boolean
  loading: boolean
  failed: boolean
}>()
defineEmits<{ 'update:model': [model: string] }>()
const { t } = useI18n()
const auth = useAuthStore()
const modes: UnderstandingMode[] = ['audio', 'mp4_audio', 'audio_file', 'hosted_video', 'local_av', 'local_seek']
// Whole-file MP4 listening uses the existing inline audio route.
const capability = (m: UnderstandingMode) => m === 'mp4_audio' ? 'audio' : m
const modeLabel = (m: UnderstandingMode) => t(m === 'mp4_audio' ? 'portal.mp4Listen' : 'admin.accounts.openai.mediaFlags.' + m)
const mode = ref<UnderstandingMode>()
const stream = ref(false)
const local = computed(() => isLocalMode(mode.value))
const keys = ref<KeyOption[]>([])
const keyId = ref<number | null>(null)
const mediaModels = computed(() => props.models.filter(({ model }) => modes.some(m => model.media_capabilities?.[capability(m)])))
const names = computed(() => [...new Set([props.model, ...mediaModels.value.map(({ model }) => model.name)])])
const available = computed(() => {
  const capabilities = new Map(props.models.filter(({ model }) => model.name === props.model && model.platform === 'openai')
    .map(({ group, model }) => [group.id, model.media_capabilities]))
  return keys.value.map(key => {
    // Files stay on the primary group. Each inline mode can independently advance
    // through the normal chain until the first group that doesn't admit this model.
    const primary = capabilities.get(key.groupIds[0])
    const flags = { audio_file: primary?.audio_file, hosted_video: primary?.hosted_video,
      audio: false, local_av: false, local_seek: false }
    for (const id of key.groupIds) {
      if (!capabilities.has(id)) break
      const current = capabilities.get(id)
      if (!current?.audio) continue
      flags.audio = true
      flags.local_av ||= !!current.local_av
      flags.local_seek ||= !!current.local_seek
    }
    return { ...key, modes: modes.filter(m => flags[capability(m)]) }
  }).filter(key => key.modes.length)
})
const selected = computed(() => available.value.find(key => key.id === keyId.value))
const media = ref<File>()
const question = ref('')
const answer = ref('')
const hostedNotice = ref<HostedNotice>()
const problem = ref('')
const pendingFile = ref<string>()
const loadingKeys = ref(false)
const request = shallowRef<AbortController>()
const inspecting = ref(false)
const duration = ref<number>()
const start = ref<number | ''>(0)
const end = ref<number | ''>('')
const progress = ref<LocalProgress>()
const analysis = ref<LocalAnalysis>()
const range = computed(() => {
  if (!duration.value || start.value === '' || end.value === '') return
  const clip = { start: start.value, end: end.value }
  return validLocalRange(clip, duration.value) ? clip : undefined
})
const ready = computed(() => !!media.value && !!question.value && !request.value && (!local.value || !!range.value))
const seconds = (value: number) => Number(value.toFixed(6))

function clearResult() {
  answer.value = ''
  hostedNotice.value = undefined
  analysis.value = undefined
}

watch(() => props.model, () => { keyId.value = null })
watch(selected, key => { mode.value = key?.modes[0] })
watch([keyId, mode], () => {
  request.value?.abort()
  stream.value = false
  media.value = undefined
  pendingFile.value = undefined
  problem.value = ''
  clearResult()
})
watch([start, end, question], clearResult)
watch(media, async (file, _, cleanup) => {
  clearResult()
  problem.value = ''
  duration.value = undefined
  inspecting.value = false
  start.value = 0
  end.value = ''
  if (!file || !mode.value || !local.value) return
  if (!file.size || !mediaExtensions(mode.value).some(ext => file.name.toLowerCase().endsWith(ext))) {
    problem.value = 'invalid'
    return
  }
  // Inspect the tracks locally before resolving a key. No decoder stays open while the user edits the range.
  const controller = new AbortController()
  cleanup(() => controller.abort())
  inspecting.value = true
  try {
    const { openLocalVideo } = await import('@/utils/videoReader')
    const source = await openLocalVideo(file, controller.signal)
    source.close()
    if (controller.signal.aborted) return
    duration.value = source.duration
    if (source.duration <= maxLocalSeconds) end.value = source.duration
  } catch (error) {
    if (!controller.signal.aborted) problem.value = error instanceof LocalVideoError ? error.code : 'decode'
  } finally {
    if (!controller.signal.aborted) inspecting.value = false
  }
})
onUnmounted(() => request.value?.abort())
watch(() => auth.isAuthenticated && props.enabled, async (enabled, _, cleanup) => {
  if (!enabled) return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  loadingKeys.value = true
  try {
    keys.value = await listMediaKeys(controller.signal)
  } catch (error) {
    if (!controller.signal.aborted) problem.value = 'keyError'
  } finally {
    if (!controller.signal.aborted) loadingKeys.value = false
  }
}, { immediate: true })

async function submit() {
  if (!ready.value || !media.value || !selected.value || !mode.value) return
  const controller = new AbortController()
  request.value = controller
  pendingFile.value = undefined
  problem.value = ''
  clearResult()
  try {
    const result = await understandMedia({
      model: props.model, keyId: selected.value.id, file: media.value, mode: mode.value, question: question.value,
      range: range.value, stream: stream.value, onProgress: stage => { progress.value = stage },
      onDelta: delta => { if (!controller.signal.aborted) answer.value += delta }
    }, controller.signal)
    if (!result.cleaned) pendingFile.value = result.fileId
    controller.signal.throwIfAborted()
    answer.value = result.text
    hostedNotice.value = result.hostedNotice
    if (result.cleaned) analysis.value = result.analysis
  } catch (error) {
    clearResult()
    const cleanupFailed = error instanceof UnderstandingError && error.code === 'cleanup'
    if (cleanupFailed) pendingFile.value = error.fileId
    const failure = cleanupFailed ? error.cause : error
    if (failure instanceof MediaError || failure instanceof UnderstandingError || failure instanceof LocalVideoError) problem.value = failure.code
    else problem.value = controller.signal.aborted ? 'stopped' : 'failed'
  } finally {
    progress.value = undefined
    request.value = undefined
  }
}
</script>

<template>
  <RouterLink v-if="!auth.isAuthenticated" class="btn btn-primary mt-4"
    :to="{ path: '/login', query: { redirect: '/docs?chapter=understand&model=' + encodeURIComponent(model) } }">{{ t('portal.mediaLogin') }}</RouterLink>
  <p v-else-if="!enabled || failed" class="mt-3 text-sm text-ink-soft" role="status">{{ t(failed ? 'portal.failed' : 'portal.mediaHidden') }}</p>
  <p v-else-if="loading || loadingKeys" class="mt-3 text-sm text-ink-soft" role="status">{{ t('mediaCanvas.loading') }}</p>
  <p v-else-if="problem === 'keyError'" class="mt-3 text-sm text-ink" role="alert">{{ t('mediaCanvas.keyError') }}</p>
  <RouterLink v-else-if="!keys.length" to="/keys" class="mt-3 block text-sm text-signal">{{ t('portal.mediaNoKeys') }}</RouterLink>
  <form v-else class="mt-4 space-y-3 rounded-2xl border border-rule bg-paper-inset p-4" @submit.prevent="submit">
    <fieldset :disabled="!!request" class="min-w-0 space-y-3">
      <select v-if="names.length > 1" :value="model" class="input font-mono" :aria-label="t('portal.model')"
        @change="$emit('update:model', ($event.target as HTMLSelectElement).value)">
        <option v-for="name in names" :key="name" :value="name">{{ name }}</option>
      </select>
      <span v-else class="block break-all font-mono text-sm text-ink">{{ model }}</span>
      <RouterLink v-if="!available.length" to="/model-plaza" class="block text-sm text-signal">{{ t('portal.mediaNoMatch') }}</RouterLink>
      <select v-else v-model="keyId" required class="input" :aria-label="t('portal.mediaKey')">
        <option :value="null" disabled>{{ t('portal.mediaKey') }}</option>
        <option v-for="key in available" :key="key.id" :value="key.id">#{{ key.id }} {{ key.name }}</option>
      </select>
      <template v-if="selected && mode">
        <select v-model="mode" class="input" :aria-label="t('portal.understand')">
          <option v-for="m in selected.modes" :key="m" :value="m">{{ modeLabel(m) }}</option>
        </select>
        <div v-if="local" class="space-y-1 text-sm leading-6 text-ink-soft">
          <p>{{ t('portal.localPrivacy') }}</p>
          <p class="font-medium text-ink">{{ t(mode === 'local_seek' ? 'portal.localSeekCost' : 'portal.localAVCost') }}</p>
        </div>
        <p v-else-if="mode === 'mp4_audio'" class="text-sm leading-6 text-ink">{{ t('portal.mp4Privacy') }}</p>
        <p v-else-if="mode === 'hosted_video'" class="text-sm leading-6 text-ink-soft">{{ t('portal.hostedHint') }}</p>
        <input :key="keyId + '-' + mode" type="file" required
          class="block w-full min-w-0 truncate text-sm text-ink-soft file:mr-3 file:cursor-pointer file:rounded-lg file:border file:border-rule file:bg-surface file:px-3 file:py-2 file:text-sm file:font-medium file:text-ink"
          :aria-label="modeLabel(mode)" :accept="mediaExtensions(mode).join(',')"
          @change="media = ($event.target as HTMLInputElement).files?.[0]" />
        <p v-if="inspecting" role="status" class="text-sm text-ink-soft">{{ t('portal.localInspect') }}</p>
        <div v-if="local && duration" class="space-y-2 text-sm">
          <p class="text-ink-soft">{{ t('portal.localDuration', { duration: seconds(duration), max: maxLocalSeconds }) }}</p>
          <div class="grid grid-cols-2 gap-3">
            <label class="min-w-0">{{ t('portal.localStart') }}
              <input v-model.number="start" type="number" required min="0" :max="duration" step="any" class="input mt-1" />
            </label>
            <label class="min-w-0">{{ t('portal.localEnd') }}
              <input v-model.number="end" type="number" required min="0" :max="duration" step="any" class="input mt-1" />
            </label>
          </div>
          <p v-if="!range" class="text-ink" role="status">{{ t('portal.mediaErrors.range') }}</p>
        </div>
        <textarea v-model.trim="question" required class="input" rows="3" :placeholder="t('portal.mediaQuestion')" :aria-label="t('portal.mediaQuestion')" />
        <label v-if="supportsMediaStream(mode)" class="flex w-fit cursor-pointer items-center gap-2 text-sm text-ink">
          <input v-model="stream" type="checkbox" class="h-4 w-4 accent-signal" />
          {{ t('portal.mediaStream') }}
        </label>
        <button type="submit" class="btn btn-primary" :disabled="!ready">{{ t(request ? 'portal.mediaWorking' : 'portal.mediaSend') }}</button>
      </template>
    </fieldset>
    <div v-if="request" class="flex flex-wrap items-center gap-3">
      <button type="button" class="btn btn-secondary" @click="request.abort()">{{ t('mediaCanvas.cancel') }}</button>
      <span v-if="progress" role="status" class="text-sm text-ink-soft">{{ t('portal.localProgress.' + progress) }}</span>
    </div>
    <p v-if="problem" class="text-sm text-ink" role="alert">{{ t(problem === 'stopped' ? 'mediaCanvas.stopped' : 'portal.mediaErrors.' + problem) }}</p>
    <p v-if="pendingFile" class="break-all text-sm text-ink" role="alert">{{ t('portal.mediaErrors.cleanup') }} <code>{{ pendingFile }}</code></p>
    <p v-if="hostedNotice" role="status" class="text-sm leading-6 text-ink">{{ t('portal.hostedNotice.' + hostedNotice) }}</p>
    <p v-if="answer" class="whitespace-pre-wrap break-words rounded-lg bg-surface p-4 text-ink" aria-live="polite" :aria-busy="!!request">{{ answer }}</p>
    <p v-if="analysis" class="break-words text-sm leading-6 text-ink-soft">
      {{ t('portal.localResult', { start: seconds(analysis.start), end: seconds(analysis.end), rounds: analysis.rounds,
        frames: analysis.timestamps.map(seconds).join(', ') }) }}
    </p>
  </form>
</template>
