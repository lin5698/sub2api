/**
 * Usage tracking API endpoints
 * Handles usage logs and statistics retrieval
 */

import { apiClient } from './client'
import type {
  UsageLog,
  UsageQueryParams,
  UsageStatsResponse,
  UsageStatsMetadata,
  PaginatedResponse,
  TrendDataPoint,
  ModelStat,
  GroupStat,
  UsageRequestType,
  UserErrorRequest,
  UserErrorRequestDetail,
  UserErrorListParams
} from '@/types'

// ==================== Dashboard Types ====================

export interface PlatformDashboardStats {
  platform: string
  total_requests: number | null
  total_tokens: number | null
  total_actual_cost: number | null
  today_requests: number | null
  today_tokens: number | null
  today_actual_cost: number | null
}

export interface UserDashboardStats extends UsageStatsMetadata {
  safe_since?: string
  usage_availability?: {
    total: boolean
    today: boolean
    performance: boolean
    wallet_cost_24h: boolean
    wallet_cost_7d: boolean
    wallet_cost_30d: boolean
  }
  total_api_keys: number
  active_api_keys: number
  total_requests: number | null
  total_input_tokens: number | null
  total_output_tokens: number | null
  total_cache_creation_tokens: number | null
  total_cache_read_tokens: number | null
  total_tokens: number | null
  total_cost: number | null // 标准计费
  total_actual_cost: number | null // 实际扣除
  wallet_cost_24h: number | null
  wallet_cost_7d: number | null
  wallet_cost_30d: number | null
  today_requests: number | null
  today_input_tokens: number | null
  today_output_tokens: number | null
  today_cache_creation_tokens: number | null
  today_cache_read_tokens: number | null
  today_tokens: number | null
  today_cost: number | null // 今日标准计费
  today_actual_cost: number | null // 今日实际扣除
  average_duration_ms: number | null
  rpm: number | null // 近5分钟平均每分钟请求数
  tpm: number | null // 近5分钟平均每分钟Token数
  by_platform?: PlatformDashboardStats[]
}

export interface TrendParams {
  start_time?: string
  end_time?: string
  start_date?: string
  end_date?: string
  granularity?: 'day' | 'hour'
  api_key_id?: number
  model?: string
  group_id?: number
  request_type?: UsageRequestType
  stream?: boolean
  native_compaction_v2?: boolean | null
  billing_type?: number | null
  billing_mode?: string | null
  timezone?: string
}

export interface TrendResponse extends UsageStatsMetadata {
  trend: TrendDataPoint[]
  start_date: string
  end_date: string
  granularity: string
}

export interface ModelStatsResponse extends UsageStatsMetadata {
  models: ModelStat[]
  start_date: string
  end_date: string
}

export interface ApiKeyDailyUsagePoint {
  date: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  total_tokens: number
  cost: number
  actual_cost: number
}

export interface ApiKeyDailyUsageResponse extends UsageStatsMetadata {
  items: ApiKeyDailyUsagePoint[]
  days: number
  start_date: string
  end_date: string
}

export interface UsageDashboardSnapshotV2Params extends TrendParams {
  allow_partial?: boolean
  include_trend?: boolean
  include_model_stats?: boolean
  include_group_stats?: boolean
}

export type UsageSectionErrors = Partial<Record<'trend' | 'models' | 'groups', 'usage_stats_incomplete' | 'failed'>>

export interface UsageDashboardSnapshotV2Response extends UsageStatsMetadata {
  section_errors?: UsageSectionErrors
  generated_at: string
  start_date: string
  end_date: string
  granularity: string
  trend?: TrendDataPoint[]
  models?: ModelStat[]
  groups?: GroupStat[]
}

/**
 * List usage logs with optional filters
 * @param page - Page number (default: 1)
 * @param pageSize - Items per page (default: 20)
 * @param apiKeyId - Filter by API key ID
 * @returns Paginated list of usage logs
 */
export async function list(
  page: number = 1,
  pageSize: number = 20,
  apiKeyId?: number
): Promise<PaginatedResponse<UsageLog>> {
  const params: UsageQueryParams = {
    page,
    page_size: pageSize
  }

  if (apiKeyId !== undefined) {
    params.api_key_id = apiKeyId
  }

  const { data } = await apiClient.get<PaginatedResponse<UsageLog>>('/usage', {
    params
  })
  return data
}

/**
 * Get usage logs with advanced query parameters
 * @param params - Query parameters for filtering and pagination
 * @returns Paginated list of usage logs
 */
export async function query(
  params: UsageQueryParams & { sort_by?: string; sort_order?: 'asc' | 'desc' },
  config: { signal?: AbortSignal } = {}
): Promise<PaginatedResponse<UsageLog>> {
  const { data } = await apiClient.get<PaginatedResponse<UsageLog>>('/usage', {
    ...config,
    params
  })
  return data
}

/**
 * Get usage statistics for a specific period
 * @param period - Time period ('today', 'week', 'month', 'year')
 * @param apiKeyId - Optional API key ID filter
 * @returns Usage statistics
 */
export async function getStats(
  paramsOrPeriod: (UsageQueryParams & { period?: string; timezone?: string }) | string = 'today',
  apiKeyId?: number
): Promise<UsageStatsResponse> {
  const params: Record<string, unknown> = typeof paramsOrPeriod === 'string'
    ? { period: paramsOrPeriod }
    : { ...paramsOrPeriod }

  if (apiKeyId !== undefined) {
    params.api_key_id = apiKeyId
  }

  const { data } = await apiClient.get<UsageStatsResponse>('/usage/stats', {
    params: { ...params, usage_basis: 'local' }
  })
  return data
}

/**
 * Get usage statistics for a date range
 * @param startDate - Start date (YYYY-MM-DD format)
 * @param endDate - End date (YYYY-MM-DD format)
 * @param apiKeyId - Optional API key ID filter
 * @returns Usage statistics
 */
export async function getStatsByDateRange(
  startDate: string,
  endDate: string,
  apiKeyId?: number
): Promise<UsageStatsResponse> {
  const params: Record<string, unknown> = {
    start_date: startDate,
    end_date: endDate
  }

  if (apiKeyId !== undefined) {
    params.api_key_id = apiKeyId
  }

  const { data } = await apiClient.get<UsageStatsResponse>('/usage/stats', {
    params: { ...params, usage_basis: 'local' }
  })
  return data
}

/**
 * Get usage by date range
 * @param startDate - Start date (YYYY-MM-DD format)
 * @param endDate - End date (YYYY-MM-DD format)
 * @param apiKeyId - Optional API key ID filter
 * @returns Usage logs within date range
 */
export async function getByDateRange(
  startDate: string,
  endDate: string,
  apiKeyId?: number
): Promise<PaginatedResponse<UsageLog>> {
  const params: UsageQueryParams = {
    start_date: startDate,
    end_date: endDate,
    page: 1,
    page_size: 100
  }

  if (apiKeyId !== undefined) {
    params.api_key_id = apiKeyId
  }

  const { data } = await apiClient.get<PaginatedResponse<UsageLog>>('/usage', {
    params
  })
  return data
}

/**
 * Get detailed usage log by ID
 * @param id - Usage log ID
 * @returns Usage log details
 */
export async function getById(id: number): Promise<UsageLog> {
  const { data } = await apiClient.get<UsageLog>(`/usage/${id}`)
  return data
}

// ==================== Dashboard API ====================

/**
 * Get user dashboard statistics
 * @returns Dashboard statistics for current user
 */
export async function getDashboardStats(): Promise<UserDashboardStats> {
  const { data } = await apiClient.get<UserDashboardStats>('/usage/dashboard/stats', {
    params: { usage_basis: 'local' }
  })
  return data
}

/**
 * Get user usage trend data
 * @param params - Query parameters for filtering
 * @returns Usage trend data for current user
 */
export async function getDashboardTrend(params?: TrendParams): Promise<TrendResponse> {
  const { data } = await apiClient.get<TrendResponse>('/usage/dashboard/trend', {
    params: { ...params, usage_basis: 'local' }
  })
  return data
}

/**
 * Get user model usage statistics
 * @param params - Query parameters for filtering
 * @returns Model usage statistics for current user
 */
export async function getDashboardModels(params?: {
  start_time?: string
  end_time?: string
  start_date?: string
  end_date?: string
  api_key_id?: number
  model?: string
  model_source?: 'requested'
  group_id?: number
  request_type?: UsageRequestType
  stream?: boolean
  native_compaction_v2?: boolean | null
  billing_type?: number | null
  billing_mode?: string | null
  timezone?: string
}): Promise<ModelStatsResponse> {
  const { data } = await apiClient.get<ModelStatsResponse>('/usage/dashboard/models', {
    params: { ...params, usage_basis: 'local' }
  })
  return data
}

/**
 * Get daily usage details for one API key owned by the current user.
 * @param apiKeyId - API key ID
 * @param days - Number of days to include (1-90)
 * @returns Daily usage detail rows
 */
export async function getMyApiKeyDailyUsage(
  apiKeyId: number,
  days: number = 30
): Promise<ApiKeyDailyUsageResponse> {
  const { data } = await apiClient.get<ApiKeyDailyUsageResponse>(
    `/user/api-keys/${apiKeyId}/usage/daily`,
    { params: { days, usage_basis: 'local' } }
  )
  return data
}

export async function getDashboardSnapshotV2(
  params?: UsageDashboardSnapshotV2Params
): Promise<UsageDashboardSnapshotV2Response> {
  const { data } = await apiClient.get<UsageDashboardSnapshotV2Response>(
    '/usage/dashboard/snapshot-v2',
    { params: { ...params, usage_basis: 'local' } }
  )
  return data
}

export interface BatchApiKeyUsageStats {
  api_key_id: number
  today_actual_cost: number | null
  total_actual_cost: number | null
}

export interface BatchApiKeysUsageResponse extends UsageStatsMetadata {
  stats: Record<string, BatchApiKeyUsageStats>
}

/**
 * Get batch usage stats for user's own API keys
 * @param apiKeyIds - Array of API key IDs
 * @param options - Optional request options
 * @returns Usage stats map keyed by API key ID
 */
export async function getDashboardApiKeysUsage(
  apiKeyIds: number[],
  options?: {
    signal?: AbortSignal
  }
): Promise<BatchApiKeysUsageResponse> {
  // DashboardAPIKeysUsage accepts at most 100 IDs, even on larger key list pages.
  const batchSize = 100
  const signal = options?.signal
  const requestBatch = async (ids: number[]) => {
    const { data } = await apiClient.post<BatchApiKeysUsageResponse>(
      '/usage/dashboard/api-keys-usage',
      { api_key_ids: ids },
      { params: { usage_basis: 'local' }, signal }
    )
    return data
  }
  if (apiKeyIds.length <= batchSize) return requestBatch(apiKeyIds)

  const result: BatchApiKeysUsageResponse = { stats: {} }
  signal?.throwIfAborted()
  for (let start = 0; start < apiKeyIds.length; start += batchSize) {
    const { stats, ...metadata } = await requestBatch(apiKeyIds.slice(start, start + batchSize))
    signal?.throwIfAborted()
    if (!stats || typeof stats !== 'object' || Array.isArray(stats)) {
      throw new Error('Invalid API key usage stats response')
    }
    Object.assign(result.stats, stats)
    Object.assign(result, metadata)
  }
  return result
}

export async function listMyErrorRequests(
  params: UserErrorListParams
): Promise<PaginatedResponse<UserErrorRequest>> {
  const { data } = await apiClient.get<PaginatedResponse<UserErrorRequest>>('/usage/errors', {
    params
  })
  return data
}

export async function getMyErrorDetail(id: number): Promise<UserErrorRequestDetail> {
  const { data } = await apiClient.get<UserErrorRequestDetail>(`/usage/errors/${id}`)
  return data
}

export const usageAPI = {
  list,
  query,
  getStats,
  getStatsByDateRange,
  getByDateRange,
  getById,
  // Dashboard
  getDashboardStats,
  getDashboardTrend,
  getDashboardModels,
  getMyApiKeyDailyUsage,
  getDashboardSnapshotV2,
  getDashboardApiKeysUsage,
  // Error requests
  listMyErrorRequests,
  getMyErrorDetail
}

export default usageAPI
