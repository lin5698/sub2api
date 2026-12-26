import { apiClient } from '../client'
import type { PaginatedResponse } from '@/types'

export interface GuardPolicy {
  mode: 'off' | 'observe' | 'enforce'
  register_limit: number | null
  login_limit: number | null
  window_days: number
  register_action: 'review' | 'block'
  review_shared_device: boolean
  review_refund_cluster: boolean
  review_first: boolean
  inviter_limit_7d: number | null
  site_limit_24h: number | null
  allow_redeem: boolean
  allow_admin_credit: boolean
}

export type ReviewType = 'affiliate' | 'device'
export const reviewStatuses = {
  affiliate: ['pending', 'frozen', 'released', 'rejected', 'retry'],
  device: ['pending', 'approved', 'rejected', 'used', 'expired', 'observed'],
} as const

interface ReviewBase {
  id: number
  reason: string
  created_at: string
  reviewed_at?: string
  reviewed_by?: number
  review_note?: string
}

export interface AffiliateReviewEvidence {
  version: number
  mode: 'observe' | 'enforce'
  window_days: number
  evaluated_at: string
  inviter_login_at?: string
  invitee_login_at?: string
  refunded_peers?: number
  last_refund_at?: string
  inviter_used_7d?: number
  inviter_limit_7d?: number
  site_used_24h?: number
  site_limit_24h?: number
}

export interface AffiliateReview extends ReviewBase {
  evidence?: AffiliateReviewEvidence
  status: typeof reviewStatuses.affiliate[number]
  inviter_id: number
  invitee_id: number
  source_kind: string
  source_order_id?: number
  amount: number
  withheld_amount?: number
  reversed_amount?: number
  frozen_until?: string
  released_at?: string
}

export interface DeviceReview extends ReviewBase {
  status: typeof reviewStatuses.device[number]
  action: 'register' | 'login'
  user_id?: number
  masked_email: string
  registered_count: number
  login_count: number
  expires_at: string
}

export type GuardReview = AffiliateReview | DeviceReview

/** A source event awaiting reconciliation, not a rebate ledger entry. */
export interface AffiliateSourceEvent {
  id: number
  source_kind: 'payment' | 'redeem' | 'admin_credit' | 'unknown'
  source_id?: number
  user_id?: number
  occurred_at?: string
  created_at: string
  reason: 'historical_settings_changed' | 'historical_terms_changed' | 'queued' | 'invalid_source'
}

export type PayoutDecision = 'paid' | 'cancelled'
export interface AffiliatePayout {
  id: number
  user_id: number
  amount: number
  status: 'reserved' | PayoutDecision
  created_by: number
  created_at: string
  decided_by?: number
  decided_at?: string
  payout_blocked: boolean
}

interface ReviewFilter {
  page: number
  page_size: number
  status?: string
  inviter_id?: number
}

export const guardAPI = {
  async listAffiliateSources(page: number, pageSize: number): Promise<PaginatedResponse<AffiliateSourceEvent>> {
    const { data } = await apiClient.get<PaginatedResponse<AffiliateSourceEvent>>('/admin/guard/affiliate-sources', {
      params: { page, page_size: pageSize },
    })
    return data
  },
  async listPayouts(userId: number): Promise<AffiliatePayout[]> {
    const { data } = await apiClient.get<AffiliatePayout[]>('/admin/guard/affiliate-payouts', {
      params: { user_id: userId },
    })
    return data
  },
  async reservePayout(userId: number, amount: number, key: string): Promise<AffiliatePayout> {
    const { data } = await apiClient.post<AffiliatePayout>(
      '/admin/guard/affiliate-payouts', { user_id: userId, amount }, { headers: { 'Idempotency-Key': key } },
    )
    return data
  },
  async decidePayout(userId: number, id: number, decision: PayoutDecision): Promise<AffiliatePayout> {
    const { data } = await apiClient.post<AffiliatePayout>(
      '/admin/guard/affiliate-payouts/' + id + '/decision', { user_id: userId, decision },
    )
    return data
  },
  async getPolicy(): Promise<GuardPolicy> {
    const { data } = await apiClient.get<GuardPolicy>('/admin/guard/policy')
    return data
  },
  async savePolicy(policy: GuardPolicy): Promise<GuardPolicy> {
    const { data } = await apiClient.put<GuardPolicy>('/admin/guard/policy', policy)
    return data
  },
  async listReviews(type: ReviewType, params: ReviewFilter): Promise<PaginatedResponse<GuardReview>> {
    const { data } = await apiClient.get<PaginatedResponse<GuardReview>>(
      '/admin/guard/' + type + '-reviews', { params },
    )
    return data
  },
  async decide(type: ReviewType, id: number, approve: boolean, reason: string) {
    const { data } = await apiClient.post<AffiliateReview | { id: number; approved: boolean }>(
      '/admin/guard/' + type + '-reviews/' + id + '/decision', { approve, reason },
    )
    return data
  },
}
