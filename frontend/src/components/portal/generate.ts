import { buildGatewayUrl } from '@/api/url'
import { isMediaModelId } from '@/components/mediaCanvas/models'
import type { BatchImageReferenceImage } from '@/api/batchImage'
import type { Shot, ImageSettings } from './projects'

export const sizes: Record<ImageSettings['size'], Record<string, string>> = {
  '1K': { '1:1': '1024x1024' },
  '2K': {
    '1:1': '2048x2048',
    '3:2': '1536x1024',
    '2:3': '1024x1536',
    '16:9': '2048x1152',
    '9:16': '1152x2048'
  },
  '4K': { '16:9': '3840x2160', '9:16': '2160x3840' }
}

// Each request produces one image. Only a changed input starts a new set of outputs.
export function planImages(shots: Shot[], settings: ImageSettings) {
  return shots.flatMap((target) => {
    const prompt = target.prompt.trim()
    if (!prompt) return []
    const references = target.reference_images.map((r) => r.id ?? r.data!)
    const prev = target.run
    const same =
      prev &&
      prev.prompt === prompt &&
      prev.size === settings.size &&
      prev.ratio === settings.ratio &&
      prev.keyId === settings.keyId &&
      (prev.groupId == null || prev.groupId === settings.groupId) &&
      prev.model === settings.model &&
      prev.references.length === references.length &&
      references.every((id, i) => id === prev.references[i])
    const run: NonNullable<Shot['run']> = same ? prev : { ...settings, prompt, references, completed: 0 }
    const count = target.output_count - run.completed
    return count > 0 ? [{ target, run, count }] : []
  })
}

export async function referenceFromImage(image: string | Blob): Promise<BatchImageReferenceImage> {
  if (typeof image === 'string' && image.startsWith('data:')) {
    const [header, data] = image.split(',')
    const match = /^data:(image\/(?:jpeg|png|webp));base64$/.exec(header)
    if (!match || atob(data).length > 10 * 1024 * 1024) throw new Error('Invalid reference image')
    return { id: crypto.randomUUID(), type: 'reference', mime_type: match[1], data }
  }
  let blob: Blob
  if (typeof image === 'string') {
    const response = await fetch(image, { credentials: 'omit', referrerPolicy: 'no-referrer' })
    if (!response.ok) throw new Error('HTTP ' + response.status)
    blob = await response.blob()
  } else {
    blob = image
  }
  if (!['image/jpeg', 'image/png', 'image/webp'].includes(blob.type) || blob.size > 10 * 1024 * 1024)
    throw new Error('Invalid reference image')
  const data = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result).split(',')[1])
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
  return { id: crypto.randomUUID(), type: 'reference', mime_type: blob.type, data }
}

export async function generateImage(
  key: string,
  platform: string,
  model: string,
  size: keyof typeof sizes,
  shot: Pick<Shot, 'prompt' | 'reference_images'>,
  ratio = Object.keys(sizes[size])[0],
  signal?: AbortSignal
) {
  if (!key || !isMediaModelId(model) || !['gemini', 'openai'].includes(platform)) throw new Error('Invalid image request')
  const gemini = platform === 'gemini'
  const headers: Record<string, string> = {}
  let body: BodyInit
  let path: string
  if (gemini) {
    headers['x-goog-api-key'] = key
    headers['Content-Type'] = 'application/json'
    path = '/v1beta/models/' + encodeURIComponent(model) + ':generateContent'
    const refs = shot.reference_images.map((r) => ({ inlineData: { mimeType: r.mime_type, data: r.data } }))
    body = JSON.stringify({
      contents: [{ role: 'user', parts: [...refs, { text: shot.prompt }] }],
      generationConfig: {
        responseModalities: ['TEXT', 'IMAGE'],
        imageConfig: { imageSize: size, aspectRatio: ratio }
      }
    })
  } else {
    headers.Authorization = 'Bearer ' + key
    const fields = { model, prompt: shot.prompt, size: sizes[size][ratio] }
    if (shot.reference_images.length) {
      path = '/v1/images/edits'
      const form = new FormData()
      for (const [name, value] of Object.entries(fields)) form.append(name, value)
      for (const r of shot.reference_images) {
        const bytes = Uint8Array.from(atob(r.data!), (c) => c.charCodeAt(0))
        form.append('image', new Blob([bytes], { type: r.mime_type }), 'input.' + r.mime_type.split('/')[1])
      }
      body = form
    } else {
      headers['Content-Type'] = 'application/json'
      path = '/v1/images/generations'
      body = JSON.stringify(fields)
    }
  }
  const res = await fetch(buildGatewayUrl(path), {
    method: 'POST',
    signal,
    headers,
    body,
    redirect: 'error',
    credentials: 'omit'
  })
  if (!res.ok) throw new Error('HTTP ' + res.status)
  const data = await res.json()
  if (gemini) {
    const part = data.candidates?.[0]?.content?.parts?.find(
      (p: { inlineData?: unknown }) => p.inlineData
    )?.inlineData
    if (part?.data) return 'data:' + part.mimeType + ';base64,' + part.data
  } else {
    const image = data.data?.[0]
    if (image?.b64_json) return 'data:image/png;base64,' + image.b64_json
    if (image?.url && /^https:\/\//.test(image.url)) return String(image.url)
  }
  throw new Error('No image in response')
}
