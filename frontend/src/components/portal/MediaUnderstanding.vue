<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores'
import type { PlazaModel } from '@/api/modelPlaza'
import {
  listMediaKeys, mediaExtensions, MediaError, UnderstandingError, understandMedia,
  type UnderstandingMode, type KeyOption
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
const modes: UnderstandingMode[] = ['audio', 'audio_file', 'hosted_video']
const mode = ref<UnderstandingMode>()
const keys = ref<KeyOption[]>([])
const keyId = ref<number | null>(null)
const mediaModels = computed(() => props.models.filter(({ model }) => modes.some(m => model.media_capabilities?.[m])))
const names = computed(() => [...new Set([props.model, ...mediaModels.value.map(({ model }) => model.name)])])
const available = computed(() => {
  const capabilities = new Map(props.models.filter(({ model }) => model.name === props.model && model.platform === 'openai')
    .map(({ group, model }) => [group.id, model.media_capabilities]))
  return keys.value.map(key => {
    // Files stay on the primary group. Audio can advance only through groups that admit this model.
    const flags = { ...capabilities.get(key.groupIds[0]) }
    for (const id of key.groupIds) {
      if (flags.audio || !capabilities.has(id)) break
      flags.audio = capabilities.get(id)?.audio
    }
    return { ...key, modes: modes.filter(m => flags[m]) }
  }).filter(key => key.modes.length)
})
const selected = computed(() => available.value.find(key => key.id === keyId.value))
const media = ref<File>()
const question = ref('')
const answer = ref('')
const problem = ref('')
const pendingFile = ref<string>()
const loadingKeys = ref(false)
const request = shallowRef<AbortController>()
watch(() => props.model, () => { keyId.value = null })
watch(selected, key => { mode.value = key?.modes[0] })
watch([keyId, mode], () => {
  media.value = undefined
  pendingFile.value = undefined
  problem.value = ''
  answer.value = ''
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
  if (!media.value || !selected.value || !mode.value || !question.value || request.value) return
  const controller = new AbortController()
  request.value = controller
  pendingFile.value = undefined
  problem.value = ''
  answer.value = ''
  try {
    const result = await understandMedia({
      model: props.model, keyId: selected.value.id, file: media.value, mode: mode.value, question: question.value
    }, controller.signal)
    answer.value = result.text
    if (!result.cleaned) pendingFile.value = result.fileId
  } catch (error) {
    const cleanupFailed = error instanceof UnderstandingError && error.code === 'cleanup'
    if (cleanupFailed) pendingFile.value = error.fileId
    const failure = cleanupFailed ? error.cause : error
    if (failure instanceof MediaError || failure instanceof UnderstandingError) problem.value = failure.code
    else problem.value = controller.signal.aborted ? 'stopped' : 'failed'
  } finally {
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
          <option v-for="m in selected.modes" :key="m" :value="m">{{ t('admin.accounts.openai.mediaFlags.' + m) }}</option>
        </select>
        <input :key="keyId + '-' + mode" type="file" required class="block w-full text-sm text-ink-soft"
          :aria-label="t('admin.accounts.openai.mediaFlags.' + mode)" :accept="mediaExtensions(mode).join(',')"
          @change="media = ($event.target as HTMLInputElement).files?.[0]" />
        <textarea v-model.trim="question" required class="input" rows="3" :placeholder="t('portal.mediaQuestion')" :aria-label="t('portal.mediaQuestion')" />
        <button type="submit" class="btn btn-primary" :disabled="!media || !question || !!request">{{ t(request ? 'portal.mediaWorking' : 'portal.mediaSend') }}</button>
      </template>
    </fieldset>
    <button v-if="request" type="button" class="btn btn-secondary" @click="request.abort()">{{ t('mediaCanvas.cancel') }}</button>
    <p v-if="problem" class="text-sm text-ink" role="alert">{{ t(problem === 'stopped' ? 'mediaCanvas.stopped' : 'portal.mediaErrors.' + problem) }}</p>
    <p v-if="pendingFile" class="break-all text-sm text-ink" role="alert">{{ t('portal.mediaErrors.cleanup') }} <code>{{ pendingFile }}</code></p>
    <p v-if="answer" class="whitespace-pre-wrap break-words rounded-lg bg-surface p-4 text-ink" aria-live="polite">{{ answer }}</p>
  </form>
</template>
