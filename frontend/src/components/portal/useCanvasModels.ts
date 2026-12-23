import { computed, inject, reactive, ref, shallowRef, watch, type Ref } from 'vue'
import { routerKey } from 'vue-router'
import { listBatchImageModels } from '@/api/batchImage'
import { listCanvasModels, type CanvasGroup } from '@/api/mediaCanvas'
import { isMediaModelId } from '@/components/mediaCanvas/models'
import { videoUnitPrice } from '@/components/mediaCanvas/videoPricing'
import type { PlazaModel } from '@/api/modelPlaza'
import type { ApiKey } from '@/types'
import { pricedImageSizes } from './useCanvasBilling'
import type { Project } from './projects'

type Kind = NonNullable<Project['settings']>['kind']
type Choice = { group: CanvasGroup; model: PlazaModel }
type Link = { canvas?: boolean; initialVideo?: boolean; initialGroup?: number; initialModel?: string }
type Selection = { id?: number; groupId?: number; model?: string }

// Clear the old catalog before the next render, even when two keys share a group.
function useKeyCatalog<T>(key: () => ApiKey | undefined, load: (key: ApiKey, signal: AbortSignal) => Promise<T>) {
  const data = shallowRef<T>()
  const loading = ref(false)
  const failed = ref(false)
  // A historical retry can belong to a different key. Check that key without
  // replacing the open selector, and never publish an out-of-order response.
  let revision = 0
  async function refresh(current: ApiKey, signal: AbortSignal) {
    const version = current === key() ? ++revision : -1
    const active = () => !signal.aborted && version === revision && current === key()
    try {
      const result = await load(current, signal)
      if (active()) {
        data.value = result
        failed.value = false
      }
      if (active() || (version === -1 && !signal.aborted)) return result
    } catch {
      if (active()) {
        data.value = undefined
        failed.value = true
      }
    } finally {
      if (active()) loading.value = false
    }
  }
  watch(key, (current, _, cleanup) => {
    revision++
    data.value = undefined
    failed.value = false
    loading.value = !!current
    if (!current) return
    const controller = new AbortController()
    cleanup(() => controller.abort())
    void refresh(current, controller.signal)
  }, { immediate: true })
  return { data, loading, failed, refresh }
}

function matchKey(keys: ApiKey[], choice: Selection) {
  if (choice.id) return keys.find(key => key.id === choice.id)
  if (choice.groupId) return keys.find(key => key.group?.id === choice.groupId)
  return keys[0]
}

export function useCanvasModels(
  link: Link, simple: () => boolean, keys: Ref<ApiKey[]>, loadingKeys: Ref<boolean>, batchDialog: Ref<boolean>
) {
  const router = inject(routerKey, null)
  const kind = ref<Kind>('direct')
  const batchMode = computed(() => kind.value === 'batch')
  const videoMode = computed(() => kind.value === 'video' && !simple())
  const choices = reactive<Record<Kind, Selection>>({ direct: {}, video: {}, batch: {} })
  const selection = computed(() => choices[videoMode.value ? 'video' : 'direct'])
  const eligible = computed(() => keys.value.filter(k => k.group && k.group.status !== 'inactive' &&
    (k.group_id == null || k.group_id === k.group.id)))
  const geminiApiKeys = computed(() => eligible.value.filter(k => k.group!.platform === 'gemini' && k.group!.allow_batch_image_generation))
  const mediaKey = (key: ApiKey) => !simple() && ['grok', 'composite'].includes(key.group!.platform)
  const imageKeys = computed(() => eligible.value.filter(k => k.group!.allow_image_generation &&
    (['openai', 'gemini'].includes(k.group!.platform) || mediaKey(k))))
  const directKeys = computed(() => videoMode.value ? imageKeys.value.filter(mediaKey) : imageKeys.value)
  const directKey = computed(() => matchKey(directKeys.value, selection.value))
  const selectedApiKey = computed(() => matchKey(geminiApiKeys.value, choices.batch))
  const canvasKey = computed(() => batchMode.value ? selectedApiKey.value : directKey.value)
  // IndexedDB and the key list load independently. A restored project may use a
  // different key or protocol from the first entry in the account's key list.
  const projectReady = ref(false)
  const direct = useKeyCatalog(() => !loadingKeys.value && link.canvas && projectReady.value && !batchMode.value ? directKey.value : undefined, listCanvasModels)
  const batch = useKeyCatalog(() => !loadingKeys.value && ((batchMode.value && projectReady.value) || batchDialog.value || !link.canvas) ? selectedApiKey.value : undefined,
    async (key, signal) => {
      const result = await listBatchImageModels(key.key, { keyId: key.id, groupId: key.group!.id, signal })
      return [...new Set(result.data.map(m => m?.id).filter(isMediaModelId))]
    })
  const directModels = computed<Choice[]>(() => {
    const group = direct.data.value
    if (!group || batchMode.value) return []
    const seen = new Set<string>()
    const options: Choice[] = []
    for (const model of group.models) {
      if (!isMediaModelId(model?.name) || seen.has(model.name)) continue
      if (group.platform !== 'composite' && group.platform !== model.platform) continue
      if (videoMode.value) {
        if (model.platform !== 'grok' || videoUnitPrice(model) == null) continue
      } else if (!['openai', 'gemini', 'grok'].includes(model.platform) ||
        model.pricing?.billing_mode !== 'image' || !pricedImageSizes(model).length) continue
      seen.add(model.name)
      options.push({ model, group })
    }
    return options
  })
  const availableBatchImageModels = computed(() => batch.data.value ?? [])
  const directChoice = computed(() => {
    const { groupId, model } = selection.value
    if (!model || (groupId && directKey.value?.group?.id !== groupId)) return
    return directModels.value.find(option => option.model.name === model)
  })
  let requested = false
  const rememberBlank = ref(false)
  function discardLink() {
    if (!router || !(link.initialModel || link.initialGroup || link.initialVideo)) return
    const { query, hash } = router.currentRoute.value
    void router.replace({ query: { ...query, model: undefined, group: undefined, mode: undefined }, hash })
  }
  function chooseKind(value: Kind) {
    if (value === kind.value || (value === 'video' && simple())) return
    discardLink()
    requested = true
    kind.value = value
    rememberBlank.value = !choices[value].model
  }
  function changeKey(value: Kind, id: number) {
    if (!id) return
    if (value === kind.value) {
      requested = true
      discardLink()
      rememberBlank.value = true
    }
    choices[value] = { id }
  }
  function chooseModel(value: Kind, key: ApiKey | undefined, model: string) {
    if (!key) return
    if (value === kind.value) {
      requested = true
      discardLink()
      rememberBlank.value = false
    }
    choices[value] = { id: key.id, groupId: key.group?.id, model }
  }
  const directKeyId = computed({
    get: () => directKey.value?.id ?? 0,
    set: (id: number) => changeKey(kind.value, id)
  })
  const batchKeyId = computed({
    get: () => selectedApiKey.value?.id ?? 0,
    set: (id: number) => changeKey('batch', id)
  })
  const directModel = computed({
    get: () => directChoice.value?.model.name ?? '',
    set: (name: string) => chooseModel(kind.value, directKey.value, name)
  })
  const batchModel = computed({
    get: () => {
      const { model, groupId } = choices.batch
      if (!model || (groupId && selectedApiKey.value?.group?.id !== groupId)) return ''
      return availableBatchImageModels.value.includes(model) ? model : ''
    },
    set: (name: string) => chooseModel('batch', selectedApiKey.value, name)
  })
  const canvasModel = computed(() => batchMode.value ? batchModel.value : directModel.value)
  const missingModel = computed(() => !!choices[kind.value].model && !canvasModel.value)
  const loadingCatalog = computed(() => (batchMode.value ? batch : direct).loading.value)
  const catalogFailed = computed(() => (batchMode.value ? batch : direct).failed.value)
  async function refreshDirect(signal: AbortSignal) {
    const key = directKey.value
    return !!key && !!await direct.refresh(key, signal)
  }
  function keysLoaded() {
    if (!requested) kind.value = imageKeys.value.length || !geminiApiKeys.value.length ? 'direct' : 'batch'
    // A link identifies a group. Once resolved, a refresh must never move the selection to a different key.
    const choice = choices[kind.value]
    const key = canvasKey.value
    if (key && !choice.id && (choice.groupId || choice.model)) {
      choice.id = key.id
      choice.groupId = key.group?.id
    }
  }
  function restoreSettings(saved: Project['settings'], first: boolean) {
    projectReady.value = true
    rememberBlank.value = false
    if (first && (link.initialGroup || link.initialModel || link.initialVideo)) {
      requested = true
      kind.value = link.initialVideo && !simple() ? 'video' : 'direct'
      choices[kind.value] = { groupId: link.initialGroup, model: link.initialModel }
      if (!loadingKeys.value) keysLoaded()
      return
    }
    if (!first) discardLink()
    choices.direct = {}
    choices.video = {}
    choices.batch = {}
    requested = !!saved && (saved.kind !== 'video' || !simple())
    if (!requested || !saved) {
      keysLoaded()
      return
    }
    kind.value = saved.kind
    choices[saved.kind] = { id: saved.keyId, groupId: saved.groupId, model: saved.model }
  }
  watch([() => link.initialGroup, () => link.initialModel, () => link.initialVideo], () => {
    if (link.initialGroup || link.initialModel || link.initialVideo) restoreSettings(undefined, true)
  }, { immediate: true })
  watch(simple, value => { if (value && kind.value === 'video') chooseKind('direct') })
  return {
    kind, batchMode, videoMode, directKeys, directKeyId, directModels, directChoice, directModel,
    geminiApiKeys, batchKeyId, batchModel, selectedApiKey, availableBatchImageModels,
    loadingModels: batch.loading, batchModelsFailed: batch.failed, canvasKey, canvasModel, loadingCatalog,
    catalogFailed, missingModel, rememberBlank, chooseKind, keysLoaded, restoreSettings, refreshDirect, refreshBatch: batch.refresh
  }
}
