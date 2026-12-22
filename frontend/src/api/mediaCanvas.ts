import { isLocalMode, type LocalAnalysis, type LocalMode } from '@/utils/localVideo'
import { analyzeLocalVideo, type LocalOptions } from './localAnalysis'
import { keysAPI } from './keys'
import { buildGatewayUrl } from './url'
import { normalGroupIds } from '@/utils/keyGroupChain'

export const mediaModels = {
  image: ['gpt-image-1', 'gpt-image-1.5', 'gpt-image-2', 'grok-imagine-image'],
  video: ['grok-imagine-video', 'grok-imagine-video-1.5']
}

export type MediaKind = keyof typeof mediaModels
export type MediaRequest = { kind: MediaKind; prompt: string; model: string; keyId: number }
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
    const status = await (await gateway(path, key, signal)).json()
    if (status?.status === 'done') {
      if (!status.video?.url) throw new MediaError('invalid')
      const content = await gateway(`${path}/content`, key, signal)
      const blob = await content.blob()
      if (!blob.size) throw new MediaError('invalid')
      if (blob.type === 'application/octet-stream') return blob.slice(0, blob.size, 'video/mp4')
      if (!['video/mp4', 'video/webm'].includes(blob.type)) throw new MediaError('invalid')
      return blob
    }
    if (!['pending', 'queued', 'processing', 'in_progress'].includes(status?.status)) throw new MediaError('failed')
    await waitForPoll(signal)
  }
}

export async function generateMedia(
  request: MediaRequest,
  signal: AbortSignal,
  onAccepted: (id: string) => void,
  resumeId?: string
): Promise<Blob> {
  const { kind, prompt, model, keyId } = request
  if (!prompt.trim() || !mediaModels[kind].includes(model)) throw new MediaError('invalid')
  // Resolve the selected key only for this one operation. Never keep it on a node or in a store.
  const { key, status, id } = await keysAPI.getById(keyId)
  signal.throwIfAborted()
  if (status !== 'active' || !key || id !== keyId) throw new MediaError('rejected')
  if (kind === 'image') {
    const image = await gateway('/v1/images/generations', key, signal, {
      model, prompt,
      ...(model.startsWith('grok-') && { response_format: 'b64_json' })
    })
    return imageBlob(image, signal)
  }
  let taskId = resumeId
  if (taskId === undefined) {
    const created = await gateway('/v1/videos/generations', key, signal, { model, prompt })
    const job = await created.json()
    taskId = job?.request_id ?? job?.id ?? job?.data?.request_id ?? job?.data?.id ?? job?.task_id
  }
  if (typeof taskId !== 'string' || !/^[A-Za-z0-9_-]+$/.test(taskId)) throw new MediaError('invalid')
  onAccepted(taskId)
  return videoBlob(taskId, key, signal)
}

export class UnderstandingError extends Error {
  constructor(readonly code: 'tooLarge' | 'unavailable' | 'pricing' | 'cleanup', readonly fileId?: string, readonly cause?: unknown) {
    super(code)
  }
}

export type UnderstandingMode = 'audio' | 'audio_file' | 'hosted_video' | LocalMode

export function mediaExtensions(mode: UnderstandingMode) {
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
  { keyId, file, mode, model, question, range, onProgress }: LocalOptions & { keyId: number; file: File; mode: UnderstandingMode; model: string; question: string },
  signal: AbortSignal
): Promise<{ text: string; cleaned: true; analysis?: LocalAnalysis } | { text: string; cleaned: false; fileId: string }> {
  if (!question.trim() || !model.trim() || !file.size) throw new MediaError('invalid')
  if (!mediaExtensions(mode).some(ext => file.name.toLowerCase().endsWith(ext))) throw new MediaError('invalid')
  signal.throwIfAborted()
  if (!isLocalMode(mode) && file.size > 100 * 1024 ** 2) throw new UnderstandingError('tooLarge')
  const { key, status, id } = await keysAPI.getById(keyId)
  signal.throwIfAborted()
  if (status !== 'active' || !key || id !== keyId) throw new MediaError('rejected')

  if (isLocalMode(mode)) {
    return analyzeLocalVideo({ file, mode, model, question, range, onProgress }, signal, async payload => {
      signal.throwIfAborted()
      return (await gateway('/v1/responses', key, signal, payload)).json()
    })
  }

  let fileId: string | undefined
  let part: object
  if (mode === 'audio') {
    if (4 * Math.ceil(file.size / 3) > 50 * 1024 ** 2) throw new UnderstandingError('tooLarge')
    const url = await new Promise<string>((resolve, reject) => {
      const reader = new FileReader()
      reader.onerror = () => reject(new MediaError('invalid'))
      reader.onload = () => resolve(String(reader.result))
      reader.readAsDataURL(file)
    })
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
  try {
    const response = await gateway('/v1/responses', key, signal, {
      model, store: false, stream: false,
      ...(mode === 'hosted_video' && { tools: [{ type: 'video_read', execution: 'server' }] }),
      input: [{ role: 'user', content: [part, { type: 'input_text', text: question }] }]
    })
    const result = await response.json()
    text = result.output?.flatMap((item: { content?: { type: string; text: string }[] }) =>
      item.content?.filter(p => p.type === 'output_text').map(p => p.text) ?? []
    ).join('\n')
    if (!text) throw new MediaError('failed')
  } catch (error) {
    if (fileId && !await deleteUploadedMedia(fileId, key)) throw new UnderstandingError('cleanup', fileId, error)
    throw error
  }
  if (fileId && !await deleteUploadedMedia(fileId, key)) return { text, cleaned: false, fileId }
  return { text, cleaned: true }
}
