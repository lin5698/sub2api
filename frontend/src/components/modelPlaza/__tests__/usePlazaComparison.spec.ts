import { flushPromises } from '@vue/test-utils'
import { effectScope, reactive, shallowRef } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getMatrix, type MonitorMatrixResponse, type MonitorMatrixRow } from '@/api/channelMonitorV2'
import { apiClient } from '@/api/client'
import { getAvailable } from '@/api/groups'
import { getPlazaEstimates, type ModelPlazaGroup, type PlazaEstimate } from '@/api/modelPlaza'
import { usePlazaComparison } from '../usePlazaComparison'

vi.mock('@/api/channelMonitorV2', () => ({ getMatrix: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get: vi.fn() } }))
vi.mock('@/api/groups', () => ({ getAvailable: vi.fn() }))
vi.mock('@/api/modelPlaza', () => ({ getPlazaEstimates: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/utils/featureFlags', () => ({ isChannelMonitorV2Mode: () => settings.v2 }))

const auth = reactive({ isAuthenticated: true, isAdmin: true, user: { id: 1 } })
const settings = reactive({ v2: true })
const access = vi.mocked(getAvailable)
const matrix = vi.mocked(getMatrix)
const estimates = vi.mocked(getPlazaEstimates)
let activeScope: ReturnType<typeof effectScope>

function group(id: number, name = 'shared', mode = 'token') {
  return {
    id, platform: 'composite',
    models: [{ platform: 'gemini', name, pricing: { billing_mode: mode } }]
  } as ModelPlazaGroup
}
function allowed(...ids: number[]) {
  return ids.map(id => ({ id })) as Awaited<ReturnType<typeof getAvailable>>
}
function row(group_id: number, model = 'shared', platform = 'gemini', has_samples = true) {
  return {
    group_id, model, platform, health: { overall: 'unknown' },
    metrics: { has_samples, request_count: 0, success_rate: 0, cache_rate: 0, cache_rate_available: true }
  } as MonitorMatrixRow
}
function results(...items: MonitorMatrixRow[]) {
  return {
    items, group_by: 'platform_group_model',
    coverage: { coverage_complete: false, data_through: '2026-12-01T10:00:00Z' }
  } as MonitorMatrixResponse
}
function quote(group_id: number, price_per_million = 0): PlazaEstimate {
  return { group_id, price_per_million, change_percent: null, hours: [], full_window: false, as_of: '' }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
function open(initial = [group(1)]) {
  const groups = shallowRef(initial)
  return { groups, ...activeScope.run(() => usePlazaComparison(groups))! }
}

beforeEach(() => {
  activeScope = effectScope()
  auth.isAuthenticated = true
  auth.user.id = 1
  settings.v2 = true
  access.mockReset().mockResolvedValue(allowed(1, 2))
  matrix.mockReset().mockResolvedValue(results(row(1)))
  estimates.mockReset().mockResolvedValue({ items: [quote(1)] })
})
afterEach(() => activeScope.stop())

describe('usePlazaComparison', () => {
  it('passes the scope and cancellation through the real user API adapters, even when viewing as admin', async () => {
    const [groupsAPI, monitorAPI, plazaAPI] = await Promise.all([
      vi.importActual<typeof import('@/api/groups')>('@/api/groups'),
      vi.importActual<typeof import('@/api/channelMonitorV2')>('@/api/channelMonitorV2'),
      vi.importActual<typeof import('@/api/modelPlaza')>('@/api/modelPlaza')
    ])
    access.mockImplementationOnce(groupsAPI.getAvailable)
    matrix.mockImplementationOnce(monitorAPI.getMatrix)
    estimates.mockImplementationOnce(plazaAPI.getPlazaEstimates)
    vi.mocked(apiClient.get).mockResolvedValueOnce({ data: allowed(1) }).mockResolvedValueOnce({ data: results(row(1)) })
    vi.mocked(apiClient.get).mockResolvedValueOnce({ data: { items: [quote(1)] } })

    const { groups, comparison } = open([group(1), group(2)])
    await flushPromises()
    expect(comparison.value).toMatchObject({ access: 'ready', monitor: 'ready', estimates: 'ready' })
    const signal = access.mock.calls[0][0]
    expect(apiClient.get).toHaveBeenCalledWith('/groups/available', { signal })
    expect(apiClient.get).toHaveBeenCalledWith('/channel-monitor-v2/matrix', expect.objectContaining({
      signal, params: { range: '24h', platform: ['gemini'], model: ['shared'], group_id: [1], group_by: 'platform_group_model' }
    }))
    expect(apiClient.get).toHaveBeenCalledWith('/model-plaza/estimates', {
      params: { platform: 'gemini', model: 'shared', group_id: '1' }, signal
    })
    groups.value = []
    await flushPromises()
    expect(signal?.aborted).toBe(true)
  })

  it('does not request private data for guests or a closed detail, or send an empty group filter', async () => {
    auth.isAuthenticated = false
    const { groups, comparison } = open()
    await flushPromises()
    expect(access).not.toHaveBeenCalled()
    groups.value = []
    auth.isAuthenticated = true
    await flushPromises()
    expect(access).not.toHaveBeenCalled()
    groups.value = [group(3)]
    await flushPromises()
    expect(comparison.value.access).toBe('ready')
    expect(comparison.value.available.size).toBe(0)
    expect(matrix).not.toHaveBeenCalled()
    expect(estimates).not.toHaveBeenCalled()
  })

  it('batches only eligible groups on the user endpoint and retains exact, redacted rows and coverage', async () => {
    access.mockResolvedValue(allowed(1, 2, 4))
    const noSamples = row(2, 'shared', 'gemini', false)
    const response = results(row(1), noSamples, row(1, '__other__'), row(1, 'another'),
      row(1, 'shared', 'openai'), row(3), row(4))
    matrix.mockResolvedValue(response)
    estimates.mockResolvedValue({ items: [quote(1), quote(2), quote(3), quote(4)] })
    const { comparison } = open([group(1), group(2, 'shared', 'image'), group(3), group(1)])
    await flushPromises()
    expect([...comparison.value.available]).toEqual([1, 2])
    expect(matrix).toHaveBeenCalledTimes(1)
    expect(matrix).toHaveBeenCalledWith({ range: '24h', platforms: ['gemini'], groupIds: [1, 2],
      models: ['shared'] }, 'platform_group_model', false, expect.any(AbortSignal))
    expect(estimates).toHaveBeenCalledTimes(1)
    expect(estimates).toHaveBeenCalledWith('gemini', 'shared', [1], expect.any(AbortSignal))
    expect(comparison.value.metrics).toEqual(new Map([[1, row(1)], [2, noSamples]]))
    expect(comparison.value.coverage).toEqual(response.coverage)
    expect(comparison.value.quotes).toEqual(new Map([[1, quote(1)]]))
  })

  it('keeps access available without V2, and skips token estimates for per-request models', async () => {
    settings.v2 = false
    const { comparison } = open([group(1, 'shared', 'per_request')])
    await flushPromises()
    expect(comparison.value.available.has(1)).toBe(true)
    expect(matrix).not.toHaveBeenCalled()
    settings.v2 = true
    await flushPromises()
    expect(comparison.value.monitor).toBe('ready')
    expect(comparison.value.estimates).toBe('idle')
    expect(estimates).not.toHaveBeenCalled()
  })

  it('distinguishes permission errors from a successful empty result and retries from access', async () => {
    access.mockRejectedValueOnce(new Error('offline'))
    const { comparison, retry } = open()
    await flushPromises()
    expect(comparison.value.access).toBe('error')
    expect(matrix).not.toHaveBeenCalled()
    expect(estimates).not.toHaveBeenCalled()
    retry()
    await flushPromises()
    expect(comparison.value).toMatchObject({ access: 'ready', monitor: 'ready', estimates: 'ready' })
  })

  it('keeps successful estimates when monitoring fails and vice versa', async () => {
    matrix.mockRejectedValueOnce(new Error('monitor unavailable'))
    estimates.mockRejectedValueOnce(new Error('quotes unavailable')).mockResolvedValueOnce({ items: [quote(1)] })
    const { comparison, retry } = open()
    await flushPromises()
    expect(comparison.value).toMatchObject({ access: 'ready', monitor: 'error', estimates: 'error' })
    matrix.mockRejectedValueOnce(new Error('monitor unavailable'))
    retry()
    await flushPromises()
    expect(comparison.value).toMatchObject({ monitor: 'error', estimates: 'ready' })
    expect(comparison.value.quotes.get(1)).toEqual(quote(1))
    estimates.mockRejectedValueOnce(new Error('quotes unavailable'))
    retry()
    await flushPromises()
    expect(comparison.value).toMatchObject({ monitor: 'ready', estimates: 'error' })
    expect(comparison.value.metrics.get(1)).toEqual(row(1))
  })

  it('cancels a pending permission request on close and ignores it even if it resolves later', async () => {
    const pending = deferred<Awaited<ReturnType<typeof getAvailable>>>()
    access.mockReturnValueOnce(pending.promise)
    const { groups, comparison } = open()
    expect(comparison.value.access).toBe('loading')
    groups.value = []
    await flushPromises()
    expect(access.mock.calls[0][0]?.aborted).toBe(true)
    pending.resolve(allowed(1))
    await flushPromises()
    expect(comparison.value.access).toBe('idle')
    expect(matrix).not.toHaveBeenCalled()
    expect(estimates).not.toHaveBeenCalled()
  })

  it('aborts both queries on model changes and drops late successes and failures', async () => {
    const oldMatrix = deferred<MonitorMatrixResponse>()
    const oldEstimates = deferred<{ items: PlazaEstimate[] }>()
    matrix.mockReturnValueOnce(oldMatrix.promise).mockResolvedValueOnce(results(row(1, 'replacement')))
    estimates.mockReturnValueOnce(oldEstimates.promise)
    const { groups, comparison } = open()
    await flushPromises()
    expect(comparison.value).toMatchObject({ monitor: 'loading', estimates: 'loading' })
    groups.value = [group(1, 'replacement')]
    await flushPromises()
    expect(matrix.mock.calls[0][3]?.aborted).toBe(true)
    expect(estimates.mock.calls[0][3]?.aborted).toBe(true)
    oldMatrix.reject(new Error('stale'))
    oldEstimates.resolve({ items: [quote(1, 99)] })
    await flushPromises()
    expect(comparison.value.monitor).toBe('ready')
    expect(comparison.value.metrics.get(1)?.model).toBe('replacement')
    expect(comparison.value.quotes.get(1)?.price_per_million).toBe(0)
    activeScope.stop()
    expect(matrix.mock.calls[1][3]?.aborted).toBe(true)
    expect(estimates.mock.calls[1][3]?.aborted).toBe(true)
  })

  it('clears private results on identity changes and never accepts a late permission error after logout', async () => {
    const { comparison } = open()
    await flushPromises()
    expect(comparison.value.quotes.size).toBe(1)
    const pending = deferred<Awaited<ReturnType<typeof getAvailable>>>()
    access.mockReturnValueOnce(pending.promise)
    auth.user.id++
    await flushPromises()
    expect(comparison.value.access).toBe('loading')
    expect(comparison.value.available.size).toBe(0)
    expect(comparison.value.metrics.size).toBe(0)
    expect(comparison.value.quotes.size).toBe(0)
    expect(comparison.value.coverage).toBeUndefined()
    auth.isAuthenticated = false
    await flushPromises()
    pending.reject(new Error('stale'))
    await flushPromises()
    expect(comparison.value.access).toBe('idle')
    expect(access).toHaveBeenCalledTimes(2)
  })
})
