import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { listBatchImageModels } from '../batchImage'

vi.mock('../client', async () => ({ buildGatewayUrl: (await import('../url')).buildGatewayUrl }))

const fetchMock = vi.fn()
const path = location.origin + '/v1/images/batches/models'
const canvas = { keyId: 2, groupId: 17, signal: new AbortController().signal }
const list = { object: 'list', data: [{ id: 'studio/poster', object: 'image.batch.model', provider: 'vertex' }] }
const catalog = { ...list, key_id: 2, group_id: 17 }

describe('listBatchImageModels', () => {
  beforeEach(() => { vi.stubGlobal('fetch', fetchMock) })
  afterEach(() => {
    vi.unstubAllGlobals()
    fetchMock.mockReset()
  })

  it('fetches a fresh canvas catalog for the selected key and accepts an empty result on refresh', async () => {
    fetchMock.mockResolvedValueOnce(Response.json(catalog)).mockResolvedValueOnce(Response.json({ ...catalog, data: [] }))
    expect(await listBatchImageModels('dummy', canvas)).toMatchObject(list)
    expect((await listBatchImageModels('dummy', canvas)).data).toEqual([])
    expect(fetchMock).toHaveBeenCalledTimes(2)
    for (const [url, init] of fetchMock.mock.calls) {
      expect(url).toBe(path + '?scope=canvas')
      expect(init.method ?? 'GET').toBe('GET')
      expect(init).toMatchObject({
        headers: { Authorization: 'Bearer dummy' }, mode: 'same-origin',
        credentials: 'omit', redirect: 'error', cache: 'no-store'
      })
      expect(init.body).toBeUndefined()
      expect(init.signal).toBe(canvas.signal)
    }
  })

  it.each([
    { key_id: 3 }, { key_id: undefined }, { group_id: 18 }, { group_id: undefined },
    { data: null }, { data: {} }
  ])('rejects an invalid canvas reply %o without retrying the unscoped endpoint', async fields => {
    fetchMock.mockResolvedValueOnce(Response.json({ ...catalog, ...fields }))
    await expect(listBatchImageModels('dummy', canvas)).rejects.toThrow('Invalid batch model catalog')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('uses the original unscoped endpoint without requiring canvas metadata for other clients', async () => {
    fetchMock.mockResolvedValueOnce(Response.json(list))
    expect(await listBatchImageModels('other')).toEqual(list)
    expect(fetchMock).toHaveBeenCalledWith(path, expect.objectContaining({ headers: { Authorization: 'Bearer other' } }))
  })

  it('propagates an aborted canvas lookup without issuing a second request', async () => {
    const controller = new AbortController()
    fetchMock.mockImplementationOnce((_, init) => new Promise((_, reject) => {
      init.signal.addEventListener('abort', () => reject(init.signal.reason), { once: true })
    }))
    const pending = listBatchImageModels('dummy', { ...canvas, signal: controller.signal })
    controller.abort()
    await expect(pending).rejects.toBe(controller.signal.reason)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('preserves the gateway error status and request ID for a denied catalog', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ error: { code: 'FORBIDDEN', message: 'Denied' } }, {
      status: 403, headers: { 'X-Request-Id': 'req-1' }
    }))
    await expect(listBatchImageModels('dummy', canvas)).rejects.toMatchObject({
      code: 'FORBIDDEN', status: 403, requestId: 'req-1'
    })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})
