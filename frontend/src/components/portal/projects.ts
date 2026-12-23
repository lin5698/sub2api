import { toRaw } from 'vue'
import type { BatchImageReferenceImage } from '@/api/batchImage'
import type { StoredMediaJob } from '../mediaCanvas/useMediaJobs'

export type ImageSettings = {
  keyId: number
  groupId?: number
  model: string
  size: '1K' | '2K' | '4K'
  ratio: string
}

export type Shot = {
  localId: string
  custom_id: string
  prompt: string
  output_count: number
  reference_images: BatchImageReferenceImage[]
  x: number
  y: number
  duration: number
  picture?: string
  outputs?: string[]
  coverIndex?: number
  previewIndex?: number
  referenceSources?: Record<string, string>
  batchResults?: Record<string, number>
  outputPrompts?: string[]
  run?: ImageSettings & {
    prompt: string
    references: string[]
    completed: number
    failure?: string
    pending?: boolean
    uncertain?: boolean
  }
}

export interface Project {
  id: string
  title: string
  shots: Shot[]
  recovered?: Shot[]
  zoom: number
  x: number
  y: number
  selectedId?: string
  mode?: 'studio' | 'board' | 'gallery'
  settings?: ImageSettings & { kind: 'direct' | 'batch' | 'video' }
  mediaJobs?: Record<string, StoredMediaJob>
}

export type ProjectSummary = Pick<Project, 'id' | 'title'>

type Asset = { id: string; blob: Blob; media: boolean }
type StoredAsset = Asset | { id: string; bytes: ArrayBuffer; type: string; media: boolean }
type AssetIds = Map<string | Blob, string>
type ProjectDocument = Omit<Project, 'mediaJobs'> & {
  mediaJobs?: Record<string, Omit<StoredMediaJob, 'blob'> & { assetId?: string }>
}

// Rebuilding and hashing every reference's base64 string on each autosave is expensive even
// when no bytes are written. A weak cache follows the lifetime of the reference itself.
const referenceUrls = new WeakMap<BatchImageReferenceImage, { data: string; mime: string; url: string }>()
function referenceUrl(reference: BatchImageReferenceImage) {
  const cached = referenceUrls.get(reference)
  const { data, mime_type: mime } = reference
  if (!data) return
  if (cached && cached.data === data && cached.mime === mime) return cached.url
  const url = 'data:' + mime + ';base64,' + data
  referenceUrls.set(reference, { data, mime, url })
  return url
}

// Store only the editable fields. In particular neither an API key from the key picker nor a
// temporary object URL created by the media player belongs in an IndexedDB snapshot.
function snapshot(project: Project, previous?: AssetIds) {
  const assets: AssetIds = new Map()
  function assetId(value: string | Blob) {
    const id = assets.get(value) ?? previous?.get(value) ?? crypto.randomUUID()
    assets.set(value, id)
    return id
  }
  function image(value: string) {
    if (value.startsWith('https://')) return value
    if (!value.startsWith('data:image/')) throw new Error('Invalid project image')
    return assetId(value)
  }
  function encodeShot(shot: Shot): Shot {
    const { run } = shot
    return {
      localId: shot.localId, custom_id: shot.custom_id, prompt: shot.prompt, output_count: shot.output_count,
      x: shot.x, y: shot.y, duration: shot.duration,
      coverIndex: shot.coverIndex, previewIndex: shot.previewIndex,
      outputs: shot.outputs?.map(image),
      outputPrompts: shot.outputPrompts?.slice(),
      batchResults: shot.batchResults && { ...shot.batchResults },
      referenceSources: shot.referenceSources && { ...shot.referenceSources },
      reference_images: shot.reference_images.map(ref => {
        const { id, type, mime_type, file_uri } = ref
        const url = referenceUrl(ref)
        return { id, type, mime_type, file_uri, data: url && image(url) }
      }),
      run: run && {
        keyId: run.keyId, groupId: run.groupId, model: run.model, size: run.size, ratio: run.ratio, prompt: run.prompt,
        references: run.references.slice(), completed: run.completed, failure: run.failure,
        pending: run.pending, uncertain: run.uncertain
      }
    }
  }
  const { id, title, x, y, zoom, selectedId, mode, settings, mediaJobs } = project
  const document: ProjectDocument = {
    id, title, x, y, zoom, selectedId, mode,
    settings: settings && {
      kind: settings.kind, keyId: settings.keyId, groupId: settings.groupId, model: settings.model, size: settings.size, ratio: settings.ratio
    },
    shots: project.shots.map(encodeShot),
    recovered: project.recovered?.map(encodeShot),
    mediaJobs: mediaJobs && Object.fromEntries(Object.entries(mediaJobs).map(([id, job]) => {
      const { source, request, state, taskId, filename, blob } = job
      const { kind, model, prompt, keyId } = request
      return [id, { source, request: { kind, model, prompt, keyId }, state, taskId, filename,
        assetId: blob && assetId(blob) }]
    }))
  }
  return { document, assets }
}

function encodeAsset(id: string, value: string | Blob): Asset {
  if (typeof value !== 'string') return { id, blob: value, media: true }
  const separator = value.indexOf(';base64,')
  if (separator < 0) throw new Error('Invalid project image')
  const decoded = atob(value.slice(separator + 8))
  const bytes = new Uint8Array(decoded.length)
  for (let i = 0; i < bytes.length; i++) bytes[i] = decoded.charCodeAt(i)
  const blob = new Blob([bytes], { type: value.slice(5, separator) })
  return { id, blob, media: false }
}

function imageUrl(blob: Blob) {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

async function restore(document: ProjectDocument, stored: StoredAsset[]) {
  const assets: AssetIds = new Map()
  const values = new Map<string, Blob | string>()
  await Promise.all(stored.map(async asset => {
    const { id, media } = asset
    if (!('blob' in asset) && (!(asset.bytes instanceof ArrayBuffer) || typeof asset.type !== 'string')) {
      throw new Error('Invalid project asset')
    }
    const blob = 'blob' in asset ? asset.blob : new Blob([asset.bytes], { type: asset.type })
    const value = media ? blob : await imageUrl(blob)
    assets.set(value, id)
    values.set(id, value)
  }))
  function image(id: string) {
    if (id.startsWith('https://')) return id
    const value = values.get(id)
    if (typeof value !== 'string') throw new Error('Missing project image')
    return value
  }
  for (const shot of [...document.shots, ...(document.recovered ?? [])]) {
    shot.outputs = shot.outputs?.map(image)
    for (const ref of shot.reference_images) {
      if (ref.data) ref.data = image(ref.data).split(',')[1]
    }
  }
  const { mediaJobs, ...rest } = document
  const project: Project = { ...rest }
  if (mediaJobs) {
    project.mediaJobs = Object.fromEntries(Object.entries(mediaJobs).map(([id, { assetId, ...job }]) => {
      if (!assetId) return [id, job]
      const blob = values.get(assetId)
      if (!(blob instanceof Blob)) throw new Error('Missing project media')
      return [id, { ...job, blob }]
    }))
  }
  return { project, assets }
}

// v1 also used picture as a temporary preview for references. Only a result that still exists
// can be selected. Keep the original v1 record intact and write v2 on the next successful save.
function migrateLegacy(project: Project) {
  for (const shot of project.shots) {
    const index = shot.picture ? shot.outputs?.indexOf(shot.picture) : undefined
    if (index !== undefined && index >= 0) shot.coverIndex = shot.previewIndex = index
    delete shot.picture
  }
  return project
}

function complete(tx: IDBTransaction) {
  return new Promise<void>((resolve, reject) => {
    tx.oncomplete = () => resolve()
    tx.onabort = () => reject(tx.error ?? new DOMException('Project transaction aborted', 'AbortError'))
  })
}

// Keys are [project ID, asset ID]. Bound scans to a single project, even in a large workspace.
const assetRange = (id: string) => IDBKeyRange.bound([id], [id, []])

// Some WebKit sessions reject Blob values in IndexedDB. Retry only a rejected asset
// write, after the entire transaction rolls back. Leave storage quota and other errors intact.
async function saveSnapshot(db: IDBDatabase, document: ProjectDocument, assets: AssetIds, activate: boolean) {
  const { id, title } = document
  const additions = new Map<string, StoredAsset>()
  const revisionKey = ['revision', id]
  let originalRevision: number | undefined
  async function commit(allowRetry: boolean) {
    const tx = db.transaction(['summaries', 'documents', 'assets', 'preferences'], 'readwrite')
    const preferences = tx.objectStore('preferences')
    const revision = preferences.get(revisionKey)
    const store = tx.objectStore('assets')
    const keys = store.getAllKeys(assetRange(id))
    let writeError: unknown
    let rejectedBlob = false
    keys.onsuccess = () => {
      try {
        // Conversion releases the transaction lock. Never replay over a newer edit in another tab.
        if (!allowRetry && revision.result !== originalRevision) throw new Error('Project changed during save')
        originalRevision = revision.result
        const existing = new Set((keys.result as string[][]).map(key => key[1]))
        for (const [value, key] of assets) {
          if (!existing.delete(key) && !additions.has(key)) additions.set(key, encodeAsset(key, value))
        }
        for (const [key, asset] of additions) {
          try {
            const request = store.put(asset, [id, key])
            request.onerror = () => { rejectedBlob ||= 'blob' in asset && request.error?.name === 'UnknownError' }
          } catch (error) {
            rejectedBlob = 'blob' in asset && error instanceof DOMException && error.name === 'UnknownError'
            throw error
          }
        }
        for (const key of existing) store.delete([id, key])
        tx.objectStore('documents').put(document)
        preferences.put((originalRevision ?? 0) + 1, revisionKey)
        if (activate) preferences.put(id, 'lastId')
        tx.objectStore('summaries').put({ id, title })
      } catch (error) {
        writeError = error
        tx.abort()
      }
    }
    try {
      await complete(tx)
    } catch (error) {
      if (!allowRetry || !rejectedBlob) throw writeError ?? error
      return false
    }
    return true
  }
  if (await commit(true)) return
  for (const [key, asset] of additions) {
    if ('blob' in asset) {
      const { blob, ...fields } = asset
      additions.set(key, { ...fields, type: blob.type, bytes: await blob.arrayBuffer() })
    }
  }
  await commit(false)
}

export async function openProjects(userId: number) {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open('sub2-canvas-' + userId, 2)
    let blocked = false
    request.onblocked = () => {
      blocked = true
      reject(new Error('Close older canvas tabs before upgrading project storage'))
    }
    request.onupgradeneeded = (event) => {
      const db = request.result
      const summaries = db.createObjectStore('summaries', { keyPath: 'id' })
      db.createObjectStore('documents', { keyPath: 'id' })
      db.createObjectStore('assets')
      db.createObjectStore('preferences')
      if (event.oldVersion === 0) {
        db.createObjectStore('projects', { keyPath: 'id' })
        return
      }
      // The compound index exposes the old titles as keys. No v1 artwork is copied into JS.
      const legacy = request.transaction!.objectStore('projects')
      const cursor = legacy.createIndex('titles', ['id', 'title']).openKeyCursor()
      cursor.onsuccess = () => {
        if (!cursor.result) return
        const [id, title] = cursor.result.key as string[]
        summaries.put({ id, title })
        cursor.result.continue()
      }
    }
    request.onsuccess = () => {
      const db = request.result
      db.onversionchange = () => db.close()
      if (blocked) db.close()
      else resolve(db)
    }
    request.onerror = () => reject(request.error)
  })
  // Background completions must not evict the open project's asset IDs. Release the lookup
  // with the project so switching between many projects doesn't keep their images in memory.
  const assetIds = new WeakMap<Project, AssetIds>()
  // Blob conversion happens outside IndexedDB. Keep writes in invocation order even
  // when a later edit or a close arrives before the first transaction is retried.
  let pending = Promise.resolve()
  return {
    async list(): Promise<ProjectSummary[]> {
      await pending
      const tx = db.transaction('summaries')
      const request = tx.objectStore('summaries').getAll()
      await complete(tx)
      return request.result
    },
    async lastId(): Promise<string | undefined> {
      await pending
      const tx = db.transaction('preferences')
      const request = tx.objectStore('preferences').get('lastId')
      await complete(tx)
      return request.result
    },
    async load(id: string): Promise<Project | undefined> {
      await pending
      const tx = db.transaction(['documents', 'projects', 'assets'])
      const doc = tx.objectStore('documents').get(id)
      const assets = tx.objectStore('assets').getAll(assetRange(id))
      let legacy: IDBRequest<Project | undefined> | undefined
      doc.onsuccess = () => {
        if (!doc.result) legacy = tx.objectStore('projects').get(id)
      }
      await complete(tx)
      const record = doc.result ?? legacy?.result
      if (!record) return
      if (record.id !== id || !Array.isArray(record.shots) || !record.shots.length) {
        throw new Error('Invalid canvas project')
      }
      if (!doc.result) return migrateLegacy(record)
      const restored = await restore(doc.result, assets.result)
      assetIds.set(restored.project, restored.assets)
      return restored.project
    },
    async save(project: Project, { activate = true } = {}) {
      const raw = toRaw(project)
      const { document, assets } = snapshot(raw, assetIds.get(raw))
      // Share IDs with the next queued save even if this transaction hasn't committed yet.
      // The write checks actual persisted keys, so a preceding abort still retries the bytes.
      assetIds.set(raw, assets)
      const write = pending.then(() => saveSnapshot(db, document, assets, activate))
      // A failed save is reported to its caller, but must not block a later retry.
      pending = write.catch(() => undefined)
      return write
    },
    close: () => { void pending.then(() => db.close()) }
  }
}
