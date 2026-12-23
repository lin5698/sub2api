import { expect, test } from '@playwright/test'
import type { Project } from '../../src/components/portal/projects'

const modulePath = '/src/components/portal/projects.ts'
const sample: Project = {
  id: 'a', title: 'Lake', x: 28, y: -70, zoom: 1.2,
  shots: [{
    localId: 's1', custom_id: 'shot_1', prompt: 'Morning', output_count: 2,
    x: 100, y: 120, duration: 3,
    reference_images: [{ id: 'r1', mime_type: 'image/png', data: 'YQ==' }],
    outputs: ['data:image/png;base64,YQ==', 'data:image/png;base64,Yg==']
  }]
}

test.beforeEach(async ({ page }) => {
  await page.goto('/e2e/harness/index.html')
})

test('lists v1 titles without loading artwork and migrates only matching covers', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const legacy = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open('sub2-canvas-1', 1)
      request.onupgradeneeded = () => request.result.createObjectStore('projects', { keyPath: 'id' })
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
    const tx = legacy.transaction('projects', 'readwrite')
    const shot = sample.shots[0]
    tx.objectStore('projects').put({ ...sample, shots: [{ ...shot, picture: shot.outputs![1] }] })
    tx.objectStore('projects').put({ ...sample, id: 'b', shots: [{ ...shot, picture: 'data:image/png;base64,Yw==' }] })
    await new Promise<void>(resolve => { tx.oncomplete = () => resolve() })
    legacy.close()
    const reads: string[] = []
    for (const op of ['get', 'getAll', 'openCursor'] as const) {
      const original = IDBObjectStore.prototype[op]
      Object.defineProperty(IDBObjectStore.prototype, op, {
        value(this: IDBObjectStore, ...args: unknown[]) {
          reads.push(this.name)
          return Reflect.apply(original, this, args)
        }
      })
    }
    const db = await openProjects(1)
    const list = await db.list()
    const initialReads = reads.slice()
    const a = await db.load('a')
    const b = await db.load('b')
    a.title = 'Updated'
    await db.save(a)
    const reloaded = await db.load('a')
    db.close()
    return { list, initialReads, a: reloaded, b }
  }, { modulePath, sample })
  expect(result.list).toEqual([{ id: 'a', title: 'Lake' }, { id: 'b', title: 'Lake' }])
  expect(result.initialReads).toEqual(['summaries'])
  expect(result.a).toMatchObject({ title: 'Updated', x: 28, y: -70, zoom: 1.2 })
  expect(result.a.shots[0]).toMatchObject({ ...sample.shots[0], coverIndex: 1, previewIndex: 1 })
  expect(result.b.shots[0].coverIndex).toBeUndefined()
  expect(result.b.shots[0].picture).toBeUndefined()
})

test('round-trips durable media with no runtime URLs or keys and reuses unchanged assets', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const db = await openProjects(8)
    const assetWrites: number[] = []
    const original = IDBObjectStore.prototype.put
    IDBObjectStore.prototype.put = function (value, ...keys) {
      if (this.name === 'assets') {
        const size = value.blob?.size ?? value.bytes.byteLength
        this.transaction.addEventListener('complete', () => assetWrites.push(size))
      }
      return original.call(this, value, ...keys)
    }
    const project = {
      ...sample, selectedId: 's1', mode: 'board',
      settings: { kind: 'video', model: 'grok-imagine-video', keyId: 7, size: '1K', ratio: '1:1', apiKey: 'secret' },
      mediaJobs: {
        done: { source: 's1', request: { kind: 'video', prompt: 'Dawn', model: 'grok-imagine-video', keyId: 7, key: 'secret' },
          state: 'done', taskId: 'video-1', url: 'blob:runtime', blob: new Blob(['clip'], { type: 'video/mp4' }) },
        pending: { source: 's1', request: { kind: 'video', prompt: 'Day', model: 'grok-imagine-video', keyId: 7 },
          state: 'waiting', taskId: 'video-2' }
      }
    }
    await db.save(project)
    project.title = 'Changed'
    await db.save(project)
    await db.save({ ...sample, shots: [{ ...sample.shots[0], outputs: [], reference_images: [] }], id: 'b' }, { activate: false })
    db.close()
    const reopened = await openProjects(8)
    const loaded = await reopened.load('a')
    await reopened.save(loaded)
    const lastId = await reopened.lastId()
    reopened.close()
    const other = await openProjects(9)
    const otherList = await other.list()
    const otherProject = await other.load('a')
    other.close()
    const clip = loaded.mediaJobs.done.blob
    return { loaded, clip: await clip.text(), clipType: clip.type, lastId, otherList, otherProject, assetWrites }
  }, { modulePath, sample })
  expect(result.loaded).toMatchObject({ ...sample, title: 'Changed', selectedId: 's1', mode: 'board' })
  expect(result.loaded.mediaJobs.pending).toMatchObject({ taskId: 'video-2', state: 'waiting' })
  expect(JSON.stringify(result.loaded)).not.toMatch(/secret|blob:runtime/)
  expect(result.clip).toBe('clip')
  expect(result.clipType).toBe('video/mp4')
  expect(result.assetWrites.sort()).toEqual([1, 1, 4])
  expect(result.lastId).toBe('a')
  expect(result.otherList).toEqual([])
  expect(result.otherProject).toBeUndefined()
})

test('rolls back aborted saves, retires removed assets, and lets in-flight writes finish on close', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const db = await openProjects(11)
    await db.save(sample)
    const original = IDBObjectStore.prototype.put
    IDBObjectStore.prototype.put = function (value, ...keys) {
      const request = original.call(this, value, ...keys)
      if (this.name === 'summaries') this.transaction.abort()
      return request
    }
    const edited = { ...sample, title: 'New', shots: [{ ...sample.shots[0], outputs: ['data:image/png;base64,Yw=='] }] }
    const aborted = await db.save(edited).then(() => false, () => true)
    IDBObjectStore.prototype.put = original
    const before = await db.load('a')
    const write = db.save(edited)
    db.close()
    await write
    const reopened = await openProjects(11)
    const after = await reopened.load('a')
    reopened.close()
    const assetCount = await new Promise<number>((resolve, reject) => {
      const request = indexedDB.open('sub2-canvas-11')
      request.onsuccess = () => {
        const tx = request.result.transaction('assets')
        const count = tx.objectStore('assets').count()
        tx.oncomplete = () => { resolve(count.result); request.result.close() }
        tx.onabort = () => reject(tx.error)
      }
      request.onerror = () => reject(request.error)
    })
    return { before, after, aborted, assetCount }
  }, { modulePath, sample })
  expect(result.aborted).toBe(true)
  expect(result.before).toMatchObject({ ...sample })
  expect(result.after).toMatchObject({ title: 'New', shots: [{ outputs: ['data:image/png;base64,Yw=='] }] })
  expect(result.assetCount).toBe(2)
})

test('preserves late results outside the storyboard without rewriting the active project', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const db = await openProjects(12)
    const writes: string[] = []
    const original = IDBObjectStore.prototype.put
    IDBObjectStore.prototype.put = function (value, ...keys) {
      if (this.name === 'assets') {
        const id = (keys[0] as string[])[0]
        this.transaction.addEventListener('complete', () => writes.push(id))
      }
      return original.call(this, value, ...keys)
    }
    const archived = {
      id: 'b', title: 'Archived', x: 0, y: 0, zoom: 1,
      shots: [{ ...sample.shots[0], localId: 'live', outputs: [], reference_images: [] }],
      recovered: [{ ...sample.shots[0], localId: 'deleted', batchResults: { task_04: 1 },
        outputs: ['data:image/png;base64,YQ==', 'data:image/png;base64,Yw=='],
        outputPrompts: ['morning', 'noon'], coverIndex: 0, previewIndex: 1,
        run: { keyId: 7, model: 'image', size: '1K', ratio: '1:1', prompt: 'sky', references: ['r1'], completed: 2 } }]
    }
    await db.save(sample)
    await db.save(archived, { activate: false })
    const loaded = await db.load('b')
    sample.shots[0].prompt = 'Afternoon'
    await db.save(sample)
    db.close()
    return { loaded, writes }
  }, { modulePath, sample })
  expect(result.loaded.shots).toHaveLength(1)
  expect(result.loaded.recovered).toMatchObject([{
    ...sample.shots[0], localId: 'deleted', batchResults: { task_04: 1 },
    outputs: ['data:image/png;base64,YQ==', 'data:image/png;base64,Yw=='],
    outputPrompts: ['morning', 'noon'], coverIndex: 0, previewIndex: 1, run: { completed: 2 }
  }])
  expect(result.writes).toEqual(['a', 'a', 'b', 'b'])
})

test('captures queued edits and rejects broken artwork without changing the last good revision', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const db = await openProjects(14)
    const first = db.save(sample)
    const ref = sample.shots[0].reference_images[0]
    ref.data = 'ZA=='
    ref.mime_type = 'image/jpeg'
    const second = db.save(sample)
    await Promise.all([first, second])
    sample.shots[0].outputs = ['blob:temporary']
    const temporaryRejected = await db.save(sample).then(() => false, () => true)
    sample.shots[0].outputs = ['data:image/png;base64,???']
    const invalidRejected = await db.save(sample).then(() => false, () => true)
    const good = await db.load('a')
    const raw = await new Promise<IDBDatabase>((resolve, reject) => {
      const request = indexedDB.open('sub2-canvas-14')
      request.onsuccess = () => resolve(request.result)
      request.onerror = () => reject(request.error)
    })
    const tx = raw.transaction('assets', 'readwrite')
    tx.objectStore('assets').clear()
    await new Promise<void>(resolve => { tx.oncomplete = () => resolve() })
    raw.close()
    const missingRejected = await db.load('a').then(() => false, () => true)
    db.close()
    return { good, temporaryRejected, invalidRejected, missingRejected }
  }, { modulePath, sample })
  expect(result.good.shots[0].outputs).toEqual(sample.shots[0].outputs)
  expect(result.good.shots[0].reference_images[0]).toMatchObject({ data: 'ZA==', mime_type: 'image/jpeg' })
  expect(result.temporaryRejected).toBe(true)
  expect(result.invalidRejected).toBe(true)
  expect(result.missingRejected).toBe(true)
})

test('saves artwork and video when storage rejects Blobs and preserves queued edits on close', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const db = await openProjects(18)
    const original = IDBObjectStore.prototype.put
    const project = { ...sample, mediaJobs: {
      done: { source: 's1', request: { kind: 'video', prompt: 'Dawn', model: 'grok-imagine-video', keyId: 7 },
        state: 'done', blob: new Blob(['clip'], { type: 'video/mp4' }) }
    } }
    let writes = 0
    IDBObjectStore.prototype.put = function (value, ...keys) {
      if (this.name === 'assets') {
        if (value.blob instanceof Blob) throw new DOMException('Cannot store Blob', 'UnknownError')
        writes++
      }
      return original.call(this, value, ...keys)
    }
    const first = db.save(project)
    project.title = 'Revised'
    const next = db.save(project)
    db.close()
    await Promise.all([first, next])
    const reopened = await openProjects(18)
    const saved = await reopened.load(sample.id)
    const clip = saved.mediaJobs.done.blob
    await reopened.save(saved)
    reopened.close()
    return { title: saved.title, shot: saved.shots[0], type: clip.type, content: await clip.text(), writes }
  }, { modulePath, sample })
  expect(result).toMatchObject({ title: 'Revised', shot: sample.shots[0], type: 'video/mp4', content: 'clip', writes: 3 })
})

test('does not retry quota errors or change saved artwork after a failed write', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const db = await openProjects(19)
    await db.save(sample)
    let attempts = 0
    const original = IDBObjectStore.prototype.put
    IDBObjectStore.prototype.put = function (value, ...keys) {
      if (this.name === 'assets') {
        attempts++
        throw new DOMException('Storage full', 'QuotaExceededError')
      }
      return original.call(this, value, ...keys)
    }
    sample.shots[0].outputs = ['data:image/jpeg;base64,eg==']
    const error = await db.save(sample).then(() => '', (cause: DOMException) => cause.name)
    const saved = await db.load(sample.id)
    db.close()
    return { error, attempts, outputs: saved.shots[0].outputs }
  }, { modulePath, sample })
  expect(result).toEqual({ error: 'QuotaExceededError', attempts: 1, outputs: sample.shots[0].outputs })
})

test('does not replace another tab’s work during an asynchronous storage retry', async ({ page }) => {
  const result = await page.evaluate(async ({ modulePath, sample }) => {
    const { openProjects } = await import(modulePath)
    const first = await openProjects(20)
    const other = await openProjects(20)
    await first.save(sample)
    const original = IDBObjectStore.prototype.put
    IDBObjectStore.prototype.put = function (value, ...keys) {
      if (this.name === 'assets' && value.blob instanceof Blob) {
        throw new DOMException('Cannot store Blob', 'UnknownError')
      }
      return original.call(this, value, ...keys)
    }
    const video = new Blob(['clip'], { type: 'video/mp4' })
    video.arrayBuffer = async () => {
      const newer = await other.load(sample.id)
      newer.title = 'New work'
      newer.shots[0].outputs.push('data:image/jpeg;base64,eg==')
      await other.save(newer)
      return Blob.prototype.arrayBuffer.call(video)
    }
    const project = await first.load(sample.id)
    project.mediaJobs = { done: { source: 's1', request: { kind: 'video', prompt: 'Dawn', model: 'grok-imagine-video', keyId: 7 },
      state: 'done', blob: video } }
    const failed = await first.save(project).then(() => false, () => true)
    const saved = await other.load(sample.id)
    first.close()
    other.close()
    return { failed, title: saved.title, lastOutput: saved.shots[0].outputs.at(-1) }
  }, { modulePath, sample })
  expect(result).toEqual({ failed: true, title: 'New work', lastOutput: 'data:image/jpeg;base64,eg==' })
})
