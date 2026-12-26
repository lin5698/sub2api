import { ref } from 'vue'
import { initializeDeviceContext, type DeviceReview } from '@/api/deviceGuard'
import { extractApiErrorCode, extractApiErrorMetadata } from '@/utils/apiError'

const deviceErrors = {
  DEVICE_REVIEW_PENDING: 'pending',
  DEVICE_REVIEW_REJECTED: 'rejected',
  DEVICE_REGISTER_LIMIT: 'limit',
  DEVICE_IDENTITY_REQUIRED: 'identity',
  DEVICE_REVIEW_UNAVAILABLE: 'unavailable',
  DEVICE_REVIEW_NOT_FOUND: 'missing',
} as const

type IdentityNotice = 'identity' | 'registerUnverified' | 'registerWithOAuth'
export interface DeviceNotice {
  status: DeviceReview['status'] | (typeof deviceErrors)[keyof typeof deviceErrors] | IdentityNotice
  reviewRef?: string
  latest?: boolean
  operation?: DeviceReview['operation']
  expires_at?: string
}

export function useDeviceGuard(onInterrupted: () => void) {
  const deviceNotice = ref<DeviceNotice>()
  const deviceEnabled = ref(false)
  const devicePreparing = ref(false)
  const deviceUnavailable = ref(false)

  async function prepareDevice() {
    if (localStorage.getItem('auth_token')) return
    devicePreparing.value = true
    try {
      deviceEnabled.value = await initializeDeviceContext()
      deviceUnavailable.value = false
    } catch {
      // A failed preflight must not prevent authentication on an unguarded
      // deployment. The server makes the final decision on every attempt.
      deviceUnavailable.value = true
    } finally {
      devicePreparing.value = false
    }
  }

  function handleDeviceError(error: unknown, identityNotice: IdentityNotice = 'identity'): boolean {
    const code = typeof error === 'string' ? error : extractApiErrorCode(error) ?? (error as { error?: string })?.error
    if (!code || !Object.prototype.hasOwnProperty.call(deviceErrors, code)) return false
    const status = deviceErrors[code as keyof typeof deviceErrors]
    const rawRef = extractApiErrorMetadata(error)?.review_ref
    // Keep references on this page instance, not in shared browser storage.
    deviceNotice.value = {
      status: status === 'identity' ? identityNotice : status,
      reviewRef: rawRef == null ? undefined : typeof rawRef === 'string' ? rawRef : '',
    }
    deviceUnavailable.value = false
    onInterrupted()
    return true
  }

  return { deviceEnabled, deviceNotice, devicePreparing, deviceUnavailable, prepareDevice, handleDeviceError }
}
