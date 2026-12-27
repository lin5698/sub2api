import { apiClient } from '../client'

export interface CachePlan {
  mode: 'off' | 'inherit' | 'custom'
  target_pct: number
  model_targets: Record<string, number>
  dynamic_enabled: boolean
  window_hours: 1 | 24 | 168
  loss_pct: number
  include_writes: boolean
  show_to_users: boolean
  upstream_multiplier: number
  margin_pct: number
}

export interface CachePlanSettings {
  plan: CachePlan
  defaults: CachePlan
}

const path = '/admin/settings/cache-plan'

// Only an explicit null represents the global scope. Never drop an invalid group filter.
function scope(groupID: number | null) {
  if (groupID === null) return {}
  if (!Number.isSafeInteger(groupID) || groupID <= 0) throw new RangeError('Invalid cache plan group ID')
  return { group_id: groupID }
}

export async function getCachePlan(groupID: number | null): Promise<CachePlanSettings> {
  return (await apiClient.get<CachePlanSettings>(path, { params: scope(groupID) })).data
}

export async function saveCachePlan(groupID: number | null, plan: CachePlan): Promise<CachePlanSettings> {
  return (await apiClient.put<CachePlanSettings>(path, plan, { params: scope(groupID) })).data
}
