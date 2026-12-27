/**
 * User Groups API endpoints (non-admin)
 * Handles group-related operations for regular users
 */

import { apiClient } from './client'
import type { UserFacingGroup } from '@/types'

/**
 * Get available groups that the current user can bind to API keys
 * This returns groups based on user's permissions:
 * - Standard groups: public (non-exclusive) or explicitly allowed
 * - Subscription groups: user has active subscription
 * @returns List of available groups
 */
export async function getAvailable(signal?: AbortSignal): Promise<UserFacingGroup[]> {
  const { data } = await apiClient.get<UserFacingGroup[]>('/groups/available', { signal })
  return data
}

/** Group baselines only. Model names and operator assumptions stay private. */
export interface UserCachePlanPreview {
  group_id: number
  target_pct: number
  include_writes: boolean
  dynamic_enabled: boolean
}

export async function getCachePlanPreviews(signal?: AbortSignal): Promise<UserCachePlanPreview[]> {
  const { data } = await apiClient.get<UserCachePlanPreview[]>('/groups/cache-plan-previews', { signal })
  if (!Array.isArray(data) || data.some(plan => !Number.isSafeInteger(plan?.group_id) || plan.group_id <= 0)) {
    throw new TypeError('Invalid cache plan preview response')
  }
  return data
}

/** A server-selected rolling window for one group, independent of list filters. */
export interface UserCachePlanPeriod {
  group_id: number
  window_hours: 1 | 24 | 168
  start_time: string
  end_time: string
  requests: number
  eligible_tokens: number
  read_tokens: number
  additional_tokens: number
  include_writes: boolean
}

export type CachePeriodLoader = (groupId: number, signal: AbortSignal) => Promise<UserCachePlanPeriod>

export async function getCachePlanPeriod(groupId: number, signal?: AbortSignal): Promise<UserCachePlanPeriod> {
  if (!Number.isSafeInteger(groupId) || groupId <= 0) throw new RangeError('Invalid cache plan group ID')
  const { data } = await apiClient.get<UserCachePlanPeriod>('/groups/cache-plan-previews/' + groupId + '/period', { signal })
  if (data?.group_id !== groupId || ![1, 24, 168].includes(data.window_hours) ||
      typeof data.start_time !== 'string' || typeof data.end_time !== 'string' ||
      Date.parse(data.end_time) - Date.parse(data.start_time) !== data.window_hours * 3_600_000 ||
      typeof data.include_writes !== 'boolean' ||
      ![data.requests, data.eligible_tokens, data.read_tokens, data.additional_tokens].every(n => Number.isSafeInteger(n) && n >= 0) ||
      (!data.requests && data.eligible_tokens > 0) || data.read_tokens + data.additional_tokens > data.eligible_tokens) {
    throw new TypeError('Invalid cache plan period response')
  }
  return data
}

/**
 * Get current user's custom group rate multipliers
 * @returns Map of group_id to custom rate_multiplier
 */
export async function getUserGroupRates(): Promise<Record<number, number>> {
  const { data } = await apiClient.get<Record<number, number> | null>('/groups/rates')
  return data || {}
}

export const userGroupsAPI = {
  getAvailable,
  getCachePlanPreviews,
  getCachePlanPeriod,
  getUserGroupRates
}

export default userGroupsAPI
