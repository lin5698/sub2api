import { extractApiErrorCode } from '@/utils/apiError'
import { apiClient } from './client'

export type DeviceReviewStatus = 'pending' | 'approved' | 'rejected' | 'used' | 'expired' | 'missing'
export interface DeviceReview {
  status: DeviceReviewStatus
  operation?: 'login' | 'register'
  expires_at?: string
}

const headers = { 'Cache-Control': 'no-store' }
let initializing: Promise<boolean> | undefined

// The server owns both the device and review cookies. Never generate or store
// a browser identity in JavaScript, or reuse the response on the next visit.
export function initializeDeviceContext(): Promise<boolean> {
  initializing ??= apiClient.get<{ enabled: boolean }>('/auth/device-context', { headers, timeout: 5000 })
    .then(({ data }) => data.enabled)
    .catch((error: unknown) => {
      if ((error as { status?: number })?.status === 404) return false // rolling upgrade
      throw error
    })
    .finally(() => { initializing = undefined })
  return initializing
}

export async function getDeviceReview(reviewRef?: string): Promise<DeviceReview> {
  // Never downgrade a malformed or unknown reference to a different request.
  if (reviewRef !== undefined && !/^[0-9a-f]{64}$/.test(reviewRef)) return { status: 'missing' }
  try {
    const { data } = await apiClient.get<DeviceReview | null>('/auth/device-review', {
      headers,
      ...(reviewRef ? { params: { review_ref: reviewRef } } : {}),
    })
    return data ?? { status: 'missing' }
  } catch (error) {
    if (extractApiErrorCode(error) === 'DEVICE_REVIEW_NOT_FOUND') return { status: 'missing' }
    throw error
  }
}
