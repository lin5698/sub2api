import { apiClient } from '../client'

export type BalanceTemplate = '' | 'sub2api' | 'newapi' | 'native'
export type BalanceState = 'ok' | 'low' | 'empty' | 'failed' | 'off' | 'pending' | 'unsupported'
export type BalanceFilter = 'all' | BalanceState
export type BalanceErrorCode = 'unsupported' | 'invalid_source' | 'proxy_unavailable' | 'unauthorized' | 'rate_limited' | 'timeout' | 'unavailable' | 'invalid_response' | 'missing_credentials' | 'source_changed'

export interface BalanceReading {
  kind: 'wallet' | 'key' | 'subscription' | 'credits'
  amount: number | null
  limit?: number
  unit: string
  window?: string
  reset_at?: string
  unlimited?: boolean
}

export interface BalanceItem {
  account_id: number
  name: string
  platform: string
  account_type: string
  source: string
  target_revision?: string
  // A representative account ID, never a credential or a credential digest.
  source_id: number
  shared: number
  templates: BalanceTemplate[]
  template: BalanceTemplate
  threshold: number
  interval_minutes: number
  version: number
  has_access_token: boolean
  user_id?: number
  state: BalanceState
  reading?: BalanceReading
  checked_at?: string
  success_at?: string
  retry_at?: string
  error_code?: BalanceErrorCode
}

export interface BalanceSettings {
  template: BalanceTemplate
  threshold: number
  interval_minutes: number
  version: number
  user_id?: number
  access_token?: string
  expected_source?: string
  target_revision?: string
}

export interface BalanceList {
  items: BalanceItem[]
  wallet_total: number | null
  wallet_count: number
  excluded_count: number
}

export interface BalanceQuery {
  platform?: string
  type?: string
  status?: string
  group?: string | number
  search?: string
  privacy_mode?: string
}

export interface BalanceBatchResult {
  queried: number
  updated: number
  failed: number
  skipped: number
}

export async function listBalances(filters: BalanceQuery, signal?: AbortSignal): Promise<BalanceList> {
  // Only list filters belong in a URL, even if a caller passes a larger form object.
  const { platform, type, status, group, search, privacy_mode } = filters
  const params = { platform, type, status, group, search, privacy_mode }
  const { data } = await apiClient.get<BalanceList>('/admin/accounts/upstream-balances', { params, signal })
  return data
}

export async function refreshBalances(ids: number[], signal?: AbortSignal): Promise<BalanceBatchResult> {
  const { data } = await apiClient.post<BalanceBatchResult>('/admin/accounts/upstream-balances/refresh', { account_ids: ids }, { signal, timeout: 60_000 })
  return data
}

export async function saveBalance(id: number, settings: BalanceSettings, signal?: AbortSignal): Promise<void> {
  await apiClient.put('/admin/accounts/' + id + '/upstream-balance', settings, { signal })
}

export async function testBalance(id: number, settings: BalanceSettings, signal?: AbortSignal): Promise<BalanceReading> {
  const { data } = await apiClient.post<BalanceReading>('/admin/accounts/' + id + '/upstream-balance/test', settings, { signal, timeout: 20_000 })
  return data
}
