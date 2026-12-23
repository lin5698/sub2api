import { BatchRecoveryError, type BatchIntent } from './recovery'

export type PendingBatch = { id: string; keyId: number; title: string; count: number }
export type BatchReceipt = {
  id: string
  rootId: string
  requestId: string
  keyId: number
  projectId?: string
  state: 'active' | 'done'
}

function completed(tx: IDBTransaction) {
  return new Promise<void>((resolve, reject) => {
    tx.oncomplete = () => resolve()
    tx.onabort = () => reject(tx.error ?? new BatchRecoveryError('storageUnavailable'))
  })
}

function result<T>(request: IDBRequest<T>) {
  return new Promise<T>((resolve, reject) => {
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error)
  })
}

// Only 'inputs' contains original prompts and reference bytes. All history and
// resume scans read small receipts, scoped to the signed-in user and key ID.
export function batchStorage(userId: number) {
  let connection: Promise<IDBDatabase> | undefined
  async function database() {
    if (!userId || typeof indexedDB === 'undefined') throw new BatchRecoveryError('storageUnavailable')
    if (!connection) {
      connection = new Promise<IDBDatabase>((resolve, reject) => {
        const request = indexedDB.open('sub2-batch-images-' + userId, 1)
        request.onupgradeneeded = () => {
          const db = request.result
          db.createObjectStore('inputs', { keyPath: 'id' })
          db.createObjectStore('pending', { keyPath: 'keyId' })
          const receipts = db.createObjectStore('receipts', { keyPath: 'id' })
          receipts.createIndex('byRoot', 'rootId')
          receipts.createIndex('byState', 'state')
        }
        request.onsuccess = () => {
          request.result.onversionchange = () => { request.result.close(); connection = undefined }
          resolve(request.result)
        }
        request.onerror = () => reject(request.error)
      })
    }
    try {
      return await connection
    } catch (error) {
      connection = undefined
      throw error
    }
  }
  async function read<T>(name: string, issue: (store: IDBObjectStore) => IDBRequest<T>) {
    const db = await database()
    return result(issue(db.transaction(name).objectStore(name)))
  }

  // Compare the pending token in the same transaction. Another tab may already
  // have resolved it and started a different request for this key.
  async function resolvePending(pending: PendingBatch, receipt?: BatchReceipt) {
    const db = await database()
    const tx = db.transaction(['pending', 'inputs', 'receipts'], 'readwrite')
    const store = tx.objectStore('pending')
    const request = store.get(pending.keyId)
    request.onsuccess = () => {
      if (request.result?.id !== pending.id) return
      store.delete(pending.keyId)
      if (receipt) tx.objectStore('receipts').put(receipt)
      // Retry references are already present on the original input.
      if (!receipt || receipt.rootId !== receipt.id) tx.objectStore('inputs').delete(pending.id)
    }
    await completed(tx)
  }

  return {
    async pending(): Promise<PendingBatch[]> {
      return read('pending', store => store.getAll())
    },
    async active(): Promise<BatchReceipt[]> {
      return read('receipts', store => store.index('byState').getAll('active'))
    },
    async family(rootId: string): Promise<string[]> {
      return read('receipts', store => store.index('byRoot').getAllKeys(rootId)) as Promise<string[]>
    },
    async input(id: string): Promise<BatchIntent | undefined> {
      return read('inputs', store => store.get(id))
    },
    async original(rootId: string): Promise<BatchIntent | undefined> {
      const receipt: BatchReceipt | undefined = await read('receipts', store => store.get(rootId))
      if (!receipt || receipt.rootId !== rootId) return
      return read('inputs', store => store.get(receipt.requestId))
    },
    async reserve(pending: PendingBatch, intent: BatchIntent) {
      const db = await database()
      const tx = db.transaction(['inputs', 'pending'], 'readwrite')
      try {
        tx.objectStore('pending').add(pending)
        tx.objectStore('inputs').add(intent)
      } catch (error) {
        // A synchronous clone failure does not abort earlier queued writes.
        tx.abort()
        throw error
      }
      try {
        await completed(tx)
      } catch (error) {
        if (error instanceof DOMException && error.name === 'ConstraintError') throw new BatchRecoveryError('pendingRequest')
        throw error
      }
    },
    resolvePending,
    async finish(receipt: BatchReceipt) {
      const db = await database()
      const tx = db.transaction('receipts', 'readwrite')
      const store = tx.objectStore('receipts')
      const request = store.get(receipt.id)
      request.onsuccess = () => {
        // A different tab may have removed the family while delivery was in flight.
        if (request.result?.requestId === receipt.requestId) store.put({ ...receipt, state: 'done' })
      }
      await completed(tx)
    },
    async remove(id: string) {
      const db = await database()
      const tx = db.transaction(['inputs', 'receipts'], 'readwrite')
      const receipts = tx.objectStore('receipts')
      const request = receipts.get(id)
      request.onsuccess = () => {
        const receipt: BatchReceipt | undefined = request.result
        if (!receipt) return
        if (id === receipt.rootId) {
          tx.objectStore('inputs').delete(receipt.requestId)
          const keys = receipts.index('byRoot').getAllKeys(id)
          keys.onsuccess = () => keys.result.forEach(key => receipts.delete(key))
        } else {
          // Retain a tombstone: a hidden success must not become eligible again.
          receipts.put({ ...receipt, state: 'done' })
        }
      }
      await completed(tx)
    },
    close() {
      void connection?.then(db => db.close(), () => undefined)
      connection = undefined
    },
  }
}
