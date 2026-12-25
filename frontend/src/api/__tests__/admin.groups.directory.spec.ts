import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getAll, getAllIncludingInactive } from '@/api/admin/groups'
import { listGroups as getAuditGroups } from '@/features/prompt-audit/api'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get } }))

const gemini = { id: 12, name: 'Gemini', platform: 'gemini', status: 'active' }
const inactive = { ...gemini, id: 13, status: 'inactive' }
const page = (items: typeof gemini[], total = items.length, current = 1) => ({
  data: { items, total, page: current, page_size: 1, pages: Math.max(1, total) }
})

describe('admin group directory', () => {
  beforeEach(() => get.mockReset())

  it('keeps a valid empty response distinct from a failed request', async () => {
    get.mockResolvedValueOnce({ data: [] })
    await expect(getAll()).resolves.toEqual([])
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('keeps a healthy scoped read on a single request', async () => {
    get.mockResolvedValueOnce({ data: [gemini] })
    await expect(getAll('gemini')).resolves.toEqual([gemini])
    expect(get).toHaveBeenCalledWith('/admin/groups/all', { params: { platform: 'gemini' } })
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('accepts a genuinely empty paginated response', async () => {
    get.mockRejectedValueOnce({ status: 408 }).mockResolvedValueOnce(page([]))
    await expect(getAll()).resolves.toEqual([])
  })

  it.each([null, {status: 200, code: 123}, {status: 503, retry_after_seconds: 15}])('does not retry an unknown, business or deferred error (%j)', async (error) => {
    get.mockRejectedValueOnce(error)
    await expect(getAll()).rejects.toBe(error)
    expect(get).toHaveBeenCalledTimes(1)
  })

  it.each([{ pages: 2 }, { page_size: 0 }, { page_size: undefined }, { page: 0 }])('rejects inconsistent page metadata (%j)', async (metadata) => {
    get.mockRejectedValueOnce({ status: 502 }).mockResolvedValueOnce({ data: { ...page([gemini]).data, ...metadata } })
    await expect(getAll()).rejects.toThrow()
  })

  it('never replaces a scoped list with groups from another platform', async () => {
    const other = { ...gemini, platform: 'openai' }
    get.mockResolvedValueOnce({ data: [other] }).mockResolvedValueOnce(page([other]))
    await expect(getAll('gemini')).rejects.toThrow()
  })

  it('recovers after a timeout with the full active directory, in order and scoped by platform', async () => {
    const second = { ...gemini, id: 20 }
    get.mockRejectedValueOnce({ status: 0, code: 'ECONNABORTED' })
      .mockResolvedValueOnce(page([gemini], 2))
      .mockResolvedValueOnce(page([second], 2, 2))
    await expect(getAll('gemini')).resolves.toEqual([gemini, second])
    for (const [index, [url, { params }]] of get.mock.calls.slice(1).entries()) {
      expect(url).toBe('/admin/groups')
      expect(params).toMatchObject({ page: index + 1, status: 'active', platform: 'gemini' })
    }
    expect(get).toHaveBeenCalledTimes(3)
  })

  it.each([getAllIncludingInactive, getAuditGroups])('keeps disabled groups when recovering historical filters (%s)', async (load) => {
    get.mockRejectedValueOnce({ status: 502 }).mockResolvedValueOnce(page([inactive]))
    await expect(load()).resolves.toEqual([inactive])
    expect(get.mock.calls.map(([url, { params }]) => [url, params.page_size, params.status])).toEqual([
      ['/admin/groups', 1000, undefined], ['/admin/groups', 100, undefined]
    ])
  })

  it('uses the post-filter total for a simple-mode history even when /all would look complete', async () => {
    const groups = Array.from({ length: 1000 }, (_, i) => ({ ...inactive, id: i + 1 }))
    get.mockImplementationOnce(async (url: string) => url === '/admin/groups/all'
      ? { data: groups.slice(0, 999) }
      : { data: { items: groups, total: 1000, page: 1, page_size: 1000, pages: 1 } })
    const result = await getAllIncludingInactive()
    expect(result).toHaveLength(1000)
    expect(result.at(-1)).toEqual(groups[999])
    expect(get).toHaveBeenCalledOnce()
  })

  it('does not retry a rejected historical read or restart an incomplete second page', async () => {
    get.mockRejectedValueOnce({ status: 403 })
    await expect(getAllIncludingInactive()).rejects.toMatchObject({ status: 403 })
    expect(get).toHaveBeenCalledOnce()
    get.mockResolvedValueOnce(page([inactive], 2)).mockRejectedValueOnce({ status: 503 })
    await expect(getAllIncludingInactive()).rejects.toMatchObject({ status: 503 })
    expect(get).toHaveBeenCalledTimes(3)
  })

  it.each([401, 403, 423, 429])('propagates HTTP %i without a second request', async (status) => {
    const failure = { status }
    get.mockRejectedValueOnce(failure)
    await expect(getAll()).rejects.toBe(failure)
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('recovers historical groups beyond the server limit of the include_inactive endpoint', async () => {
    const groups = Array.from({ length: 1001 }, (_, i) => ({ ...inactive, id: i + 1 }))
    for (let i = 0; i < groups.length; i += 1000) {
      get.mockResolvedValueOnce({ data: { items: groups.slice(i, i + 1000), total: 1001, page: 1 + i / 1000, page_size: 1000, pages: 2 } })
    }
    const result = await getAllIncludingInactive()
    expect(result).toHaveLength(1001)
    expect(result.at(-1)).toEqual(groups[1000])
    expect(get.mock.calls[1][1].params.status).toBeUndefined()
  })

  it('does not retry cancellation', async () => {
    const cancelled = { code: 'ERR_CANCELED', status: 0 }
    get.mockRejectedValueOnce(cancelled)
    await expect(getAll()).rejects.toBe(cancelled)
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('does not hand a non-JSON response to a selector', async () => {
    get.mockResolvedValueOnce({ data: '<html>unavailable</html>' }).mockResolvedValueOnce(page([gemini]))
    await expect(getAll()).resolves.toEqual([gemini])
  })

  it('never presents a partial catalog when the second page fails', async () => {
    const error = { status: 503, message: 'unavailable' }
    get.mockRejectedValueOnce({ status: 504 }).mockResolvedValueOnce(page([gemini], 2)).mockRejectedValueOnce(error)
    await expect(getAll()).rejects.toBe(error)
    expect(get).toHaveBeenCalledTimes(3)
  })

  it.each([page([gemini], 2, 2), page([], 2, 2), page([inactive], 2, 2)])('rejects a repeated, incomplete or out-of-scope page', async (last) => {
    get.mockRejectedValueOnce({ status: 502 }).mockResolvedValueOnce(page([gemini], 2)).mockResolvedValueOnce(last)
    await expect(getAll()).rejects.toThrow()
    expect(get).toHaveBeenCalledTimes(3)
  })
})
