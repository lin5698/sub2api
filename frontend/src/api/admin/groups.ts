/**
 * Admin Groups API endpoints
 * Handles API key group management for administrators
 */

import { apiClient } from '../client'
import type {
  AdminGroup,
  GroupPlatform,
  CompositeModelRoute,
  CompositeModelRouteInput,
  CompositeRoutePreviewRequest,
  CompositeRouteDecision,
  CreateGroupRequest,
  UpdateGroupRequest,
  PaginatedResponse
} from '@/types'

export interface GlobalProbePolicy {
  enabled: boolean
  observe_new_rules: boolean
}

export async function getProbePolicy(): Promise<GlobalProbePolicy> {
  const { data } = await apiClient.get<GlobalProbePolicy>('/admin/groups/probe-policy')
  return data
}

export interface LiveCapability {
  supported: boolean
  reason?: string
}

/**
 * List all groups with pagination
 * @param page - Page number (default: 1)
 * @param pageSize - Items per page (default: 20)
 * @param filters - Optional filters (platform, status, is_exclusive, search)
 * @returns Paginated list of groups
 */
export async function list(
  page: number = 1,
  pageSize: number = 20,
  filters?: {
    platform?: GroupPlatform
    status?: 'active' | 'inactive'
    is_exclusive?: boolean
    search?: string
    sort_by?: string
    sort_order?: 'asc' | 'desc'
  },
  options?: {
    signal?: AbortSignal
  }
): Promise<PaginatedResponse<AdminGroupWithPricingState>> {
  const { data } = await apiClient.get<PaginatedResponse<AdminGroupWithPricingState>>('/admin/groups', {
    params: {
      page,
      page_size: pageSize,
      ...filters
    },
    signal: options?.signal
  })
  return data
}

type DirectoryFilter = { platform?: GroupPlatform; status?: 'active' }

function validDirectory(rows: AdminGroup[], filter: DirectoryFilter): boolean {
  return Array.isArray(rows) && rows.every(group =>
    Number.isSafeInteger(group?.id) && group.id > 0 && typeof group.name === 'string' &&
    typeof group.platform === 'string' && group.platform.length > 0 &&
    (!filter.platform || group.platform === filter.platform) &&
    (group.status === 'active' || (!filter.status && group.status === 'inactive'))
  ) && new Set(rows.map(group => group.id)).size === rows.length
}

// A partial directory would silently drop existing bindings when editing a channel.
// The paged endpoint has the same server-side scope, DTO and default sort as /all.
async function readDirectoryPages(filter: DirectoryFilter): Promise<AdminGroupWithPricingState[]> {
  const rows: AdminGroupWithPricingState[] = []
  let expectedTotal: number | undefined
  let pageSize: number | undefined
  for (let page = 1; ; page++) {
    // Historical reads normally fit in one page. On a transient first-page failure
    // retry once with smaller pages, as we do for the active directory below.
    let result: PaginatedResponse<AdminGroupWithPricingState>
    try {
      result = await list(page, pageSize ?? (filter.status ? 100 : 1000), filter)
    } catch (error) {
      if (page !== 1 || filter.status || !canRetryDirectory(error)) throw error
      result = await list(1, 100, filter)
    }
    if (!Number.isSafeInteger(result?.total) || result.total < 0 || result.page !== page ||
        !Number.isSafeInteger(result.page_size) || result.page_size < 1 ||
        (pageSize !== undefined && pageSize !== result.page_size) ||
        (expectedTotal !== undefined && result.total !== expectedTotal) ||
        result.pages !== Math.max(1, Math.ceil(result.total / result.page_size))) {
      throw new Error('Inconsistent group directory response')
    }
    expectedTotal = result.total
    pageSize = result.page_size
    if (!Array.isArray(result.items) || result.items.length !== Math.min(pageSize, expectedTotal - rows.length)) {
      throw new Error('Incomplete group directory response')
    }
    rows.push(...result.items)
    if (page === result.pages) break
  }
  if (!validDirectory(rows, filter)) throw new Error('Invalid group directory entries')
  return rows
}

function canRetryDirectory(error: unknown): boolean {
  if (!error || typeof error !== 'object') return false
  const { status, code, retry_after_seconds } = error as { status?: number; code?: string; retry_after_seconds?: number }
  if (code === 'ERR_CANCELED' || retry_after_seconds) return false
  return status === 0 || status === 408 || (typeof status === 'number' && status >= 500 && status < 600)
}

/** All active groups, optionally scoped to one platform. */
export async function getAll(platform?: GroupPlatform): Promise<AdminGroupWithPricingState[]> {
  const filter: DirectoryFilter = { status: 'active', platform }
  try {
    const { data } = await apiClient.get<AdminGroupWithPricingState[]>('/admin/groups/all', {
      params: platform ? { platform } : undefined
    })
    if (validDirectory(data, filter)) return data
  } catch (error) {
    // Respect cancellation, auth, policy and rate limits. Retry only transient reads.
    if (!canRetryDirectory(error)) throw error
  }
  return readDirectoryPages(filter)
}

/**
 * Get ALL groups including disabled ones — used by the API Key group filter so
 * that admins can filter users whose keys are still bound to a now-disabled group.
 */
export function getAllIncludingInactive(): Promise<AdminGroup[]> {
  // /all?include_inactive=true caps results before simple-mode filtering. Only
  // the paged endpoint provides a total for the actual set of visible groups.
  return readDirectoryPages({})
}

/**
 * Get active groups by platform
 * @param platform - Platform to filter by
 * @returns List of groups for the specified platform
 */
export async function getByPlatform(platform: GroupPlatform): Promise<AdminGroup[]> {
  return getAll(platform)
}

/** 获取当前 Sub2API 服务端的 Live 运行环境能力。 */
export async function getLiveCapability(): Promise<LiveCapability> {
  const { data } = await apiClient.get<LiveCapability>('/admin/groups/live-capability')
  return data
}

/**
 * Get group by ID
 * @param id - Group ID
 * @returns Group details
 */
export async function getById(id: number): Promise<AdminGroup> {
  const { data } = await apiClient.get<AdminGroup>(`/admin/groups/${id}`)
  return data
}

/**
 * Get concrete model names configured on enabled upstreams in an existing group.
 */
export async function getModelMappingCandidates(id: number, platform: GroupPlatform): Promise<string[]> {
  const { data } = await apiClient.get<{ models: string[] }>(
    `/admin/groups/${id}/model-mapping-candidates`, { params: { platform } }
  )
  return data.models || []
}

/** Get allowlist candidates; id=0 includes platform defaults for group creation. */
export async function getModelAllowlistCandidates(
  id: number,
  platform?: GroupPlatform
): Promise<string[]> {
  const { data } = await apiClient.get<{ models: string[] }>(
    `/admin/groups/${id}/model-allowlist-candidates`,
    {
      params: platform ? { platform } : undefined
    }
  )
  return data.models || []
}

/**
 * Create new group
 * @param groupData - Group data
 * @returns Created group
 */
export async function create(groupData: CreateGroupRequest): Promise<AdminGroup> {
  const { data } = await apiClient.post<AdminGroup>('/admin/groups', groupData)
  return data
}

/**
 * Duplicate a group on the server so configuration that is not present in the
 * list response is preserved. Keep the operation key after ambiguous failures
 * so a retry replays the original operation instead of creating another group.
 */
const duplicateOperationKeys = new Map<string, string>()

interface DuplicateOperationScope {
  adminID: string
  key: string
}

function getCurrentAdminID(): string | null {
  try {
    const rawUser = globalThis.localStorage?.getItem('auth_user')
    if (!rawUser) return null

    const user: unknown = JSON.parse(rawUser)
    if (typeof user !== 'object' || user === null) return null

    const id = (user as { id?: unknown }).id
    if (typeof id !== 'number' || !Number.isSafeInteger(id) || id <= 0) return null
    return String(id)
  } catch {
    return null
  }
}

function duplicateOperationScope(id: number): DuplicateOperationScope | null {
  const adminID = getCurrentAdminID()
  if (!adminID) return null

  return {
    adminID,
    key: `sub2api:admin:group-duplicate:${adminID}:${id}`
  }
}

function getStoredDuplicateOperationKey(storageKey: string): string | null {
  try {
    return globalThis.sessionStorage?.getItem(storageKey) ?? null
  } catch {
    return null
  }
}

function storeDuplicateOperationKey(storageKey: string, key: string | null): void {
  try {
    if (key) globalThis.sessionStorage?.setItem(storageKey, key)
    else globalThis.sessionStorage?.removeItem(storageKey)
  } catch {
    // In-memory retry protection still works when browser storage is unavailable.
  }
}

export async function duplicate(id: number): Promise<AdminGroup> {
  const scope = duplicateOperationScope(id)
  let idempotencyKey = scope
    ? duplicateOperationKeys.get(scope.key) ?? getStoredDuplicateOperationKey(scope.key)
    : null
  if (!idempotencyKey) {
    const requestID = globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`
    idempotencyKey = `group-duplicate-${scope?.adminID ?? 'unknown-admin'}-${id}-${requestID}`
  }
  if (scope) {
    duplicateOperationKeys.set(scope.key, idempotencyKey)
    storeDuplicateOperationKey(scope.key, idempotencyKey)
  }

  const { data } = await apiClient.post<AdminGroup>(`/admin/groups/${id}/duplicate`, undefined, {
    headers: { 'Idempotency-Key': idempotencyKey }
  })

  if (scope) {
    duplicateOperationKeys.delete(scope.key)
    storeDuplicateOperationKey(scope.key, null)
  }
  return data
}

/**
 * Update group
 * @param id - Group ID
 * @param updates - Fields to update
 * @returns Updated group
 */
export async function update(id: number, updates: UpdateGroupRequest): Promise<AdminGroup> {
  const { data } = await apiClient.put<AdminGroup>(`/admin/groups/${id}`, updates)
  return data
}

/**
 * Delete group
 * @param id - Group ID
 * @returns Success confirmation
 */
export async function deleteGroup(id: number): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(`/admin/groups/${id}`)
  return data
}

/**
 * Toggle group status
 * @param id - Group ID
 * @param status - New status
 * @returns Updated group
 */
export async function toggleStatus(id: number, status: 'active' | 'inactive'): Promise<AdminGroup> {
  return update(id, { status })
}

/**
 * Get group statistics
 * @param id - Group ID
 * @returns Group usage statistics
 */
export async function getStats(id: number): Promise<{
  total_api_keys: number
  active_api_keys: number
  total_requests: number
  total_cost: number
}> {
  const { data } = await apiClient.get<{
    total_api_keys: number
    active_api_keys: number
    total_requests: number
    total_cost: number
  }>(`/admin/groups/${id}/stats`)
  return data
}

/**
 * Get API keys in a group
 * @param id - Group ID
 * @param page - Page number
 * @param pageSize - Items per page
 * @returns Paginated list of API keys in the group
 */
export async function getGroupApiKeys(
  id: number,
  page: number = 1,
  pageSize: number = 20
): Promise<PaginatedResponse<any>> {
  const { data } = await apiClient.get<PaginatedResponse<any>>(`/admin/groups/${id}/api-keys`, {
    params: { page, page_size: pageSize }
  })
  return data
}

export async function listCompositeRoutes(id: number): Promise<CompositeModelRoute[]> {
  const { data } = await apiClient.get<CompositeModelRoute[]>(`/admin/groups/${id}/composite-routes`)
  return data
}

export async function createCompositeRoute(
  id: number,
  route: CompositeModelRouteInput
): Promise<CompositeModelRoute> {
  const { data } = await apiClient.post<CompositeModelRoute>(
    `/admin/groups/${id}/composite-routes`,
    route
  )
  return data
}

export async function updateCompositeRoute(
  id: number,
  routeId: number,
  route: CompositeModelRouteInput
): Promise<CompositeModelRoute> {
  const { data } = await apiClient.put<CompositeModelRoute>(
    `/admin/groups/${id}/composite-routes/${routeId}`,
    route
  )
  return data
}

export async function deleteCompositeRoute(
  id: number,
  routeId: number
): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(
    `/admin/groups/${id}/composite-routes/${routeId}`
  )
  return data
}

export async function previewCompositeRoute(
  id: number,
  request: CompositeRoutePreviewRequest
): Promise<CompositeRouteDecision> {
  const { data } = await apiClient.post<CompositeRouteDecision>(
    `/admin/groups/${id}/composite-routes/preview`,
    request
  )
  return data
}

/**
 * DeepSeek 官方计价状态（后端分组 DTO 字段 `deepseek_pricing_state`）。
 *
 * 峰谷按官方时段自动判定（Asia/Shanghai），管理员不能手动改判定，
 * 只能改分组自己的倍率。字段缺失（老数据 / 接口未下发）时必须容错：
 * 调用方按 `null` 处理，不渲染徽标而不是报错。
 */
export interface DeepSeekPricingState {
  /** "peak" | "valley" | "none" */
  state: string
  /** 人类可读说明，如「峰价时段 09:00-12:00 / 14:00-18:00」 */
  label?: string
  /** 固定 "Asia/Shanghai" */
  timezone?: string
  /** 当前生效的峰谷倍率；未启用时为 1 */
  multiplier?: number
}

/** 分组 DTO 上的可选峰谷状态；缺失时为 undefined。 */
export type GroupWithPricingState = {
  deepseek_pricing_state?: DeepSeekPricingState | null
}

/**
 * 管理端分组 DTO：基础分组字段 + 可选峰谷状态。
 * 峰谷状态是后端新加的可选字段，老数据 / 未下发时为 undefined，调用方必须容错。
 */
export type AdminGroupWithPricingState = AdminGroup & GroupWithPricingState

/**
 * Rate multiplier entry for a user in a group
 */
export interface GroupRateMultiplierEntry {
  user_id: number
  user_name: string
  user_email: string
  user_notes: string
  user_status: string
  rate_multiplier?: number | null
  rpm_override?: number | null
}

/**
 * Get rate multipliers for users in a group
 * @param id - Group ID
 * @returns List of user rate multiplier entries
 */
export async function getGroupRateMultipliers(id: number): Promise<GroupRateMultiplierEntry[]> {
  const { data } = await apiClient.get<GroupRateMultiplierEntry[]>(
    `/admin/groups/${id}/rate-multipliers`
  )
  return data
}

/**
 * Update group sort orders
 * @param updates - Array of { id, sort_order } objects
 * @returns Success confirmation
 */
export async function updateSortOrder(
  updates: Array<{ id: number; sort_order: number }>
): Promise<{ message: string }> {
  const { data } = await apiClient.put<{ message: string }>('/admin/groups/sort-order', {
    updates
  })
  return data
}

/**
 * Clear all rate multipliers for a group
 * @param id - Group ID
 * @returns Success confirmation
 */
export async function clearGroupRateMultipliers(id: number): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(`/admin/groups/${id}/rate-multipliers`)
  return data
}

/**
 * Batch set rate multipliers for users in a group
 * Only touches rate_multiplier column; preserves rpm_override on existing rows.
 */
export async function batchSetGroupRateMultipliers(
  id: number,
  entries: Array<{ user_id: number; rate_multiplier: number }>
): Promise<{ message: string }> {
  const { data } = await apiClient.put<{ message: string }>(
    `/admin/groups/${id}/rate-multipliers`,
    { entries }
  )
  return data
}

/**
 * RPM override entry for a user in a group
 */
export interface GroupRPMOverrideEntry {
  user_id: number
  user_name: string
  user_email: string
  user_notes: string
  user_status: string
  rpm_override: number
}

/**
 * Get RPM overrides for users in a group (subset of rate-multipliers endpoint).
 */
export async function getGroupRPMOverrides(id: number): Promise<GroupRPMOverrideEntry[]> {
  const { data } = await apiClient.get<GroupRateMultiplierEntry[]>(
    `/admin/groups/${id}/rate-multipliers`
  )
  return data
    .filter(e => e.rpm_override != null)
    .map(e => ({
      user_id: e.user_id,
      user_name: e.user_name,
      user_email: e.user_email,
      user_notes: e.user_notes,
      user_status: e.user_status,
      rpm_override: e.rpm_override as number
    }))
}

/**
 * Batch set RPM overrides for users in a group.
 * Only touches rpm_override column; preserves rate_multiplier on existing rows.
 */
export async function batchSetGroupRPMOverrides(
  id: number,
  entries: Array<{ user_id: number; rpm_override: number }>
): Promise<{ message: string }> {
  const { data } = await apiClient.put<{ message: string }>(
    `/admin/groups/${id}/rpm-overrides`,
    { entries }
  )
  return data
}

/**
 * Clear all RPM overrides for a group (preserves rate_multiplier).
 */
export async function clearGroupRPMOverrides(id: number): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(`/admin/groups/${id}/rpm-overrides`)
  return data
}

export interface GroupUsageSummary {
  group_id: number
  today_cost: number | null
  yesterday_cost: number | null
  total_cost: number | null
}

/** The group page requests local totals in the server timezone. */
export async function getUsageSummary(params?: { sections: true }): Promise<GroupUsageSummary[]> {
  const path = '/admin/groups/usage-summary'
  const { data } = params
    ? await apiClient.get<GroupUsageSummary[]>(path, { params: { ...params, usage_basis: 'local' } })
    : await apiClient.get<GroupUsageSummary[]>(path)
  return data
}

/**
 * Get capacity summary (concurrency/sessions/RPM) for all active groups
 */
export async function getCapacitySummary(): Promise<
  { group_id: number; concurrency_used: number; concurrency_max: number; sessions_used: number; sessions_max: number; rpm_used: number; rpm_max: number }[]
> {
  const { data } = await apiClient.get<
    { group_id: number; concurrency_used: number; concurrency_max: number; sessions_used: number; sessions_max: number; rpm_used: number; rpm_max: number }[]
  >('/admin/groups/capacity-summary')
  return data
}

export async function syncUpstreamModels(group_ids: number[], platform: string): Promise<{ models: string[], failed_accounts: number, total_accounts: number }> {
  const { data } = await apiClient.post('/admin/groups/models/sync-upstream', { group_ids, platform })
  return data
}

export const groupsAPI = {
  list,
  getAll,
  getByPlatform,
  getAllIncludingInactive,
  getLiveCapability,
  getProbePolicy,
  getById,
  getModelAllowlistCandidates,
  getModelMappingCandidates,
  syncUpstreamModels,
  create,
  duplicate,
  update,
  delete: deleteGroup,
  toggleStatus,
  getStats,
  getGroupApiKeys,
  listCompositeRoutes,
  createCompositeRoute,
  updateCompositeRoute,
  deleteCompositeRoute,
  previewCompositeRoute,
  getGroupRateMultipliers,
  clearGroupRateMultipliers,
  batchSetGroupRateMultipliers,
  getGroupRPMOverrides,
  clearGroupRPMOverrides,
  batchSetGroupRPMOverrides,
  updateSortOrder,
  getUsageSummary,
  getCapacitySummary
}

export default groupsAPI
