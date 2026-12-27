import { apiClient } from '../client'
import type { PaginatedResponse } from '@/types'
import type {
  LocalCaptchaAction, LocalCaptchaEnvironment, LocalCaptchaInput, LocalCaptchaKind, LocalCaptchaSample,
} from '@/api/localCaptcha'

export const verificationStatuses = [
  'pending', 'passed', 'failed', 'expired', 'limited', 'approved', 'rejected', 'error',
] as const
export type VerificationStatus = typeof verificationStatuses[number]
export type EnvironmentCheck = 'platform' | 'language' | 'timezone' | 'touch'

export interface VerificationRecord {
  id: string
  created_at: string
  expires_at?: string
  action: LocalCaptchaAction
  kind: LocalCaptchaKind | 'assist' | 'trusted'
  status: VerificationStatus
  mode: 'adaptive' | 'always'
  masked_target?: string
  reason: string
  input?: LocalCaptchaInput
  elapsed_ms: number
  moves: number
  trace?: LocalCaptchaSample[]
  environment?: Partial<LocalCaptchaEnvironment>
  checks?: Partial<Record<EnvironmentCheck, boolean>>
  reviewed_by?: number
  review_note?: string
}

const endpoint = '/admin/local-captcha/records'
export const verificationRecordsAPI = {
  async list(params: { page: number; page_size: number; status: VerificationStatus | '' }) {
    const { data } = await apiClient.get<PaginatedResponse<VerificationRecord>>(endpoint, { params })
    return data
  },
  async decide(id: string, approve: boolean, reason: string) {
    const { data } = await apiClient.post<{ status: 'approved' | 'rejected' }>(
      endpoint + '/' + encodeURIComponent(id) + '/decision', { approve, reason },
    )
    return data
  },
}
