import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getDeviceReview, initializeDeviceContext } from '../deviceGuard'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../client', () => ({ apiClient: { get } }))

describe('authentication device context', () => {
  beforeEach(() => { get.mockReset() })

  it('shares a request only while it is in flight and never caches a policy decision', async () => {
    get.mockResolvedValueOnce({ data: { enabled: true } }).mockResolvedValueOnce({ data: { enabled: false } })
    const first = initializeDeviceContext()
    const second = initializeDeviceContext()
    expect(await Promise.all([first, second])).toEqual([true, true])
    expect(get).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledWith('/auth/device-context', expect.objectContaining({
      headers: { 'Cache-Control': 'no-store' }
    }))
    expect(await initializeDeviceContext()).toBe(false)
    expect(get).toHaveBeenCalledTimes(2)
  })

  it('accepts a legacy server but surfaces outages and allows a fresh retry', async () => {
    get.mockRejectedValueOnce({ status: 404 }).mockRejectedValueOnce({ status: 503 })
      .mockResolvedValueOnce({ data: { enabled: true } })
    expect(await initializeDeviceContext()).toBe(false)
    await expect(initializeDeviceContext()).rejects.toMatchObject({ status: 503 })
    expect(await initializeDeviceContext()).toBe(true)
  })

  it('does not retry unknown or malformed review references against the newest request', async () => {
    const ref = 'f'.repeat(64)
    get.mockResolvedValueOnce({ data: null })
    expect(await getDeviceReview(ref)).toEqual({ status: 'missing' })
    expect(get).toHaveBeenCalledWith('/auth/device-review', expect.objectContaining({ params: { review_ref: ref } }))
    expect(await getDeviceReview('invalid')).toEqual({ status: 'missing' })
    expect(await getDeviceReview('')).toEqual({ status: 'missing' })
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('checks only this browser’s review and never treats an unavailable service as an approval', async () => {
    get.mockResolvedValueOnce({ data: { status: 'approved', operation: 'login' } })
      .mockRejectedValueOnce({ reason: 'DEVICE_REVIEW_NOT_FOUND' }).mockRejectedValueOnce({ status: 503 })
    expect(await getDeviceReview()).toEqual({ status: 'approved', operation: 'login' })
    expect(get).toHaveBeenCalledWith('/auth/device-review', expect.objectContaining({
      headers: { 'Cache-Control': 'no-store' }
    }))
    expect(await getDeviceReview()).toEqual({ status: 'missing' })
    await expect(getDeviceReview()).rejects.toMatchObject({ status: 503 })
  })
})
