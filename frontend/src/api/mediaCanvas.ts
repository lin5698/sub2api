import { isLocalMode, LocalVideoError, readMediaDataURL, type LocalAnalysis, type LocalMode } from '@/utils/localVideo'
import { analyzeLocalVideo, completedMediaOutput, type LocalOptions, type MediaOutput, type ResponseBody } from './localAnalysis'
import { readMediaResponseStream } from './mediaResponseStream'
import { keysAPI } from './keys'
import type { ApiKey } from '@/types'
import type { ModelPlazaGroup } from './modelPlaza'
import { buildGatewayUrl } from './url'
import { normalGroupIds } from '@/utils/keyGroupChain'
import { isMediaModelId, videoDefaults } from '@/components/mediaCanvas/models'

export { videoDefaults }

export type MediaKind = 'image' | 'video'
export type MediaRequest = {
  kind: MediaKind
  prompt: string
  model: string
  keyId: number
  /** Group that supplied the displayed price. Only checked on creation. */
  groupId?: number
}
export type KeyOption = { id: number; name: string; groupIds: number[] }

export class MediaError extends Error {
  constructor(readonly code: 'invalid' | 'failed' | 'rejected') {
    super(code)
  }
}

export async function listMediaKeys(signal: AbortSignal): Promise<KeyOption[]> {
  const options: KeyOption[] = []
  for (let page = 1; ; page++) {
    const { items, pages } = await keysAPI.list(page, 100, { status: 'active' }, { signal })
    for (const item of items) {
      const { id, name, key, status } = item
      if (status === 'active' && key) options.push({ id, name: name.includes(key) ? '' : name, groupIds: normalGroupIds(item) })
    }
    if (page >= pages || !pages || !items.length || signal.aborted) return options
  }
}

export async function listCanvasKeys(signal: AbortSignal): Promise<ApiKey[]> {
  const keys: ApiKey[] = []
  for (let page = 1; ; page++) {
    const { items, pages } = await keysAPI.list(page, 100, { status: 'active', sort_by: 'created_at', sort_order: 'desc' }, { signal })
    keys.push(...items.filter(item => item.status === 'active' && item.key))
    if (page >= pages || !pages || !items.length || signal.aborted) return keys
  }
}

// Only fixed gateway paths and validated video IDs may reach this authenticated transport.
async function gateway(path: string, key: string, signal: AbortSignal, payload?: object, method = payload ? 'POST' : 'GET') {
  const url = new URL(buildGatewayUrl(path), window.location.origin)
  if (url.origin !== window.location.origin || url.pathname !== path || url.search || url.hash) {
    throw new MediaError('rejected')
  }
  const response = await fetch(url.href, {
    method,
    mode: 'same-origin',
    credentials: 'omit',
    redirect: 'error',
    cache: 'no-store',
    signal,
    headers: {
      Authorization: `Bearer ${key}`,
      ...(payload && 'stream' in payload && payload.stream === true && { Accept: 'text/event-stream' }),
      ...(payload && !(payload instanceof FormData) && { 'Content-Type': 'application/json' })
    },
    body: payload instanceof FormData ? payload : payload ? JSON.stringify(payload) : undefined
  })
  if (!response.ok) {
    if (path === '/v1/responses' || path === '/v1/files') {
      if (response.status === 413) throw new UnderstandingError('tooLarge')
      if (response.status === 503 && response.headers.get('content-type')?.includes('application/json')) {
        const type = (await response.json()).error?.type
        if (type === 'media_unavailable') throw new UnderstandingError('unavailable')
        if (type === 'pricing_unavailable') throw new UnderstandingError('pricing')
      }
    }
    throw new MediaError([401, 402, 403].includes(response.status) ? 'rejected' : 'failed')
  }
  return response
}

export type CanvasGroup = Pick<ModelPlazaGroup, 'id' | 'platform' | 'models' | 'rate_multiplier' | 'user_rate_multiplier' |
  'image_rate_independent' | 'image_rate_multiplier' | 'video_rate_independent' | 'video_rate_multiplier'>

export async function listCanvasModels(key: ApiKey, signal: AbortSignal): Promise<CanvasGroup> {
  const response = await gateway('/v1/sub2api/canvas-models', key.key, signal)
  const group = await response.json() as CanvasGroup & { key_id: number }
  if (!key.group || group?.key_id !== key.id || group.id !== key.group.id || group.platform !== key.group.platform ||
      !Array.isArray(group.models) || group.models.some(model => {
        const tiers = model?.pricing?.intervals
        return tiers != null && (!Array.isArray(tiers) || tiers.some(t => !t || typeof t !== 'object' || Array.isArray(t)))
      }) || !Number.isFinite(group.rate_multiplier) || group.rate_multiplier < 0 ||
      (group.image_rate_independent && (!Number.isFinite(group.image_rate_multiplier) || group.image_rate_multiplier < 0)) ||
      (group.video_rate_independent && (!Number.isFinite(group.video_rate_multiplier) || group.video_rate_multiplier < 0))) {
    throw new MediaError('invalid')
  }
  return group
}

async function imageBlob(response: Response, responseSignal: AbortSignal) {
  const item = (await response.json())?.data?.[0]
  if (typeof item?.b64_json === 'string' && item.b64_json) {
    const bytes = Uint8Array.from(atob(item.b64_json), char => char.charCodeAt(0))
    const type = bytes[0] === 0xff ? 'image/jpeg' : bytes[0] === 0x52 ? 'image/webp' : 'image/png'
    return new Blob([bytes], { type })
  }
  if (typeof item?.url === 'string') {
    const url = new URL(item.url)
    if (url.protocol !== 'https:' || url.username || url.password) throw new MediaError('invalid')
    // Some providers return a public image URL. Never forward the gateway headers or cookies.
    const image = await fetch(url.href, { credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer', signal: responseSignal })
    const blob = await image.blob()
    if (image.ok && blob.size && ['image/jpeg', 'image/png', 'image/webp'].includes(blob.type)) return blob
  }
  throw new MediaError('invalid')
}

function waitForPoll(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const cancel = () => {
      clearTimeout(timer)
      reject(signal.reason)
    }
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', cancel)
      resolve()
    }, 3000)
    if (signal.aborted) cancel()
    else signal.addEventListener('abort', cancel, { once: true })
  })
}

async function videoBlob(id: string, key: string, signal: AbortSignal) {
  const path = `/v1/videos/${id}`
  for (;;) {
    const body = await (await gateway(path, key, signal)).json()
    const status = typeof body?.status === 'string' ? body.status.trim().toLowerCase() : ''
    if (status === 'done') {
      if (typeof body.video?.url !== 'string' || !body.video.url.trim()) throw new MediaError('invalid')
      const content = await gateway(`${path}/content`, key, signal)
      const blob = await content.blob()
      if (!blob.size) throw new MediaError('invalid')
      if (blob.type === 'application/octet-stream') return blob.slice(0, blob.size, 'video/mp4')
      if (!['video/mp4', 'video/webm'].includes(blob.type)) throw new MediaError('invalid')
      return blob
    }
    if (!['pending', 'queued', 'processing', 'in_progress'].includes(status)) throw new MediaError('failed')
    await waitForPoll(signal)
  }
}

export async function generateMedia(
  request: MediaRequest,
  signal: AbortSignal,
  onAccepted: (id: string) => void | Promise<void>,
  resumeId?: string
): Promise<Blob> {
  const { kind, prompt, model, keyId, groupId } = request
  if (!Number.isSafeInteger(keyId) || keyId <= 0 || (kind !== 'image' && kind !== 'video')) {
    throw new MediaError('invalid')
  }
  // An accepted video can outlive its catalog entry. Lookup needs only its ID and original key.
  if (resumeId !== undefined) {
    if (kind !== 'video' || !validTaskId(resumeId)) throw new MediaError('invalid')
  } else if (typeof prompt !== 'string' || !prompt.trim() || !isMediaModelId(model)) {
    throw new MediaError('invalid')
  }
  // Resolve the selected key only for this one operation. Never keep it on a node or in a store.
  const { key, status, id, group, group_id } = await keysAPI.getById(keyId)
  signal.throwIfAborted()
  if (status !== 'active' || !key || id !== keyId) throw new MediaError('rejected')
  if (resumeId === undefined) {
    if (groupId !== undefined && (group?.id ?? group_id) !== groupId) throw new MediaError('rejected')
    if (group?.allow_image_generation === false || group?.status === 'inactive') throw new MediaError('rejected')
  }
  if (kind === 'image') {
    const image = await gateway('/v1/images/generations', key, signal, {
      model, prompt,
      ...((group?.platform === 'grok' || group?.platform === 'composite') && { response_format: 'b64_json', size: '1024x1024' })
    })
    return imageBlob(image, signal)
  }
  let taskId = resumeId
  if (taskId === undefined) {
    const created = await gateway('/v1/videos/generations', key, signal, { model, prompt, ...videoDefaults })
    const job = await created.json()
    // Keep the same precedence as extractGrokMediaVideoRequestID in grok_media.go.
    taskId = [
      job?.request_id, job?.id, job?.data?.request_id, job?.data?.id,
      job?.video?.request_id, job?.video?.id, job?.task_id, job?.data?.task_id, job?.video?.task_id
    ].find(value => typeof value === 'string' && value.trim())?.trim()
  }
  if (!validTaskId(taskId)) throw new MediaError('invalid')
  await onAccepted(taskId)
  signal.throwIfAborted()
  return videoBlob(taskId, key, signal)
}

export class UnderstandingError extends Error {
  constructor(readonly code: 'tooLarge' | 'unavailable' | 'pricing' | 'cleanup', readonly fileId?: string, readonly cause?: unknown) {
    super(code)
  }
}

export type UnderstandingMode = 'audio' | 'mp4_audio' | 'audio_file' | 'hosted_video' | LocalMode
export type HostedNotice = 'framesOnly' | 'noRead'
type UnderstandingRequest = LocalOptions & {
  keyId: number; file: File; mode: UnderstandingMode; model: string; question: string
  onDelta?: (delta: string) => void
}
type UnderstandingResult = { text: string; hostedNotice?: HostedNotice } & (
  { cleaned: true; analysis?: LocalAnalysis } | { cleaned: false; fileId: string }
)

export function supportsMediaStream(mode?: UnderstandingMode) {
  return mode === 'local_av' || mode === 'mp4_audio' || mode === 'audio'
}

function hostedReadNotice(output: MediaOutput[]): HostedNotice | undefined {
  // has_audio describes the file, not what the provider actually read.
  const reads = output.filter(i => i.type === 'video_read_call' && i.execution === 'server' && i.status === 'completed')
  if (!reads.length) return 'noRead'
  if (reads.every(i => Array.isArray(i.modalities) && i.modalities.length === 1 && i.modalities[0] === 'frames')) return 'framesOnly'
}

export function mediaExtensions(mode: UnderstandingMode) {
  if (mode === 'mp4_audio') return ['.mp4']
  return (mode === 'hosted_video' || isLocalMode(mode)) ? ['.mp4', '.webm', '.mov'] : ['.wav', '.mp3', '.flac', '.m4a', '.ogg']
}

async function deleteUploadedMedia(fileId: string, key: string) {
  try {
    const deletion = await gateway('/v1/files/' + fileId, key, AbortSignal.timeout(15000), undefined, 'DELETE')
    const receipt = await deletion.json()
    return receipt?.id === fileId && receipt.deleted === true
  } catch (error) {
    if (error instanceof MediaError || error instanceof TypeError || error instanceof DOMException || error instanceof SyntaxError) return false
    throw error
  }
}

export async function understandMedia(
  { keyId, file, mode, model, question, range, onProgress, stream = false, onDelta }: UnderstandingRequest,
  signal: AbortSignal
): Promise<UnderstandingResult> {
  if (!question.trim() || !model.trim() || !file.size) throw new MediaError('invalid')
  if (!mediaExtensions(mode).some(ext => file.name.toLowerCase().endsWith(ext))) throw new MediaError('invalid')
  if ((stream && !supportsMediaStream(mode)) || (mode === 'mp4_audio' && range)) throw new MediaError('invalid')
  signal.throwIfAborted()
  if (!isLocalMode(mode) && file.size > 100 * 1024 ** 2) throw new UnderstandingError('tooLarge')
  const inline = mode === 'audio' || mode === 'mp4_audio'
  const mime = mode === 'mp4_audio' ? 'audio/mp4' : file.type
  if (inline && ('data:' + mime + ';base64,').length + 4 * Math.ceil(file.size / 3) > 50 * 1024 ** 2) {
    throw new UnderstandingError('tooLarge')
  }
  if (mode === 'mp4_audio') {
    const { checkMP4Audio } = await import('@/utils/videoReader')
    await checkMP4Audio(file, signal)
    signal.throwIfAborted()
  }
  const { key, status, id } = await keysAPI.getById(keyId)
  signal.throwIfAborted()
  if (status !== 'active' || !key || id !== keyId) throw new MediaError('rejected')

  const send = async (payload: object): Promise<ResponseBody> => {
    signal.throwIfAborted()
    const response = await gateway('/v1/responses', key, signal, payload)
    return stream ? readMediaResponseStream(response, signal, onDelta) : response.json()
  }
  if (isLocalMode(mode)) return analyzeLocalVideo({ file, mode, model, question, range, onProgress, stream }, signal, send)

  let fileId: string | undefined
  let part: object
  if (inline) {
    // Explicit whole-file audio input. Never fall back to this path from a local clip.
    const url = await readMediaDataURL(mode === 'mp4_audio' ? file.slice(0, file.size, mime) : file, signal)
    if (!url.startsWith('data:audio/')) throw new MediaError('invalid')
    if (url.length > 50 * 1024 ** 2) throw new UnderstandingError('tooLarge')
    part = { type: 'input_audio', audio_url: url }
  } else {
    const form = new FormData()
    form.set('purpose', 'user_data')
    form.set('model', model)
    form.set('file', file)
    const uploaded = await (await gateway('/v1/files', key, signal, form)).json()
    if (typeof uploaded.id !== 'string' || !/^file-sub2-[a-f0-9-]{36}$/.test(uploaded.id)) throw new MediaError('invalid')
    fileId = uploaded.id
    part = mode === 'hosted_video'
      ? { type: 'input_video_reference', execution: 'server', file_id: fileId }
      : { type: 'input_audio', file_id: fileId }
  }
  let text = ''
  let hostedNotice: HostedNotice | undefined
  try {
    const result = await send({
      model, store: false, stream,
      ...(mode === 'hosted_video' && { tools: [{ type: 'video_read', execution: 'server' }] }),
      input: [{ role: 'user', content: [part, { type: 'input_text', text: question }] }]
    })
    signal.throwIfAborted()
    const output = completedMediaOutput(result)
    if (mode === 'hosted_video') hostedNotice = hostedReadNotice(output)
    const messages = output.filter(item => item.type === 'message')
    if (messages.some(item => item.status !== undefined && item.status !== 'completed')) throw new LocalVideoError('incomplete')
    text = messages.flatMap(item => item.content?.filter(p => p.type === 'output_text' && typeof p.text === 'string')
      .map(p => p.text) ?? []).join('\n').trim()
    if (!text) throw new LocalVideoError('incomplete')
  } catch (error) {
    if (fileId && !await deleteUploadedMedia(fileId, key)) throw new UnderstandingError('cleanup', fileId, error)
    throw error
  }
  if (fileId && !await deleteUploadedMedia(fileId, key)) return { text, cleaned: false, fileId, hostedNotice }
  return { text, cleaned: true, hostedNotice }
}

function validTaskId(value: unknown): value is string {
  return typeof value === 'string' && /^[A-Za-z0-9_-]+$/.test(value)
}
